package report

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
	"healthmata/pkg/locale"
)

// Service defines Flow 12 AI report creation, listing, detail lookup, retry, and printable file export.
type Service interface {
	CreateReport(ctx context.Context, actorID, profileID, idempotencyKey string, req CreateReportRequest) (*CreateReportAcceptedResponse, error)
	ListReports(ctx context.Context, actorID, profileID, cursor string, limit int) (*ReportListResponse, error)
	GetReportDetail(ctx context.Context, actorID, profileID, reportID, loc string) (*ReportDetailResponse, error)
	RetryReport(ctx context.Context, actorID, profileID, reportID, idempotencyKey string) (*CreateReportAcceptedResponse, error)
	RenderReportFile(ctx context.Context, actorID, profileID, reportID, loc string) (string, string, error)
}

type serviceImpl struct {
	repo        Repository
	author      authz.ProfileAuthorizer
	healthRdr   HealthSnapshotReader
	medRdr      MedicationSnapshotReader
	dispatcher  JobDispatcher
	narrator    SnapshotNarrator
	entitlement EntitlementChecker
	nowFn       func() time.Time
}

// NewService constructs a Flow 12 report Service.
func NewService(
	repo Repository,
	author authz.ProfileAuthorizer,
	healthRdr HealthSnapshotReader,
	medRdr MedicationSnapshotReader,
	dispatcher JobDispatcher,
	narrator SnapshotNarrator,
) Service {
	return &serviceImpl{
		repo:       repo,
		author:     author,
		healthRdr:  healthRdr,
		medRdr:     medRdr,
		dispatcher: dispatcher,
		narrator:   narrator,
		nowFn:      func() time.Time { return time.Now().UTC() },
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

func loadLocation(tz string) (*time.Location, string) {
	name := strings.TrimSpace(tz)
	if name == "" {
		name = authz.DefaultProfileTimezone
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC, "UTC"
	}
	return loc, name
}

func hashRequest(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (s *serviceImpl) CreateReport(ctx context.Context, actorID, profileID, idempotencyKey string, req CreateReportRequest) (*CreateReportAcceptedResponse, error) {
	access, err := s.author.AuthorizeProfile(ctx, actorID, profileID)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	key := strings.TrimSpace(idempotencyKey)
	if len(key) > config.MaxIdempotencyKeyLength {
		return nil, fmt.Errorf("%w: Idempotency-Key exceeds %d characters", ErrValidationFailed, config.MaxIdempotencyKeyLength)
	}

	periodDays := req.PeriodDays
	if periodDays == 0 {
		periodDays = config.DefaultAnalysisPeriodDays
	}
	if !slices.Contains(config.AllowedAnalysisPeriodDays(), periodDays) {
		return nil, fmt.Errorf("%w: period_days must be one of 3, 7, 30, 60, 90", ErrValidationFailed)
	}

	scope := ReportScope{Health: true, Medication: false}
	if req.Scope != nil {
		scope = *req.Scope
	}
	if !scope.Health {
		return nil, fmt.Errorf("%w: scope.health must be true", ErrValidationFailed)
	}

	tmpl := strings.ToUpper(strings.TrimSpace(req.Template))
	if tmpl == "" {
		tmpl = TemplateStandard
	}
	if tmpl != TemplateStandard && tmpl != TemplateFamilyPlus {
		return nil, fmt.Errorf("%w: template must be STANDARD or FAMILY_PLUS", ErrValidationFailed)
	}
	if tmpl == TemplateFamilyPlus && s.entitlement != nil {
		ok, err := s.entitlement.HasFeature(ctx, access.OwnerAccountID, config.FeatureReportTemplateFamilyPlus)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrEntitlementRequired
		}
	}

	locObj, tzName := loadLocation(access.Timezone)
	nowLocal := s.nowFn().In(locObj)
	todayLocal := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, locObj)

	endDay := todayLocal
	if strings.TrimSpace(req.EndDate) != "" {
		parsed, err := time.ParseInLocation(dateLayoutYMD, strings.TrimSpace(req.EndDate), locObj)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid end_date format (expected YYYY-MM-DD)", ErrValidationFailed)
		}
		if parsed.After(todayLocal) {
			return nil, fmt.Errorf("%w: end_date cannot be after today (%s)", ErrValidationFailed, todayLocal.Format(dateLayoutYMD))
		}
		endDay = parsed
	}
	fromDay := endDay.AddDate(0, 0, -(periodDays - 1))
	endExclusive := endDay.AddDate(0, 0, 1)

	normLoc := locale.Normalize(req.Locale)
	healthSnap, err := s.healthRdr.ReadHealthSnapshot(ctx, actorID, access.ProfileID, periodDays, endDay.Format(dateLayoutYMD), normLoc)
	if err != nil {
		return nil, err
	}

	sourceSet := map[string]bool{}
	for _, sid := range healthSnap.SourceIDs {
		sourceSet[sid] = true
	}

	var medSnap *MedicationSnapshotData
	if scope.Medication && s.medRdr != nil {
		medSnap, err = s.medRdr.ReadMedicationSnapshot(ctx, access.ProfileID, fromDay.UTC(), endExclusive.UTC())
		if err != nil {
			return nil, err
		}
		for _, sid := range medSnap.SourceIDs {
			sourceSet[sid] = true
		}
	}

	allSources := sortedKeys(sourceSet)
	snapshot := ReportSnapshot{
		ProfileID:  access.ProfileID,
		PeriodDays: periodDays,
		FromDate:   fromDay.Format(dateLayoutYMD),
		ToDate:     endDay.Format(dateLayoutYMD),
		Timezone:   tzName,
		Template:   tmpl,
		Scope:      scope,
		Health:     healthSnap,
		Medication: medSnap,
		SourceIDs:  allSources,
	}

	payloadHash := hashRequest(struct {
		ProfileID  string      `json:"profile_id"`
		PeriodDays int         `json:"period_days"`
		EndDate    string      `json:"end_date"`
		Template   string      `json:"template"`
		Scope      ReportScope `json:"scope"`
	}{
		ProfileID:  access.ProfileID,
		PeriodDays: periodDays,
		EndDate:    endDay.Format(dateLayoutYMD),
		Template:   tmpl,
		Scope:      scope,
	})

	nowUTC := s.nowFn()
	job, opID, replayed, err := s.repo.CreateReportJobTx(ctx, ReportJob{
		ID:                id.NewUUID(),
		ProfileID:         access.ProfileID,
		ActorAccountID:    actorID,
		PeriodDays:        periodDays,
		FromDate:          fromDay.Format(dateLayoutYMD),
		ToDate:            endDay.Format(dateLayoutYMD),
		Timezone:          tzName,
		DefaultLocale:     normLoc,
		IncludeHealth:     scope.Health,
		IncludeMedication: scope.Medication,
		Snapshot:          snapshot,
		SourceIDs:         allSources,
		CreatedAt:         nowUTC,
		UpdatedAt:         nowUTC,
	}, key, payloadHash)
	if err != nil {
		return nil, err
	}

	if !replayed && s.dispatcher != nil {
		s.dispatcher.Enqueue(job.ID, normLoc)
	}

	return &CreateReportAcceptedResponse{
		OperationID: opID,
		ReportID:    job.ID,
		ProfileID:   job.ProfileID,
		Status:      job.Status,
		PeriodDays:  job.PeriodDays,
		FromDate:    job.FromDate,
		ToDate:      job.ToDate,
		Locale:      normLoc,
	}, nil
}

