package health

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"healthmata/internal/config"
	"healthmata/internal/health/catalog"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
	"healthmata/pkg/locale"
)

const dateFormatYMD = "2006-01-02"

var metricSpecRegistry = map[string]MetricSpec{
	MetricBloodPressure: {
		Unit:         UnitBloodPressure,
		RequiresPair: true,
		MinPrimary:   config.BloodPressureSystolicMin,
		MaxPrimary:   config.BloodPressureSystolicMax,
		MinSecondary: config.BloodPressureDiastolicMin,
		MaxSecondary: config.BloodPressureDiastolicMax,
	},
	MetricHeartRate: {
		Unit:         UnitHeartRate,
		RequiresPair: false,
		MinPrimary:   config.HeartRateMinBPM,
		MaxPrimary:   config.HeartRateMaxBPM,
	},
	MetricWeight: {
		Unit:         UnitWeight,
		RequiresPair: false,
		MinPrimary:   config.WeightMinKG,
		MaxPrimary:   config.WeightMaxKG,
	},
	MetricTemperature: {
		Unit:         UnitTemperature,
		RequiresPair: false,
		MinPrimary:   config.TemperatureMinCelsius,
		MaxPrimary:   config.TemperatureMaxCelsius,
	},
}

// Service exposes Flow 04 health check-in, manual measurement, and deterministic analysis operations.
type Service interface {
	CreateCheckinSession(ctx context.Context, actorID, profileID, idempotencyKey, loc string) (*CheckinSessionResponse, error)
	GetCheckinSession(ctx context.Context, actorID, profileID, sessionID, loc string) (*CheckinSessionResponse, error)
	SubmitAnswer(ctx context.Context, actorID, profileID, sessionID, idempotencyKey string, req SubmitAnswerRequest) (*CheckinSessionResponse, error)
	SubmitAnswersBatch(ctx context.Context, actorID, profileID, sessionID, idempotencyKey string, req SubmitBatchAnswersRequest) (*CheckinSessionResponse, error)
	SubmitCheckin(ctx context.Context, actorID, profileID, sessionID, idempotencyKey string, req SubmitCheckinRequest) (*SubmitCheckinResponse, error)
	CreateMeasurement(ctx context.Context, actorID, profileID, idempotencyKey string, req CreateMeasurementRequest) (*HealthRecordItem, error)
	ListHealthRecords(ctx context.Context, actorID, profileID string, recordType, metricType, fromStr, toStr, cursor string, limit int) (*HealthRecordListResponse, error)
	GetHealthRecordDetail(ctx context.Context, actorID, profileID, recordID, loc string) (*HealthRecordItem, error)
	AmendMeasurement(ctx context.Context, actorID, profileID, recordID, idempotencyKey string, req AmendMeasurementRequest) (*HealthRecordItem, error)
	GetAnalysis(ctx context.Context, actorID, profileID string, periodDays int, endDateStr, loc string) (*AnalysisResponse, error)
}

type serviceImpl struct {
	repo     Repository
	author   authz.ProfileAuthorizer
	selector catalog.QuestionSelector
	nowFn    func() time.Time
}

// NewService constructs a Flow 04 health Service with question bank + adaptive question selector.
func NewService(repo Repository, author authz.ProfileAuthorizer, selector catalog.QuestionSelector) Service {
	if selector == nil {
		selector = catalog.NewRuleBasedQuestionSelector()
	}
	return &serviceImpl{
		repo:     repo,
		author:   author,
		selector: selector,
		nowFn:    func() time.Time { return time.Now().UTC() },
	}
}

func mapAuthzError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, authz.ErrAuthRequired):
		return ErrAuthRequired
	case errors.Is(err, authz.ErrInvalidProfileID):
		return fmt.Errorf("%w: %v", ErrValidationFailed, err)
	case errors.Is(err, authz.ErrProfileNotFound):
		return ErrNotFound
	case errors.Is(err, authz.ErrProfileForbidden):
		return ErrAccessDenied
	default:
		return err
	}
}

func validateUUID(raw, field string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if !id.IsValidUUID(trimmed) {
		return "", fmt.Errorf("%w: %s must be a valid UUID", ErrValidationFailed, field)
	}
	return trimmed, nil
}

func validateIdempotencyKey(key string) (string, error) {
	trimmed := strings.TrimSpace(key)
	if len(trimmed) > config.MaxIdempotencyKeyLength {
		return "", fmt.Errorf("%w: Idempotency-Key exceeds %d characters", ErrValidationFailed, config.MaxIdempotencyKeyLength)
	}
	return trimmed, nil
}

