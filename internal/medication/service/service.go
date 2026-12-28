package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"healthmata/internal/medication/dto"
	mederrors "healthmata/internal/medication/errors"
	"healthmata/internal/medication/model"
	"healthmata/internal/medication/repository"
	"healthmata/pkg/authz"
)

const (
	MaxPreGenerationDays   = 30
	TimeFormatHM           = "15:04"
	DateFormatYMD          = "2006-01-02"
	OccurrenceIDPrefix     = "occ_"
	OccurrenceHashLength   = 24
	DefaultPaginationPage  = 1
	DefaultPaginationLimit = 20
	MaxPaginationLimit     = 100
)

// MedicationService defines the business logic contract for the medication module.
type MedicationService interface {
	CreateSchedule(
		ctx context.Context,
		actorAccountID string,
		profileID string,
		idempotencyKey string,
		req dto.CreateScheduleRequest,
	) (*dto.CreateScheduleResponse, error)
	GetScheduleDetail(
		ctx context.Context,
		actorAccountID string,
		profileID string,
		scheduleID string,
	) (*dto.ScheduleDetailResponse, error)
	ListSchedules(
		ctx context.Context,
		actorAccountID string,
		profileID string,
		page int,
		limit int,
		statusFilter string,
	) (*dto.ListSchedulesResponse, error)
	UpdateSchedule(
		ctx context.Context,
		actorAccountID string,
		profileID string,
		scheduleID string,
		idempotencyKey string,
		req dto.UpdateScheduleRequest,
	) (*dto.UpdateScheduleResponse, error)
	StopSchedule(
		ctx context.Context,
		actorAccountID string,
		profileID string,
		scheduleID string,
		idempotencyKey string,
		req dto.StopScheduleRequest,
	) (*dto.StopScheduleResponse, error)
}

// TodayEnricher loads optional compact health and reminder summaries for GET /profiles/{profileId}/today (s04/s16).
type TodayEnricher interface {
	LoadTodayExtras(ctx context.Context, actorAccountID, profileID string, startUTC, endUTC time.Time) (*dto.TodayHealthSummary, *dto.TodayReminderSummary, error)
}

type medicationService struct {
	repo          repository.MedicationRepository
	doseRepo      repository.DoseRepository
	author        authz.ProfileAuthorizer
	todayEnricher TodayEnricher
}

// NewMedicationService constructs an instance of MedicationService.
func NewMedicationService(repo repository.MedicationRepository) MedicationService {
	return &medicationService{repo: repo}
}

// NewMedicationServiceWithDeps constructs a medicationService wired with shared ProfileAuthorizer and optional TodayEnricher.
func NewMedicationServiceWithDeps(
	repo repository.MedicationRepository,
	doseRepo repository.DoseRepository,
	author authz.ProfileAuthorizer,
	enricher TodayEnricher,
) *medicationService {
	return &medicationService{
		repo:          repo,
		doseRepo:      doseRepo,
		author:        author,
		todayEnricher: enricher,
	}
}

