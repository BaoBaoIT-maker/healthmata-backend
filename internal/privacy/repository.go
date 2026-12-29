package privacy

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
)

const (
	inviteStatusPending  = "PENDING"
	inviteStatusAccepted = "ACCEPTED"
	inviteStatusCanceled = "CANCELED"
	grantStatusRevoked   = "REVOKED"
	taskStatusAssigned   = "ASSIGNED"
	taskStatusPending    = "PENDING_ACCEPTANCE"
)

// AccountLockedTxHook runs inside CreateDeletionRequestTx so dependent modules (e.g. Flow 11 care tasks)
// react atomically without coupling privacy to their internal tables.
type AccountLockedTxHook func(ctx context.Context, tx *sql.Tx, accountID string, nowUTC time.Time) error

// Repository defines persistence operations for Flow 10 (Raw Data Export & Account Deletion).
type Repository interface {
	GetUserAuthInfo(ctx context.Context, accountID string) (*UserAuthInfo, error)

	CreateExportJobTx(ctx context.Context, job ExportJob, idempotencyKey, payloadHash string) (*ExportItem, error)
	ListExports(ctx context.Context, accountID string) ([]ExportJob, error)
	GetExportByID(ctx context.Context, exportID string) (*ExportJob, error)
	GetExportArtifact(ctx context.Context, exportID string) (*ExportJob, []byte, error)

	ClaimExportJob(ctx context.Context, exportID string, staleBefore, nowUTC time.Time) (*ExportJob, bool, error)
	ListStaleOrQueuedExports(ctx context.Context, staleBefore time.Time, limit int) ([]string, error)
	ListStaleOrPendingDeletions(ctx context.Context, staleBefore time.Time, limit int) ([]DeletionRequest, error)
	BuildExportBundle(ctx context.Context, job ExportJob) (*ExportBundle, error)
	SaveExportReadyTx(ctx context.Context, exportID string, bundle *ExportBundle, rawJSON []byte, shaHex string, expiresAt, nowUTC time.Time) error
	MarkExportFailed(ctx context.Context, exportID, errCode, errMsg string, nowUTC time.Time) error

	GetDeletionImpact(ctx context.Context, accountID string) (*DeletionImpact, error)
	CreateDeletionRequestTx(ctx context.Context, req DeletionRequest, idempotencyKey, payloadHash string, nowUTC time.Time) (*DeletionReceiptResponse, bool, error)
	LookupDeletionByTrackingCode(ctx context.Context, trackingCode string) (*DeletionRequest, error)
	ExecuteAccountPurge(ctx context.Context, requestID, accountID string, nowUTC time.Time) error
}

type pgRepository struct {
	db                *sql.DB
	accountLockedHook []AccountLockedTxHook
}

// NewRepository constructs a PostgreSQL-backed privacy Repository.
func NewRepository(db *sql.DB, hooks ...AccountLockedTxHook) Repository {
	return &pgRepository{db: db, accountLockedHook: hooks}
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
		return nil, false, fmt.Errorf("lookup privacy operation: %w", err)
	}
	if existingHash != payloadHash {
		return nil, true, ErrOperationKeyReused
	}
	return raw, true, nil
}