func hashPayload(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func loadLocation(tz string) (*time.Location, string) {
	name := strings.TrimSpace(tz)
	if name == "" {
		name = authz.DefaultProfileTimezone
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		name = authz.DefaultProfileTimezone
		loc, err = time.LoadLocation(name)
		if err != nil {
			return time.UTC, "UTC"
		}
	}
	return loc, name
}

func buildAnsweredMap(rows []CheckinAnswer) map[string]catalog.AnsweredState {
	m := make(map[string]catalog.AnsweredState, len(rows))
	for _, a := range rows {
		m[a.QuestionID] = catalog.AnsweredState{
			QuestionID:   a.QuestionID,
			AnswerCode:   a.AnswerCode,
			NumericValue: a.NumericValue,
			Unit:         a.Unit,
			Skipped:      a.Skipped,
		}
	}
	return m
}

func (s *serviceImpl) loadBank(ctx context.Context, version string) (*catalog.QuestionBank, error) {
	bank, err := s.repo.LoadQuestionBank(ctx, version)
	if err != nil {
		return nil, err
	}
	return bank, nil
}

func (s *serviceImpl) buildSessionResponse(bank *catalog.QuestionBank, detail *CheckinSessionDetail, opID, loc string, nextOverride *catalog.QuestionDef, readyOverride *bool) *CheckinSessionResponse {
	normLoc := locale.Normalize(loc)
	answeredMap := buildAnsweredMap(detail.Answers)
	active := s.selector.ActiveQuestions(bank, answeredMap, detail.Session.AISelectedIDs)

	summaries := make([]LocalizedAnswerSummary, 0, len(active))
	answeredCount := 0
	for _, q := range active {
		st, ok := answeredMap[q.ID]
		if !ok {
			continue
		}
		if !st.Skipped {
			answeredCount++
		}
		summaries = append(summaries, LocalizedAnswerSummary{
			QuestionID:   q.ID,
			Prompt:       q.Prompt.Get(normLoc),
			AnswerCode:   st.AnswerCode,
			NumericValue: st.NumericValue,
			Unit:         st.Unit,
			AnswerLabel:  bank.OptionLabel(q.ID, st.AnswerCode, st.Skipped, normLoc),
			Skipped:      st.Skipped,
		})
	}

	var nextQ *catalog.LocalizedQuestion
	var anchorQuestions []catalog.LocalizedQuestion
	var followupQuestions []catalog.LocalizedQuestion
	ready := false
	if detail.Session.Status == SessionStatusDraft {
		for _, q := range bank.Questions {
			if q.Tier == catalog.TierCore || q.Tier == catalog.TierMandatoryFollowup {
				anchorQuestions = append(anchorQuestions, q.Localize(normLoc))
			}
		}
		for _, q := range active {
			if _, ok := answeredMap[q.ID]; ok {
				continue
			}
			if q.Tier == catalog.TierMandatoryFollowup || q.Tier == catalog.TierAdaptiveFollowup {
				followupQuestions = append(followupQuestions, q.Localize(normLoc))
			}
		}
		if readyOverride != nil {
			ready = *readyOverride
			if nextOverride != nil {
				lq := nextOverride.Localize(normLoc)
				nextQ = &lq
			}
		} else {
			for i := range active {
				if _, ok := answeredMap[active[i].ID]; !ok {
					lq := active[i].Localize(normLoc)
					nextQ = &lq
					break
				}
			}
			ready = nextQ == nil && detail.Session.AICompleted
		}
	} else {
		ready = true
	}

	return &CheckinSessionResponse{
		OperationID:          opID,
		SessionID:            detail.Session.ID,
		ProfileID:            detail.Session.ProfileID,
		QuestionnaireVersion: detail.Session.QuestionnaireVersion,
		Status:               detail.Session.Status,
		Version:              detail.Session.Version,
		Locale:               normLoc,
		AnsweredCount:        answeredCount,
		TotalActiveQuestions: len(active),
		ReadyForReview:       ready,
		SelectorSource:       detail.Session.SelectorSource,
		AIModelVersion:       detail.Session.AIModelVersion,
		PromptVersion:        detail.Session.PromptVersion,
		NextQuestion:         nextQ,
		AnchorQuestions:      anchorQuestions,
		FollowupQuestions:    followupQuestions,
		Answers:              summaries,
		ReportedAt:           detail.Session.ReportedAt,
	}
}

func (s *serviceImpl) CreateCheckinSession(ctx context.Context, actorID, profileID, idempotencyKey, loc string) (*CheckinSessionResponse, error) {
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeWriteHealth)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	key, err := validateIdempotencyKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	bank, err := s.loadBank(ctx, catalog.QuestionnaireVersionV1)
	if err != nil {
		return nil, err
	}

	initialActive := s.selector.ActiveQuestions(bank, map[string]catalog.AnsweredState{}, nil)
	initialOrder := make([]string, 0, len(initialActive))
	for _, q := range initialActive {
		initialOrder = append(initialOrder, q.ID)
	}

	payloadHash := hashPayload(struct {
		ProfileID string `json:"profile_id"`
		Command   string `json:"command"`
	}{ProfileID: access.ProfileID, Command: CommandCreateCheckinSession})

	detail, opID, _, err := s.repo.CreateCheckinSessionTx(ctx, access.ProfileID, actorID, key, payloadHash, initialOrder, s.nowFn())
	if err != nil {
		return nil, err
	}
	return s.buildSessionResponse(bank, detail, opID, loc, nil, nil), nil
}

func (s *serviceImpl) GetCheckinSession(ctx context.Context, actorID, profileID, sessionID, loc string) (*CheckinSessionResponse, error) {
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeViewHealth)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	validSessionID, err := validateUUID(sessionID, "sessionId")
	if err != nil {
		return nil, err
	}
	detail, err := s.repo.GetCheckinSessionDetail(ctx, access.ProfileID, validSessionID)
	if err != nil {
		return nil, err
	}
	bank, err := s.loadBank(ctx, detail.Session.QuestionnaireVersion)
	if err != nil {
		return nil, err
	}
	return s.buildSessionResponse(bank, detail, "", loc, nil, nil), nil
}

func (s *serviceImpl) loadRecentProfileContext(ctx context.Context, profileID string, nowUTC time.Time) *catalog.RecentProfileContext {
	startUTC := nowUTC.AddDate(0, 0, -config.RecentContextWindowDays)
	source, err := s.repo.LoadPeriodSourceData(ctx, profileID, startUTC, nowUTC)
	if err != nil || source == nil {
		return nil
	}

	out := &catalog.RecentProfileContext{
		WindowDays:         config.RecentContextWindowDays,
		RecentCheckinCount: len(source.Checkins),
		SymptomDays7d:      map[string]int{},
	}

	sleepSum := 0.0
	sleepCount := 0
	for _, ch := range source.Checkins {
		for _, a := range ch.Answers {
			if a.Skipped {
				continue
			}
			if a.QuestionID == catalog.QuestionSleepHours && a.NumericValue != nil {
				sleepSum += *a.NumericValue
				sleepCount++
			}
			if a.QuestionID == catalog.QuestionSymptom && a.AnswerCode != nil && *a.AnswerCode != catalog.SymptomNone {
				out.SymptomDays7d[*a.AnswerCode]++
			}
		}
	}
	if sleepCount > 0 {
		avg := round1(sleepSum / float64(sleepCount))
		out.AvgSleepHours7d = &avg
	}

	latestByMetric := map[string]catalog.RecentMeasurementSummary{}
	for _, m := range source.Measurements {
		if m.ValuePrimary == nil {
			continue
		}
		latestByMetric[m.MetricType] = catalog.RecentMeasurementSummary{
			MetricType:      m.MetricType,
			LatestPrimary:   *m.ValuePrimary,
			LatestSecondary: m.ValueSecondary,
			Unit:            m.Unit,
		}
	}
	for _, summary := range latestByMetric {
		out.LatestMeasurements = append(out.LatestMeasurements, summary)
	}
	sort.Slice(out.LatestMeasurements, func(i, j int) bool {
		return out.LatestMeasurements[i].MetricType < out.LatestMeasurements[j].MetricType
	})
	return out
}

