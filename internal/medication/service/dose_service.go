package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"healthmata/internal/config"
	"healthmata/internal/medication/dto"
	mederrors "healthmata/internal/medication/errors"
	"healthmata/internal/medication/model"
	"healthmata/internal/medication/repository"
	"healthmata/pkg/authz"
)

// DoseService defines business logic for Flow 03 (today, occurrence detail, dose events, history) and Flow 09 operation lookup.
type DoseService interface {
	GetToday(ctx context.Context, actorAccountID, profileID, dateStr string) (*dto.TodayResponse, error)
	GetOccurrenceDetail(ctx context.Context, actorAccountID, profileID, occurrenceID string) (*dto.OccurrenceDetailResponse, error)
	RecordDoseEvent(ctx context.Context, actorAccountID, profileID, occurrenceID, idempotencyKey string, req dto.RecordDoseEventRequest) (*dto.RecordDoseEventResponse, error)
	GetDoseHistory(ctx context.Context, actorAccountID, profileID, fromStr, toStr, cursor string, limit int) (*dto.DoseHistoryResponse, error)
	GetOperationStatus(ctx context.Context, actorAccountID, operationID string) (*dto.OperationStatusResponse, error)
}

// NewMedicationServiceWithDose constructs a service backed by both schedule and dose repositories.
func NewMedicationServiceWithDose(repo repository.MedicationRepository, doseRepo repository.DoseRepository) *medicationService {
	return &medicationService{repo: repo, doseRepo: doseRepo}
}

func (s *medicationService) ensureDoseRepo() error {
	if s.doseRepo == nil {
		return fmt.Errorf("%w: dose repository is not configured", mederrors.ErrInternalError)
	}
	return nil
}

// authorizeProfile verifies owner-only access via shared pkg/authz when wired.
func (s *medicationService) authorizeProfile(ctx context.Context, actorAccountID, profileID string) (*model.Profile, *time.Location, string, error) {
	profile, loc, tzName, _, err := s.authorizeProfileScope(ctx, actorAccountID, profileID, authz.ScopeOwnerOnly)
	return profile, loc, tzName, err
}

// authorizeProfileScope verifies authentication, profile existence, and ownership or active grant
// satisfying requiredScope via shared pkg/authz when wired.
func (s *medicationService) authorizeProfileScope(ctx context.Context, actorAccountID, profileID string, required authz.Scope) (*model.Profile, *time.Location, string, *authz.ProfileAccess, error) {
	if actorAccountID == "" {
		return nil, nil, "", nil, mederrors.ErrAuthRequired
	}
	if strings.TrimSpace(profileID) == "" {
		return nil, nil, "", nil, mederrors.ErrValidationFailed
	}

	var (
		profile *model.Profile
		access  *authz.ProfileAccess
	)
	if s.author != nil {
		var err error
		access, err = s.author.AuthorizeProfileScope(ctx, actorAccountID, profileID, required)
		if err != nil {
			switch {
			case errors.Is(err, authz.ErrAuthRequired):
				return nil, nil, "", nil, mederrors.ErrAuthRequired
			case errors.Is(err, authz.ErrInvalidProfileID), errors.Is(err, authz.ErrProfileNotFound):
				return nil, nil, "", nil, mederrors.ErrProfileNotFound
			case errors.Is(err, authz.ErrProfileForbidden):
				return nil, nil, "", nil, mederrors.ErrAccessDenied
			default:
				return nil, nil, "", nil, err
			}
		}
		profile = &model.Profile{
			ID:             access.ProfileID,
			OwnerAccountID: access.OwnerAccountID,
			Timezone:       access.Timezone,
		}
	} else {
		var err error
		profile, err = s.repo.FindProfileByID(ctx, profileID)
		if err != nil {
			return nil, nil, "", nil, err
		}
		if profile.OwnerAccountID != actorAccountID {
			return nil, nil, "", nil, mederrors.ErrAccessDenied
		}
		access = &authz.ProfileAccess{
			ProfileID:      profile.ID,
			OwnerAccountID: profile.OwnerAccountID,
			Timezone:       profile.Timezone,
			IsOwner:        true,
			Scopes:         authz.AllScopes(),
		}
	}

	tzName := strings.TrimSpace(profile.Timezone)
	if tzName == "" {
		tzName = model.DefaultTimezone
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		tzName = model.DefaultTimezone
		loc, _ = time.LoadLocation(tzName)
	}
	return profile, loc, tzName, access, nil
}

