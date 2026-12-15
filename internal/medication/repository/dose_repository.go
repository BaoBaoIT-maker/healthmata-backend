package repository

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"healthmata/internal/medication/dto"
	mederrors "healthmata/internal/medication/errors"
	"healthmata/internal/medication/model"
)

// TodayOccurrenceRow holds a joined occurrence, its schedule revision snapshot, and its latest dose event.
type TodayOccurrenceRow struct {
	Occurrence   model.DoseOccurrence
	MedName      string
	Instructions string
	CurrentEvent *model.DoseEvent
}

// OccurrenceDetailRow holds a single occurrence, its schedule snapshot, and its full event timeline.
type OccurrenceDetailRow struct {
	Occurrence   model.DoseOccurrence
	MedName      string
	Instructions string
	Events       []model.DoseEvent
}

// RecordDoseEventParams holds validated inputs for committing a dose event transactionally.
type RecordDoseEventParams struct {
	OperationID     string
	ActorAccountID  string
	ProfileID       string
	OccurrenceID    string
	EventID         string
	EventType       string
	ExpectedVersion int
	ReportedTakenAt *time.Time
	TargetEventID   *string
	Note            *string
	PayloadHash     string
	NowUTC          time.Time
}

// DoseRepository abstracts persistence for Flow 03 dose tracking, history, and today aggregation.
type DoseRepository interface {
	ListTodayOccurrences(ctx context.Context, profileID string, startUTC, endUTC time.Time) ([]TodayOccurrenceRow, error)
	FindOccurrenceDetail(ctx context.Context, profileID, occurrenceID string) (*OccurrenceDetailRow, error)
	RecordDoseEventTx(ctx context.Context, params RecordDoseEventParams) (*dto.RecordDoseEventResponse, error)
	ListDoseHistory(ctx context.Context, profileID string, startUTC, endUTC time.Time, cursorTime *time.Time, cursorID string, limit int) ([]dto.DoseHistoryItem, *string, bool, error)
}

// NewDoseRepository returns a PostgreSQL-backed DoseRepository sharing the medication DB pool.
func NewDoseRepository(db *sql.DB) DoseRepository {
	return &pgMedicationRepository{db: db}
}

// ResolveNextOccurrenceStatus validates the dose event state transition and returns the target occurrence status.
// Shared by PostgreSQL and in-memory test repositories so transition rules never drift.
func ResolveNextOccurrenceStatus(currentOccStatus string, latestEventID string, params RecordDoseEventParams) (string, error) {
	switch params.EventType {
	case model.DoseEventConfirmTaken:
		if currentOccStatus != model.OccurrenceStatusPending {
			return "", fmt.Errorf("%w: occurrence is already %s", mederrors.ErrResourceStateConflict, currentOccStatus)
		}
		return model.OccurrenceStatusTaken, nil
	case model.DoseEventSkip:
		if currentOccStatus != model.OccurrenceStatusPending {
			return "", fmt.Errorf("%w: occurrence is already %s", mederrors.ErrResourceStateConflict, currentOccStatus)
		}
		return model.OccurrenceStatusSkipped, nil
	case model.DoseEventAmend:
		if currentOccStatus != model.OccurrenceStatusTaken {
			return "", fmt.Errorf("%w: only taken occurrences can be amended", mederrors.ErrResourceStateConflict)
		}
		if latestEventID == "" || params.TargetEventID == nil || *params.TargetEventID != latestEventID {
			return "", fmt.Errorf("%w: target_event_id does not match current event", mederrors.ErrVersionConflict)
		}
		return model.OccurrenceStatusTaken, nil
	case model.DoseEventUnconfirm:
		if currentOccStatus != model.OccurrenceStatusTaken && currentOccStatus != model.OccurrenceStatusSkipped {
			return "", fmt.Errorf("%w: occurrence has no confirmation to undo", mederrors.ErrResourceStateConflict)
		}
		if latestEventID == "" || params.TargetEventID == nil || *params.TargetEventID != latestEventID {
			return "", fmt.Errorf("%w: target_event_id does not match current event", mederrors.ErrVersionConflict)
		}
		return model.OccurrenceStatusPending, nil
	default:
		return "", fmt.Errorf("%w: unsupported dose event type", mederrors.ErrValidationFailed)
	}
}