func (s *medicationService) CreateSchedule(
	ctx context.Context,
	actorAccountID string,
	profileID string,
	idempotencyKey string,
	req dto.CreateScheduleRequest,
) (*dto.CreateScheduleResponse, error) {
	if actorAccountID == "" {
		return nil, mederrors.ErrAuthRequired
	}
	if strings.TrimSpace(profileID) == "" {
		return nil, mederrors.ErrValidationFailed
	}

	// 1. Verify access to target profile
	profile, _, _, err := s.authorizeProfile(ctx, actorAccountID, profileID)
	if err != nil {
		return nil, err
	}

	// 2. Resolve timezone: payload timezone > profile timezone > default
	tzName := strings.TrimSpace(req.Timezone)
	if tzName == "" {
		tzName = strings.TrimSpace(profile.Timezone)
	}
	if tzName == "" {
		tzName = model.DefaultTimezone
	}

	loc, err := time.LoadLocation(tzName)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid timezone '%s'", mederrors.ErrValidationFailed, tzName)
	}

	// 3. Validate request fields
	if strings.TrimSpace(req.MedicationName) == "" {
		return nil, fmt.Errorf("%w: medication_name is required", mederrors.ErrValidationFailed)
	}

	recType := strings.ToUpper(strings.TrimSpace(req.Recurrence.Type))
	if recType != model.RecurrenceDaily && recType != model.RecurrenceWeekdays && recType != model.RecurrenceOneTime {
		return nil, fmt.Errorf("%w: recurrence type must be DAILY, WEEKDAYS, or ONE_TIME", mederrors.ErrValidationFailed)
	}

	if len(req.Recurrence.LocalTimes) == 0 {
		return nil, fmt.Errorf("%w: at least one local_time is required", mederrors.ErrValidationFailed)
	}

	// Deduplicate and validate local_times
	timeSet := make(map[string]struct{})
	var validTimes []string
	for _, tStr := range req.Recurrence.LocalTimes {
		trimmed := strings.TrimSpace(tStr)
		if _, parseErr := time.Parse(TimeFormatHM, trimmed); parseErr != nil {
			return nil, fmt.Errorf("%w: invalid local_time format '%s' (expected HH:mm)", mederrors.ErrValidationFailed, trimmed)
		}
		if _, exists := timeSet[trimmed]; !exists {
			timeSet[trimmed] = struct{}{}
			validTimes = append(validTimes, trimmed)
		}
	}
	sort.Strings(validTimes)
	req.Recurrence.LocalTimes = validTimes

	// Validate start_date
	startDate, err := time.ParseInLocation(DateFormatYMD, strings.TrimSpace(req.Recurrence.StartDate), loc)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid start_date format '%s' (expected YYYY-MM-DD)", mederrors.ErrValidationFailed, req.Recurrence.StartDate)
	}

	// Validate end_date if provided
	var endDate *time.Time
	if req.Recurrence.EndDate != nil && strings.TrimSpace(*req.Recurrence.EndDate) != "" {
		parsedEnd, parseErr := time.ParseInLocation(DateFormatYMD, strings.TrimSpace(*req.Recurrence.EndDate), loc)
		if parseErr != nil {
			return nil, fmt.Errorf("%w: invalid end_date format '%s' (expected YYYY-MM-DD)", mederrors.ErrValidationFailed, *req.Recurrence.EndDate)
		}
		if parsedEnd.Before(startDate) {
			return nil, fmt.Errorf("%w: end_date cannot be before start_date", mederrors.ErrValidationFailed)
		}
		endDate = &parsedEnd
	}

	// 4. Idempotency Check & Fingerprinting
	canonicalBytes, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to canonicalize request: %v", mederrors.ErrInternalError, err)
	}
	hash := sha256.Sum256(canonicalBytes)
	payloadHash := hex.EncodeToString(hash[:])

	opID := strings.TrimSpace(idempotencyKey)
	if opID != "" {
		existingOp, getErr := s.repo.GetOperation(ctx, actorAccountID, opID)
		if getErr != nil {
			return nil, getErr
		}
		if existingOp != nil {
			if existingOp.PayloadHash == payloadHash {
				var cachedResp dto.CreateScheduleResponse
				if unmarshalErr := json.Unmarshal(existingOp.ResponsePayload, &cachedResp); unmarshalErr == nil {
					return &cachedResp, nil
				}
			}
			return nil, mederrors.ErrOperationKeyReused
		}
	} else {
		generatedID, uuidErr := newUUID()
		if uuidErr != nil {
			return nil, fmt.Errorf("%w: failed to generate operation id: %v", mederrors.ErrInternalError, uuidErr)
		}
		opID = generatedID
	}

	// 5. Generate Entities
	scheduleID, err := newUUID()
	if err != nil {
		return nil, fmt.Errorf("%w: failed to generate schedule id: %v", mederrors.ErrInternalError, err)
	}
	revisionID, err := newUUID()
	if err != nil {
		return nil, fmt.Errorf("%w: failed to generate revision id: %v", mederrors.ErrInternalError, err)
	}

	nowUTC := time.Now().UTC()
	effectiveAt := nowUTC.Truncate(time.Second)

	recRuleBytes, err := json.Marshal(req.Recurrence)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to encode recurrence rule: %v", mederrors.ErrInternalError, err)
	}

	// 6. Pre-generate Dose Occurrences (up to 30 days)
	occurrences := s.generateOccurrences(scheduleID, profileID, recType, validTimes, startDate, endDate, loc, tzName, nowUTC, model.InitialVersion, time.Time{})

	// 7. Persist Schedule, Revision, Occurrences, and Operation record atomically
	schedule := &model.MedicationSchedule{
		ID:             scheduleID,
		ProfileID:      profileID,
		CurrentVersion: model.InitialVersion,
		Status:         model.ScheduleStatusActive,
		CreatedAt:      nowUTC,
		UpdatedAt:      nowUTC,
	}

	revision := &model.ScheduleRevision{
		ID:             revisionID,
		ScheduleID:     scheduleID,
		Version:        model.InitialVersion,
		EffectiveAt:    effectiveAt,
		MedicationName: strings.TrimSpace(req.MedicationName),
		Instructions:   strings.TrimSpace(req.Instructions),
		RecurrenceType: recType,
		RecurrenceRule: recRuleBytes,
		Timezone:       tzName,
		ActorAccountID: actorAccountID,
		CreatedAt:      nowUTC,
	}

	resp := &dto.CreateScheduleResponse{
		OperationID:      opID,
		OperationStatus:  model.OperationStatusSucceeded,
		ProfileID:        profileID,
		ScheduleID:       scheduleID,
		Version:          model.InitialVersion,
		Status:           model.ScheduleStatusActive,
		EffectiveAt:      effectiveAt.Format(time.RFC3339),
		OccurrencesCount: len(occurrences),
	}

	respBytes, err := json.Marshal(resp)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to serialize response: %v", mederrors.ErrInternalError, err)
	}

	op := &model.Operation{
		ID:              opID,
		ActorAccountID:  actorAccountID,
		ResourceScope:   model.ResourceScopeMedicationSchedule,
		CommandType:     model.CommandCreateSchedule,
		PayloadHash:     payloadHash,
		Status:          model.OperationStatusSucceeded,
		ResponsePayload: respBytes,
		CreatedAt:       nowUTC,
	}

	if err := s.repo.CreateScheduleTx(ctx, op, schedule, revision, occurrences); err != nil {
		return nil, err
	}
	if len(op.ResponsePayload) > 0 {
		var committed dto.CreateScheduleResponse
		if unmarshalErr := json.Unmarshal(op.ResponsePayload, &committed); unmarshalErr == nil {
			return &committed, nil
		}
	}
	return resp, nil
}