func (s *medicationService) GetToday(ctx context.Context, actorAccountID, profileID, dateStr string) (*dto.TodayResponse, error) {
	if err := s.ensureDoseRepo(); err != nil {
		return nil, err
	}
	_, loc, tzName, access, err := s.authorizeProfileScope(ctx, actorAccountID, profileID, authz.ScopeAnyRead)
	if err != nil {
		return nil, err
	}

	var targetDate time.Time
	trimmedDate := strings.TrimSpace(dateStr)
	if trimmedDate == "" {
		nowLocal := time.Now().In(loc)
		targetDate = time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	} else {
		parsed, parseErr := time.ParseInLocation(DateFormatYMD, trimmedDate, loc)
		if parseErr != nil {
			return nil, fmt.Errorf("%w: invalid date format '%s' (expected YYYY-MM-DD)", mederrors.ErrValidationFailed, trimmedDate)
		}
		targetDate = parsed
	}

	startUTC := targetDate.UTC()
	endUTC := targetDate.AddDate(0, 0, 1).UTC()

	canViewMed := access.IsOwner || access.Scopes.Medicine
	canViewHealth := access.IsOwner || access.Scopes.Health

	items := make([]dto.TodayOccurrenceItem, 0)
	var summary dto.TodaySummary

	if canViewMed {
		rows, err := s.doseRepo.ListTodayOccurrences(ctx, profileID, startUTC, endUTC)
		if err != nil {
			return nil, err
		}
		summary.Total = len(rows)
		items = make([]dto.TodayOccurrenceItem, 0, len(rows))

		for _, r := range rows {
			reportStatus := repository.ReportStatusForOccurrence(r.Occurrence.Status)
			switch reportStatus {
			case model.ReportStatusConfirmed:
				summary.Confirmed++
			case model.ReportStatusSkipped:
				summary.Skipped++
			default:
				summary.Unconfirmed++
			}

			items = append(items, dto.TodayOccurrenceItem{
				OccurrenceID:    r.Occurrence.ID,
				ScheduleID:      r.Occurrence.ScheduleID,
				ScheduleVersion: r.Occurrence.ScheduleVersion,
				MedicationName:  r.MedName,
				Instructions:    r.Instructions,
				ScheduledAt:     r.Occurrence.ScheduledAt.UTC().Format(time.RFC3339),
				Timezone:        r.Occurrence.Timezone,
				Status:          r.Occurrence.Status,
				ReportStatus:    reportStatus,
				Version:         r.Occurrence.Version,
				CurrentEvent:    mapDoseEventSummary(r.CurrentEvent),
				AllowedActions:  filterAllowedActions(allowedActionsForOccurrence(r.Occurrence.Status), access),
			})
		}
	}

	resp := &dto.TodayResponse{
		ProfileID: profileID,
		Date:      targetDate.Format(DateFormatYMD),
		Timezone:  tzName,
		SharedSections: &dto.TodaySharedSections{
			Medicine: canViewMed,
			Health:   canViewHealth,
		},
		Summary: summary,
		Items:   items,
	}
	if s.todayEnricher != nil {
		if hs, rs, enrichErr := s.todayEnricher.LoadTodayExtras(ctx, actorAccountID, profileID, startUTC, endUTC); enrichErr == nil {
			if canViewHealth {
				resp.HealthSummary = hs
			}
			if access.IsOwner {
				resp.ReminderSummary = rs
			}
		}
	}
	return resp, nil
}