func (s *serviceImpl) SubmitAnswer(ctx context.Context, actorID, profileID, sessionID, idempotencyKey string, req SubmitAnswerRequest) (*CheckinSessionResponse, error) {
	qID := strings.TrimSpace(req.QuestionID)
	payloadHash := hashPayload(struct {
		SessionID       string   `json:"session_id"`
		QuestionID      string   `json:"question_id"`
		AnswerCode      *string  `json:"answer_code"`
		NumericValue    *float64 `json:"numeric_value"`
		Skipped         bool     `json:"skipped"`
		ExpectedVersion int      `json:"expected_version"`
	}{
		SessionID:       strings.TrimSpace(sessionID),
		QuestionID:      qID,
		AnswerCode:      req.AnswerCode,
		NumericValue:    req.NumericValue,
		Skipped:         req.Skipped,
		ExpectedVersion: req.ExpectedVersion,
	})
	return s.submitAnswersInternal(ctx, actorID, profileID, sessionID, idempotencyKey, req.ExpectedVersion, req.Locale, CommandSubmitCheckinAnswer, payloadHash, []AnswerInput{
		{
			QuestionID:      qID,
			RawAnswerCode:   req.AnswerCode,
			RawNumericValue: req.NumericValue,
			Skipped:         req.Skipped,
		},
	})
}

func (s *serviceImpl) SubmitAnswersBatch(ctx context.Context, actorID, profileID, sessionID, idempotencyKey string, req SubmitBatchAnswersRequest) (*CheckinSessionResponse, error) {
	inputs := make([]AnswerInput, 0, len(req.Answers))
	for _, it := range req.Answers {
		inputs = append(inputs, AnswerInput{
			QuestionID:      strings.TrimSpace(it.QuestionID),
			RawAnswerCode:   it.AnswerCode,
			RawNumericValue: it.NumericValue,
			Skipped:         it.Skipped,
		})
	}
	payloadHash := hashPayload(struct {
		SessionID       string            `json:"session_id"`
		Answers         []BatchAnswerItem `json:"answers"`
		ExpectedVersion int               `json:"expected_version"`
	}{
		SessionID:       strings.TrimSpace(sessionID),
		Answers:         req.Answers,
		ExpectedVersion: req.ExpectedVersion,
	})
	return s.submitAnswersInternal(ctx, actorID, profileID, sessionID, idempotencyKey, req.ExpectedVersion, req.Locale, CommandSubmitCheckinAnswersBatch, payloadHash, inputs)
}

func (s *serviceImpl) submitAnswersInternal(ctx context.Context, actorID, profileID, sessionID, idempotencyKey string, expectedVersion int, loc, cmdType, payloadHash string, inputs []AnswerInput) (*CheckinSessionResponse, error) {
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeWriteHealth)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	validSessionID, err := validateUUID(sessionID, "sessionId")
	if err != nil {
		return nil, err
	}
	key, err := validateIdempotencyKey(idempotencyKey)
	if err != nil {
		return nil, err
	}

	nowUTC := s.nowFn()
	var cachedBank *catalog.QuestionBank
	detail, opID, replayed, err := s.repo.UpsertCheckinAnswersTx(ctx, UpsertAnswersTxParams{
		ProfileID:       access.ProfileID,
		ActorID:         actorID,
		SessionID:       validSessionID,
		ExpectedVersion: expectedVersion,
		Answers:         inputs,
		CommandType:     cmdType,
		LoadBankFn: func(ctx context.Context, version string) (*catalog.QuestionBank, error) {
			b, loadErr := s.loadBank(ctx, version)
			if loadErr == nil {
				cachedBank = b
			}
			return b, loadErr
		},
		PruneInvalidFn: func(bank *catalog.QuestionBank, answered map[string]catalog.AnsweredState, existingSelected []string) ([]string, []string) {
			valid := s.selector.PruneInvalidFollowups(bank, answered, existingSelected)
			validSet := map[string]bool{}
			for _, idVal := range valid {
				validSet[idVal] = true
			}
			var removed []string
			for _, prevID := range existingSelected {
				if !validSet[prevID] {
					removed = append(removed, prevID)
				}
			}
			for _, q := range bank.Questions {
				if q.Tier == catalog.TierMandatoryFollowup && !catalog.EvaluateTriggerRule(q.TriggerRule, answered) {
					if _, exists := answered[q.ID]; exists {
						removed = append(removed, q.ID)
					}
				}
			}
			return valid, removed
		},
		IdempotencyKey: key,
		PayloadHash:    payloadHash,
		NowUTC:         nowUTC,
	})
	if err != nil {
		return nil, err
	}
	if cachedBank == nil {
		cachedBank, err = s.loadBank(ctx, detail.Session.QuestionnaireVersion)
		if err != nil {
			return nil, err
		}
	}
	if replayed {
		return s.buildSessionResponse(cachedBank, detail, opID, loc, nil, nil), nil
	}

	// Run question selection outside DB transaction so external Gemini calls never hold row locks.
	answeredAfter := buildAnsweredMap(detail.Answers)
	var recentCtx *catalog.RecentProfileContext
	if _, isAdaptive := s.selector.(*catalog.HybridAdaptiveQuestionSelector); isAdaptive {
		anchorDone := true
		for _, aq := range s.selector.ActiveQuestions(cachedBank, answeredAfter, detail.Session.AISelectedIDs) {
			if _, ok := answeredAfter[aq.ID]; !ok {
				anchorDone = false
				break
			}
		}
		if anchorDone && !detail.Session.AICompleted {
			recentCtx = s.loadRecentProfileContext(ctx, access.ProfileID, nowUTC)
		}
	}

	decision := s.selector.SelectNext(ctx, cachedBank, answeredAfter, detail.Session.AISelectedIDs, detail.Session.AICompleted, recentCtx)
	selectedBatch := decision.SelectedAdaptiveIDs

	if len(selectedBatch) > 0 || decision.AICompleted != detail.Session.AICompleted {
		nextSelected := append([]string(nil), detail.Session.AISelectedIDs...)
		for _, sid := range selectedBatch {
			if sid != "" && !slices.Contains(nextSelected, sid) {
				nextSelected = append(nextSelected, sid)
			}
		}
		activeNow := s.selector.ActiveQuestions(cachedBank, answeredAfter, nextSelected)
		nextOrder := make([]string, 0, len(activeNow))
		for _, q := range activeNow {
			nextOrder = append(nextOrder, q.ID)
		}

		// Preserve GEMINI / RULE_FALLBACK audit trail when finalizing after quota/candidates exhaustion.
		source := detail.Session.SelectorSource
		modelVer := detail.Session.AIModelVersion
		promptVer := detail.Session.PromptVersion
		if decision.SelectorSource == catalog.SelectorSourceGemini || decision.SelectorSource == catalog.SelectorSourceRuleFallback {
			source = decision.SelectorSource
			modelVer = decision.ModelVersion
			promptVer = decision.PromptVersion
		} else if source == "" {
			source = decision.SelectorSource
		}

		if err := s.repo.UpdateSessionAISelection(
			ctx, access.ProfileID, validSessionID, nextSelected, nextOrder,
			decision.AICompleted, source, modelVer, promptVer, nowUTC,
		); err != nil {
			return nil, fmt.Errorf("persist AI question selection: %w", err)
		}
		detail.Session.AISelectedIDs = nextSelected
		detail.Session.QuestionOrder = nextOrder
		detail.Session.AICompleted = decision.AICompleted
		detail.Session.SelectorSource = source
		detail.Session.AIModelVersion = modelVer
		detail.Session.PromptVersion = promptVer
	}

	ready := decision.ReadyForReview
	return s.buildSessionResponse(cachedBank, detail, opID, loc, decision.NextQuestion, &ready), nil
}