func (s *serviceImpl) ListReports(ctx context.Context, actorID, profileID, cursor string, limit int) (*ReportListResponse, error) {
	access, err := s.author.AuthorizeProfile(ctx, actorID, profileID)
	if err != nil {
		return nil, mapAuthzError(err)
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
		limit = config.DefaultReportHistoryLimit
	}
	if limit > config.MaxReportHistoryLimit {
		limit = config.MaxReportHistoryLimit
	}

	items, nextCursor, hasMore, err := s.repo.ListReportJobs(ctx, access.ProfileID, cursorTime, cursorID, limit)
	if err != nil {
		return nil, err
	}
	return &ReportListResponse{Items: items, NextCursor: nextCursor, HasMore: hasMore}, nil
}

func (s *serviceImpl) resolveLocalizedGeneration(ctx context.Context, job *ReportJob, loc string) (*AIReportGeneration, error) {
	normLoc := locale.Normalize(loc)
	gen, err := s.repo.GetGeneration(ctx, job.ID, normLoc)
	if err != nil {
		return nil, err
	}
	if gen != nil {
		return gen, nil
	}
	// If job is READY in another language, generate the requested locale from the exact frozen Snapshot.
	if s.narrator != nil {
		generated := s.narrator.GenerateOnDemandNarrative(ctx, job.Snapshot, job.ID, normLoc)
		if !generated.Validation.Passed {
			return nil, fmt.Errorf("%w: generated %s narrative failed validation", ErrInternalError, normLoc)
		}
		if err := s.repo.SaveGeneration(ctx, generated); err != nil {
			return nil, fmt.Errorf("persist localized generation: %w", err)
		}
		return &generated, nil
	}
	return nil, nil
}