func (s *medicationService) GetOccurrenceDetail(ctx context.Context, actorAccountID, profileID, occurrenceID string) (*dto.OccurrenceDetailResponse, error) {
	if err := s.ensureDoseRepo(); err != nil {
		return nil, err
	}
	_, _, _, access, err := s.authorizeProfileScope(ctx, actorAccountID, profileID, authz.ScopeViewMedicine)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(occurrenceID) == "" {
		return nil, fmt.Errorf("%w: occurrence_id is required", mederrors.ErrValidationFailed)
	}

	detail, err := s.doseRepo.FindOccurrenceDetail(ctx, profileID, occurrenceID)
	if err != nil {
		return nil, err
	}

	events := make([]dto.DoseEventSummary, 0, len(detail.Events))
	for i := range detail.Events {
		events = append(events, *mapDoseEventSummary(&detail.Events[i]))
	}
	var current *dto.DoseEventSummary
	if len(events) > 0 {
		current = &events[0]
	}

	return &dto.OccurrenceDetailResponse{
		OccurrenceID:    detail.Occurrence.ID,
		ProfileID:       detail.Occurrence.ProfileID,
		ScheduleID:      detail.Occurrence.ScheduleID,
		ScheduleVersion: detail.Occurrence.ScheduleVersion,
		MedicationName:  detail.MedName,
		Instructions:    detail.Instructions,
		ScheduledAt:     detail.Occurrence.ScheduledAt.UTC().Format(time.RFC3339),
		Timezone:        detail.Occurrence.Timezone,
		Status:          detail.Occurrence.Status,
		ReportStatus:    repository.ReportStatusForOccurrence(detail.Occurrence.Status),
		Version:         detail.Occurrence.Version,
		CurrentEvent:    current,
		Events:          events,
		AllowedActions:  filterAllowedActions(allowedActionsForOccurrence(detail.Occurrence.Status), access),
	}, nil
}

func (s *medicationService) RecordDoseEvent(
	ctx context.Context,
	actorAccountID, profileID, occurrenceID, idempotencyKey string,
	req dto.RecordDoseEventRequest,
) (*dto.RecordDoseEventResponse, error) {
	if err := s.ensureDoseRepo(); err != nil {
		return nil, err
	}
	requiredScope := authz.ScopeWriteMedicine
	switch strings.ToUpper(strings.TrimSpace(req.Type)) {
	case model.DoseEventAmend, model.DoseEventUnconfirm:
		requiredScope = authz.ScopeEditMedicine
	}
	if _, _, _, _, err := s.authorizeProfileScope(ctx, actorAccountID, profileID, requiredScope); err != nil {
		return nil, err
	}
	if strings.TrimSpace(occurrenceID) == "" {
		return nil, fmt.Errorf("%w: occurrence_id is required", mederrors.ErrValidationFailed)
	}

	nowUTC := time.Now().UTC()
	eventType, reportedAt, targetID, note, err := validateDoseEventRequest(req, nowUTC)
	if err != nil {
		return nil, err
	}

	// Fingerprint includes profileID + occurrenceID + request payload so reusing a key on another occurrence conflicts.
	fpInput := struct {
		ProfileID    string                     `json:"profile_id"`
		OccurrenceID string                     `json:"occurrence_id"`
		Body         dto.RecordDoseEventRequest `json:"body"`
	}{ProfileID: profileID, OccurrenceID: occurrenceID, Body: req}
	fpBytes, err := json.Marshal(fpInput)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to canonicalize request: %v", mederrors.ErrInternalError, err)
	}
	sum := sha256.Sum256(fpBytes)
	payloadHash := hex.EncodeToString(sum[:])

	opID := strings.TrimSpace(idempotencyKey)
	if opID != "" {
		existingOp, getErr := s.repo.GetOperation(ctx, actorAccountID, opID)
		if getErr != nil {
			return nil, getErr
		}
		if existingOp != nil {
			if existingOp.PayloadHash == payloadHash {
				var cached dto.RecordDoseEventResponse
				if unmarshalErr := json.Unmarshal(existingOp.ResponsePayload, &cached); unmarshalErr == nil {
					return &cached, nil
				}
			}
			return nil, mederrors.ErrOperationKeyReused
		}
	} else {
		generatedOpID, uuidErr := newUUID()
		if uuidErr != nil {
			return nil, fmt.Errorf("%w: failed to generate operation id: %v", mederrors.ErrInternalError, uuidErr)
		}
		opID = generatedOpID
	}

	occDetail, err := s.doseRepo.FindOccurrenceDetail(ctx, profileID, occurrenceID)
	if err != nil {
		return nil, err
	}
	if err := validateDoseTimingWindow(occDetail.Occurrence.ScheduledAt, reportedAt, nowUTC); err != nil {
		return nil, err
	}

	eventID, err := newUUID()
	if err != nil {
		return nil, fmt.Errorf("%w: failed to generate event id: %v", mederrors.ErrInternalError, err)
	}

	return s.doseRepo.RecordDoseEventTx(ctx, repository.RecordDoseEventParams{
		OperationID:     opID,
		ActorAccountID:  actorAccountID,
		ProfileID:       profileID,
		OccurrenceID:    occurrenceID,
		EventID:         eventID,
		EventType:       eventType,
		ExpectedVersion: req.ExpectedVersion,
		ReportedTakenAt: reportedAt,
		TargetEventID:   targetID,
		Note:            note,
		PayloadHash:     payloadHash,
		NowUTC:          nowUTC,
	})
}

