package caretask

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
)

const (
	pgUniqueViolation             = "23505"
	constraintPendingHandoffIndex = "uq_care_task_handoffs_pending"
)

// Repository defines persistence operations for Flow 11 (Care Tasks, Handoffs, Timeline, Reminder Prefs).
type Repository interface {
	ListTasks(ctx context.Context, actorID, profileID, statusFilter string, limit int, nowUTC time.Time) ([]TaskItem, error)
	GetBoard(ctx context.Context, profileID string, nowUTC time.Time) (*BoardResponse, error)
	GetTaskDetail(ctx context.Context, taskID string, nowUTC time.Time) (*CareTask, *Handoff, []TaskEvent, error)
	HasActiveGrant(ctx context.Context, profileID, accountID string) (bool, error)

	CreateTaskTx(ctx context.Context, task CareTask, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error)
	UpdateTaskTx(ctx context.Context, ownerID, taskID string, expectedVersion int, title, note *string, dueAt *time.Time, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error)
	AcceptTaskTx(ctx context.Context, actorID, taskID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error)
	DeclineTaskTx(ctx context.Context, actorID, taskID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error)
	ReassignTaskTx(ctx context.Context, ownerID, taskID, invitedID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error)
	CompleteTaskTx(ctx context.Context, actorID, taskID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error)
	CancelTaskTx(ctx context.Context, ownerID, taskID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error)

	CreateHandoffTx(ctx context.Context, actorID, taskID, toAccountID, note string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error)
	AcceptHandoffTx(ctx context.Context, actorID, taskID, handoffID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error)
	DeclineHandoffTx(ctx context.Context, actorID, taskID, handoffID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error)
	CancelHandoffTx(ctx context.Context, actorID, taskID, handoffID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error)

	GetReminderPreferences(ctx context.Context, accountID string) (*ReminderPreferences, error)
	UpsertReminderPreferences(ctx context.Context, prefs ReminderPreferences) (*ReminderPreferences, error)
}

type pgRepository struct {
	db *sql.DB
}

// NewRepository constructs a PostgreSQL-backed caretask Repository.
func NewRepository(db *sql.DB) Repository {
	return &pgRepository{db: db}
}

// OnGrantEndedTx atomically moves active/pending tasks owned by profileID for granteeID to
// NEEDS_REASSIGNMENT and invalidates any pending handoffs involving granteeID.
// Designed to be registered as a family.GrantEndedTxHook (zero coupling from family to caretask).
func OnGrantEndedTx(ctx context.Context, tx *sql.Tx, profileID, granteeID, actorID string, nowUTC time.Time) error {
	rows, err := tx.QueryContext(ctx, `
		UPDATE care_tasks
		SET status = $3,
			invited_assignee_account_id = NULL,
			current_assignee_account_id = NULL,
			version = version + 1,
			updated_at = $4
		WHERE profile_id = $1::uuid
			AND (
				(status = $5 AND current_assignee_account_id = $2::uuid)
				OR (status = $6 AND invited_assignee_account_id = $2::uuid)
			)
		RETURNING id, version
	`, profileID, granteeID, StatusNeedsReassignment, nowUTC, StatusAssigned, StatusPendingAcceptance)
	if err != nil {
		return fmt.Errorf("reassign tasks on grant end: %w", err)
	}
	if err := recordAccessLostEventsTx(ctx, tx, rows, actorID, granteeID, nowUTC); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE care_task_handoffs h
		SET status = $3, resolved_at = $4
		FROM care_tasks t
		WHERE h.task_id = t.id
			AND t.profile_id = $1::uuid
			AND h.status = $5
			AND (h.from_account_id = $2::uuid OR h.to_account_id = $2::uuid)
	`, profileID, granteeID, HandoffInvalidated, nowUTC, HandoffPending); err != nil {
		return fmt.Errorf("invalidate handoffs on grant end: %w", err)
	}
	return nil
}

// OnAccountLockedTx atomically moves all active/pending tasks involving accountID across ALL profiles
// to NEEDS_REASSIGNMENT, writes ASSIGNEE_ACCESS_LOST timeline events, and invalidates pending handoffs.
// Designed to be registered as a privacy.AccountLockedTxHook (SOLID DIP: privacy never touches care_tasks SQL).
func OnAccountLockedTx(ctx context.Context, tx *sql.Tx, accountID string, nowUTC time.Time) error {
	rows, err := tx.QueryContext(ctx, `
		UPDATE care_tasks
		SET status = $2,
			invited_assignee_account_id = NULL,
			current_assignee_account_id = NULL,
			version = version + 1,
			updated_at = $3
		WHERE (status = $4 AND current_assignee_account_id = $1::uuid)
			OR (status = $5 AND invited_assignee_account_id = $1::uuid)
		RETURNING id, version
	`, accountID, StatusNeedsReassignment, nowUTC, StatusAssigned, StatusPendingAcceptance)
	if err != nil {
		return fmt.Errorf("reassign tasks on account lock: %w", err)
	}
	if err := recordAccessLostEventsTx(ctx, tx, rows, accountID, accountID, nowUTC); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE care_task_handoffs
		SET status = $2, resolved_at = $3
		WHERE status = $4 AND (from_account_id = $1::uuid OR to_account_id = $1::uuid)
	`, accountID, HandoffInvalidated, nowUTC, HandoffPending); err != nil {
		return fmt.Errorf("invalidate handoffs on account lock: %w", err)
	}
	return nil
}