func (s *serviceImpl) GetReportDetail(ctx context.Context, actorID, profileID, reportID, loc string) (*ReportDetailResponse, error) {
	access, err := s.author.AuthorizeProfile(ctx, actorID, profileID)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	if !id.IsValidUUID(strings.TrimSpace(reportID)) {
		return nil, fmt.Errorf("%w: reportId must be a valid UUID", ErrValidationFailed)
	}

	job, err := s.repo.GetReportJob(ctx, access.ProfileID, strings.TrimSpace(reportID))
	if err != nil {
		return nil, err
	}

	normLoc := locale.Normalize(loc)
	if strings.TrimSpace(loc) == "" {
		normLoc = job.DefaultLocale
	}

	resp := &ReportDetailResponse{
		ReportID:     job.ID,
		ProfileID:    job.ProfileID,
		Status:       job.Status,
		Locale:       normLoc,
		PeriodDays:   job.PeriodDays,
		FromDate:     job.FromDate,
		ToDate:       job.ToDate,
		Timezone:     job.Timezone,
		ErrorCode:    job.ErrorCode,
		ErrorMessage: job.ErrorMessage,
		CreatedAt:    job.CreatedAt,
		CompletedAt:  job.CompletedAt,
	}

	if job.Status == StatusReady {
		snapCopy := job.Snapshot
		resp.Snapshot = &snapCopy
		gen, err := s.resolveLocalizedGeneration(ctx, job, normLoc)
		if err != nil {
			return nil, err
		}
		if gen != nil {
			secCopy := gen.Sections
			resp.Sections = &secCopy
			resp.Provenance = &struct {
				GenerationSource string           `json:"generation_source"`
				ModelVersion     string           `json:"model_version,omitempty"`
				PromptVersion    string           `json:"prompt_version"`
				SchemaVersion    string           `json:"schema_version"`
				Validation       ValidationResult `json:"validation_result"`
				SourceIDs        []string         `json:"source_ids"`
			}{
				GenerationSource: gen.GenerationSource,
				ModelVersion:     gen.ModelVersion,
				PromptVersion:    gen.PromptVersion,
				SchemaVersion:    gen.SchemaVersion,
				Validation:       gen.Validation,
				SourceIDs:        job.SourceIDs,
			}
		}
	}
	return resp, nil
}

func (s *serviceImpl) RetryReport(ctx context.Context, actorID, profileID, reportID, idempotencyKey string) (*CreateReportAcceptedResponse, error) {
	access, err := s.author.AuthorizeProfile(ctx, actorID, profileID)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	trimmedID := strings.TrimSpace(reportID)
	if !id.IsValidUUID(trimmedID) {
		return nil, fmt.Errorf("%w: reportId must be a valid UUID", ErrValidationFailed)
	}
	key := strings.TrimSpace(idempotencyKey)
	if len(key) > config.MaxIdempotencyKeyLength {
		return nil, fmt.Errorf("%w: Idempotency-Key exceeds %d characters", ErrValidationFailed, config.MaxIdempotencyKeyLength)
	}

	payloadHash := hashRequest(struct {
		Action    string `json:"action"`
		ProfileID string `json:"profile_id"`
		ReportID  string `json:"report_id"`
	}{
		Action:    CommandRetryReport,
		ProfileID: access.ProfileID,
		ReportID:  trimmedID,
	})

	nowUTC := s.nowFn()
	job, opID, replayed, err := s.repo.ResetJobForRetryTx(ctx, actorID, access.ProfileID, trimmedID, key, payloadHash, nowUTC.Add(-config.ReportStaleJobTimeout), nowUTC)
	if err != nil {
		return nil, err
	}
	if !replayed && s.dispatcher != nil {
		s.dispatcher.Enqueue(job.ID, job.DefaultLocale)
	}
	return &CreateReportAcceptedResponse{
		OperationID: opID,
		ReportID:    job.ID,
		ProfileID:   job.ProfileID,
		Status:      job.Status,
		PeriodDays:  job.PeriodDays,
		FromDate:    job.FromDate,
		ToDate:      job.ToDate,
		Locale:      job.DefaultLocale,
	}, nil
}

func (s *serviceImpl) RenderReportFile(ctx context.Context, actorID, profileID, reportID, loc string) (string, string, error) {
	access, err := s.author.AuthorizeProfile(ctx, actorID, profileID)
	if err != nil {
		return "", "", mapAuthzError(err)
	}
	if !id.IsValidUUID(strings.TrimSpace(reportID)) {
		return "", "", fmt.Errorf("%w: reportId must be a valid UUID", ErrValidationFailed)
	}

	job, err := s.repo.GetReportJob(ctx, access.ProfileID, strings.TrimSpace(reportID))
	if err != nil {
		return "", "", err
	}
	if job.Status != StatusReady {
		return "", "", ErrReportNotReady
	}

	normLoc := locale.Normalize(loc)
	if strings.TrimSpace(loc) == "" {
		normLoc = job.DefaultLocale
	}
	gen, err := s.resolveLocalizedGeneration(ctx, job, normLoc)
	if err != nil {
		return "", "", err
	}
	if gen == nil {
		return "", "", ErrReportNotReady
	}

	html, err := RenderReportHTML(*job, *gen)
	if err != nil {
		return "", "", err
	}
	filename := fmt.Sprintf("healmata-report-%s-%s.html", job.ID[:8], normLoc)
	return html, filename, nil
}