func parseOptionalTimestamp(raw *string, nowUTC time.Time) (time.Time, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nowUTC, nil
	}
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(*raw))
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid RFC3339 timestamp", ErrValidationFailed)
	}
	utc := parsed.UTC()
	if utc.After(nowUTC.Add(config.HealthMaxFutureClockSkew)) {
		return time.Time{}, fmt.Errorf("%w: timestamp cannot be in the future beyond %s", ErrFutureTimestamp, config.HealthMaxFutureClockSkew)
	}
	return utc, nil
}

func (s *serviceImpl) SubmitCheckin(ctx context.Context, actorID, profileID, sessionID, idempotencyKey string, req SubmitCheckinRequest) (*SubmitCheckinResponse, error) {
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeWriteHealth)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	validSessionID, err := validateUUID(sessionID, "sessionId")
	if err != nil {
		return nil, err
	}
	key, err := validateIdempotencyKey(idempotencyKey)
	if err != nil {
		return nil, err
	}

	nowUTC := s.nowFn()
	reportedAt, err := parseOptionalTimestamp(req.ReportedAt, nowUTC)
	if err != nil {
		return nil, err
	}
	payloadHash := hashPayload(struct {
		SessionID       string    `json:"session_id"`
		ExpectedVersion int       `json:"expected_version"`
		ReportedAt      time.Time `json:"reported_at"`
	}{SessionID: validSessionID, ExpectedVersion: req.ExpectedVersion, ReportedAt: reportedAt})

	return s.repo.SubmitCheckinSessionTx(ctx, access.ProfileID, actorID, validSessionID, req.ExpectedVersion, reportedAt, key, payloadHash, nowUTC)
}

func validateMeasurementValues(metricType, unit string, primary, secondary *float64) error {
	spec, ok := metricSpecRegistry[metricType]
	if !ok {
		return fmt.Errorf("%w: unsupported metric_type %q", ErrValidationFailed, metricType)
	}
	if strings.TrimSpace(unit) != spec.Unit {
		return fmt.Errorf("%w: metric %s requires unit %q", ErrInvalidMetricUnit, metricType, spec.Unit)
	}
	if primary == nil || math.IsNaN(*primary) || math.IsInf(*primary, 0) {
		return fmt.Errorf("%w: value_primary must be a finite number", ErrValidationFailed)
	}
	if *primary < spec.MinPrimary || *primary > spec.MaxPrimary {
		return fmt.Errorf("%w: value_primary out of range [%.1f, %.1f]", ErrValidationFailed, spec.MinPrimary, spec.MaxPrimary)
	}
	if spec.RequiresPair {
		if secondary == nil || math.IsNaN(*secondary) || math.IsInf(*secondary, 0) {
			return fmt.Errorf("%w: value_secondary (diastolic) is required for %s", ErrValidationFailed, metricType)
		}
		if *secondary < spec.MinSecondary || *secondary > spec.MaxSecondary {
			return fmt.Errorf("%w: value_secondary out of range [%.1f, %.1f]", ErrValidationFailed, spec.MinSecondary, spec.MaxSecondary)
		}
		if *primary <= *secondary {
			return fmt.Errorf("%w: systolic (value_primary) must be greater than diastolic (value_secondary)", ErrValidationFailed)
		}
	} else if secondary != nil {
		return fmt.Errorf("%w: value_secondary is only supported for BLOOD_PRESSURE", ErrValidationFailed)
	}
	return nil
}