func recordAccessLostEventsTx(ctx context.Context, tx *sql.Tx, rows *sql.Rows, actorID, granteeID string, nowUTC time.Time) error {
	type updatedTask struct {
		id  string
		ver int
	}
	var updated []updatedTask
	for rows.Next() {
		var u updatedTask
		if err := rows.Scan(&u.id, &u.ver); err != nil {
			_ = rows.Close()
			return err
		}
		updated = append(updated, u)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	for _, u := range updated {
		if err := insertEventTx(ctx, tx, u.id, EventAssigneeAccessLost, &actorID, &granteeID, u.ver, nowUTC); err != nil {
			return err
		}
	}
	return nil
}

func isPendingHandoffConflict(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation && pgErr.ConstraintName == constraintPendingHandoffIndex
}

func checkOpTx(ctx context.Context, tx *sql.Tx, actorID, key, payloadHash string) ([]byte, bool, error) {
	if strings.TrimSpace(key) == "" {
		return nil, false, nil
	}
	var existingHash string
	var raw []byte
	err := tx.QueryRowContext(ctx, `
		SELECT payload_hash, response_payload
		FROM operations
		WHERE actor_account_id = $1::uuid AND id = $2
	`, actorID, key).Scan(&existingHash, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("lookup caretask operation: %w", err)
	}
	if existingHash != payloadHash {
		return nil, true, ErrOperationKeyReused
	}
	return raw, true, nil
}

func decodeCachedResp(raw []byte) (*TaskActionResponse, bool) {
	var cached TaskActionResponse
	if err := json.Unmarshal(raw, &cached); err != nil || cached.Task.TaskID == "" {
		return nil, false
	}
	return &cached, true
}

func saveOpTx(ctx context.Context, tx *sql.Tx, actorID, profileID, opID, cmdType, payloadHash string, resp *TaskActionResponse) error {
	if strings.TrimSpace(opID) == "" {
		return nil
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("marshal caretask operation: %w", err)
	}
	var profileArg any
	if strings.TrimSpace(profileID) != "" {
		profileArg = profileID
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO operations (id, actor_account_id, profile_id, resource_scope, command_type, payload_hash, status, response_payload)
		VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6, $7, $8)
		ON CONFLICT (actor_account_id, id) DO NOTHING
	`, opID, actorID, profileArg, OperationScopeCareTask, cmdType, payloadHash, OpStatusSucceeded, b); err != nil {
		return fmt.Errorf("save caretask operation: %w", err)
	}
	return nil
}

func insertEventTx(ctx context.Context, tx *sql.Tx, taskID, eventType string, actorID, targetID *string, taskVer int, nowUTC time.Time) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO care_task_events (id, task_id, event_type, actor_account_id, target_account_id, task_version, created_at)
		VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7)
	`, id.NewUUID(), taskID, eventType, nullUUID(actorID), nullUUID(targetID), taskVer, nowUTC)
	if err != nil {
		return fmt.Errorf("insert care_task_event: %w", err)
	}
	return nil
}

func nullUUID(p *string) any {
	if p == nil || strings.TrimSpace(*p) == "" {
		return nil
	}
	return *p
}

func hasActiveGrantTx(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, profileID, accountID string) (bool, error) {
	var exists bool
	err := q.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM access_grants
			WHERE profile_id = $1::uuid AND grantee_account_id = $2::uuid AND status = $3
		)
	`, profileID, accountID, authz.GrantStatusActive).Scan(&exists)
	return exists, err
}

func (r *pgRepository) HasActiveGrant(ctx context.Context, profileID, accountID string) (bool, error) {
	return hasActiveGrantTx(ctx, r.db, profileID, accountID)
}

func scanTask(row interface{ Scan(...any) error }) (CareTask, error) {
	var (
		t                CareTask
		invited, current sql.NullString
		resolvedAt       sql.NullTime
	)
	err := row.Scan(
		&t.ID, &t.ProfileID, &t.ProfileName, &t.ProfileOwnerID, &t.CreatorName, &t.Timezone,
		&invited, &t.InvitedAssigneeName,
		&current, &t.CurrentAssigneeName,
		&t.Title, &t.Note, &t.DueAt,
		&t.Status, &t.Version, &resolvedAt, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return t, err
	}
	if invited.Valid {
		v := invited.String
		t.InvitedAssigneeAccountID = &v
	}
	if current.Valid {
		v := current.String
		t.CurrentAssigneeAccountID = &v
	}
	if resolvedAt.Valid {
		v := resolvedAt.Time
		t.ResolvedAt = &v
	}
	return t, nil
}

const taskSelectCols = `
	t.id, t.profile_id, p.display_name, p.owner_account_id, COALESCE(uo.full_name, ''), p.timezone,
	t.invited_assignee_account_id::text, COALESCE(ui.full_name, ''),
	t.current_assignee_account_id::text, COALESCE(ua.full_name, ''),
	t.title, t.note, t.due_at,
	t.status, t.version, t.resolved_at, t.created_at, t.updated_at