// ReportStatusForOccurrence maps internal occurrence status to the normalized Flow 03 report_status.
func ReportStatusForOccurrence(status string) string {
	switch status {
	case model.OccurrenceStatusTaken:
		return model.ReportStatusConfirmed
	case model.OccurrenceStatusSkipped:
		return model.ReportStatusSkipped
	default:
		return model.ReportStatusUnconfirmed
	}
}

// EncodeHistoryCursor encodes (recorded_at, event_id) into an opaque URL-safe cursor.
func EncodeHistoryCursor(recordedAt time.Time, eventID string) string {
	raw := fmt.Sprintf("%s|%s", recordedAt.UTC().Format(time.RFC3339Nano), eventID)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeHistoryCursor decodes an opaque cursor back into (recorded_at, event_id).
func DecodeHistoryCursor(cursor string) (*time.Time, string, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(cursor))
	if err != nil {
		return nil, "", fmt.Errorf("%w: invalid cursor", mederrors.ErrValidationFailed)
	}
	parts := strings.SplitN(string(decoded), "|", 2)
	if len(parts) != 2 || !model.IsValidUUID(parts[1]) {
		return nil, "", fmt.Errorf("%w: invalid cursor", mederrors.ErrValidationFailed)
	}
	ts, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return nil, "", fmt.Errorf("%w: invalid cursor timestamp", mederrors.ErrValidationFailed)
	}
	return &ts, parts[1], nil
}

