package caretask

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
	pkgvalidator "healthmata/pkg/validator"
)

// Service defines business operations for Flow 11 (Care Tasks, 2-way Handoffs, Timeline, Reminder Prefs).
type Service interface {
	ListTasks(ctx context.Context, actorID, profileID, statusFilter, limitRaw string) (*TaskListResponse, error)
	GetBoard(ctx context.Context, actorID, profileID string) (*BoardResponse, error)
	GetTaskDetail(ctx context.Context, actorID, taskID, loc string) (*TaskDetailResponse, error)
	CreateTask(ctx context.Context, actorID, profileID, idempotencyKey string, req CreateTaskRequest) (*TaskActionResponse, error)
	UpdateTask(ctx context.Context, actorID, taskID, idempotencyKey string, req UpdateTaskRequest) (*TaskActionResponse, error)
	AcceptTask(ctx context.Context, actorID, taskID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error)
	DeclineTask(ctx context.Context, actorID, taskID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error)
	ReassignTask(ctx context.Context, actorID, taskID, idempotencyKey string, req ReassignTaskRequest) (*TaskActionResponse, error)
	CompleteTask(ctx context.Context, actorID, taskID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error)
	CancelTask(ctx context.Context, actorID, taskID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error)
	CreateHandoff(ctx context.Context, actorID, taskID, idempotencyKey string, req CreateHandoffRequest) (*TaskActionResponse, error)
	AcceptHandoff(ctx context.Context, actorID, taskID, handoffID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error)
	DeclineHandoff(ctx context.Context, actorID, taskID, handoffID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error)
	CancelHandoff(ctx context.Context, actorID, taskID, handoffID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error)
	GetReminderPreferences(ctx context.Context, actorID string) (*ReminderPreferences, error)
	UpdateReminderPreferences(ctx context.Context, actorID string, req UpdateReminderPreferencesRequest) (*ReminderPreferences, error)
}

type serviceImpl struct {
	repo   Repository
	author authz.ProfileAuthorizer
	nowFn  func() time.Time
}

// NewService constructs a caretask Service backed by Repository and shared ProfileAuthorizer.
func NewService(repo Repository, author authz.ProfileAuthorizer) Service {
	return &serviceImpl{
		repo:   repo,
		author: author,
		nowFn:  func() time.Time { return time.Now().UTC() },
	}
}