func (s *serviceImpl) CreateMeasurement(ctx context.Context, actorID, profileID, idempotencyKey string, req CreateMeasurementRequest) (*HealthRecordItem, error) {
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeWriteHealth)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	key, err := validateIdempotencyKey(idempotencyKey)
	if err != nil {
		return nil, err
	}

	metric := strings.ToUpper(strings.TrimSpace(req.MetricType))
	unit := strings.TrimSpace(req.Unit)
	if err := validateMeasurementValues(metric, unit, req.ValuePrimary, req.ValueSecondary); err != nil {
		return nil, err
	}
	note := strings.TrimSpace(req.Note)
	if utf8.RuneCountInString(note) > config.HealthMaxNoteRunes {
		return nil, fmt.Errorf("%w: note cannot exceed %d characters", ErrValidationFailed, config.HealthMaxNoteRunes)
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = SourceSelfReported
	}

	nowUTC := s.nowFn()
	recordedFor, err := parseOptionalTimestamp(req.RecordedForAt, nowUTC)
	if err != nil {
		return nil, err
	}

	rec := HealthRecord{
		ID:             id.NewUUID(),
		ProfileID:      access.ProfileID,
		ActorAccountID: actorID,
		RecordType:     RecordTypeMeasurement,
		MetricType:     metric,
		ValuePrimary:   req.ValuePrimary,
		ValueSecondary: req.ValueSecondary,
		Unit:           unit,
		Note:           note,
		Source:         source,
		RecordedForAt:  recordedFor,
		Version:        1,
		CreatedAt:      nowUTC,
		UpdatedAt:      nowUTC,
	}
	payloadHash := hashPayload(struct {
		ProfileID      string   `json:"profile_id"`
		MetricType     string   `json:"metric_type"`
		ValuePrimary   *float64 `json:"value_primary"`
		ValueSecondary *float64 `json:"value_secondary"`
		Unit           string   `json:"unit"`
		Note           string   `json:"note"`
		RecordedForAt  *string  `json:"recorded_for_at"`
	}{
		ProfileID:      access.ProfileID,
		MetricType:     metric,
		ValuePrimary:   req.ValuePrimary,
		ValueSecondary: req.ValueSecondary,
		Unit:           unit,
		Note:           note,
		RecordedForAt:  req.RecordedForAt,
	})

	return s.repo.CreateMeasurementTx(ctx, rec, key, payloadHash)
}

func (s *serviceImpl) ListHealthRecords(ctx context.Context, actorID, profileID string, recordType, metricType, fromStr, toStr, cursor string, limit int) (*HealthRecordListResponse, error) {
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeViewHealth)
	if err != nil {
		return nil, mapAuthzError(err)
	}

	loc, _ := loadLocation(access.Timezone)

	var rtPtr *string
	if trimmed := strings.ToUpper(strings.TrimSpace(recordType)); trimmed != "" {
		if trimmed != RecordTypeCheckin && trimmed != RecordTypeMeasurement {
			return nil, fmt.Errorf("%w: record_type must be CHECKIN or MEASUREMENT", ErrValidationFailed)
		}
		rtPtr = &trimmed
	}
	var mtPtr *string
	if trimmed := strings.ToUpper(strings.TrimSpace(metricType)); trimmed != "" {
		mtPtr = &trimmed
	}

	var fromUTC, toUTC *time.Time
	if strings.TrimSpace(fromStr) != "" {
		d, err := time.ParseInLocation(dateFormatYMD, strings.TrimSpace(fromStr), loc)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid from date (expected YYYY-MM-DD)", ErrValidationFailed)
		}
		u := d.UTC()
		fromUTC = &u
	}
	if strings.TrimSpace(toStr) != "" {
		d, err := time.ParseInLocation(dateFormatYMD, strings.TrimSpace(toStr), loc)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid to date (expected YYYY-MM-DD)", ErrValidationFailed)
		}
		u := d.AddDate(0, 0, 1).UTC()
		toUTC = &u
	}
	if fromUTC != nil && toUTC != nil && !fromUTC.Before(*toUTC) {
		return nil, fmt.Errorf("%w: from date must be <= to date", ErrValidationFailed)
	}

	var cursorTime *time.Time
	var cursorID string
	if strings.TrimSpace(cursor) != "" {
		ct, cid, err := DecodeCursor(cursor)
		if err != nil {
			return nil, err
		}
		cursorTime = ct
		cursorID = cid
	}

	if limit <= 0 {
		limit = config.DefaultHealthHistoryLimit
	}
	if limit > config.MaxHealthHistoryLimit {
		limit = config.MaxHealthHistoryLimit
	}

	rows, nextCursor, hasMore, err := s.repo.ListHealthRecords(ctx, access.ProfileID, rtPtr, mtPtr, fromUTC, toUTC, cursorTime, cursorID, limit)
	if err != nil {
		return nil, err
	}

	items := make([]HealthRecordItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, HealthRecordItem{
			ID:               r.ID,
			ProfileID:        r.ProfileID,
			ActorAccountID:   r.ActorAccountID,
			RecordType:       r.RecordType,
			CheckinSessionID: r.CheckinSessionID,
			MetricType:       r.MetricType,
			ValuePrimary:     r.ValuePrimary,
			ValueSecondary:   r.ValueSecondary,
			Unit:             r.Unit,
			Note:             r.Note,
			Source:           r.Source,
			RecordedForAt:    r.RecordedForAt,
			Version:          r.Version,
			CreatedAt:        r.CreatedAt,
			UpdatedAt:        r.UpdatedAt,
		})
	}
	return &HealthRecordListResponse{Items: items, NextCursor: nextCursor, HasMore: hasMore}, nil
}

func (s *serviceImpl) GetHealthRecordDetail(ctx context.Context, actorID, profileID, recordID, loc string) (*HealthRecordItem, error) {
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeViewHealth)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	validRecordID, err := validateUUID(recordID, "recordId")
	if err != nil {
		return nil, err
	}

	hr, answers, revisions, err := s.repo.GetHealthRecordDetail(ctx, access.ProfileID, validRecordID)
	if err != nil {
		return nil, err
	}

	normLoc := locale.Normalize(loc)
	var summaries []LocalizedAnswerSummary
	if len(answers) > 0 && hr.CheckinSessionID != nil {
		sessDetail, err := s.repo.GetCheckinSessionDetail(ctx, access.ProfileID, *hr.CheckinSessionID)
		if err != nil {
			return nil, err
		}
		bank, err := s.loadBank(ctx, sessDetail.Session.QuestionnaireVersion)
		if err != nil {
			return nil, err
		}
		answeredMap := buildAnsweredMap(answers)
		for _, q := range s.selector.ActiveQuestions(bank, answeredMap, sessDetail.Session.AISelectedIDs) {
			st, ok := answeredMap[q.ID]
			if !ok {
				continue
			}
			summaries = append(summaries, LocalizedAnswerSummary{
				QuestionID:   q.ID,
				Prompt:       q.Prompt.Get(normLoc),
				AnswerCode:   st.AnswerCode,
				NumericValue: st.NumericValue,
				Unit:         st.Unit,
				AnswerLabel:  bank.OptionLabel(q.ID, st.AnswerCode, st.Skipped, normLoc),
				Skipped:      st.Skipped,
			})
		}
	}

	return &HealthRecordItem{
		ID:               hr.ID,
		ProfileID:        hr.ProfileID,
		ActorAccountID:   hr.ActorAccountID,
		RecordType:       hr.RecordType,
		CheckinSessionID: hr.CheckinSessionID,
		MetricType:       hr.MetricType,
		ValuePrimary:     hr.ValuePrimary,
		ValueSecondary:   hr.ValueSecondary,
		Unit:             hr.Unit,
		Note:             hr.Note,
		Source:           hr.Source,
		RecordedForAt:    hr.RecordedForAt,
		Version:          hr.Version,
		CreatedAt:        hr.CreatedAt,
		UpdatedAt:        hr.UpdatedAt,
		Answers:          summaries,
		Revisions:        revisions,
	}, nil
}