func (s *medicationService) GetDoseHistory(
	ctx context.Context,
	actorAccountID, profileID, fromStr, toStr, cursor string,
	limit int,
) (*dto.DoseHistoryResponse, error) {
	if err := s.ensureDoseRepo(); err != nil {
		return nil, err
	}
	_, loc, tzName, _, err := s.authorizeProfileScope(ctx, actorAccountID, profileID, authz.ScopeViewMedicine)
	if err != nil {
		return nil, err
	}

	nowLocal := time.Now().In(loc)
	todayLocal := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)

	toDate := todayLocal
	if trimmedTo := strings.TrimSpace(toStr); trimmedTo != "" {
		parsed, parseErr := time.ParseInLocation(DateFormatYMD, trimmedTo, loc)
		if parseErr != nil {
			return nil, fmt.Errorf("%w: invalid 'to' date format (expected YYYY-MM-DD)", mederrors.ErrValidationFailed)
		}
		toDate = parsed
	}

	fromDate := toDate.AddDate(0, 0, -(config.DefaultDoseHistoryDays - 1))
	if trimmedFrom := strings.TrimSpace(fromStr); trimmedFrom != "" {
		parsed, parseErr := time.ParseInLocation(DateFormatYMD, trimmedFrom, loc)
		if parseErr != nil {
			return nil, fmt.Errorf("%w: invalid 'from' date format (expected YYYY-MM-DD)", mederrors.ErrValidationFailed)
		}
		fromDate = parsed
	}

	if fromDate.After(toDate) {
		return nil, fmt.Errorf("%w: 'from' date cannot be after 'to' date", mederrors.ErrValidationFailed)
	}
	if toDate.Sub(fromDate) > time.Duration(config.MaxDoseHistoryRangeDays)*24*time.Hour {
		return nil, fmt.Errorf("%w: history date range cannot exceed %d days", mederrors.ErrValidationFailed, config.MaxDoseHistoryRangeDays)
	}

	if limit <= 0 {
		limit = config.DefaultDoseHistoryLimit
	} else if limit > config.MaxDoseHistoryLimit {
		limit = config.MaxDoseHistoryLimit
	}

	var cursorTime *time.Time
	var cursorID string
	if strings.TrimSpace(cursor) != "" {
		ct, cid, curErr := repository.DecodeHistoryCursor(cursor)
		if curErr != nil {
			return nil, curErr
		}
		cursorTime = ct
		cursorID = cid
	}

	startUTC := fromDate.UTC()
	endUTC := toDate.AddDate(0, 0, 1).UTC()

	items, nextCursor, hasMore, err := s.doseRepo.ListDoseHistory(ctx, profileID, startUTC, endUTC, cursorTime, cursorID, limit)
	if err != nil {
		return nil, err
	}

	return &dto.DoseHistoryResponse{
		ProfileID: profileID,
		From:      fromDate.Format(DateFormatYMD),
		To:        toDate.Format(DateFormatYMD),
		Timezone:  tzName,
		Items:     items,
		Pagination: dto.CursorPaginationMeta{
			Limit:      limit,
			NextCursor: nextCursor,
			HasMore:    hasMore,
		},
	}, nil
}