func mapAuthzError(err error) error {
	switch {
	case errors.Is(err, authz.ErrAuthRequired):
		return ErrAuthRequired
	case errors.Is(err, authz.ErrInvalidProfileID), errors.Is(err, authz.ErrProfileNotFound):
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

func validateKey(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > config.MaxIdempotencyKeyLength {
		return "", fmt.Errorf("%w: Idempotency-Key exceeds %d characters", ErrValidationFailed, config.MaxIdempotencyKeyLength)
	}
	return trimmed, nil
}

func validateVersioned(resourceID, field, key string, expectedVersion int) (string, string, error) {
	validID, err := validateUUID(resourceID, field)
	if err != nil {
		return "", "", err
	}
	validKey, err := validateKey(key)
	if err != nil {
		return "", "", err
	}
	if expectedVersion <= 0 {
		return "", "", fmt.Errorf("%w: expected_version must be a positive integer", ErrValidationFailed)
	}
	return validID, validKey, nil
}

func hashPayload(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func validateHHMM(raw *string, field string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil, nil
	}
	if _, err := time.Parse("15:04", trimmed); err != nil {
		return nil, fmt.Errorf("%w: %s must use HH:MM 24-hour format", ErrValidationFailed, field)
	}
	return &trimmed, nil
}

func isValidStatus(status string) bool {
	switch status {
	case StatusPendingAcceptance, StatusAssigned, StatusNeedsReassignment, StatusCompleted, StatusCanceled:
		return true
	default:
		return false
	}
}

func (s *serviceImpl) ListTasks(ctx context.Context, actorID, profileID, statusFilter, limitRaw string) (*TaskListResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	prof := strings.TrimSpace(profileID)
	if prof != "" {
		var err error
		if prof, err = validateUUID(prof, "profile_id"); err != nil {
			return nil, err
		}
	}
	st := strings.ToUpper(strings.TrimSpace(statusFilter))
	if st != "" && !isValidStatus(st) {
		return nil, fmt.Errorf("%w: invalid status filter", ErrValidationFailed)
	}
	limit := config.CareTaskDefaultLimit
	if strings.TrimSpace(limitRaw) != "" {
		parsed, err := strconv.Atoi(strings.TrimSpace(limitRaw))
		if err != nil || parsed <= 0 || parsed > config.CareTaskMaxLimit {
			return nil, fmt.Errorf("%w: limit must be between 1 and %d", ErrValidationFailed, config.CareTaskMaxLimit)
		}
		limit = parsed
	}
	items, err := s.repo.ListTasks(ctx, actorID, prof, st, limit, s.nowFn())
	if err != nil {
		return nil, err
	}
	return &TaskListResponse{Items: items}, nil
}

func (s *serviceImpl) GetBoard(ctx context.Context, actorID, profileID string) (*BoardResponse, error) {
	// Per HM-FLOW-11 III.1.a: both owner and active caregivers on the profile can view the coordination board.
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeAnyRead)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	return s.repo.GetBoard(ctx, access.ProfileID, s.nowFn())
}

func (s *serviceImpl) GetTaskDetail(ctx context.Context, actorID, taskID, loc string) (*TaskDetailResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	tID, err := validateUUID(taskID, "taskId")
	if err != nil {
		return nil, err
	}
	nowUTC := s.nowFn()
	t, pendingHandoff, events, err := s.repo.GetTaskDetail(ctx, tID, nowUTC)
	if err != nil {
		return nil, err
	}
	allowed := t.ProfileOwnerID == actorID ||
		(t.CurrentAssigneeAccountID != nil && *t.CurrentAssigneeAccountID == actorID) ||
		(t.InvitedAssigneeAccountID != nil && *t.InvitedAssigneeAccountID == actorID) ||
		(pendingHandoff != nil && pendingHandoff.ToAccountID != nil && *pendingHandoff.ToAccountID == actorID)
	if !allowed {
		return nil, ErrAccessDenied
	}
	for i := range events {
		events[i].Summary = LocalizeEventSummary(events[i].EventType, loc)
	}
	return &TaskDetailResponse{
		Task:           toTaskItem(*t, nowUTC),
		PendingHandoff: pendingHandoff,
		Events:         events,
	}, nil
}

func (s *serviceImpl) CreateTask(ctx context.Context, actorID, profileID, idempotencyKey string, req CreateTaskRequest) (*TaskActionResponse, error) {
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeOwnerOnly)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	key, err := validateKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || utf8.RuneCountInString(title) > config.CareTaskMaxTitleRunes || pkgvalidator.HasControlChars(title) {
		return nil, fmt.Errorf("%w: title is required and must not exceed %d characters", ErrValidationFailed, config.CareTaskMaxTitleRunes)
	}
	note := strings.TrimSpace(req.Note)
	if utf8.RuneCountInString(note) > config.CareTaskMaxNoteRunes {
		return nil, fmt.Errorf("%w: note must not exceed %d characters", ErrValidationFailed, config.CareTaskMaxNoteRunes)
	}
	dueAt, err := time.Parse(time.RFC3339, strings.TrimSpace(req.DueAt))
	if err != nil {
		return nil, fmt.Errorf("%w: due_at must be a valid RFC3339 timestamp", ErrValidationFailed)
	}
	invitedID, err := validateUUID(req.InvitedAssigneeAccountID, "invited_assignee_account_id")
	if err != nil {
		return nil, err
	}
	if invitedID == actorID {
		return nil, fmt.Errorf("%w: invited_assignee_account_id must be a connected caregiver", ErrAssigneeNotEligible)
	}

	task := CareTask{
		ID:                       id.NewUUID(),
		ProfileID:                access.ProfileID,
		ProfileOwnerID:           actorID,
		InvitedAssigneeAccountID: &invitedID,
		Title:                    title,
		Note:                     note,
		DueAt:                    dueAt.UTC(),
		Timezone:                 access.Timezone,
	}
	payloadHash := hashPayload(struct {
		Action    string            `json:"action"`
		ProfileID string            `json:"profile_id"`
		Req       CreateTaskRequest `json:"req"`
	}{CommandCreateTask, access.ProfileID, CreateTaskRequest{Title: title, Note: note, DueAt: task.DueAt.Format(time.RFC3339), InvitedAssigneeAccountID: invitedID}})
	return s.repo.CreateTaskTx(ctx, task, key, payloadHash, s.nowFn())
}

