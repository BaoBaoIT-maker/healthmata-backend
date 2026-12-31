package support

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"healthmata/internal/config"
	"healthmata/pkg/id"
)

// Repository defines persistence operations for Flow 17 (strict 3NF: 2 tables).
type Repository interface {
	CreateCaseTx(ctx context.Context, c SupportCase, idempotencyKey, payloadHash string, nowUTC time.Time) (*CaseDetailResponse, error)
	GetCaseDetail(ctx context.Context, caseID string, includeInternal bool) (*CaseDetailResponse, error)
	ListCasesByReporter(ctx context.Context, reporterID, query string, limit int) ([]SupportCase, error)
	ListCasesForOps(ctx context.Context, team, status, query string, limit int) ([]SupportCase, error)
	AddSupplementTx(ctx context.Context, caseID, actorID, content string, nowUTC time.Time) (*CaseDetailResponse, error)
	RouteCaseTx(ctx context.Context, caseID, staffID, team, note string, expectedVersion int, nowUTC time.Time) (*CaseDetailResponse, error)
	DecideCaseTx(ctx context.Context, caseID, staffID, decisionText, action string, expectedVersion int, nowUTC time.Time) (*CaseDetailResponse, error)
	AppealCaseTx(ctx context.Context, caseID, actorID, reason string, expectedDecisionVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*CaseDetailResponse, error)
}

type pgRepository struct {
	db *sql.DB
}

// NewRepository constructs a PostgreSQL-backed support Repository.
func NewRepository(db *sql.DB) Repository {
	return &pgRepository{db: db}
}

const caseCols = `
	id, case_code, reporter_account_id::text, reporter_role, category,
	reference_code, booking_id::text, description, attachment_name,
	assigned_team, assigned_staff_id::text, status, decision_text,
	decision_action, decided_by_account_id::text, decided_at,
	version, created_at, updated_at
`

const eventCols = `
	id, case_id, actor_account_id::text, event_type, visibility, decision_version, content, created_at
`

func scanCase(row interface{ Scan(...any) error }) (SupportCase, error) {
	var (
		c                            SupportCase
		reporter, bid, staff, decBy  sql.NullString
		decAt                        sql.NullTime
	)
	if err := row.Scan(
		&c.ID, &c.CaseCode, &reporter, &c.ReporterRole, &c.Category,
		&c.ReferenceCode, &bid, &c.Description, &c.AttachmentName,
		&c.AssignedTeam, &staff, &c.Status, &c.DecisionText,
		&c.DecisionAction, &decBy, &decAt,
		&c.Version, &c.CreatedAt, &c.UpdatedAt,
	); err != nil {
		return c, err
	}
	if reporter.Valid {
		v := reporter.String
		c.ReporterAccountID = &v
	}
	if bid.Valid {
		v := bid.String
		c.BookingID = &v
	}
	if staff.Valid {
		v := staff.String
		c.AssignedStaffID = &v
	}
	if decBy.Valid {
		v := decBy.String
		c.DecidedByAccountID = &v
	}
	if decAt.Valid {
		v := decAt.Time
		c.DecidedAt = &v
	}
	return c, nil
}