func saveOpTx(ctx context.Context, tx *sql.Tx, actorID, profileID, opID, cmdType, payloadHash string, resp any) error {
	if strings.TrimSpace(opID) == "" {
		return nil
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("marshal privacy operation: %w", err)
	}
	var profileArg any
	if strings.TrimSpace(profileID) != "" {
		profileArg = profileID
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO operations (id, actor_account_id, profile_id, resource_scope, command_type, payload_hash, status, response_payload)
		VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6, $7, $8)
		ON CONFLICT (actor_account_id, id) DO NOTHING
	`, opID, actorID, profileArg, OperationScopePrivacy, cmdType, payloadHash, OpStatusSucceeded, b); err != nil {
		return fmt.Errorf("save privacy operation: %w", err)
	}
	return nil
}

func (r *pgRepository) GetUserAuthInfo(ctx context.Context, accountID string) (*UserAuthInfo, error) {
	var info UserAuthInfo
	var pw sql.NullString
	err := r.db.QueryRowContext(ctx, `
		SELECT id, status, password_hash FROM users WHERE id = $1::uuid
	`, accountID).Scan(&info.ID, &info.Status, &pw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAuthRequired
	}
	if err != nil {
		return nil, fmt.Errorf("get user auth info: %w", err)
	}
	if pw.Valid {
		info.PasswordHash = pw.String
	}
	return &info, nil
}

func scanExportMeta(row interface{ Scan(...any) error }) (ExportJob, error) {
	var (
		j           ExportJob
		expiresAt   sql.NullTime
		completedAt sql.NullTime
	)
	err := row.Scan(
		&j.ID, &j.AccountID, &j.ProfileID, &j.Scope, &j.Format, &j.Locale,
		&j.FromDate, &j.ToDate, &j.Timezone, &j.CutoffAt, &j.Status,
		&j.MedicationCount, &j.DoseEventCount, &j.HealthRecordCount,
		&j.ArtifactSHA256, &j.ErrorCode, &j.ErrorMessage,
		&expiresAt, &j.CreatedAt, &j.UpdatedAt, &completedAt,
	)
	if err != nil {
		return j, err
	}
	if expiresAt.Valid {
		v := expiresAt.Time
		j.ExpiresAt = &v
	}
	if completedAt.Valid {
		v := completedAt.Time
		j.CompletedAt = &v
	}
	return j, nil
}

// Never select artifact_payload in metadata list/status queries to keep polling responses tiny.
// Owner AccountID is derived via JOIN profiles (strict 3NF).
const exportMetaCols = `
	j.id, p.owner_account_id, j.profile_id, j.scope, j.format, j.locale,
	TO_CHAR(j.from_date, 'YYYY-MM-DD'), TO_CHAR(j.to_date, 'YYYY-MM-DD'),
	j.timezone, j.cutoff_at, j.status,
	j.medication_count, j.dose_event_count, j.health_record_count,
	j.artifact_sha256, j.error_code, j.error_message,
	j.expires_at, j.created_at, j.updated_at, j.completed_at
`

func (r *pgRepository) CreateExportJobTx(ctx context.Context, job ExportJob, idempotencyKey, payloadHash string) (*ExportItem, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var userStatus string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM users WHERE id = $1::uuid FOR UPDATE`, job.AccountID).Scan(&userStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAuthRequired
		}
		return nil, err
	}
	if userStatus != UserStatusActive {
		return nil, ErrAccessDenied
	}

	if raw, hit, err := checkOpTx(ctx, tx, job.AccountID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		var cached ExportItem
		if err := json.Unmarshal(raw, &cached); err == nil && cached.ExportID != "" {
			return &cached, nil
		}
	}

	var openCount int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM privacy_export_jobs j
		JOIN profiles p ON p.id = j.profile_id
		WHERE p.owner_account_id = $1::uuid AND j.status IN ($2, $3)
	`, job.AccountID, ExportStatusQueued, ExportStatusProcessing).Scan(&openCount); err != nil {
		return nil, err
	}
	if openCount >= config.PrivacyMaxConcurrentExports {
		return nil, ErrConcurrentExportLimit
	}

	job.Status = ExportStatusQueued
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO privacy_export_jobs (
			id, profile_id, scope, format, locale,
			from_date, to_date, timezone, cutoff_at, status, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6::date, $7::date, $8, $9, $10, $11, $11)
	`, job.ID, job.ProfileID, job.Scope, job.Format, job.Locale,
		job.FromDate, job.ToDate, job.Timezone, job.CutoffAt, job.Status, job.CreatedAt); err != nil {
		return nil, fmt.Errorf("insert privacy_export_job: %w", err)
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	item := toExportItem(job, opID)
	if err := saveOpTx(ctx, tx, job.AccountID, job.ProfileID, opID, CommandCreateExport, payloadHash, item); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *pgRepository) ListExports(ctx context.Context, accountID string) ([]ExportJob, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+exportMetaCols+`
		FROM privacy_export_jobs j
		JOIN profiles p ON p.id = j.profile_id
		WHERE p.owner_account_id = $1::uuid
		ORDER BY j.created_at DESC, j.id DESC
		LIMIT $2
	`, accountID, config.PrivacyExportListLimit)
	if err != nil {
		return nil, fmt.Errorf("list export jobs: %w", err)
	}
	defer rows.Close()

	items := make([]ExportJob, 0)
	for rows.Next() {
		j, err := scanExportMeta(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, j)
	}
	return items, rows.Err()
}