`

const taskFromJoins = `
	FROM care_tasks t
	JOIN profiles p ON p.id = t.profile_id
	LEFT JOIN users uo ON uo.id = p.owner_account_id
	LEFT JOIN users ui ON ui.id = t.invited_assignee_account_id
	LEFT JOIN users ua ON ua.id = t.current_assignee_account_id
`

func lockTaskTx(ctx context.Context, tx *sql.Tx, taskID string) (*CareTask, error) {
	t, err := scanTask(tx.QueryRowContext(ctx, `SELECT `+taskSelectCols+taskFromJoins+` WHERE t.id = $1::uuid FOR UPDATE OF t`, taskID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock care task: %w", err)
	}
	return &t, nil
}

func invalidatePendingHandoffsTx(ctx context.Context, tx *sql.Tx, taskID string, taskVer int, actorID string, nowUTC time.Time) error {
	res, err := tx.ExecContext(ctx, `
		UPDATE care_task_handoffs
		SET status = $2, resolved_at = $3
		WHERE task_id = $1::uuid AND status = $4
	`, taskID, HandoffInvalidated, nowUTC, HandoffPending)
	if err != nil {
		return fmt.Errorf("invalidate pending handoff: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		var actorPtr *string
		if actorID != "" {
			actorPtr = &actorID
		}
		return insertEventTx(ctx, tx, taskID, EventHandoffInvalidated, actorPtr, nil, taskVer, nowUTC)
	}
	return nil
}

func (r *pgRepository) ListTasks(ctx context.Context, actorID, profileID, statusFilter string, limit int, nowUTC time.Time) ([]TaskItem, error) {
	if limit <= 0 || limit > config.CareTaskMaxLimit {
		limit = config.CareTaskDefaultLimit
	}
	q := `SELECT ` + taskSelectCols + taskFromJoins + `
		WHERE (
			p.owner_account_id = $1::uuid
			OR t.current_assignee_account_id = $1::uuid
			OR t.invited_assignee_account_id = $1::uuid
			OR EXISTS (
				SELECT 1 FROM care_task_handoffs h
				WHERE h.task_id = t.id AND h.to_account_id = $1::uuid AND h.status = $2
			)
		)
	`
	args := []any{actorID, HandoffPending}
	idx := 3
	if profileID != "" {
		q += fmt.Sprintf(` AND t.profile_id = $%d::uuid`, idx)
		args = append(args, profileID)
		idx++
	}
	if statusFilter != "" {
		q += fmt.Sprintf(` AND t.status = $%d`, idx)
		args = append(args, statusFilter)
		idx++
	}
	q += fmt.Sprintf(` ORDER BY t.due_at ASC, t.created_at DESC LIMIT $%d`, idx)
	args = append(args, limit)

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list care tasks: %w", err)
	}
	defer rows.Close()

	items := make([]TaskItem, 0)
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("scan care task: %w", err)
		}
		items = append(items, toTaskItem(t, nowUTC))
	}
	return items, rows.Err()
}

func (r *pgRepository) GetBoard(ctx context.Context, profileID string, nowUTC time.Time) (*BoardResponse, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+taskSelectCols+taskFromJoins+` WHERE t.profile_id = $1::uuid ORDER BY t.due_at ASC, t.created_at DESC LIMIT $2`, profileID, config.CareTaskMaxLimit)
	if err != nil {
		return nil, fmt.Errorf("get care board: %w", err)
	}
	defer rows.Close()

	out := &BoardResponse{ProfileID: profileID, Items: make([]TaskItem, 0)}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		item := toTaskItem(t, nowUTC)
		switch item.Status {
		case StatusPendingAcceptance:
			out.Counts.PendingAcceptance++
		case StatusAssigned:
			out.Counts.Assigned++
		case StatusNeedsReassignment:
			out.Counts.NeedsReassignment++
		case StatusCompleted:
			out.Counts.Completed++
		case StatusCanceled:
			out.Counts.Canceled++
		}
		if item.IsOverdue {
			out.Counts.Overdue++
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

func (r *pgRepository) GetTaskDetail(ctx context.Context, taskID string, nowUTC time.Time) (*CareTask, *Handoff, []TaskEvent, error) {
	t, err := scanTask(r.db.QueryRowContext(ctx, `SELECT `+taskSelectCols+taskFromJoins+` WHERE t.id = $1::uuid`, taskID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, nil, fmt.Errorf("get care task: %w", err)
	}

	var pendingHandoff *Handoff
	var (
		h            Handoff
		fromID, toID sql.NullString
		resolvedAt   sql.NullTime
	)
	err = r.db.QueryRowContext(ctx, `
		SELECT h.id, h.task_id, h.task_version_at_request,
			h.from_account_id::text, COALESCE(uf.full_name, ''),
			h.to_account_id::text, COALESCE(ut.full_name, ''),
			h.note, h.status, h.created_at, h.resolved_at
		FROM care_task_handoffs h
		LEFT JOIN users uf ON uf.id = h.from_account_id
		LEFT JOIN users ut ON ut.id = h.to_account_id
		WHERE h.task_id = $1::uuid AND h.status = $2
	`, taskID, HandoffPending).Scan(
		&h.ID, &h.TaskID, &h.TaskVersionAtRequest,
		&fromID, &h.FromName, &toID, &h.ToName,
		&h.Note, &h.Status, &h.CreatedAt, &resolvedAt,
	)
	if err == nil {
		if fromID.Valid {
			v := fromID.String
			h.FromAccountID = &v
		}
		if toID.Valid {
			v := toID.String
			h.ToAccountID = &v
		}
		if resolvedAt.Valid {
			v := resolvedAt.Time
			h.ResolvedAt = &v
		}
		pendingHandoff = &h
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil, fmt.Errorf("get pending handoff: %w", err)
	}

	evRows, err := r.db.QueryContext(ctx, `
		SELECT id, task_id, event_type, actor_account_id::text, target_account_id::text, task_version, created_at
		FROM care_task_events
		WHERE task_id = $1::uuid
		ORDER BY created_at DESC, id DESC
	`, taskID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("list care task events: %w", err)
	}
	defer evRows.Close()

	events := make([]TaskEvent, 0)
	for evRows.Next() {
		var ev TaskEvent
		var actorID, targetID sql.NullString
		if err := evRows.Scan(&ev.ID, &ev.TaskID, &ev.EventType, &actorID, &targetID, &ev.TaskVersion, &ev.CreatedAt); err != nil {
			return nil, nil, nil, err
		}
		if actorID.Valid {
			v := actorID.String
			ev.ActorAccountID = &v
		}
		if targetID.Valid {
			v := targetID.String
			ev.TargetAccountID = &v
		}
		events = append(events, ev)
	}
	return &t, pendingHandoff, events, evRows.Err()
}

func (r *pgRepository) CreateTaskTx(ctx context.Context, task CareTask, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if raw, hit, err := checkOpTx(ctx, tx, task.ProfileOwnerID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}

	ok, err := hasActiveGrantTx(ctx, tx, task.ProfileID, *task.InvitedAssigneeAccountID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrAssigneeNotEligible
	}

	task.Status = StatusPendingAcceptance
	task.Version = 1
	task.CreatedAt = nowUTC
	task.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO care_tasks (
			id, profile_id, invited_assignee_account_id, current_assignee_account_id,
			title, note, due_at, status, version, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, NULL, $4, $5, $6, $7, 1, $8, $8)
	`, task.ID, task.ProfileID, *task.InvitedAssigneeAccountID, task.Title, task.Note, task.DueAt, task.Status, nowUTC); err != nil {
		return nil, fmt.Errorf("insert care_task: %w", err)
	}

	ownerID := task.ProfileOwnerID
	if err := insertEventTx(ctx, tx, task.ID, EventTaskCreated, &ownerID, task.InvitedAssigneeAccountID, 1, nowUTC); err != nil {
		return nil, err
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(task, nowUTC)}
	if err := saveOpTx(ctx, tx, ownerID, task.ProfileID, opID, CommandCreateTask, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) UpdateTaskTx(ctx context.Context, ownerID, taskID string, expectedVersion int, title, note *string, dueAt *time.Time, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	t, err := lockTaskTx(ctx, tx, taskID)
	if err != nil {
		return nil, err
	}
	if t.ProfileOwnerID != ownerID {
		return nil, ErrAccessDenied
	}
	if raw, hit, err := checkOpTx(ctx, tx, ownerID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.Status == StatusCompleted || t.Status == StatusCanceled {
		return nil, fmt.Errorf("%w: task is already %s", ErrResourceStateConflict, t.Status)
	}
	if t.Version != expectedVersion {
		return nil, ErrVersionConflict
	}

	materialChange := false
	if title != nil && *title != t.Title {
		t.Title = *title
		materialChange = true
	}
	if dueAt != nil && !dueAt.Equal(t.DueAt) {
		t.DueAt = dueAt.UTC()
		materialChange = true
	}
	if note != nil {
		t.Note = *note
	}

	// Per HM-FLOW-11: changing core commitment (title or due_at) requires the assignee to re-confirm.
	if materialChange && t.Status == StatusAssigned && t.CurrentAssigneeAccountID != nil {
		t.InvitedAssigneeAccountID = t.CurrentAssigneeAccountID
		t.CurrentAssigneeAccountID = nil
		t.Status = StatusPendingAcceptance
	}
	t.Version++
	t.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE care_tasks
		SET title = $2, note = $3, due_at = $4, status = $5,
			invited_assignee_account_id = $6, current_assignee_account_id = $7,
			version = $8, updated_at = $9
		WHERE id = $1::uuid
	`, t.ID, t.Title, t.Note, t.DueAt, t.Status, nullUUID(t.InvitedAssigneeAccountID), nullUUID(t.CurrentAssigneeAccountID), t.Version, nowUTC); err != nil {
		return nil, fmt.Errorf("update care_task: %w", err)
	}
	if materialChange {
		if err := invalidatePendingHandoffsTx(ctx, tx, t.ID, t.Version, ownerID, nowUTC); err != nil {
			return nil, err
		}
	}
	if err := insertEventTx(ctx, tx, t.ID, EventTaskUpdated, &ownerID, nil, t.Version, nowUTC); err != nil {
		return nil, err
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, nowUTC)}
	if err := saveOpTx(ctx, tx, ownerID, t.ProfileID, opID, CommandUpdateTask, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) AcceptTaskTx(ctx context.Context, actorID, taskID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	t, err := lockTaskTx(ctx, tx, taskID)
	if err != nil {
		return nil, err
	}
	if raw, hit, err := checkOpTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.InvitedAssigneeAccountID == nil || *t.InvitedAssigneeAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if t.Status != StatusPendingAcceptance {
		return nil, fmt.Errorf("%w: task is %s", ErrResourceStateConflict, t.Status)
	}
	if t.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	ok, err := hasActiveGrantTx(ctx, tx, t.ProfileID, actorID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrAccessDenied
	}

	t.Status = StatusAssigned
	t.CurrentAssigneeAccountID = &actorID
	t.InvitedAssigneeAccountID = nil
	t.Version++
	t.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE care_tasks
		SET status = $2, current_assignee_account_id = $3::uuid, invited_assignee_account_id = NULL,
			version = $4, updated_at = $5
		WHERE id = $1::uuid
	`, t.ID, t.Status, actorID, t.Version, nowUTC); err != nil {
		return nil, fmt.Errorf("accept care_task: %w", err)
	}
	if err := insertEventTx(ctx, tx, t.ID, EventTaskAccepted, &actorID, &actorID, t.Version, nowUTC); err != nil {
		return nil, err
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, nowUTC)}
	if err := saveOpTx(ctx, tx, actorID, t.ProfileID, opID, CommandAcceptTask, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) DeclineTaskTx(ctx context.Context, actorID, taskID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	t, err := lockTaskTx(ctx, tx, taskID)
	if err != nil {
		return nil, err
	}
	if raw, hit, err := checkOpTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.InvitedAssigneeAccountID == nil || *t.InvitedAssigneeAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if t.Status != StatusPendingAcceptance {
		return nil, fmt.Errorf("%w: task is %s", ErrResourceStateConflict, t.Status)
	}
	if t.Version != expectedVersion {
		return nil, ErrVersionConflict
	}

	t.Status = StatusNeedsReassignment
	t.InvitedAssigneeAccountID = nil
	t.CurrentAssigneeAccountID = nil
	t.Version++
	t.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE care_tasks
		SET status = $2, invited_assignee_account_id = NULL, current_assignee_account_id = NULL,
			version = $3, updated_at = $4
		WHERE id = $1::uuid
	`, t.ID, t.Status, t.Version, nowUTC); err != nil {
		return nil, fmt.Errorf("decline care_task: %w", err)
	}
	if err := insertEventTx(ctx, tx, t.ID, EventTaskDeclined, &actorID, nil, t.Version, nowUTC); err != nil {
		return nil, err
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, nowUTC)}
	if err := saveOpTx(ctx, tx, actorID, t.ProfileID, opID, CommandDeclineTask, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) ReassignTaskTx(ctx context.Context, ownerID, taskID, invitedID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	t, err := lockTaskTx(ctx, tx, taskID)
	if err != nil {
		return nil, err
	}
	if t.ProfileOwnerID != ownerID {
		return nil, ErrAccessDenied
	}
	if raw, hit, err := checkOpTx(ctx, tx, ownerID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.Status != StatusNeedsReassignment && t.Status != StatusPendingAcceptance {
		return nil, fmt.Errorf("%w: task is %s and cannot be reassigned directly", ErrResourceStateConflict, t.Status)
	}
	if t.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	ok, err := hasActiveGrantTx(ctx, tx, t.ProfileID, invitedID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrAssigneeNotEligible
	}

	t.Status = StatusPendingAcceptance
	t.InvitedAssigneeAccountID = &invitedID
	t.CurrentAssigneeAccountID = nil
	t.Version++
	t.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE care_tasks
		SET status = $2, invited_assignee_account_id = $3::uuid, current_assignee_account_id = NULL,
			version = $4, updated_at = $5
		WHERE id = $1::uuid
	`, t.ID, t.Status, invitedID, t.Version, nowUTC); err != nil {
		return nil, fmt.Errorf("reassign care_task: %w", err)
	}
	if err := insertEventTx(ctx, tx, t.ID, EventTaskReassigned, &ownerID, &invitedID, t.Version, nowUTC); err != nil {
		return nil, err
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, nowUTC)}
	if err := saveOpTx(ctx, tx, ownerID, t.ProfileID, opID, CommandReassignTask, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) CompleteTaskTx(ctx context.Context, actorID, taskID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	t, err := lockTaskTx(ctx, tx, taskID)
	if err != nil {
		return nil, err
	}
	if raw, hit, err := checkOpTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.CurrentAssigneeAccountID == nil || *t.CurrentAssigneeAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if t.Status != StatusAssigned {
		return nil, fmt.Errorf("%w: task is %s", ErrResourceStateConflict, t.Status)
	}
	if t.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	ok, err := hasActiveGrantTx(ctx, tx, t.ProfileID, actorID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrAccessDenied
	}

	t.Status = StatusCompleted
	t.ResolvedAt = &nowUTC
	t.Version++
	t.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE care_tasks
		SET status = $2, resolved_at = $3, version = $4, updated_at = $3
		WHERE id = $1::uuid
	`, t.ID, t.Status, nowUTC, t.Version); err != nil {
		return nil, fmt.Errorf("complete care_task: %w", err)
	}
	if err := invalidatePendingHandoffsTx(ctx, tx, t.ID, t.Version, actorID, nowUTC); err != nil {
		return nil, err
	}
	if err := insertEventTx(ctx, tx, t.ID, EventTaskCompleted, &actorID, nil, t.Version, nowUTC); err != nil {
		return nil, err
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, nowUTC)}
	if err := saveOpTx(ctx, tx, actorID, t.ProfileID, opID, CommandCompleteTask, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) CancelTaskTx(ctx context.Context, ownerID, taskID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	t, err := lockTaskTx(ctx, tx, taskID)
	if err != nil {
		return nil, err
	}
	if t.ProfileOwnerID != ownerID {
		return nil, ErrAccessDenied
	}
	if raw, hit, err := checkOpTx(ctx, tx, ownerID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.Status == StatusCompleted || t.Status == StatusCanceled {
		return nil, fmt.Errorf("%w: task is already %s", ErrResourceStateConflict, t.Status)
	}
	if t.Version != expectedVersion {
		return nil, ErrVersionConflict
	}

	t.Status = StatusCanceled
	t.ResolvedAt = &nowUTC
	t.Version++
	t.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE care_tasks
		SET status = $2, resolved_at = $3, version = $4, updated_at = $3
		WHERE id = $1::uuid
	`, t.ID, t.Status, nowUTC, t.Version); err != nil {
		return nil, fmt.Errorf("cancel care_task: %w", err)
	}
	if err := invalidatePendingHandoffsTx(ctx, tx, t.ID, t.Version, ownerID, nowUTC); err != nil {
		return nil, err
	}
	if err := insertEventTx(ctx, tx, t.ID, EventTaskCanceled, &ownerID, nil, t.Version, nowUTC); err != nil {
		return nil, err
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, nowUTC)}
	if err := saveOpTx(ctx, tx, ownerID, t.ProfileID, opID, CommandCancelTask, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) CreateHandoffTx(ctx context.Context, actorID, taskID, toAccountID, note string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	t, err := lockTaskTx(ctx, tx, taskID)
	if err != nil {
		return nil, err
	}
	if raw, hit, err := checkOpTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.CurrentAssigneeAccountID == nil || *t.CurrentAssigneeAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if t.Status != StatusAssigned {
		return nil, fmt.Errorf("%w: task is %s", ErrResourceStateConflict, t.Status)
	}
	if t.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	if toAccountID == actorID {
		return nil, fmt.Errorf("%w: cannot hand off task to yourself", ErrAssigneeNotEligible)
	}
	okFrom, err := hasActiveGrantTx(ctx, tx, t.ProfileID, actorID)
	if err != nil {
		return nil, err
	}
	if !okFrom {
		return nil, ErrAccessDenied
	}
	okTo, err := hasActiveGrantTx(ctx, tx, t.ProfileID, toAccountID)
	if err != nil {
		return nil, err
	}
	if !okTo {
		return nil, ErrAssigneeNotEligible
	}

	h := Handoff{
		ID:                   id.NewUUID(),
		TaskID:               t.ID,
		TaskVersionAtRequest: t.Version,
		FromAccountID:        &actorID,
		ToAccountID:          &toAccountID,
		Note:                 note,
		Status:               HandoffPending,
		CreatedAt:            nowUTC,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO care_task_handoffs (id, task_id, task_version_at_request, from_account_id, to_account_id, note, status, created_at)
		VALUES ($1::uuid, $2::uuid, $3, $4::uuid, $5::uuid, $6, $7, $8)
	`, h.ID, h.TaskID, h.TaskVersionAtRequest, actorID, toAccountID, h.Note, h.Status, nowUTC); err != nil {
		if isPendingHandoffConflict(err) {
			return nil, ErrHandoffAlreadyPending
		}
		return nil, fmt.Errorf("insert care_task_handoff: %w", err)
	}
	if err := insertEventTx(ctx, tx, t.ID, EventHandoffRequested, &actorID, &toAccountID, t.Version, nowUTC); err != nil {
		return nil, err
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, nowUTC), Handoff: &h}
	if err := saveOpTx(ctx, tx, actorID, t.ProfileID, opID, CommandRequestHandoff, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func lockHandoffTx(ctx context.Context, tx *sql.Tx, taskID, handoffID string) (*Handoff, error) {
	var (
		h            Handoff
		fromID, toID sql.NullString
		resolvedAt   sql.NullTime
	)
	err := tx.QueryRowContext(ctx, `
		SELECT id, task_id, task_version_at_request, from_account_id::text, to_account_id::text, note, status, created_at, resolved_at
		FROM care_task_handoffs
		WHERE id = $1::uuid AND task_id = $2::uuid
		FOR UPDATE
	`, handoffID, taskID).Scan(&h.ID, &h.TaskID, &h.TaskVersionAtRequest, &fromID, &toID, &h.Note, &h.Status, &h.CreatedAt, &resolvedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock handoff: %w", err)
	}
	if fromID.Valid {
		v := fromID.String
		h.FromAccountID = &v
	}
	if toID.Valid {
		v := toID.String
		h.ToAccountID = &v
	}
	if resolvedAt.Valid {
		v := resolvedAt.Time
		h.ResolvedAt = &v
	}
	return &h, nil
}

func (r *pgRepository) AcceptHandoffTx(ctx context.Context, actorID, taskID, handoffID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	t, err := lockTaskTx(ctx, tx, taskID)
	if err != nil {
		return nil, err
	}
	h, err := lockHandoffTx(ctx, tx, taskID, handoffID)
	if err != nil {
		return nil, err
	}
	if raw, hit, err := checkOpTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if h.ToAccountID == nil || *h.ToAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if h.Status != HandoffPending {
		return nil, fmt.Errorf("%w: handoff is %s", ErrResourceStateConflict, h.Status)
	}
	if t.Status != StatusAssigned || t.CurrentAssigneeAccountID == nil || h.FromAccountID == nil || *t.CurrentAssigneeAccountID != *h.FromAccountID {
		return nil, fmt.Errorf("%w: task state changed since handoff request", ErrResourceStateConflict)
	}
	if t.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	okTo, err := hasActiveGrantTx(ctx, tx, t.ProfileID, actorID)
	if err != nil {
		return nil, err
	}
	if !okTo {
		return nil, ErrAccessDenied
	}

	h.Status = HandoffAccepted
	h.ResolvedAt = &nowUTC
	if _, err := tx.ExecContext(ctx, `UPDATE care_task_handoffs SET status = $2, resolved_at = $3 WHERE id = $1::uuid`, h.ID, h.Status, nowUTC); err != nil {
		return nil, err
	}
	t.CurrentAssigneeAccountID = &actorID
	t.Version++
	t.UpdatedAt = nowUTC
	if _, err := tx.ExecContext(ctx, `UPDATE care_tasks SET current_assignee_account_id = $2::uuid, version = $3, updated_at = $4 WHERE id = $1::uuid`, t.ID, actorID, t.Version, nowUTC); err != nil {
		return nil, err
	}
	if err := insertEventTx(ctx, tx, t.ID, EventHandoffAccepted, &actorID, &actorID, t.Version, nowUTC); err != nil {
		return nil, err
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, nowUTC), Handoff: h}
	if err := saveOpTx(ctx, tx, actorID, t.ProfileID, opID, CommandAcceptHandoff, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) resolveHandoffTx(ctx context.Context, actorID, taskID, handoffID, targetStatus, eventType, cmdType string, expectSender bool, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	t, err := lockTaskTx(ctx, tx, taskID)
	if err != nil {
		return nil, err
	}
	h, err := lockHandoffTx(ctx, tx, taskID, handoffID)
	if err != nil {
		return nil, err
	}
	if raw, hit, err := checkOpTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if expectSender {
		if h.FromAccountID == nil || *h.FromAccountID != actorID {
			return nil, ErrAccessDenied
		}
	} else {
		if h.ToAccountID == nil || *h.ToAccountID != actorID {
			return nil, ErrAccessDenied
		}
	}
	if h.Status != HandoffPending {
		return nil, fmt.Errorf("%w: handoff is %s", ErrResourceStateConflict, h.Status)
	}
	if t.Version != expectedVersion {
		return nil, ErrVersionConflict
	}

	h.Status = targetStatus
	h.ResolvedAt = &nowUTC
	if _, err := tx.ExecContext(ctx, `UPDATE care_task_handoffs SET status = $2, resolved_at = $3 WHERE id = $1::uuid`, h.ID, targetStatus, nowUTC); err != nil {
		return nil, err
	}
	if err := insertEventTx(ctx, tx, t.ID, eventType, &actorID, nil, t.Version, nowUTC); err != nil {
		return nil, err
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, nowUTC), Handoff: h}
	if err := saveOpTx(ctx, tx, actorID, t.ProfileID, opID, cmdType, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) DeclineHandoffTx(ctx context.Context, actorID, taskID, handoffID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error) {
	return r.resolveHandoffTx(ctx, actorID, taskID, handoffID, HandoffDeclined, EventHandoffDeclined, CommandDeclineHandoff, false, expectedVersion, idempotencyKey, payloadHash, nowUTC)
}

func (r *pgRepository) CancelHandoffTx(ctx context.Context, actorID, taskID, handoffID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*TaskActionResponse, error) {
	return r.resolveHandoffTx(ctx, actorID, taskID, handoffID, HandoffCanceled, EventHandoffCanceled, CommandCancelHandoff, true, expectedVersion, idempotencyKey, payloadHash, nowUTC)
}

func (r *pgRepository) GetReminderPreferences(ctx context.Context, accountID string) (*ReminderPreferences, error) {
	var (
		p            ReminderPreferences
		qStart, qEnd sql.NullString
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT account_id, invite_enabled, due_enabled, handoff_enabled, quiet_hours_start, quiet_hours_end, version, updated_at
		FROM care_task_reminder_preferences
		WHERE account_id = $1::uuid
	`, accountID).Scan(&p.AccountID, &p.InviteEnabled, &p.DueEnabled, &p.HandoffEnabled, &qStart, &qEnd, &p.Version, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return &ReminderPreferences{
			AccountID:      accountID,
			InviteEnabled:  true,
			DueEnabled:     true,
			HandoffEnabled: true,
			Version:        0,
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get care task reminder prefs: %w", err)
	}
	if qStart.Valid {
		v := qStart.String
		p.QuietHoursStart = &v
	}
	if qEnd.Valid {
		v := qEnd.String
		p.QuietHoursEnd = &v
	}
	return &p, nil
}

func (r *pgRepository) UpsertReminderPreferences(ctx context.Context, prefs ReminderPreferences) (*ReminderPreferences, error) {
	var (
		out          ReminderPreferences
		qStart, qEnd sql.NullString
	)
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO care_task_reminder_preferences (account_id, invite_enabled, due_enabled, handoff_enabled, quiet_hours_start, quiet_hours_end, version, updated_at)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, 1, $7)
		ON CONFLICT (account_id) DO UPDATE SET
			invite_enabled = EXCLUDED.invite_enabled,
			due_enabled = EXCLUDED.due_enabled,
			handoff_enabled = EXCLUDED.handoff_enabled,
			quiet_hours_start = EXCLUDED.quiet_hours_start,
			quiet_hours_end = EXCLUDED.quiet_hours_end,
			version = care_task_reminder_preferences.version + 1,
			updated_at = EXCLUDED.updated_at
		RETURNING account_id, invite_enabled, due_enabled, handoff_enabled, quiet_hours_start, quiet_hours_end, version, updated_at
	`, prefs.AccountID, prefs.InviteEnabled, prefs.DueEnabled, prefs.HandoffEnabled, prefs.QuietHoursStart, prefs.QuietHoursEnd, prefs.UpdatedAt).Scan(
		&out.AccountID, &out.InviteEnabled, &out.DueEnabled, &out.HandoffEnabled, &qStart, &qEnd, &out.Version, &out.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("upsert care task reminder prefs: %w", err)
	}
	if qStart.Valid {
		v := qStart.String
		out.QuietHoursStart = &v
	}
	if qEnd.Valid {
		v := qEnd.String
		out.QuietHoursEnd = &v
	}
	return &out, nil
}