func (s *medicationService) GetScheduleDetail(
	ctx context.Context,
	actorAccountID string,
	profileID string,
	scheduleID string,
) (*dto.ScheduleDetailResponse, error) {
	if actorAccountID == "" {
		return nil, mederrors.ErrAuthRequired
	}
	if strings.TrimSpace(profileID) == "" || strings.TrimSpace(scheduleID) == "" {
		return nil, mederrors.ErrValidationFailed
	}

	// 1. Verify caller has schedule read access to the target profile
	if _, _, _, _, err := s.authorizeProfileScope(ctx, actorAccountID, profileID, authz.ScopeViewSchedule); err != nil {
		return nil, err
	}

	// 2. Retrieve schedule detail scoped to profileID (enforces cross-profile data leakage protection)
	detail, err := s.repo.FindScheduleDetail(ctx, profileID, scheduleID)
	if err != nil {
		return nil, err
	}

	return detail, nil
}

func (s *medicationService) ListSchedules(
	ctx context.Context,
	actorAccountID string,
	profileID string,
	page int,
	limit int,
	statusFilter string,
) (*dto.ListSchedulesResponse, error) {
	if actorAccountID == "" {
		return nil, mederrors.ErrAuthRequired
	}
	if strings.TrimSpace(profileID) == "" {
		return nil, mederrors.ErrValidationFailed
	}

	// 1. Verify schedule read access to target profile (access boundary check)
	if _, _, _, _, err := s.authorizeProfileScope(ctx, actorAccountID, profileID, authz.ScopeViewSchedule); err != nil {
		return nil, err
	}

	// 2. Validate & normalize pagination parameters
	if page < 1 {
		page = DefaultPaginationPage
	}
	if limit < 1 {
		limit = DefaultPaginationLimit
	} else if limit > MaxPaginationLimit {
		limit = MaxPaginationLimit
	}

	offset := (page - 1) * limit

	// Optional status filter normalization
	statusFilter = strings.ToUpper(strings.TrimSpace(statusFilter))
	if statusFilter != "" && statusFilter != model.ScheduleStatusActive && statusFilter != model.ScheduleStatusStopped {
		return nil, fmt.Errorf("%w: invalid status filter '%s'", mederrors.ErrValidationFailed, statusFilter)
	}

	// 3. Query repository
	items, totalItems, err := s.repo.ListSchedulesByProfile(ctx, profileID, statusFilter, offset, limit)
	if err != nil {
		return nil, err
	}

	// 4. Calculate pagination metadata
	totalPages := 0
	if totalItems > 0 {
		totalPages = (totalItems + limit - 1) / limit
	}
	hasMore := page < totalPages

	return &dto.ListSchedulesResponse{
		Items: items,
		Pagination: dto.PaginationMeta{
			Page:       page,
			Limit:      limit,
			TotalItems: totalItems,
			TotalPages: totalPages,
			HasMore:    hasMore,
		},
	}, nil
}