func (s *medicationService) GetOperationStatus(ctx context.Context, actorAccountID, operationID string) (*dto.OperationStatusResponse, error) {
	if actorAccountID == "" {
		return nil, mederrors.ErrAuthRequired
	}
	opID := strings.TrimSpace(operationID)
	if opID == "" {
		return nil, fmt.Errorf("%w: operation_id is required", mederrors.ErrValidationFailed)
	}

	op, err := s.repo.GetOperation(ctx, actorAccountID, opID)
	if err != nil {
		return nil, err
	}
	if op == nil {
		return nil, mederrors.ErrOperationNotFound
	}
	// QA-02A: re-verify actor still holds read access to the target profile before disclosing operation results.
	if op.ProfileID != nil && strings.TrimSpace(*op.ProfileID) != "" {
		if _, _, _, _, err := s.authorizeProfileScope(ctx, actorAccountID, *op.ProfileID, authz.ScopeAnyRead); err != nil {
			return nil, err
		}
	}

	return &dto.OperationStatusResponse{
		OperationID:     op.ID,
		OperationStatus: op.Status,
		ResourceScope:   op.ResourceScope,
		CommandType:     op.CommandType,
		Result:          op.ResponsePayload,
		CreatedAt:       op.CreatedAt.UTC().Format(time.RFC3339),
	}, nil
}

func validateDoseEventRequest(req dto.RecordDoseEventRequest, nowUTC time.Time) (string, *time.Time, *string, *string, error) {
	if req.ExpectedVersion <= 0 {
		return "", nil, nil, nil, fmt.Errorf("%w: expected_version must be a positive integer", mederrors.ErrValidationFailed)
	}

	evType := strings.ToUpper(strings.TrimSpace(req.Type))
	switch evType {
	case model.DoseEventConfirmTaken, model.DoseEventSkip, model.DoseEventAmend, model.DoseEventUnconfirm:
	default:
		return "", nil, nil, nil, fmt.Errorf("%w: type must be CONFIRM_TAKEN, SKIP, AMEND, or UNCONFIRM", mederrors.ErrValidationFailed)
	}

	var reportedAt *time.Time
	if req.ReportedTakenAt != nil && strings.TrimSpace(*req.ReportedTakenAt) != "" {
		parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(*req.ReportedTakenAt))
		if err != nil {
			return "", nil, nil, nil, fmt.Errorf("%w: reported_taken_at must be valid RFC3339 timestamp", mederrors.ErrValidationFailed)
		}
		utc := parsed.UTC()
		if utc.After(nowUTC.Add(config.DoseMaxFutureClockSkew)) {
			return "", nil, nil, nil, fmt.Errorf("%w: reported_taken_at cannot be in the future", mederrors.ErrValidationFailed)
		}
		reportedAt = &utc
	} else if evType == model.DoseEventConfirmTaken {
		reportedAt = &nowUTC
	}

	if evType == model.DoseEventAmend && reportedAt == nil {
		return "", nil, nil, nil, fmt.Errorf("%w: reported_taken_at is required when type is AMEND", mederrors.ErrValidationFailed)
	}
	if evType == model.DoseEventSkip || evType == model.DoseEventUnconfirm {
		reportedAt = nil
	}

	var targetID *string
	if req.TargetEventID != nil && strings.TrimSpace(*req.TargetEventID) != "" {
		trimmed := strings.TrimSpace(*req.TargetEventID)
		if !model.IsValidUUID(trimmed) {
			return "", nil, nil, nil, fmt.Errorf("%w: target_event_id must be a valid UUID", mederrors.ErrValidationFailed)
		}
		targetID = &trimmed
	}
	if (evType == model.DoseEventAmend || evType == model.DoseEventUnconfirm) && targetID == nil {
		return "", nil, nil, nil, fmt.Errorf("%w: target_event_id is required for %s", mederrors.ErrValidationFailed, evType)
	}

	var note *string
	if req.Note != nil && strings.TrimSpace(*req.Note) != "" {
		trimmed := strings.TrimSpace(*req.Note)
		if utf8.RuneCountInString(trimmed) > config.MaxDoseEventNoteRunes {
			return "", nil, nil, nil, fmt.Errorf("%w: note must not exceed %d characters", mederrors.ErrValidationFailed, config.MaxDoseEventNoteRunes)
		}
		note = &trimmed
	}

	return evType, reportedAt, targetID, note, nil
}