func (r *pgMedicationRepository) ListTodayOccurrences(ctx context.Context, profileID string, startUTC, endUTC time.Time) ([]TodayOccurrenceRow, error) {
	const query = `
		SELECT
			o.id, o.schedule_id, o.schedule_version, o.profile_id, o.scheduled_at, o.timezone, o.status, o.version, o.created_at,
			sr.medication_name, COALESCE(sr.instructions, ''),
			ce.id, ce.occurrence_id, ce.profile_id, ce.operation_id, ce.actor_account_id, ce.event_type, ce.reported_taken_at, ce.recorded_at, ce.target_event_id, ce.note
		FROM dose_occurrences o
		JOIN schedule_revisions sr ON sr.schedule_id = o.schedule_id AND sr.version = o.schedule_version
		LEFT JOIN LATERAL (
			SELECT id, occurrence_id, profile_id, operation_id, actor_account_id, event_type, reported_taken_at, recorded_at, target_event_id, note
			FROM dose_events
			WHERE occurrence_id = o.id
			ORDER BY recorded_at DESC, id DESC
			LIMIT 1
		) ce ON true
		WHERE o.profile_id = $1::uuid AND o.scheduled_at >= $2 AND o.scheduled_at < $3
		ORDER BY o.scheduled_at ASC, o.id ASC
	`
	rows, err := r.db.QueryContext(ctx, query, profileID, startUTC, endUTC)
	if err != nil {
		return nil, fmt.Errorf("list today occurrences failed: %w", err)
	}
	defer rows.Close()

	result := make([]TodayOccurrenceRow, 0)
	for rows.Next() {
		var row TodayOccurrenceRow
		var evID, evOccID, evProfID, evOpID, evActorID, evType sql.NullString
		var evReported, evRecorded sql.NullTime
		var evTarget, evNote sql.NullString

		if err := rows.Scan(
			&row.Occurrence.ID, &row.Occurrence.ScheduleID, &row.Occurrence.ScheduleVersion, &row.Occurrence.ProfileID,
			&row.Occurrence.ScheduledAt, &row.Occurrence.Timezone, &row.Occurrence.Status, &row.Occurrence.Version, &row.Occurrence.CreatedAt,
			&row.MedName, &row.Instructions,
			&evID, &evOccID, &evProfID, &evOpID, &evActorID, &evType, &evReported, &evRecorded, &evTarget, &evNote,
		); err != nil {
			return nil, fmt.Errorf("scan today occurrence failed: %w", err)
		}
		if evID.Valid {
			row.CurrentEvent = scanNullDoseEvent(evID, evOccID, evProfID, evOpID, evActorID, evType, evReported, evRecorded, evTarget, evNote)
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate today occurrences failed: %w", err)
	}
	return result, nil
}

func (r *pgMedicationRepository) FindOccurrenceDetail(ctx context.Context, profileID, occurrenceID string) (*OccurrenceDetailRow, error) {
	const occQuery = `
		SELECT
			o.id, o.schedule_id, o.schedule_version, o.profile_id, o.scheduled_at, o.timezone, o.status, o.version, o.created_at,
			sr.medication_name, COALESCE(sr.instructions, '')
		FROM dose_occurrences o
		JOIN schedule_revisions sr ON sr.schedule_id = o.schedule_id AND sr.version = o.schedule_version
		WHERE o.id = $1 AND o.profile_id = $2::uuid
		LIMIT 1
	`
	var detail OccurrenceDetailRow
	if err := r.db.QueryRowContext(ctx, occQuery, occurrenceID, profileID).Scan(
		&detail.Occurrence.ID, &detail.Occurrence.ScheduleID, &detail.Occurrence.ScheduleVersion, &detail.Occurrence.ProfileID,
		&detail.Occurrence.ScheduledAt, &detail.Occurrence.Timezone, &detail.Occurrence.Status, &detail.Occurrence.Version, &detail.Occurrence.CreatedAt,
		&detail.MedName, &detail.Instructions,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, mederrors.ErrOccurrenceNotFound
		}
		return nil, fmt.Errorf("find occurrence detail failed: %w", err)
	}

	const eventsQuery = `
		SELECT id, occurrence_id, profile_id, operation_id, actor_account_id, event_type, reported_taken_at, recorded_at, target_event_id, note
		FROM dose_events
		WHERE occurrence_id = $1
		ORDER BY recorded_at DESC, id DESC
	`
	rows, err := r.db.QueryContext(ctx, eventsQuery, occurrenceID)
	if err != nil {
		return nil, fmt.Errorf("list occurrence events failed: %w", err)
	}
	defer rows.Close()

	detail.Events = make([]model.DoseEvent, 0)
	for rows.Next() {
		var ev model.DoseEvent
		var reported sql.NullTime
		var target, note sql.NullString
		if err := rows.Scan(
			&ev.ID, &ev.OccurrenceID, &ev.ProfileID, &ev.OperationID, &ev.ActorAccountID,
			&ev.EventType, &reported, &ev.RecordedAt, &target, &note,
		); err != nil {
			return nil, fmt.Errorf("scan occurrence event failed: %w", err)
		}
		if reported.Valid {
			t := reported.Time.UTC()
			ev.ReportedTakenAt = &t
		}
		if target.Valid {
			v := target.String
			ev.TargetEventID = &v
		}
		if note.Valid {
			v := note.String
			ev.Note = &v
		}
		detail.Events = append(detail.Events, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate occurrence events failed: %w", err)
	}
	return &detail, nil
}

func (r *pgMedicationRepository) RecordDoseEventTx(ctx context.Context, params RecordDoseEventParams) (*dto.RecordDoseEventResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin dose event tx failed: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	const lockOccQuery = `
		SELECT id, schedule_id, schedule_version, profile_id, scheduled_at, timezone, status, version
		FROM dose_occurrences
		WHERE id = $1 AND profile_id = $2::uuid
		FOR UPDATE
	`
	var occ model.DoseOccurrence
	if err := tx.QueryRowContext(ctx, lockOccQuery, params.OccurrenceID, params.ProfileID).Scan(
		&occ.ID, &occ.ScheduleID, &occ.ScheduleVersion, &occ.ProfileID,
		&occ.ScheduledAt, &occ.Timezone, &occ.Status, &occ.Version,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, mederrors.ErrOccurrenceNotFound
		}
		return nil, fmt.Errorf("lock occurrence failed: %w", err)
	}

	// Re-check idempotency inside the row-locked transaction so concurrent retries with the same key
	// return the committed response instead of failing with 409 VERSION_CONFLICT (QA-01B).
	var existingHash string
	var existingResp []byte
	opErr := tx.QueryRowContext(ctx, `
		SELECT payload_hash, response_payload
		FROM operations
		WHERE actor_account_id = $1::uuid AND id = $2
	`, params.ActorAccountID, params.OperationID).Scan(&existingHash, &existingResp)
	if opErr == nil {
		if existingHash != params.PayloadHash {
			return nil, mederrors.ErrOperationKeyReused
		}
		var cached dto.RecordDoseEventResponse
		if unmarshalErr := json.Unmarshal(existingResp, &cached); unmarshalErr == nil {
			return &cached, nil
		}
		return nil, fmt.Errorf("%w: corrupted cached operation payload", mederrors.ErrInternalError)
	} else if !errors.Is(opErr, sql.ErrNoRows) {
		return nil, fmt.Errorf("check operation inside tx failed: %w", opErr)
	}

	if occ.Version != params.ExpectedVersion {
		return nil, mederrors.ErrVersionConflict
	}

	var latestEventID string
	if err := tx.QueryRowContext(ctx, `
		SELECT id FROM dose_events WHERE occurrence_id = $1 ORDER BY recorded_at DESC, id DESC LIMIT 1
	`, occ.ID).Scan(&latestEventID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("fetch latest dose event failed: %w", err)
	}

	nextStatus, err := ResolveNextOccurrenceStatus(occ.Status, latestEventID, params)
	if err != nil {
		return nil, err
	}

	const insertEventQuery = `
		INSERT INTO dose_events (id, occurrence_id, profile_id, operation_id, actor_account_id, event_type, reported_taken_at, recorded_at, target_event_id, note)
		VALUES ($1::uuid, $2, $3::uuid, $4, $5::uuid, $6, $7, $8, $9::uuid, $10)
	`
	if _, err := tx.ExecContext(ctx, insertEventQuery,
		params.EventID, params.OccurrenceID, params.ProfileID, params.OperationID, params.ActorAccountID,
		params.EventType, params.ReportedTakenAt, params.NowUTC, params.TargetEventID, params.Note,
	); err != nil {
		return nil, fmt.Errorf("insert dose event failed: %w", err)
	}

	var newVersion int
	if err := tx.QueryRowContext(ctx, `
		UPDATE dose_occurrences SET status = $1, version = version + 1 WHERE id = $2 RETURNING version
	`, nextStatus, occ.ID).Scan(&newVersion); err != nil {
		return nil, fmt.Errorf("update occurrence status failed: %w", err)
	}

	var reportedStr *string
	if params.ReportedTakenAt != nil {
		formatted := params.ReportedTakenAt.UTC().Format(time.RFC3339)
		reportedStr = &formatted
	}

	resp := &dto.RecordDoseEventResponse{
		OperationID:       params.OperationID,
		OperationStatus:   model.OperationStatusSucceeded,
		ProfileID:         params.ProfileID,
		OccurrenceID:      params.OccurrenceID,
		EventID:           params.EventID,
		ActorAccountID:    params.ActorAccountID,
		OccurrenceVersion: newVersion,
		ScheduledAt:       occ.ScheduledAt.UTC().Format(time.RFC3339),
		ReportedTakenAt:   reportedStr,
		RecordedAt:        params.NowUTC.UTC().Format(time.RFC3339),
		ReportStatus:      ReportStatusForOccurrence(nextStatus),
		TargetEventID:     params.TargetEventID,
	}

	respBytes, err := json.Marshal(resp)
	if err != nil {
		return nil, fmt.Errorf("marshal dose event response failed: %w", err)
	}

	const insertOpQuery = `
		INSERT INTO operations (id, actor_account_id, resource_scope, command_type, payload_hash, status, response_payload, created_at)
		VALUES ($1, $2::uuid, $3, $4, $5, $6, $7, $8)
	`
	if _, err := tx.ExecContext(ctx, insertOpQuery,
		params.OperationID, params.ActorAccountID, model.ResourceScopeDoseOccurrence, model.CommandRecordDoseEvent,
		params.PayloadHash, model.OperationStatusSucceeded, respBytes, params.NowUTC,
	); err != nil {
		return nil, fmt.Errorf("insert dose operation failed: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit dose event tx failed: %w", err)
	}
	return resp, nil
}