func (s *medicationService) UpdateSchedule(
	ctx context.Context,
	actorAccountID string,
	profileID string,
	scheduleID string,
	idempotencyKey string,
	req dto.UpdateScheduleRequest,
) (*dto.UpdateScheduleResponse, error) {
	if actorAccountID == "" {
		return nil, mederrors.ErrAuthRequired
	}
	if strings.TrimSpace(profileID) == "" || strings.TrimSpace(scheduleID) == "" {
		return nil, mederrors.ErrValidationFailed
	}
	if req.ExpectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be greater than 0", mederrors.ErrValidationFailed)
	}

	// 1. Verify access to target profile
	_, _, _, err := s.authorizeProfile(ctx, actorAccountID, profileID)
	if err != nil {
		return nil, err
	}

	// 2. Idempotency Check & Fingerprinting (Must precede OCC check to properly serve duplicate retries)
	canonicalBytes, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to canonicalize update request: %v", mederrors.ErrInternalError, err)
	}
	hash := sha256.Sum256(canonicalBytes)
	payloadHash := hex.EncodeToString(hash[:])

	opID := strings.TrimSpace(idempotencyKey)
	if opID != "" {
		existingOp, getErr := s.repo.GetOperation(ctx, actorAccountID, opID)
		if getErr != nil {
			return nil, getErr
		}
		if existingOp != nil {
			if existingOp.PayloadHash == payloadHash {
				var cachedResp dto.UpdateScheduleResponse
				if unmarshalErr := json.Unmarshal(existingOp.ResponsePayload, &cachedResp); unmarshalErr == nil {
					return &cachedResp, nil
				}
			}
			return nil, mederrors.ErrOperationKeyReused
		}
	} else {
		generatedID, uuidErr := newUUID()
		if uuidErr != nil {
			return nil, fmt.Errorf("%w: failed to generate operation id: %v", mederrors.ErrInternalError, uuidErr)
		}
		opID = generatedID
	}

	// 3. Fetch current schedule details & Optimistic Concurrency check
	detail, err := s.repo.FindScheduleDetail(ctx, profileID, scheduleID)
	if err != nil {
		return nil, err
	}
	if detail.Status != model.ScheduleStatusActive {
		return nil, mederrors.ErrResourceStateConflict
	}
	if detail.Version != req.ExpectedVersion {
		return nil, mederrors.ErrVersionConflict
	}

	// 4. Resolve Fields (Inherit from current revision if omitted in partial update)
	medName := detail.MedicationName
	if req.MedicationName != nil {
		trimmed := strings.TrimSpace(*req.MedicationName)
		if trimmed == "" {
			return nil, fmt.Errorf("%w: medication_name cannot be empty", mederrors.ErrValidationFailed)
		}
		medName = trimmed
	}

	instructions := detail.Instructions
	if req.Instructions != nil {
		instructions = strings.TrimSpace(*req.Instructions)
	}

	tzName := detail.Timezone
	if req.Timezone != nil && strings.TrimSpace(*req.Timezone) != "" {
		tzName = strings.TrimSpace(*req.Timezone)
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid timezone '%s'", mederrors.ErrValidationFailed, tzName)
	}

	recRule := detail.Recurrence
	if req.Recurrence != nil {
		recType := strings.ToUpper(strings.TrimSpace(req.Recurrence.Type))
		if recType != "" {
			if recType != model.RecurrenceDaily && recType != model.RecurrenceWeekdays && recType != model.RecurrenceOneTime {
				return nil, fmt.Errorf("%w: recurrence type must be DAILY, WEEKDAYS, or ONE_TIME", mederrors.ErrValidationFailed)
			}
			recRule.Type = recType
		}

		if len(req.Recurrence.LocalTimes) > 0 {
			timeSet := make(map[string]struct{})
			var validTimes []string
			for _, tStr := range req.Recurrence.LocalTimes {
				trimmed := strings.TrimSpace(tStr)
				if _, parseErr := time.Parse(TimeFormatHM, trimmed); parseErr != nil {
					return nil, fmt.Errorf("%w: invalid local_time format '%s' (expected HH:mm)", mederrors.ErrValidationFailed, trimmed)
				}
				if _, exists := timeSet[trimmed]; !exists {
					timeSet[trimmed] = struct{}{}
					validTimes = append(validTimes, trimmed)
				}
			}
			sort.Strings(validTimes)
			recRule.LocalTimes = validTimes
		}

		if strings.TrimSpace(req.Recurrence.StartDate) != "" {
			recRule.StartDate = strings.TrimSpace(req.Recurrence.StartDate)
		}
		if req.Recurrence.EndDate != nil {
			recRule.EndDate = req.Recurrence.EndDate
		}
	}

	// Validate parsed dates with location
	startDate, err := time.ParseInLocation(DateFormatYMD, recRule.StartDate, loc)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid start_date format '%s' (expected YYYY-MM-DD)", mederrors.ErrValidationFailed, recRule.StartDate)
	}
	var endDate *time.Time
	if recRule.EndDate != nil && strings.TrimSpace(*recRule.EndDate) != "" {
		parsedEnd, parseErr := time.ParseInLocation(DateFormatYMD, strings.TrimSpace(*recRule.EndDate), loc)
		if parseErr != nil {
			return nil, fmt.Errorf("%w: invalid end_date format '%s' (expected YYYY-MM-DD)", mederrors.ErrValidationFailed, *recRule.EndDate)
		}
		if parsedEnd.Before(startDate) {
			return nil, fmt.Errorf("%w: end_date cannot be before start_date", mederrors.ErrValidationFailed)
		}
		endDate = &parsedEnd
	}

	// 5. Build New Revision & Pre-generate Future Occurrences
	nowUTC := time.Now().UTC()
	effectiveAt := nowUTC.Truncate(time.Second)
	newVersion := req.ExpectedVersion + 1

	recRuleBytes, err := json.Marshal(recRule)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to encode recurrence rule: %v", mederrors.ErrInternalError, err)
	}

	revisionID, err := newUUID()
	if err != nil {
		return nil, fmt.Errorf("%w: failed to generate revision id: %v", mederrors.ErrInternalError, err)
	}

	newRevision := &model.ScheduleRevision{
		ID:             revisionID,
		ScheduleID:     scheduleID,
		Version:        newVersion,
		EffectiveAt:    effectiveAt,
		MedicationName: medName,
		Instructions:   instructions,
		RecurrenceType: recRule.Type,
		RecurrenceRule: recRuleBytes,
		Timezone:       tzName,
		ActorAccountID: actorAccountID,
		CreatedAt:      nowUTC,
	}

	// Start occurrence generation from today or startDate (whichever is later)
	todayInLoc := time.Date(nowUTC.In(loc).Year(), nowUTC.In(loc).Month(), nowUTC.In(loc).Day(), 0, 0, 0, 0, loc)
	genStartDate := startDate
	if todayInLoc.After(startDate) {
		genStartDate = todayInLoc
	}

	newOccurrences := s.generateOccurrences(
		scheduleID,
		profileID,
		recRule.Type,
		recRule.LocalTimes,
		genStartDate,
		endDate,
		loc,
		tzName,
		nowUTC,
		newVersion,
		effectiveAt,
	)

	// 6. Build response payload & Operation record
	resp := &dto.UpdateScheduleResponse{
		OperationID:      opID,
		OperationStatus:  model.OperationStatusSucceeded,
		ProfileID:        profileID,
		ScheduleID:       scheduleID,
		Version:          newVersion,
		Status:           model.ScheduleStatusActive,
		EffectiveAt:      effectiveAt.Format(time.RFC3339),
		OccurrencesCount: len(newOccurrences),
	}

	respBytes, err := json.Marshal(resp)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to serialize update response: %v", mederrors.ErrInternalError, err)
	}

	op := &model.Operation{
		ID:              opID,
		ActorAccountID:  actorAccountID,
		ResourceScope:   model.ResourceScopeMedicationSchedule,
		CommandType:     model.CommandUpdateSchedule,
		PayloadHash:     payloadHash,
		Status:          model.OperationStatusSucceeded,
		ResponsePayload: respBytes,
		CreatedAt:       nowUTC,
	}

	// 7. Execute transactional persistence
	if err := s.repo.UpdateScheduleTx(ctx, op, scheduleID, profileID, req.ExpectedVersion, newRevision, newOccurrences, effectiveAt); err != nil {
		return nil, err
	}
	if len(op.ResponsePayload) > 0 {
		var committed dto.UpdateScheduleResponse
		if unmarshalErr := json.Unmarshal(op.ResponsePayload, &committed); unmarshalErr == nil {
			return &committed, nil
		}
	}
	return resp, nil
}