func validateDoseTimingWindow(scheduledAt time.Time, reportedAt *time.Time, nowUTC time.Time) error {
	if nowUTC.Before(scheduledAt.Add(-config.DoseEarlyConfirmWindow)) {
		return fmt.Errorf("%w: cannot record dose event more than %v before scheduled time", mederrors.ErrValidationFailed, config.DoseEarlyConfirmWindow)
	}
	if nowUTC.After(scheduledAt.Add(config.DoseBackfillAndAmendWindow)) {
		return fmt.Errorf("%w: cannot record or amend dose event older than %v", mederrors.ErrValidationFailed, config.DoseBackfillAndAmendWindow)
	}
	if reportedAt != nil && reportedAt.Before(scheduledAt.Add(-config.DoseBackfillAndAmendWindow)) {
		return fmt.Errorf("%w: reported_taken_at is outside the allowed backfill window", mederrors.ErrValidationFailed)
	}
	return nil
}

func filterAllowedActions(actions []string, access *authz.ProfileAccess) []string {
	if access == nil || access.IsOwner {
		return actions
	}
	out := make([]string, 0, len(actions))
	for _, a := range actions {
		switch a {
		case model.DoseEventConfirmTaken, model.DoseEventSkip:
			if access.Scopes.Write {
				out = append(out, a)
			}
		case model.DoseEventAmend, model.DoseEventUnconfirm:
			if access.Scopes.Edit {
				out = append(out, a)
			}
		}
	}
	return out
}

func allowedActionsForOccurrence(status string) []string {
	switch status {
	case model.OccurrenceStatusPending:
		return []string{model.DoseEventConfirmTaken, model.DoseEventSkip}
	case model.OccurrenceStatusTaken:
		return []string{model.DoseEventAmend, model.DoseEventUnconfirm}
	case model.OccurrenceStatusSkipped:
		return []string{model.DoseEventUnconfirm}
	default:
		return []string{}
	}
}

func mapDoseEventSummary(ev *model.DoseEvent) *dto.DoseEventSummary {
	if ev == nil {
		return nil
	}
	var reportedStr *string
	if ev.ReportedTakenAt != nil {
		s := ev.ReportedTakenAt.UTC().Format(time.RFC3339)
		reportedStr = &s
	}
	return &dto.DoseEventSummary{
		EventID:         ev.ID,
		OccurrenceID:    ev.OccurrenceID,
		OperationID:     ev.OperationID,
		ActorAccountID:  ev.ActorAccountID,
		Type:            ev.EventType,
		ReportedTakenAt: reportedStr,
		RecordedAt:      ev.RecordedAt.UTC().Format(time.RFC3339),
		TargetEventID:   ev.TargetEventID,
		Note:            ev.Note,
	}
}