// AmendMeasurement validates input bounds and delegates atomic lock-merge-validate-update-revision to the repository.
func (s *serviceImpl) AmendMeasurement(ctx context.Context, actorID, profileID, recordID, idempotencyKey string, req AmendMeasurementRequest) (*HealthRecordItem, error) {
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeEditHealth)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	key, err := validateIdempotencyKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	validRecordID, err := validateUUID(recordID, "recordId")
	if err != nil {
		return nil, err
	}

	reason := strings.TrimSpace(req.Reason)
	if utf8.RuneCountInString(reason) > config.HealthMaxReasonRunes {
		return nil, fmt.Errorf("%w: reason cannot exceed %d characters", ErrValidationFailed, config.HealthMaxReasonRunes)
	}

	var notePtr *string
	if req.Note != nil {
		trimmed := strings.TrimSpace(*req.Note)
		if utf8.RuneCountInString(trimmed) > config.HealthMaxNoteRunes {
			return nil, fmt.Errorf("%w: note cannot exceed %d characters", ErrValidationFailed, config.HealthMaxNoteRunes)
		}
		notePtr = &trimmed
	}

	nowUTC := s.nowFn()
	var recordedForPtr *time.Time
	if req.RecordedForAt != nil && strings.TrimSpace(*req.RecordedForAt) != "" {
		parsed, err := parseOptionalTimestamp(req.RecordedForAt, nowUTC)
		if err != nil {
			return nil, err
		}
		recordedForPtr = &parsed
	}

	payloadHash := hashPayload(struct {
		ProfileID string                  `json:"profile_id"`
		RecordID  string                  `json:"record_id"`
		Req       AmendMeasurementRequest `json:"req"`
	}{
		ProfileID: access.ProfileID,
		RecordID:  validRecordID,
		Req:       req,
	})

	updated, err := s.repo.AmendMeasurementTx(ctx, AmendMeasurementPatch{
		ProfileID:       access.ProfileID,
		RecordID:        validRecordID,
		ActorID:         actorID,
		ExpectedVersion: req.ExpectedVersion,
		ValuePrimary:    req.ValuePrimary,
		ValueSecondary:  req.ValueSecondary,
		Unit:            req.Unit,
		Note:            notePtr,
		RecordedForAt:   recordedForPtr,
		Reason:          reason,
		IdempotencyKey:  key,
		PayloadHash:     payloadHash,
		NowUTC:          nowUTC,
		ValidateMerged:  validateMeasurementValues,
	})
	if err != nil {
		return nil, err
	}

	return &HealthRecordItem{
		ID:             updated.ID,
		ProfileID:      updated.ProfileID,
		ActorAccountID: updated.ActorAccountID,
		RecordType:     updated.RecordType,
		MetricType:     updated.MetricType,
		ValuePrimary:   updated.ValuePrimary,
		ValueSecondary: updated.ValueSecondary,
		Unit:           updated.Unit,
		Note:           updated.Note,
		Source:         updated.Source,
		RecordedForAt:  updated.RecordedForAt,
		Version:        updated.Version,
		CreatedAt:      updated.CreatedAt,
		UpdatedAt:      updated.UpdatedAt,
	}, nil
}