func (s *medicationService) StopSchedule(
	ctx context.Context,
	actorAccountID string,
	profileID string,
	scheduleID string,
	idempotencyKey string,
	req dto.StopScheduleRequest,
) (*dto.StopScheduleResponse, error) {
	if actorAccountID == "" {
		return nil, mederrors.ErrAuthRequired
	}
	if strings.TrimSpace(profileID) == "" || strings.TrimSpace(scheduleID) == "" {
		return nil, mederrors.ErrValidationFailed
	}
	if req.ExpectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be greater than 0", mederrors.ErrValidationFailed)
	}

	// 1. Verify access to target profile
	_, _, _, err := s.authorizeProfile(ctx, actorAccountID, profileID)
	if err != nil {
		return nil, err
	}

	// 2. Idempotency Check & Fingerprinting (Must precede OCC check)
	canonicalBytes, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to canonicalize stop request: %v", mederrors.ErrInternalError, err)
	}
	hash := sha256.Sum256(canonicalBytes)
	payloadHash := hex.EncodeToString(hash[:])

	opID := strings.TrimSpace(idempotencyKey)
	if opID != "" {
		existingOp, getErr := s.repo.GetOperation(ctx, actorAccountID, opID)
		if getErr != nil {
			return nil, getErr
		}
		if existingOp != nil {
			if existingOp.PayloadHash == payloadHash {
				var cachedResp dto.StopScheduleResponse
				if unmarshalErr := json.Unmarshal(existingOp.ResponsePayload, &cachedResp); unmarshalErr == nil {
					return &cachedResp, nil
				}
			}
			return nil, mederrors.ErrOperationKeyReused
		}
	} else {
		generatedID, uuidErr := newUUID()
		if uuidErr != nil {
			return nil, fmt.Errorf("%w: failed to generate operation id: %v", mederrors.ErrInternalError, uuidErr)
		}
		opID = generatedID
	}

	// 3. Fetch current schedule details & Optimistic Concurrency check
	detail, err := s.repo.FindScheduleDetail(ctx, profileID, scheduleID)
	if err != nil {
		return nil, err
	}
	if detail.Status != model.ScheduleStatusActive {
		return nil, mederrors.ErrResourceStateConflict
	}
	if detail.Version != req.ExpectedVersion {
		return nil, mederrors.ErrVersionConflict
	}

	// 4. Resolve effectiveAt
	effectiveAt := time.Now().UTC()
	if req.StoppedAt != nil && strings.TrimSpace(*req.StoppedAt) != "" {
		parsedTime, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(*req.StoppedAt))
		if parseErr != nil {
			return nil, fmt.Errorf("%w: invalid stopped_at format '%s' (expected RFC3339)", mederrors.ErrValidationFailed, *req.StoppedAt)
		}
		effectiveAt = parsedTime.UTC()
	}

	// 5. Build New Revision Snapshot & Operation
	newVersion := req.ExpectedVersion + 1
	recRuleBytes, err := json.Marshal(detail.Recurrence)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to encode recurrence rule: %v", mederrors.ErrInternalError, err)
	}

	revisionID, err := newUUID()
	if err != nil {
		return nil, fmt.Errorf("%w: failed to generate revision id: %v", mederrors.ErrInternalError, err)
	}

	newRev := &model.ScheduleRevision{
		ID:             revisionID,
		ScheduleID:     scheduleID,
		Version:        newVersion,
		EffectiveAt:    effectiveAt,
		MedicationName: detail.MedicationName,
		Instructions:   detail.Instructions,
		RecurrenceType: detail.Recurrence.Type,
		RecurrenceRule: recRuleBytes,
		Timezone:       detail.Timezone,
		ActorAccountID: actorAccountID,
		CreatedAt:      effectiveAt,
	}

	resp := &dto.StopScheduleResponse{
		OperationID:     opID,
		OperationStatus: model.OperationStatusSucceeded,
		ProfileID:       profileID,
		ScheduleID:      scheduleID,
		Version:         newVersion,
		Status:          model.ScheduleStatusStopped,
		EffectiveAt:     effectiveAt.UTC().Format(time.RFC3339),
		ReminderStatus: &dto.ReminderStatus{
			Enabled:   false,
			UpdatedAt: effectiveAt.UTC().Format(time.RFC3339),
		},
	}

	respBytes, err := json.Marshal(resp)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to marshal response payload: %v", mederrors.ErrInternalError, err)
	}

	op := &model.Operation{
		ID:              opID,
		ActorAccountID:  actorAccountID,
		ResourceScope:   model.ResourceScopeMedicationSchedule,
		CommandType:     model.CommandStopSchedule,
		PayloadHash:     payloadHash,
		Status:          model.OperationStatusSucceeded,
		ResponsePayload: respBytes,
		CreatedAt:       effectiveAt,
	}

	// 6. Execute Transaction
	if err := s.repo.StopScheduleTx(ctx, op, scheduleID, profileID, req.ExpectedVersion, newRev, effectiveAt); err != nil {
		return nil, err
	}
	if len(op.ResponsePayload) > 0 {
		var committed dto.StopScheduleResponse
		if unmarshalErr := json.Unmarshal(op.ResponsePayload, &committed); unmarshalErr == nil {
			return &committed, nil
		}
	}
	return resp, nil
}