func (s *serviceImpl) UpdateTask(ctx context.Context, actorID, taskID, idempotencyKey string, req UpdateTaskRequest) (*TaskActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	tID, key, err := validateVersioned(taskID, "taskId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	var (
		cleanTitle *string
		cleanNote  *string
		cleanDue   *time.Time
	)
	if req.Title != nil {
		v := strings.TrimSpace(*req.Title)
		if v == "" || utf8.RuneCountInString(v) > config.CareTaskMaxTitleRunes || pkgvalidator.HasControlChars(v) {
			return nil, fmt.Errorf("%w: title must be non-empty and not exceed %d characters", ErrValidationFailed, config.CareTaskMaxTitleRunes)
		}
		cleanTitle = &v
	}
	if req.Note != nil {
		v := strings.TrimSpace(*req.Note)
		if utf8.RuneCountInString(v) > config.CareTaskMaxNoteRunes {
			return nil, fmt.Errorf("%w: note must not exceed %d characters", ErrValidationFailed, config.CareTaskMaxNoteRunes)
		}
		cleanNote = &v
	}
	if req.DueAt != nil {
		parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(*req.DueAt))
		if err != nil {
			return nil, fmt.Errorf("%w: due_at must be a valid RFC3339 timestamp", ErrValidationFailed)
		}
		u := parsed.UTC()
		cleanDue = &u
	}
	if cleanTitle == nil && cleanNote == nil && cleanDue == nil {
		return nil, fmt.Errorf("%w: at least one of title, note, or due_at is required", ErrValidationFailed)
	}
	payloadHash := hashPayload(struct {
		Action string            `json:"action"`
		TaskID string            `json:"task_id"`
		Req    UpdateTaskRequest `json:"req"`
	}{CommandUpdateTask, tID, req})
	return s.repo.UpdateTaskTx(ctx, actorID, tID, req.ExpectedVersion, cleanTitle, cleanNote, cleanDue, key, payloadHash, s.nowFn())
}

func (s *serviceImpl) AcceptTask(ctx context.Context, actorID, taskID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	tID, key, err := validateVersioned(taskID, "taskId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	hash := hashPayload(struct {
		Action string `json:"action"`
		TaskID string `json:"task_id"`
		Ver    int    `json:"expected_version"`
	}{CommandAcceptTask, tID, req.ExpectedVersion})
	return s.repo.AcceptTaskTx(ctx, actorID, tID, req.ExpectedVersion, key, hash, s.nowFn())
}

func (s *serviceImpl) DeclineTask(ctx context.Context, actorID, taskID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	tID, key, err := validateVersioned(taskID, "taskId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	hash := hashPayload(struct {
		Action string `json:"action"`
		TaskID string `json:"task_id"`
		Ver    int    `json:"expected_version"`
	}{CommandDeclineTask, tID, req.ExpectedVersion})
	return s.repo.DeclineTaskTx(ctx, actorID, tID, req.ExpectedVersion, key, hash, s.nowFn())
}

func (s *serviceImpl) ReassignTask(ctx context.Context, actorID, taskID, idempotencyKey string, req ReassignTaskRequest) (*TaskActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	tID, key, err := validateVersioned(taskID, "taskId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	invitedID, err := validateUUID(req.InvitedAssigneeAccountID, "invited_assignee_account_id")
	if err != nil {
		return nil, err
	}
	if invitedID == actorID {
		return nil, fmt.Errorf("%w: invited_assignee_account_id must be a connected caregiver", ErrAssigneeNotEligible)
	}
	hash := hashPayload(struct {
		Action    string `json:"action"`
		TaskID    string `json:"task_id"`
		Ver       int    `json:"expected_version"`
		InvitedID string `json:"invited_assignee_account_id"`
	}{CommandReassignTask, tID, req.ExpectedVersion, invitedID})
	return s.repo.ReassignTaskTx(ctx, actorID, tID, invitedID, req.ExpectedVersion, key, hash, s.nowFn())
}

func (s *serviceImpl) CompleteTask(ctx context.Context, actorID, taskID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	tID, key, err := validateVersioned(taskID, "taskId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	hash := hashPayload(struct {
		Action string `json:"action"`
		TaskID string `json:"task_id"`
		Ver    int    `json:"expected_version"`
	}{CommandCompleteTask, tID, req.ExpectedVersion})
	return s.repo.CompleteTaskTx(ctx, actorID, tID, req.ExpectedVersion, key, hash, s.nowFn())
}

func (s *serviceImpl) CancelTask(ctx context.Context, actorID, taskID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	tID, key, err := validateVersioned(taskID, "taskId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	hash := hashPayload(struct {
		Action string `json:"action"`
		TaskID string `json:"task_id"`
		Ver    int    `json:"expected_version"`
	}{CommandCancelTask, tID, req.ExpectedVersion})
	return s.repo.CancelTaskTx(ctx, actorID, tID, req.ExpectedVersion, key, hash, s.nowFn())
}