func (r *pgRepository) GetExportByID(ctx context.Context, exportID string) (*ExportJob, error) {
	j, err := scanExportMeta(r.db.QueryRowContext(ctx, `
		SELECT `+exportMetaCols+`
		FROM privacy_export_jobs j
		JOIN profiles p ON p.id = j.profile_id
		WHERE j.id = $1::uuid
	`, exportID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get export job: %w", err)
	}
	return &j, nil
}

func (r *pgRepository) GetExportArtifact(ctx context.Context, exportID string) (*ExportJob, []byte, error) {
	var (
		j           ExportJob
		expiresAt   sql.NullTime
		completedAt sql.NullTime
		payload     []byte
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT `+exportMetaCols+`, j.artifact_payload
		FROM privacy_export_jobs j
		JOIN profiles p ON p.id = j.profile_id
		WHERE j.id = $1::uuid
	`, exportID).Scan(
		&j.ID, &j.AccountID, &j.ProfileID, &j.Scope, &j.Format, &j.Locale,
		&j.FromDate, &j.ToDate, &j.Timezone, &j.CutoffAt, &j.Status,
		&j.MedicationCount, &j.DoseEventCount, &j.HealthRecordCount,
		&j.ArtifactSHA256, &j.ErrorCode, &j.ErrorMessage,
		&expiresAt, &j.CreatedAt, &j.UpdatedAt, &completedAt, &payload,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, fmt.Errorf("get export artifact: %w", err)
	}
	if expiresAt.Valid {
		v := expiresAt.Time
		j.ExpiresAt = &v
	}
	if completedAt.Valid {
		v := completedAt.Time
		j.CompletedAt = &v
	}
	return &j, payload, nil
}

func (r *pgRepository) ClaimExportJob(ctx context.Context, exportID string, staleBefore, nowUTC time.Time) (*ExportJob, bool, error) {
	j, err := scanExportMeta(r.db.QueryRowContext(ctx, `
		UPDATE privacy_export_jobs j
		SET status = $2, updated_at = $3
		FROM profiles p
		WHERE j.id = $1::uuid
			AND j.profile_id = p.id
			AND (j.status = $4 OR (j.status = $2 AND j.updated_at < $5))
		RETURNING `+exportMetaCols, exportID, ExportStatusProcessing, nowUTC, ExportStatusQueued, staleBefore))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("claim export job: %w", err)
	}
	return &j, true, nil
}

func (r *pgRepository) ListStaleOrQueuedExports(ctx context.Context, staleBefore time.Time, limit int) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id::text
		FROM privacy_export_jobs
		WHERE status = $1 OR (status = $2 AND updated_at < $3)
		ORDER BY updated_at ASC
		LIMIT $4
	`, ExportStatusQueued, ExportStatusProcessing, staleBefore, limit)
	if err != nil {
		return nil, fmt.Errorf("list stale or queued exports: %w", err)
	}
	defer rows.Close()

	ids := make([]string, 0)
	for rows.Next() {
		var exportID string
		if err := rows.Scan(&exportID); err != nil {
			return nil, err
		}
		ids = append(ids, exportID)
	}
	return ids, rows.Err()
}

func (r *pgRepository) ListStaleOrPendingDeletions(ctx context.Context, staleBefore time.Time, limit int) ([]DeletionRequest, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id::text, account_id::text
		FROM privacy_deletion_requests
		WHERE account_id IS NOT NULL
			AND (status = $1 OR (status = $2 AND updated_at < $3))
		ORDER BY updated_at ASC
		LIMIT $4
	`, DeletionStatusReceived, DeletionStatusProcessing, staleBefore, limit)
	if err != nil {
		return nil, fmt.Errorf("list stale or pending deletions: %w", err)
	}
	defer rows.Close()

	reqs := make([]DeletionRequest, 0)
	for rows.Next() {
		var d DeletionRequest
		var accID string
		if err := rows.Scan(&d.ID, &accID); err != nil {
			return nil, err
		}
		d.AccountID = &accID
		reqs = append(reqs, d)
	}
	return reqs, rows.Err()
}

func (r *pgRepository) BuildExportBundle(ctx context.Context, job ExportJob) (*ExportBundle, error) {
	loc, err := time.LoadLocation(job.Timezone)
	if err != nil {
		loc = time.UTC
	}
	fromLocal, err := time.ParseInLocation("2006-01-02", job.FromDate, loc)
	if err != nil {
		return nil, err
	}
	toLocal, err := time.ParseInLocation("2006-01-02", job.ToDate, loc)
	if err != nil {
		return nil, err
	}
	rangeStart := fromLocal.UTC()
	dayAfterEnd := toLocal.AddDate(0, 0, 1).UTC()

	bundle := &ExportBundle{
		Medications:     make([]ExportedMedication, 0),
		DoseEvents:      make([]ExportedDoseEvent, 0),
		HealthRecords:   make([]ExportedHealthRecord, 0),
		CheckinAnswers:  make([]ExportedCheckinAnswer, 0),
		HealthRevisions: make([]ExportedHealthRevision, 0),
	}

	includeMed := job.Scope == ExportScopeAll || job.Scope == ExportScopeMedication
	includeHealth := job.Scope == ExportScopeAll || job.Scope == ExportScopeHealth

	if includeMed {
		mRows, err := r.db.QueryContext(ctx, `
			SELECT s.id, s.status, sr.version, sr.medication_name, COALESCE(sr.instructions, ''),
				sr.recurrence_type, sr.recurrence_rule, sr.timezone, sr.effective_at,
				CASE WHEN sr.actor_account_id = p.owner_account_id THEN $3 ELSE $4 END
			FROM medication_schedules s
			JOIN profiles p ON p.id = s.profile_id
			JOIN schedule_revisions sr ON sr.schedule_id = s.id AND sr.created_at <= $2
			WHERE s.profile_id = $1::uuid
			ORDER BY sr.created_at ASC, sr.version ASC
		`, job.ProfileID, job.CutoffAt, RoleOwner, RoleCaregiver)
		if err != nil {
			return nil, fmt.Errorf("export medications: %w", err)
		}
		for mRows.Next() {
			var m ExportedMedication
			var ruleRaw []byte
			if err := mRows.Scan(&m.ScheduleID, &m.Status, &m.Version, &m.MedicationName, &m.Instructions,
				&m.RecurrenceType, &ruleRaw, &m.Timezone, &m.EffectiveAt, &m.AuthoredByRole); err != nil {
				_ = mRows.Close()
				return nil, err
			}
			_ = json.Unmarshal(ruleRaw, &m.RecurrenceRule)
			bundle.Medications = append(bundle.Medications, m)
		}
		if err := mRows.Err(); err != nil {
			_ = mRows.Close()
			return nil, fmt.Errorf("iterate medications: %w", err)
		}
		_ = mRows.Close()

		dRows, err := r.db.QueryContext(ctx, `
			SELECT de.id, de.occurrence_id, o.schedule_id, de.event_type, o.scheduled_at,
				de.reported_taken_at, de.recorded_at, COALESCE(de.note, ''),
				CASE WHEN de.actor_account_id = p.owner_account_id THEN $5 ELSE $6 END
			FROM dose_events de
			JOIN dose_occurrences o ON o.id = de.occurrence_id
			JOIN profiles p ON p.id = de.profile_id
			WHERE de.profile_id = $1::uuid
				AND de.recorded_at >= $2 AND de.recorded_at < $3
				AND de.recorded_at <= $4
			ORDER BY de.recorded_at ASC
		`, job.ProfileID, rangeStart, dayAfterEnd, job.CutoffAt, RoleOwner, RoleCaregiver)
		if err != nil {
			return nil, fmt.Errorf("export dose events: %w", err)
		}
		for dRows.Next() {
			var d ExportedDoseEvent
			var taken sql.NullTime
			if err := dRows.Scan(&d.EventID, &d.OccurrenceID, &d.ScheduleID, &d.EventType, &d.ScheduledAt,
				&taken, &d.RecordedAt, &d.Note, &d.AuthoredByRole); err != nil {
				_ = dRows.Close()
				return nil, err
			}
			if taken.Valid {
				v := taken.Time
				d.ReportedTakenAt = &v
			}
			bundle.DoseEvents = append(bundle.DoseEvents, d)
		}
		if err := dRows.Err(); err != nil {
			_ = dRows.Close()
			return nil, fmt.Errorf("iterate dose events: %w", err)
		}
		_ = dRows.Close()
	}

	if includeHealth {
		hRows, err := r.db.QueryContext(ctx, `
			SELECT hr.id, hr.record_type, hr.metric_type, hr.value_primary, hr.value_secondary,
				COALESCE(hr.unit, ''), COALESCE(hr.note, ''), hr.source, hr.version,
				hr.recorded_for_at, hr.created_at,
				CASE WHEN hr.actor_account_id = p.owner_account_id THEN $5 ELSE $6 END
			FROM health_records hr
			JOIN profiles p ON p.id = hr.profile_id
			WHERE hr.profile_id = $1::uuid
				AND hr.is_deleted = FALSE
				AND hr.recorded_for_at >= $2 AND hr.recorded_for_at < $3
				AND hr.created_at <= $4
			ORDER BY hr.recorded_for_at ASC
		`, job.ProfileID, rangeStart, dayAfterEnd, job.CutoffAt, RoleOwner, RoleCaregiver)
		if err != nil {
			return nil, fmt.Errorf("export health records: %w", err)
		}
		for hRows.Next() {
			var h ExportedHealthRecord
			var v1, v2 sql.NullFloat64
			if err := hRows.Scan(&h.RecordID, &h.RecordType, &h.MetricType, &v1, &v2,
				&h.Unit, &h.Note, &h.Source, &h.Version, &h.RecordedForAt, &h.CreatedAt, &h.AuthoredByRole); err != nil {
				_ = hRows.Close()
				return nil, err
			}
			if v1.Valid {
				v := v1.Float64
				h.ValuePrimary = &v
			}
			if v2.Valid {
				v := v2.Float64
				h.ValueSecondary = &v
			}
			bundle.HealthRecords = append(bundle.HealthRecords, h)
		}
		if err := hRows.Err(); err != nil {
			_ = hRows.Close()
			return nil, fmt.Errorf("iterate health records: %w", err)
		}
		_ = hRows.Close()

		aRows, err := r.db.QueryContext(ctx, `
			SELECT a.session_id, a.question_id, a.answer_code, a.numeric_value, COALESCE(a.unit, ''),
				a.skipped, a.provenance, a.answered_at,
				CASE WHEN s.actor_account_id = p.owner_account_id THEN $5 ELSE $6 END
			FROM health_checkin_answers a
			JOIN health_checkin_sessions s ON s.id = a.session_id
			JOIN profiles p ON p.id = s.profile_id
			WHERE s.profile_id = $1::uuid
				AND a.answered_at >= $2 AND a.answered_at < $3
				AND a.answered_at <= $4
			ORDER BY a.answered_at ASC
		`, job.ProfileID, rangeStart, dayAfterEnd, job.CutoffAt, RoleOwner, RoleCaregiver)
		if err != nil {
			return nil, fmt.Errorf("export checkin answers: %w", err)
		}
		for aRows.Next() {
			var a ExportedCheckinAnswer
			var code sql.NullString
			var num sql.NullFloat64
			if err := aRows.Scan(&a.SessionID, &a.QuestionID, &code, &num, &a.Unit, &a.Skipped, &a.Provenance, &a.AnsweredAt, &a.AuthoredByRole); err != nil {
				_ = aRows.Close()
				return nil, err
			}
			if code.Valid {
				v := code.String
				a.AnswerCode = &v
			}
			if num.Valid {
				v := num.Float64
				a.NumericValue = &v
			}
			bundle.CheckinAnswers = append(bundle.CheckinAnswers, a)
		}
		if err := aRows.Err(); err != nil {
			_ = aRows.Close()
			return nil, fmt.Errorf("iterate checkin answers: %w", err)
		}
		_ = aRows.Close()

		rRows, err := r.db.QueryContext(ctx, `
			SELECT rev.id, rev.health_record_id, rev.version, COALESCE(rev.reason, ''),
				rev.previous_payload, rev.new_payload, rev.created_at,
				CASE WHEN rev.actor_account_id = p.owner_account_id THEN $5 ELSE $6 END
			FROM health_record_revisions rev
			JOIN health_records hr ON hr.id = rev.health_record_id
			JOIN profiles p ON p.id = hr.profile_id
			WHERE hr.profile_id = $1::uuid
				AND rev.created_at >= $2 AND rev.created_at < $3
				AND rev.created_at <= $4
			ORDER BY rev.created_at ASC, rev.version ASC
		`, job.ProfileID, rangeStart, dayAfterEnd, job.CutoffAt, RoleOwner, RoleCaregiver)
		if err != nil {
			return nil, fmt.Errorf("export health revisions: %w", err)
		}
		for rRows.Next() {
			var rev ExportedHealthRevision
			var prevRaw, newRaw []byte
			if err := rRows.Scan(&rev.RevisionID, &rev.HealthRecordID, &rev.Version, &rev.Reason, &prevRaw, &newRaw, &rev.CreatedAt, &rev.AuthoredByRole); err != nil {
				_ = rRows.Close()
				return nil, err
			}
			if len(prevRaw) > 0 {
				_ = json.Unmarshal(prevRaw, &rev.PreviousValue)
			}
			if len(newRaw) > 0 {
				_ = json.Unmarshal(newRaw, &rev.NewValue)
			}
			bundle.HealthRevisions = append(bundle.HealthRevisions, rev)
		}
		if err := rRows.Err(); err != nil {
			_ = rRows.Close()
			return nil, fmt.Errorf("iterate health revisions: %w", err)
		}
		_ = rRows.Close()
	}

	bundle.Manifest = ExportManifest{
		SchemaVersion:       ExportSchemaVersion,
		ExportID:            job.ID,
		OwnerProfileID:      job.ProfileID,
		Scope:               job.Scope,
		Format:              job.Format,
		Locale:              job.Locale,
		FromDate:            job.FromDate,
		ToDate:              job.ToDate,
		Timezone:            job.Timezone,
		CutoffAt:            job.CutoffAt.UTC(),
		MedicationCount:     len(bundle.Medications),
		DoseEventCount:      len(bundle.DoseEvents),
		HealthRecordCount:   len(bundle.HealthRecords),
		CheckinAnswerCount:  len(bundle.CheckinAnswers),
		HealthRevisionCount: len(bundle.HealthRevisions),
		Notes:               LocalizeExportDisclaimer(job.Locale),
	}
	return bundle, nil
}

func (r *pgRepository) SaveExportReadyTx(ctx context.Context, exportID string, bundle *ExportBundle, rawJSON []byte, shaHex string, expiresAt, nowUTC time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Export-vs-Delete race guard: never resurrect an artifact if the owner account was locked/deleted mid-flight.
	var userStatus string
	err = tx.QueryRowContext(ctx, `
		SELECT u.status
		FROM privacy_export_jobs j
		JOIN profiles p ON p.id = j.profile_id
		JOIN users u ON u.id = p.owner_account_id
		WHERE j.id = $1::uuid
		FOR UPDATE OF j
	`, exportID).Scan(&userStatus)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("check export owner status: %w", err)
	}
	if errors.Is(err, sql.ErrNoRows) || userStatus != UserStatusActive {
		if _, err := tx.ExecContext(ctx, `
			UPDATE privacy_export_jobs
			SET status = $2, artifact_payload = NULL, artifact_sha256 = '', updated_at = $3
			WHERE id = $1::uuid
		`, exportID, ExportStatusRevoked, nowUTC); err != nil {
			return fmt.Errorf("revoke export on inactive user: %w", err)
		}
		return tx.Commit()
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE privacy_export_jobs
		SET status = $2,
			medication_count = $3,
			dose_event_count = $4,
			health_record_count = $5,
			artifact_payload = $6,
			artifact_sha256 = $7,
			expires_at = $8,
			updated_at = $9,
			completed_at = $9
		WHERE id = $1::uuid AND status = $10
	`, exportID, ExportStatusReady, bundle.Manifest.MedicationCount, bundle.Manifest.DoseEventCount,
		bundle.Manifest.HealthRecordCount, rawJSON, shaHex, expiresAt, nowUTC, ExportStatusProcessing); err != nil {
		return fmt.Errorf("save ready export: %w", err)
	}
	return tx.Commit()
}