func scanCaseRows(rows *sql.Rows) ([]SupportCase, error) {
	out := make([]SupportCase, 0)
	for rows.Next() {
		c, err := scanCase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanEvent(row interface{ Scan(...any) error }) (SupportCaseEvent, error) {
	var (
		e     SupportCaseEvent
		actor sql.NullString
		dVer  sql.NullInt32
	)
	if err := row.Scan(&e.ID, &e.CaseID, &actor, &e.EventType, &e.Visibility, &dVer, &e.Content, &e.CreatedAt); err != nil {
		return e, err
	}
	if actor.Valid {
		v := actor.String
		e.ActorAccountID = &v
	}
	if dVer.Valid {
		v := int(dVer.Int32)
		e.DecisionVersion = &v
	}
	return e, nil
}

func loadEvents(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, caseID string, includeInternal bool) ([]SupportCaseEvent, error) {
	query := `SELECT ` + eventCols + ` FROM support_case_events WHERE case_id = $1::uuid AND visibility = $2 ORDER BY created_at ASC, id ASC`
	args := []any{caseID, VisibilityPublic}
	if includeInternal {
		query = `SELECT ` + eventCols + ` FROM support_case_events WHERE case_id = $1::uuid ORDER BY created_at ASC, id ASC`
		args = []any{caseID}
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load support case events: %w", err)
	}
	defer rows.Close()

	out := make([]SupportCaseEvent, 0)
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func checkOpTx(ctx context.Context, tx *sql.Tx, actorID, key, payloadHash string) ([]byte, bool, error) {
	if strings.TrimSpace(key) == "" {
		return nil, false, nil
	}
	var existingHash string
	var raw []byte
	err := tx.QueryRowContext(ctx, `
		SELECT payload_hash, response_payload FROM operations
		WHERE actor_account_id = $1::uuid AND id = $2
	`, actorID, key).Scan(&existingHash, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("lookup support operation: %w", err)
	}
	if existingHash != payloadHash {
		return nil, true, ErrOperationKeyReused
	}
	return raw, true, nil
}

func saveOpTx(ctx context.Context, tx *sql.Tx, actorID, opID, cmdType, payloadHash string, resp any) error {
	if strings.TrimSpace(opID) == "" {
		return nil
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO operations (id, actor_account_id, resource_scope, command_type, payload_hash, status, response_payload)
		VALUES ($1, $2::uuid, $3, $4, $5, $6, $7)
		ON CONFLICT (actor_account_id, id) DO NOTHING
	`, opID, actorID, OperationScopeSupport, cmdType, payloadHash, OpStatusSucceeded, b)
	return err
}

func nullStrPtr(p *string) any {
	if p == nil || strings.TrimSpace(*p) == "" {
		return nil
	}
	return *p
}

func (r *pgRepository) CreateCaseTx(ctx context.Context, c SupportCase, idempotencyKey, payloadHash string, nowUTC time.Time) (*CaseDetailResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	actorID := *c.ReporterAccountID
	if raw, hit, err := checkOpTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		var cached CaseDetailResponse
		if err := json.Unmarshal(raw, &cached); err == nil && cached.Case.ID != "" {
			return &cached, nil
		}
	}

	c.Status = StatusReceived
	c.DecisionAction = ActionNone
	c.Version = 1
	c.CreatedAt = nowUTC
	c.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO support_cases (
			id, case_code, reporter_account_id, reporter_role, category,
			reference_code, booking_id, description, attachment_name,
			status, decision_action, version, created_at, updated_at
		) VALUES ($1::uuid, $2, $3::uuid, $4, $5, $6, $7::uuid, $8, $9, $10, $11, 1, $12, $12)
	`, c.ID, c.CaseCode, actorID, c.ReporterRole, c.Category,
		c.ReferenceCode, nullStrPtr(c.BookingID), c.Description, c.AttachmentName,
		c.Status, c.DecisionAction, nowUTC); err != nil {
		return nil, fmt.Errorf("insert support case: %w", err)
	}

	ev := SupportCaseEvent{
		ID:             id.NewUUID(),
		CaseID:         c.ID,
		ActorAccountID: &actorID,
		EventType:      EventSubmitted,
		Visibility:     VisibilityPublic,
		Content:        c.Description,
		CreatedAt:      nowUTC,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO support_case_events (id, case_id, actor_account_id, event_type, visibility, content, created_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7)
	`, ev.ID, ev.CaseID, actorID, ev.EventType, ev.Visibility, ev.Content, nowUTC); err != nil {
		return nil, fmt.Errorf("insert submitted event: %w", err)
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &CaseDetailResponse{OperationID: opID, Case: c, Events: []SupportCaseEvent{ev}}
	if err := saveOpTx(ctx, tx, actorID, opID, CommandSubmitCase, payloadHash, resp); err != nil {
		return nil, err
	}
	return resp, tx.Commit()
}

func (r *pgRepository) GetCaseDetail(ctx context.Context, caseID string, includeInternal bool) (*CaseDetailResponse, error) {
	c, err := scanCase(r.db.QueryRowContext(ctx, `SELECT `+caseCols+` FROM support_cases WHERE id = $1::uuid`, caseID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get support case: %w", err)
	}
	events, err := loadEvents(ctx, r.db, caseID, includeInternal)
	if err != nil {
		return nil, err
	}
	return &CaseDetailResponse{Case: c, Events: events}, nil
}

func (r *pgRepository) ListCasesByReporter(ctx context.Context, reporterID, query string, limit int) ([]SupportCase, error) {
	if limit <= 0 || limit > config.SupportListMaxLimit {
		limit = config.SupportListDefaultLimit
	}
	q := strings.ToLower(strings.TrimSpace(query))
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+caseCols+` FROM support_cases
		WHERE reporter_account_id = $1::uuid
			AND ($2 = '' OR LOWER(case_code) LIKE '%' || $2 || '%' OR LOWER(reference_code) LIKE '%' || $2 || '%' OR LOWER(description) LIKE '%' || $2 || '%')
		ORDER BY created_at DESC, id DESC
		LIMIT $3
	`, reporterID, q, limit)
	if err != nil {
		return nil, fmt.Errorf("list reporter cases: %w", err)
	}
	defer rows.Close()
	return scanCaseRows(rows)
}

func (r *pgRepository) ListCasesForOps(ctx context.Context, team, status, query string, limit int) ([]SupportCase, error) {
	if limit <= 0 || limit > config.SupportListMaxLimit {
		limit = config.SupportListDefaultLimit
	}
	q := strings.ToLower(strings.TrimSpace(query))
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+caseCols+` FROM support_cases
		WHERE ($1 = '' OR assigned_team = $1 OR (assigned_team = '' AND category = $1))
			AND ($2 = '' OR status = $2)
			AND ($3 = '' OR LOWER(case_code) LIKE '%' || $3 || '%' OR LOWER(reference_code) LIKE '%' || $3 || '%' OR LOWER(description) LIKE '%' || $3 || '%')
		ORDER BY updated_at DESC, id DESC
		LIMIT $4
	`, strings.ToUpper(strings.TrimSpace(team)), strings.ToUpper(strings.TrimSpace(status)), q, limit)
	if err != nil {
		return nil, fmt.Errorf("list ops cases: %w", err)
	}
	defer rows.Close()
	return scanCaseRows(rows)
}

func (r *pgRepository) AddSupplementTx(ctx context.Context, caseID, actorID, content string, nowUTC time.Time) (*CaseDetailResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	c, err := scanCase(tx.QueryRowContext(ctx, `SELECT `+caseCols+` FROM support_cases WHERE id = $1::uuid FOR UPDATE`, caseID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if c.ReporterAccountID == nil || *c.ReporterAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if c.Status == StatusClosed {
		return nil, fmt.Errorf("%w: cannot supplement a closed case", ErrResourceState)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO support_case_events (id, case_id, actor_account_id, event_type, visibility, content, created_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7)
	`, id.NewUUID(), caseID, actorID, EventSupplement, VisibilityPublic, content, nowUTC); err != nil {
		return nil, err
	}
	c.Version++
	c.UpdatedAt = nowUTC
	if _, err := tx.ExecContext(ctx, `UPDATE support_cases SET version = $2, updated_at = $3 WHERE id = $1::uuid`, caseID, c.Version, nowUTC); err != nil {
		return nil, err
	}
	events, err := loadEvents(ctx, tx, caseID, false)
	if err != nil {
		return nil, err
	}
	return &CaseDetailResponse{Case: c, Events: events}, tx.Commit()
}

func (r *pgRepository) RouteCaseTx(ctx context.Context, caseID, staffID, team, note string, expectedVersion int, nowUTC time.Time) (*CaseDetailResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	c, err := scanCase(tx.QueryRowContext(ctx, `SELECT `+caseCols+` FROM support_cases WHERE id = $1::uuid FOR UPDATE`, caseID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if c.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	if c.Status == StatusClosed {
		return nil, fmt.Errorf("%w: cannot route a closed case", ErrResourceState)
	}
	c.AssignedTeam = team
	c.AssignedStaffID = &staffID
	if c.Status == StatusReceived {
		c.Status = StatusInReview
	}
	c.Version++
	c.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE support_cases
		SET assigned_team = $2, assigned_staff_id = $3::uuid, status = $4, version = $5, updated_at = $6
		WHERE id = $1::uuid
	`, caseID, c.AssignedTeam, staffID, c.Status, c.Version, nowUTC); err != nil {
		return nil, err
	}
	content := "Routed to " + team
	if note != "" {
		content += ": " + note
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO support_case_events (id, case_id, actor_account_id, event_type, visibility, content, created_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7)
	`, id.NewUUID(), caseID, staffID, EventRouted, VisibilityInternal, content, nowUTC); err != nil {
		return nil, err
	}
	events, err := loadEvents(ctx, tx, caseID, true)
	if err != nil {
		return nil, err
	}
	return &CaseDetailResponse{Case: c, Events: events}, tx.Commit()
}

func (r *pgRepository) DecideCaseTx(ctx context.Context, caseID, staffID, decisionText, action string, expectedVersion int, nowUTC time.Time) (*CaseDetailResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	c, err := scanCase(tx.QueryRowContext(ctx, `SELECT `+caseCols+` FROM support_cases WHERE id = $1::uuid FOR UPDATE`, caseID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if c.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	if c.Status != StatusReceived && c.Status != StatusInReview && c.Status != StatusAppealed {
		return nil, fmt.Errorf("%w: case status %s cannot receive a decision", ErrResourceState, c.Status)
	}
	// COI enforcement (TC 17-09 / TC 17-19): reporter or prior decision-maker on appeal cannot decide.
	if c.ReporterAccountID != nil && *c.ReporterAccountID == staffID {
		return nil, ErrConflictOfInterest
	}
	if c.Status == StatusAppealed && c.DecidedByAccountID != nil && *c.DecidedByAccountID == staffID {
		return nil, fmt.Errorf("%w: appeal must be reviewed by a different staff member", ErrConflictOfInterest)
	}

	c.Status = StatusDecided
	c.DecisionText = decisionText
	c.DecisionAction = action
	c.DecidedByAccountID = &staffID
	c.DecidedAt = &nowUTC
	c.Version++
	c.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE support_cases
		SET status = $2, decision_text = $3, decision_action = $4, decided_by_account_id = $5::uuid, decided_at = $6, version = $7, updated_at = $6
		WHERE id = $1::uuid
	`, caseID, c.Status, c.DecisionText, c.DecisionAction, staffID, nowUTC, c.Version); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO support_case_events (id, case_id, actor_account_id, event_type, visibility, decision_version, content, created_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8)
	`, id.NewUUID(), caseID, staffID, EventDecided, VisibilityPublic, c.Version, decisionText, nowUTC); err != nil {
		return nil, err
	}
	events, err := loadEvents(ctx, tx, caseID, true)
	if err != nil {
		return nil, err
	}
	return &CaseDetailResponse{Case: c, Events: events}, tx.Commit()
}

func (r *pgRepository) AppealCaseTx(ctx context.Context, caseID, actorID, reason string, expectedDecisionVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*CaseDetailResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if raw, hit, err := checkOpTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		var cached CaseDetailResponse
		if err := json.Unmarshal(raw, &cached); err == nil && cached.Case.ID != "" {
			return &cached, nil
		}
	}

	c, err := scanCase(tx.QueryRowContext(ctx, `SELECT `+caseCols+` FROM support_cases WHERE id = $1::uuid FOR UPDATE`, caseID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if c.ReporterAccountID == nil || *c.ReporterAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if c.Status != StatusDecided {
		return nil, fmt.Errorf("%w: only a DECIDED case can be appealed", ErrResourceState)
	}
	if c.Version != expectedDecisionVersion {
		return nil, ErrVersionConflict
	}

	c.Status = StatusAppealed
	c.Version++
	c.UpdatedAt = nowUTC
	if _, err := tx.ExecContext(ctx, `UPDATE support_cases SET status = $2, version = $3, updated_at = $4 WHERE id = $1::uuid`, caseID, c.Status, c.Version, nowUTC); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO support_case_events (id, case_id, actor_account_id, event_type, visibility, decision_version, content, created_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8)
	`, id.NewUUID(), caseID, actorID, EventAppealed, VisibilityPublic, expectedDecisionVersion, reason, nowUTC); err != nil {
		return nil, err
	}
	events, err := loadEvents(ctx, tx, caseID, false)
	if err != nil {
		return nil, err
	}
	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &CaseDetailResponse{OperationID: opID, Case: c, Events: events}
	if err := saveOpTx(ctx, tx, actorID, opID, CommandAppealCase, payloadHash, resp); err != nil {
		return nil, err
	}
	return resp, tx.Commit()
}

// OnAccountLockedTx is registered as a privacy.AccountLockedTxHook (Flow 10).
// Anonymizes account references while preserving case history and audit events.
func OnAccountLockedTx(ctx context.Context, tx *sql.Tx, accountID string, nowUTC time.Time) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE support_cases
		SET reporter_account_id = CASE WHEN reporter_account_id = $1::uuid THEN NULL ELSE reporter_account_id END,
			assigned_staff_id = CASE WHEN assigned_staff_id = $1::uuid THEN NULL ELSE assigned_staff_id END,
			decided_by_account_id = CASE WHEN decided_by_account_id = $1::uuid THEN NULL ELSE decided_by_account_id END,
			updated_at = $2
		WHERE reporter_account_id = $1::uuid OR assigned_staff_id = $1::uuid OR decided_by_account_id = $1::uuid
	`, accountID, nowUTC); err != nil {
		return fmt.Errorf("anonymize support cases on account lock: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE support_case_events SET actor_account_id = NULL WHERE actor_account_id = $1::uuid
	`, accountID); err != nil {
		return fmt.Errorf("anonymize support case events on account lock: %w", err)
	}
	return nil
}