func (s *serviceImpl) CreateHandoff(ctx context.Context, actorID, taskID, idempotencyKey string, req CreateHandoffRequest) (*TaskActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	tID, key, err := validateVersioned(taskID, "taskId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	toID, err := validateUUID(req.ToAccountID, "to_account_id")
	if err != nil {
		return nil, err
	}
	note := strings.TrimSpace(req.Note)
	if utf8.RuneCountInString(note) > config.CareTaskMaxNoteRunes {
		return nil, fmt.Errorf("%w: note must not exceed %d characters", ErrValidationFailed, config.CareTaskMaxNoteRunes)
	}
	hash := hashPayload(struct {
		Action string `json:"action"`
		TaskID string `json:"task_id"`
		Ver    int    `json:"expected_version"`
		To     string `json:"to_account_id"`
		Note   string `json:"note"`
	}{CommandRequestHandoff, tID, req.ExpectedVersion, toID, note})
	return s.repo.CreateHandoffTx(ctx, actorID, tID, toID, note, req.ExpectedVersion, key, hash, s.nowFn())
}

func (s *serviceImpl) AcceptHandoff(ctx context.Context, actorID, taskID, handoffID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	tID, key, err := validateVersioned(taskID, "taskId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	hID, err := validateUUID(handoffID, "handoffId")
	if err != nil {
		return nil, err
	}
	hash := hashPayload(struct {
		Action    string `json:"action"`
		TaskID    string `json:"task_id"`
		HandoffID string `json:"handoff_id"`
		Ver       int    `json:"expected_version"`
	}{CommandAcceptHandoff, tID, hID, req.ExpectedVersion})
	return s.repo.AcceptHandoffTx(ctx, actorID, tID, hID, req.ExpectedVersion, key, hash, s.nowFn())
}

func (s *serviceImpl) DeclineHandoff(ctx context.Context, actorID, taskID, handoffID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	tID, key, err := validateVersioned(taskID, "taskId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	hID, err := validateUUID(handoffID, "handoffId")
	if err != nil {
		return nil, err
	}
	hash := hashPayload(struct {
		Action    string `json:"action"`
		TaskID    string `json:"task_id"`
		HandoffID string `json:"handoff_id"`
		Ver       int    `json:"expected_version"`
	}{CommandDeclineHandoff, tID, hID, req.ExpectedVersion})
	return s.repo.DeclineHandoffTx(ctx, actorID, tID, hID, req.ExpectedVersion, key, hash, s.nowFn())
}

func (s *serviceImpl) CancelHandoff(ctx context.Context, actorID, taskID, handoffID, idempotencyKey string, req VersionedActionRequest) (*TaskActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	tID, key, err := validateVersioned(taskID, "taskId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	hID, err := validateUUID(handoffID, "handoffId")
	if err != nil {
		return nil, err
	}
	hash := hashPayload(struct {
		Action    string `json:"action"`
		TaskID    string `json:"task_id"`
		HandoffID string `json:"handoff_id"`
		Ver       int    `json:"expected_version"`
	}{CommandCancelHandoff, tID, hID, req.ExpectedVersion})
	return s.repo.CancelHandoffTx(ctx, actorID, tID, hID, req.ExpectedVersion, key, hash, s.nowFn())
}

func (s *serviceImpl) GetReminderPreferences(ctx context.Context, actorID string) (*ReminderPreferences, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	return s.repo.GetReminderPreferences(ctx, actorID)
}

func (s *serviceImpl) UpdateReminderPreferences(ctx context.Context, actorID string, req UpdateReminderPreferencesRequest) (*ReminderPreferences, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	qStart, err := validateHHMM(req.QuietHoursStart, "quiet_hours_start")
	if err != nil {
		return nil, err
	}
	qEnd, err := validateHHMM(req.QuietHoursEnd, "quiet_hours_end")
	if err != nil {
		return nil, err
	}
	return s.repo.UpsertReminderPreferences(ctx, ReminderPreferences{
		AccountID:       actorID,
		InviteEnabled:   req.InviteEnabled,
		DueEnabled:      req.DueEnabled,
		HandoffEnabled:  req.HandoffEnabled,
		QuietHoursStart: qStart,
		QuietHoursEnd:   qEnd,
		UpdatedAt:       s.nowFn(),
	})
}