func (r *pgRepository) MarkExportFailed(ctx context.Context, exportID, errCode, errMsg string, nowUTC time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE privacy_export_jobs
		SET status = $2, error_code = $3, error_message = $4, updated_at = $5
		WHERE id = $1::uuid AND status IN ($6, $7)
	`, exportID, ExportStatusFailed, errCode, errMsg, nowUTC, ExportStatusQueued, ExportStatusProcessing)
	return err
}

// GetDeletionImpact fetches all 5 impact counts in a single SQL roundtrip.
func (r *pgRepository) GetDeletionImpact(ctx context.Context, accountID string) (*DeletionImpact, error) {
	info, err := r.GetUserAuthInfo(ctx, accountID)
	if err != nil {
		return nil, err
	}
	var out DeletionImpact
	err = r.db.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM profiles WHERE owner_account_id = $1::uuid),
			(SELECT COUNT(*) FROM access_grants WHERE status = $2 AND (owner_account_id = $1::uuid OR grantee_account_id = $1::uuid)),
			(SELECT COUNT(*) FROM family_invitations WHERE status IN ($3, $4) AND inviter_account_id = $1::uuid),
			(SELECT COUNT(*) FROM privacy_export_jobs j JOIN profiles p ON p.id = j.profile_id WHERE p.owner_account_id = $1::uuid AND j.status IN ($5, $6, $7)),
			(SELECT COUNT(*) FROM care_tasks WHERE (status = $8 AND current_assignee_account_id = $1::uuid) OR (status = $9 AND invited_assignee_account_id = $1::uuid))
	`, accountID, authz.GrantStatusActive, inviteStatusPending, inviteStatusAccepted,
		ExportStatusQueued, ExportStatusProcessing, ExportStatusReady,
		taskStatusAssigned, taskStatusPending).Scan(
		&out.OwnedProfilesCount,
		&out.ActiveGrantsCount,
		&out.OpenInvitesCount,
		&out.ActiveExportsCount,
		&out.AssignedTasksCount,
	)
	if err != nil {
		return nil, fmt.Errorf("get deletion impact: %w", err)
	}
	out.RequiresPassword = info.PasswordHash != ""
	out.ConfirmPhraseNeeded = !out.RequiresPassword
	out.UnsyncedWarning = true
	return &out, nil
}