func (r *pgMedicationRepository) ListDoseHistory(
	ctx context.Context,
	profileID string,
	startUTC, endUTC time.Time,
	cursorTime *time.Time,
	cursorID string,
	limit int,
) ([]dto.DoseHistoryItem, *string, bool, error) {
	baseQuery := `
		SELECT
			e.id, e.occurrence_id, o.schedule_id, o.schedule_version, sr.medication_name,
			o.scheduled_at, o.timezone, e.actor_account_id, e.event_type, e.reported_taken_at,
			e.recorded_at, e.target_event_id, e.note
		FROM dose_events e
		JOIN dose_occurrences o ON o.id = e.occurrence_id
		JOIN schedule_revisions sr ON sr.schedule_id = o.schedule_id AND sr.version = o.schedule_version
		WHERE e.profile_id = $1::uuid AND e.recorded_at >= $2 AND e.recorded_at < $3
	`
	args := []any{profileID, startUTC, endUTC}
	if cursorTime != nil && cursorID != "" {
		baseQuery += ` AND (e.recorded_at < $4 OR (e.recorded_at = $4 AND e.id < $5::uuid))`
		args = append(args, *cursorTime, cursorID)
	}
	baseQuery += fmt.Sprintf(` ORDER BY e.recorded_at DESC, e.id DESC LIMIT $%d`, len(args)+1)
	args = append(args, limit+1)

	rows, err := r.db.QueryContext(ctx, baseQuery, args...)
	if err != nil {
		return nil, nil, false, fmt.Errorf("list dose history failed: %w", err)
	}
	defer rows.Close()

	items := make([]dto.DoseHistoryItem, 0, limit)
	var lastRecorded time.Time
	var lastID string

	for rows.Next() {
		var item dto.DoseHistoryItem
		var schedAt, recAt time.Time
		var repAt sql.NullTime
		var targetID, note sql.NullString

		if err := rows.Scan(
			&item.EventID, &item.OccurrenceID, &item.ScheduleID, &item.ScheduleVersion, &item.MedicationName,
			&schedAt, &item.Timezone, &item.ActorAccountID, &item.Type, &repAt,
			&recAt, &targetID, &note,
		); err != nil {
			return nil, nil, false, fmt.Errorf("scan dose history failed: %w", err)
		}
		item.ScheduledAt = schedAt.UTC().Format(time.RFC3339)
		item.RecordedAt = recAt.UTC().Format(time.RFC3339)
		if repAt.Valid {
			s := repAt.Time.UTC().Format(time.RFC3339)
			item.ReportedTakenAt = &s
		}
		if targetID.Valid {
			v := targetID.String
			item.TargetEventID = &v
		}
		if note.Valid {
			v := note.String
			item.Note = &v
		}

		if len(items) == limit {
			cursor := EncodeHistoryCursor(lastRecorded, lastID)
			return items, &cursor, true, nil
		}
		items = append(items, item)
		lastRecorded = recAt
		lastID = item.EventID
	}
	if err := rows.Err(); err != nil {
		return nil, nil, false, fmt.Errorf("iterate dose history failed: %w", err)
	}
	return items, nil, false, nil
}

func scanNullDoseEvent(
	evID, evOccID, evProfID, evOpID, evActorID, evType sql.NullString,
	evReported, evRecorded sql.NullTime,
	evTarget, evNote sql.NullString,
) *model.DoseEvent {
	ev := &model.DoseEvent{
		ID:             evID.String,
		OccurrenceID:   evOccID.String,
		ProfileID:      evProfID.String,
		OperationID:    evOpID.String,
		ActorAccountID: evActorID.String,
		EventType:      evType.String,
		RecordedAt:     evRecorded.Time.UTC(),
	}
	if evReported.Valid {
		t := evReported.Time.UTC()
		ev.ReportedTakenAt = &t
	}
	if evTarget.Valid {
		v := evTarget.String
		ev.TargetEventID = &v
	}
	if evNote.Valid {
		v := evNote.String
		ev.Note = &v
	}
	return ev
}