// generateOccurrences builds stable dose occurrences across the pre-generation window.
// ponytail: 30-day pre-generation window; ceiling: schedules running beyond 30 days require scheduled background replenishment (Flow 08/worker) or lazy on-demand generation in Flow 03.
func (s *medicationService) generateOccurrences(
	scheduleID string,
	profileID string,
	recType string,
	times []string,
	startDate time.Time,
	endDate *time.Time,
	loc *time.Location,
	tzName string,
	createdAt time.Time,
	scheduleVersion int,
	effectiveAfter time.Time,
) []model.DoseOccurrence {
	var occurrences []model.DoseOccurrence

	// Limit window to 30 days max
	maxDate := startDate.AddDate(0, 0, MaxPreGenerationDays-1)
	effectiveEnd := maxDate
	if endDate != nil && endDate.Before(maxDate) {
		effectiveEnd = *endDate
	}

	current := startDate
	for !current.After(effectiveEnd) {
		weekday := current.Weekday() // 0 = Sunday, 1 = Monday, ..., 6 = Saturday

		matches := false
		switch recType {
		case model.RecurrenceOneTime:
			matches = current.Equal(startDate)
		case model.RecurrenceWeekdays:
			matches = weekday >= time.Monday && weekday <= time.Friday
		case model.RecurrenceDaily:
			matches = true
		}

		if matches {
			for _, tStr := range times {
				parsedTime, _ := time.Parse(TimeFormatHM, tStr)

				localScheduled := time.Date(
					current.Year(),
					current.Month(),
					current.Day(),
					parsedTime.Hour(),
					parsedTime.Minute(),
					0,
					0,
					loc,
				)
				scheduledAtUTC := localScheduled.UTC()

				// If effectiveAfter is specified, only include future occurrences
				if !effectiveAfter.IsZero() && !scheduledAtUTC.After(effectiveAfter) {
					continue
				}

				// Deterministic stable occurrence ID: hex_sha256(scheduleID + "_" + scheduled_at_rfc3339)[:24]
				hashInput := fmt.Sprintf("%s_%s", scheduleID, scheduledAtUTC.Format(time.RFC3339))
				sum := sha256.Sum256([]byte(hashInput))
				occID := fmt.Sprintf("%s%s", OccurrenceIDPrefix, hex.EncodeToString(sum[:])[:OccurrenceHashLength])

				occurrences = append(occurrences, model.DoseOccurrence{
					ID:              occID,
					ScheduleID:      scheduleID,
					ScheduleVersion: scheduleVersion,
					ProfileID:       profileID,
					ScheduledAt:     scheduledAtUTC,
					Timezone:        tzName,
					Status:          model.OccurrenceStatusPending,
					Version:         scheduleVersion,
					CreatedAt:       createdAt,
				})
			}
		}

		if recType == model.RecurrenceOneTime {
			break
		}
		current = current.AddDate(0, 0, 1)
	}

	return occurrences
}

// newUUID generates an RFC 4122 Version 4 UUID using standard crypto/rand.
func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant RFC 4122
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