func (r *pgRepository) CreateDeletionRequestTx(ctx context.Context, req DeletionRequest, idempotencyKey, payloadHash string, nowUTC time.Time) (*DeletionReceiptResponse, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()

	accountID := *req.AccountID
	var userStatus string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM users WHERE id = $1::uuid FOR UPDATE`, accountID).Scan(&userStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, ErrAuthRequired
		}
		return nil, false, err
	}

	if raw, hit, err := checkOpTx(ctx, tx, accountID, idempotencyKey, payloadHash); err != nil {
		return nil, false, err
	} else if hit {
		var cached DeletionReceiptResponse
		if err := json.Unmarshal(raw, &cached); err == nil && cached.RequestID != "" {
			return &cached, true, nil
		}
	}

	var activeExists bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM privacy_deletion_requests WHERE account_id = $1::uuid AND status IN ($2, $3))
	`, accountID, DeletionStatusReceived, DeletionStatusProcessing).Scan(&activeExists); err != nil {
		return nil, false, err
	}
	if activeExists {
		return nil, false, ErrDeletionAlreadyExists
	}

	// 1. Insert durable deletion request with atomic 3-store statuses.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO privacy_deletion_requests (
			id, account_id, tracking_code, tracking_token_hash, status,
			store_account_status, store_health_status, store_files_status,
			requested_at, updated_at
		) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $9)
	`, req.ID, accountID, req.TrackingCode, req.TrackingTokenHash, DeletionStatusReceived,
		StoreStatusProcessed, StoreStatusPending, StoreStatusProcessed, nowUTC); err != nil {
		return nil, false, fmt.Errorf("insert deletion request: %w", err)
	}

	// 2. Lock account immediately and revoke all sessions & refresh tokens (Flow 01).
	if _, err := tx.ExecContext(ctx, `UPDATE users SET status = $2, updated_at = $3 WHERE id = $1::uuid`, accountID, UserStatusDisabled, nowUTC); err != nil {
		return nil, false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE user_sessions SET revoked_at = $2 WHERE user_id = $1::uuid AND revoked_at IS NULL`, accountID, nowUTC); err != nil {
		return nil, false, fmt.Errorf("revoke user sessions: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE refresh_tokens SET revoked_at = $2 WHERE user_id = $1::uuid AND revoked_at IS NULL`, accountID, nowUTC); err != nil {
		return nil, false, fmt.Errorf("revoke refresh tokens: %w", err)
	}

	// 3. Revoke all active grants (both directions) and cancel open invitations (Flow 07),
	// including unclaimed PENDING invitations addressed to the deleted user's email.
	if _, err := tx.ExecContext(ctx, `
		UPDATE access_grants
		SET status = $4, revoked_at = $2, revoked_by_account_id = $1::uuid, version = version + 1, updated_at = $2
		WHERE status = $3 AND (owner_account_id = $1::uuid OR grantee_account_id = $1::uuid)
	`, accountID, nowUTC, authz.GrantStatusActive, grantStatusRevoked); err != nil {
		return nil, false, fmt.Errorf("revoke access grants: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE family_invitations
		SET status = $3, resolved_at = $2, version = version + 1, updated_at = $2
		WHERE status IN ($4, $5)
			AND (
				inviter_account_id = $1::uuid
				OR claimed_by_account_id = $1::uuid
				OR recipient_email = (SELECT LOWER(email) FROM users WHERE id = $1::uuid AND email IS NOT NULL)
			)
	`, accountID, nowUTC, inviteStatusCanceled, inviteStatusPending, inviteStatusAccepted); err != nil {
		return nil, false, fmt.Errorf("cancel open invitations: %w", err)
	}

	// 4. Notify dependent modules atomically (e.g. Flow 11 caretask.OnAccountLockedTx writes timeline events).
	for _, hook := range r.accountLockedHook {
		if hook == nil {
			continue
		}
		if err := hook(ctx, tx, accountID, nowUTC); err != nil {
			return nil, false, fmt.Errorf("account locked hook: %w", err)
		}
	}

	// 5. Immediately revoke & wipe all export artifacts for profiles owned by this account (Flow 10).
	if _, err := tx.ExecContext(ctx, `
		UPDATE privacy_export_jobs j
		SET status = $2, artifact_payload = NULL, artifact_sha256 = '', updated_at = $3
		FROM profiles p
		WHERE j.profile_id = p.id
			AND p.owner_account_id = $1::uuid
			AND j.status IN ($4, $5, $6)
	`, accountID, ExportStatusRevoked, nowUTC, ExportStatusQueued, ExportStatusProcessing, ExportStatusReady); err != nil {
		return nil, false, fmt.Errorf("revoke export jobs: %w", err)
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	receipt := &DeletionReceiptResponse{
		OperationID:  opID,
		RequestID:    req.ID,
		TrackingCode: req.TrackingCode,
		Status:       DeletionStatusReceived,
		Stores: StoreStatusView{
			Account: StoreStatusProcessed,
			Health:  StoreStatusPending,
			Files:   StoreStatusProcessed,
		},
		RequestedAt: nowUTC,
	}
	if err := saveOpTx(ctx, tx, accountID, "", opID, CommandCreateDeletionRequest, payloadHash, receipt); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return receipt, false, nil
}

func (r *pgRepository) LookupDeletionByTrackingCode(ctx context.Context, trackingCode string) (*DeletionRequest, error) {
	var (
		d           DeletionRequest
		completedAt sql.NullTime
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT id, tracking_code, tracking_token_hash, status,
			store_account_status, store_health_status, store_files_status,
			error_code, error_message, requested_at, updated_at, completed_at
		FROM privacy_deletion_requests
		WHERE tracking_code = $1
	`, strings.ToUpper(strings.TrimSpace(trackingCode))).Scan(
		&d.ID, &d.TrackingCode, &d.TrackingTokenHash, &d.Status,
		&d.StoreAccountStatus, &d.StoreHealthStatus, &d.StoreFilesStatus,
		&d.ErrorCode, &d.ErrorMessage, &d.RequestedAt, &d.UpdatedAt, &completedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lookup deletion request: %w", err)
	}
	if completedAt.Valid {
		v := completedAt.Time
		d.CompletedAt = &v
	}
	return &d, nil
}

// ExecuteAccountPurge runs inside the background worker to purge all owned health/medication data
// (explicitly deleting dose_occurrences before profiles to respect fk_dose_occurrences_schedule_revision ON DELETE RESTRICT)
// and anonymize PII on users into a deleted tombstone (preserving caregiver history on OTHER users' profiles).
func (r *pgRepository) ExecuteAccountPurge(ctx context.Context, requestID, accountID string, nowUTC time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Roll back tx before updating the request row on a separate connection to prevent self-deadlock on the row lock.
	failPurge := func(code string, cause error) error {
		_ = tx.Rollback()
		return r.markDeletionFailed(ctx, requestID, code, cause.Error(), nowUTC)
	}

	if _, err := tx.ExecContext(ctx, `UPDATE privacy_deletion_requests SET status = $2, updated_at = $3 WHERE id = $1::uuid`, requestID, DeletionStatusProcessing, nowUTC); err != nil {
		return failPurge("MARK_PROCESSING_FAILED", err)
	}

	// Avoid fk_dose_occurrences_schedule_revision ON DELETE RESTRICT when cascading profile deletion.
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM dose_occurrences
		WHERE profile_id IN (SELECT id FROM profiles WHERE owner_account_id = $1::uuid)
	`, accountID); err != nil {
		return failPurge("PURGE_OCCURRENCES_FAILED", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM profiles WHERE owner_account_id = $1::uuid`, accountID); err != nil {
		return failPurge("PURGE_PROFILES_FAILED", err)
	}

	// Wipe email/phone OTP requests BEFORE clearing users.email / users.phone.
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM otp_requests
		WHERE LOWER(identifier) IN (
			SELECT LOWER(email) FROM users WHERE id = $1::uuid AND email IS NOT NULL
			UNION
			SELECT phone FROM users WHERE id = $1::uuid AND phone IS NOT NULL
		)
	`, accountID); err != nil {
		return failPurge("PURGE_OTP_FAILED", err)
	}

	// Wipe cached command response JSONB receipts so zero health/medication payloads remain on the tombstone user.
	if _, err := tx.ExecContext(ctx, `DELETE FROM operations WHERE actor_account_id = $1::uuid`, accountID); err != nil {
		return failPurge("PURGE_OPERATIONS_FAILED", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM social_accounts WHERE user_id = $1::uuid`, accountID); err != nil {
		return failPurge("PURGE_SOCIAL_FAILED", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM device_registrations WHERE account_id = $1::uuid`, accountID); err != nil {
		return failPurge("PURGE_DEVICES_FAILED", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_sessions WHERE user_id = $1::uuid`, accountID); err != nil {
		return failPurge("PURGE_SESSIONS_FAILED", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM refresh_tokens WHERE user_id = $1::uuid`, accountID); err != nil {
		return failPurge("PURGE_TOKENS_FAILED", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM care_task_reminder_preferences WHERE account_id = $1::uuid`, accountID); err != nil {
		return failPurge("PURGE_CARE_PREFS_FAILED", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM reminder_preferences WHERE account_id = $1::uuid`, accountID); err != nil {
		return failPurge("PURGE_REMINDER_PREFS_FAILED", err)
	}

	// Keep a zero-PII tombstone row so restore/backup reconciliation never resurrects a deleted account.
	if _, err := tx.ExecContext(ctx, `
		UPDATE users
		SET full_name = NULL, email = NULL, phone = NULL, password_hash = NULL,
			email_verified_at = NULL, first_setup_completed = FALSE, status = $2, updated_at = $3
		WHERE id = $1::uuid
	`, accountID, UserStatusDeleted, nowUTC); err != nil {
		return failPurge("ANONYMIZE_USER_FAILED", err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE privacy_deletion_requests
		SET status = $2, store_account_status = $3, store_health_status = $3, store_files_status = $3,
			error_code = '', error_message = '', updated_at = $4, completed_at = $4
		WHERE id = $1::uuid
	`, requestID, DeletionStatusCompleted, StoreStatusProcessed, nowUTC); err != nil {
		return failPurge("COMPLETE_DELETION_FAILED", err)
	}
	if err := tx.Commit(); err != nil {
		return r.markDeletionFailed(ctx, requestID, "COMMIT_PURGE_FAILED", err.Error(), nowUTC)
	}
	return nil
}

func (r *pgRepository) markDeletionFailed(ctx context.Context, requestID, code, msg string, nowUTC time.Time) error {
	_, _ = r.db.ExecContext(ctx, `
		UPDATE privacy_deletion_requests
		SET status = $2, store_health_status = $3, error_code = $4, error_message = $5, updated_at = $6
		WHERE id = $1::uuid
	`, requestID, DeletionStatusFailed, StoreStatusFailed, code, msg, nowUTC)
	return fmt.Errorf("%s: %s", code, msg)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