func isAllowedPeriod(days int) bool {
	return slices.Contains(config.AllowedAnalysisPeriodDays(), days)
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func meanFloatPtrs(vals []*float64) *float64 {
	sum := 0.0
	count := 0
	for _, v := range vals {
		if v != nil {
			sum += *v
			count++
		}
	}
	if count == 0 {
		return nil
	}
	res := round1(sum / float64(count))
	return &res
}

type periodAggregate struct {
	AnsweredDays       int
	CheckinCount       int
	SkippedCount       int
	DailySeries        []AnalysisDailyPoint
	AvgFeeling         *float64
	AvgSleepHours      *float64
	AvgSleepQuality    *float64
	AvgActivityMinutes *float64
	AvgStress          *float64
	HighStressDays     int
	SymptomCooccurDays int
	SymptomDays        map[string]int
	Score              TrackingScoreSummary
}

func aggregateCheckinsForRange(loc *time.Location, fromDay time.Time, periodDays int, checkins []CheckinRecordWithAnswers, skippedTimes []time.Time) periodAggregate {
	dateKeys := make([]string, periodDays)
	byDate := make(map[string]*AnalysisDailyPoint, periodDays)
	daySymptoms := make(map[string]map[string]bool, periodDays)
	dayHasCheckin := make(map[string]bool, periodDays)

	for i := 0; i < periodDays; i++ {
		d := fromDay.AddDate(0, 0, i).Format(dateFormatYMD)
		dateKeys[i] = d
		byDate[d] = &AnalysisDailyPoint{Date: d}
		daySymptoms[d] = map[string]bool{}
	}

	checkinCount := 0
	// Checkins are ordered chronologically ascending, so iterating linearly overwrites
	// each question per day with the latest non-skipped valid answer for that day.
	for _, ch := range checkins {
		dayKey := ch.Record.RecordedForAt.In(loc).Format(dateFormatYMD)
		pt, inRange := byDate[dayKey]
		if !inRange {
			continue
		}
		checkinCount++
		dayHasCheckin[dayKey] = true

		var checkinSymptom *string
		var checkinSeverity *float64
		for _, a := range ch.Answers {
			if a.Skipped {
				continue
			}
			switch a.QuestionID {
			case catalog.QuestionFeeling:
				if a.NumericValue != nil {
					v := *a.NumericValue
					pt.Feeling = &v
				}
			case catalog.QuestionSleepHours:
				if a.NumericValue != nil {
					v := *a.NumericValue
					pt.SleepHours = &v
				}
			case catalog.QuestionSleepQuality:
				if a.NumericValue != nil {
					v := *a.NumericValue
					pt.SleepQuality = &v
				}
			case catalog.QuestionActivityMinutes:
				if a.NumericValue != nil {
					v := *a.NumericValue
					pt.ActivityMinutes = &v
				}
			case catalog.QuestionStress:
				if a.NumericValue != nil {
					v := *a.NumericValue
					pt.Stress = &v
				}
			case catalog.QuestionSymptom:
				if a.AnswerCode != nil {
					s := *a.AnswerCode
					checkinSymptom = &s
					if s != catalog.SymptomNone {
						daySymptoms[dayKey][s] = true
					}
				}
			case catalog.QuestionSeverity:
				if a.NumericValue != nil {
					v := *a.NumericValue
					checkinSeverity = &v
				}
			}
		}

		if checkinSymptom != nil {
			pt.Symptom = checkinSymptom
			// Reset prior severity whenever a new symptom answer is recorded on the same day.
			pt.Severity = nil
			if *checkinSymptom != catalog.SymptomNone && checkinSeverity != nil {
				pt.Severity = checkinSeverity
			}
		} else if checkinSeverity != nil {
			pt.Severity = checkinSeverity
		}
	}

	skippedCount := 0
	for _, ts := range skippedTimes {
		if _, inRange := byDate[ts.In(loc).Format(dateFormatYMD)]; inRange {
			skippedCount++
		}
	}

	daily := make([]AnalysisDailyPoint, periodDays)
	feelings := make([]*float64, 0, periodDays)
	sleeps := make([]*float64, 0, periodDays)
	sleepQualities := make([]*float64, 0, periodDays)
	activities := make([]*float64, 0, periodDays)
	stresses := make([]*float64, 0, periodDays)

	sleepQNorm := make([]*float64, 0, periodDays)
	activityNorm := make([]*float64, 0, periodDays)
	feelingNorm := make([]*float64, 0, periodDays)
	relaxNorm := make([]*float64, 0, periodDays)

	symptomDays := map[string]int{
		catalog.SymptomHeadache: 0,
		catalog.SymptomFatigue:  0,
		catalog.SymptomOther:    0,
	}
	highStressDays := 0
	cooccurDays := 0

	// Compute daily metrics and high-stress / co-occurrence flags strictly from finalized end-of-day values.
	for i, d := range dateKeys {
		pt := byDate[d]
		daily[i] = *pt
		feelings = append(feelings, pt.Feeling)
		sleeps = append(sleeps, pt.SleepHours)
		sleepQualities = append(sleepQualities, pt.SleepQuality)
		activities = append(activities, pt.ActivityMinutes)
		stresses = append(stresses, pt.Stress)

		if pt.SleepQuality != nil {
			v := (*pt.SleepQuality - config.LikertMinScore) * config.ScoreScaleStep
			sleepQNorm = append(sleepQNorm, &v)
		}
		if pt.ActivityMinutes != nil {
			v := math.Min(100.0, (*pt.ActivityMinutes/config.ActivityTargetMinutes)*100.0)
			activityNorm = append(activityNorm, &v)
		}
		if pt.Feeling != nil {
			v := (*pt.Feeling - config.LikertMinScore) * config.ScoreScaleStep
			feelingNorm = append(feelingNorm, &v)
		}
		if pt.Stress != nil {
			v := (config.LikertMaxScore - *pt.Stress) * config.ScoreScaleStep
			relaxNorm = append(relaxNorm, &v)
			if *pt.Stress >= config.HighStressThreshold {
				highStressDays++
				if pt.Symptom != nil && *pt.Symptom != catalog.SymptomNone {
					cooccurDays++
				}
			}
		}
		for sym := range daySymptoms[d] {
			symptomDays[sym]++
		}
	}

	score := TrackingScoreSummary{
		SleepQualityScore: meanFloatPtrs(sleepQNorm),
		ActivityScore:     meanFloatPtrs(activityNorm),
		FeelingScore:      meanFloatPtrs(feelingNorm),
		RelaxationScore:   meanFloatPtrs(relaxNorm),
		TotalComponents:   config.TrackingScoreTotalComponents,
		IsDemoMetric:      true,
	}
	componentSum := 0.0
	for _, comp := range []*float64{score.SleepQualityScore, score.ActivityScore, score.FeelingScore, score.RelaxationScore} {
		if comp != nil {
			score.AvailableComponents++
			componentSum += *comp
		}
	}
	if score.AvailableComponents > 0 {
		rounded := int(math.Round(componentSum / float64(score.AvailableComponents)))
		score.Score = &rounded
	}

	return periodAggregate{
		AnsweredDays:       len(dayHasCheckin),
		CheckinCount:       checkinCount,
		SkippedCount:       skippedCount,
		DailySeries:        daily,
		AvgFeeling:         meanFloatPtrs(feelings),
		AvgSleepHours:      meanFloatPtrs(sleeps),
		AvgSleepQuality:    meanFloatPtrs(sleepQualities),
		AvgActivityMinutes: meanFloatPtrs(activities),
		AvgStress:          meanFloatPtrs(stresses),
		HighStressDays:     highStressDays,
		SymptomCooccurDays: cooccurDays,
		SymptomDays:        symptomDays,
		Score:              score,
	}
}

func buildMeasurementSeries(loc *time.Location, fromDay, endExclusive time.Time, rows []HealthRecord) []MeasurementSeries {
	byMetric := map[string]*MeasurementSeries{}
	metricOrder := []string{MetricBloodPressure, MetricHeartRate, MetricWeight, MetricTemperature}

	for _, r := range rows {
		tsLocal := r.RecordedForAt.In(loc)
		if tsLocal.Before(fromDay) || !tsLocal.Before(endExclusive) || r.ValuePrimary == nil {
			continue
		}
		ms, ok := byMetric[r.MetricType]
		if !ok {
			ms = &MeasurementSeries{
				MetricType: r.MetricType,
				Unit:       r.Unit,
			}
			byMetric[r.MetricType] = ms
		}
		ms.Points = append(ms.Points, MeasurementPoint{
			ID:             r.ID,
			RecordedForAt:  r.RecordedForAt,
			ValuePrimary:   *r.ValuePrimary,
			ValueSecondary: r.ValueSecondary,
			Unit:           r.Unit,
			Version:        r.Version,
		})
	}

	out := make([]MeasurementSeries, 0, len(byMetric))
	appendMetric := func(ms *MeasurementSeries) {
		ms.Count = len(ms.Points)
		if ms.Count > 0 {
			sum := 0.0
			minV := ms.Points[0].ValuePrimary
			maxV := ms.Points[0].ValuePrimary
			for _, pt := range ms.Points {
				sum += pt.ValuePrimary
				if pt.ValuePrimary < minV {
					minV = pt.ValuePrimary
				}
				if pt.ValuePrimary > maxV {
					maxV = pt.ValuePrimary
				}
			}
			avg := round1(sum / float64(ms.Count))
			ms.AvgPrimary = &avg
			ms.MinPrimary = &minV
			ms.MaxPrimary = &maxV
		}
		out = append(out, *ms)
	}

	seen := map[string]bool{}
	for _, m := range metricOrder {
		if ms, ok := byMetric[m]; ok {
			seen[m] = true
			appendMetric(ms)
		}
	}
	var extra []string
	for m := range byMetric {
		if !seen[m] {
			extra = append(extra, m)
		}
	}
	sort.Strings(extra)
	for _, m := range extra {
		appendMetric(byMetric[m])
	}
	return out
}

func (s *serviceImpl) GetAnalysis(ctx context.Context, actorID, profileID string, periodDays int, endDateStr, locStr string) (*AnalysisResponse, error) {
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeViewHealth)
	if err != nil {
		return nil, mapAuthzError(err)
	}

	if periodDays == 0 {
		periodDays = config.DefaultAnalysisPeriodDays
	}
	if !isAllowedPeriod(periodDays) {
		return nil, fmt.Errorf("%w: period_days must be one of 3, 7, 30, 60, 90", ErrValidationFailed)
	}

	loc, tzName := loadLocation(access.Timezone)
	nowLocal := s.nowFn().In(loc)

	var toDay time.Time
	if strings.TrimSpace(endDateStr) == "" {
		toDay = time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	} else {
		parsed, err := time.ParseInLocation(dateFormatYMD, strings.TrimSpace(endDateStr), loc)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid end_date format (expected YYYY-MM-DD)", ErrValidationFailed)
		}
		toDay = parsed
	}

	fromDay := toDay.AddDate(0, 0, -(periodDays - 1))
	endExclusive := toDay.AddDate(0, 0, 1)
	prevFromDay := fromDay.AddDate(0, 0, -periodDays)

	sourceData, err := s.repo.LoadPeriodSourceData(ctx, access.ProfileID, prevFromDay.UTC(), endExclusive.UTC())
	if err != nil {
		return nil, err
	}
	bank, err := s.loadBank(ctx, catalog.QuestionnaireVersionV1)
	if err != nil {
		return nil, err
	}

	currAgg := aggregateCheckinsForRange(loc, fromDay, periodDays, sourceData.Checkins, sourceData.SkippedRanges)
	prevAgg := aggregateCheckinsForRange(loc, prevFromDay, periodDays, sourceData.Checkins, sourceData.SkippedRanges)

	comparison := PeriodComparisonSummary{
		MinRequiredDays:      config.MinComparisonDays,
		CurrentAnsweredDays:  currAgg.AnsweredDays,
		PreviousAnsweredDays: prevAgg.AnsweredDays,
	}
	if currAgg.AnsweredDays >= config.MinComparisonDays && prevAgg.AnsweredDays >= config.MinComparisonDays {
		comparison.Eligible = true
		comparison.PreviousSleepAvg = prevAgg.AvgSleepHours
		comparison.PreviousFeelingAvg = prevAgg.AvgFeeling
		if currAgg.AvgSleepHours != nil && prevAgg.AvgSleepHours != nil {
			d := round1(*currAgg.AvgSleepHours - *prevAgg.AvgSleepHours)
			comparison.SleepDeltaHours = &d
		}
		if currAgg.AvgFeeling != nil && prevAgg.AvgFeeling != nil {
			d := round1(*currAgg.AvgFeeling - *prevAgg.AvgFeeling)
			comparison.FeelingDelta = &d
		}
	}

	normLoc := locale.Normalize(locStr)
	symptomOrder := []string{catalog.SymptomHeadache, catalog.SymptomFatigue, catalog.SymptomOther}
	symptomList := make([]SymptomDayCount, 0, len(symptomOrder))
	for _, sym := range symptomOrder {
		code := sym
		symptomList = append(symptomList, SymptomDayCount{
			Symptom: sym,
			Label:   bank.OptionLabel(catalog.QuestionSymptom, &code, false, normLoc),
			Days:    currAgg.SymptomDays[sym],
		})
	}

	resp := &AnalysisResponse{
		ProfileID:         access.ProfileID,
		Locale:            normLoc,
		Timezone:          tzName,
		PeriodDays:        periodDays,
		FromDate:          fromDay.Format(dateFormatYMD),
		ToDate:            toDay.Format(dateFormatYMD),
		SymptomDays:       symptomList,
		TrackingScore:     currAgg.Score,
		PeriodComparison:  comparison,
		DailySeries:       currAgg.DailySeries,
		MeasurementSeries: buildMeasurementSeries(loc, fromDay, endExclusive, sourceData.Measurements),
	}
	resp.Coverage.TotalDays = periodDays
	resp.Coverage.AnsweredDays = currAgg.AnsweredDays
	resp.Coverage.MissingDays = periodDays - currAgg.AnsweredDays
	resp.Coverage.CheckinCount = currAgg.CheckinCount
	resp.Coverage.SkippedCount = currAgg.SkippedCount

	resp.SummaryStats.AvgFeeling = currAgg.AvgFeeling
	resp.SummaryStats.AvgSleepHours = currAgg.AvgSleepHours
	resp.SummaryStats.AvgSleepQuality = currAgg.AvgSleepQuality
	resp.SummaryStats.AvgActivityMinutes = currAgg.AvgActivityMinutes
	resp.SummaryStats.AvgStress = currAgg.AvgStress
	resp.SummaryStats.HighStressDays = currAgg.HighStressDays
	resp.SummaryStats.SymptomCooccurDays = currAgg.SymptomCooccurDays

	return resp, nil
}
