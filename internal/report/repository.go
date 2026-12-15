package report

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"healthmata/pkg/id"
)

// Repository defines PostgreSQL persistence for Flow 12 report jobs and AI narrative generations.
type Repository interface {
	CreateReportJobTx(ctx context.Context, job ReportJob, idempotencyKey, payloadHash string) (*ReportJob, string, bool, error)
	GetReportJob(ctx context.Context, profileID, reportID string) (*ReportJob, error)
	ListReportJobs(ctx context.Context, profileID string, cursorTime *time.Time, cursorID string, limit int) ([]ReportSummaryItem, *string, bool, error)
	ClaimReportJob(ctx context.Context, reportID string, staleBefore, nowUTC time.Time) (*ReportJob, bool, error)
	MarkJobValidating(ctx context.Context, reportID string, nowUTC time.Time) error
	SaveGenerationAndMarkReadyTx(ctx context.Context, gen AIReportGeneration, nowUTC time.Time) error
	SaveGeneration(ctx context.Context, gen AIReportGeneration) error
	MarkJobFailed(ctx context.Context, reportID, errCode, errMsg string, nowUTC time.Time) error
	ResetJobForRetryTx(ctx context.Context, actorID, profileID, reportID, idempotencyKey, payloadHash string, staleBefore, nowUTC time.Time) (*ReportJob, string, bool, error)
	GetGeneration(ctx context.Context, reportID, loc string) (*AIReportGeneration, error)
	ListStaleOrQueuedJobs(ctx context.Context, staleBefore time.Time, limit int) ([]ReportJob, error)
}

type pgReportRepository struct {
	db *sql.DB
}

// NewRepository constructs a PostgreSQL-backed report Repository.
func NewRepository(db *sql.DB) Repository {
	return &pgReportRepository{db: db}
}

// EncodeCursor encodes (created_at, id) into an opaque URL-safe cursor.
func EncodeCursor(t time.Time, idVal string) string {
	raw := fmt.Sprintf("%s|%s", t.UTC().Format(time.RFC3339Nano), idVal)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeCursor decodes an opaque cursor back into (created_at, id).
func DecodeCursor(cursor string) (*time.Time, string, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(cursor))
	if err != nil {
		return nil, "", fmt.Errorf("%w: invalid cursor", ErrValidationFailed)
	}
	parts := strings.SplitN(string(decoded), "|", 2)
	if len(parts) != 2 || !id.IsValidUUID(parts[1]) {
		return nil, "", fmt.Errorf("%w: invalid cursor", ErrValidationFailed)
	}
	parsedTime, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return nil, "", fmt.Errorf("%w: invalid cursor timestamp", ErrValidationFailed)
	}
	t := parsedTime.UTC()
	return &t, parts[1], nil
}

func (r *pgReportRepository) CreateReportJobTx(ctx context.Context, job ReportJob, idempotencyKey, payloadHash string) (*ReportJob, string, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", false, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var lockedProfileID string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM profiles WHERE id = $1 FOR UPDATE`, job.ProfileID).Scan(&lockedProfileID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", false, ErrNotFound
		}
		return nil, "", false, fmt.Errorf("lock profile: %w", err)
	}

	if strings.TrimSpace(idempotencyKey) != "" {
		const opQ = `SELECT payload_hash, response_payload FROM operations WHERE actor_account_id = $1 AND id = $2`
		var existingHash string
		var raw []byte
		err := tx.QueryRowContext(ctx, opQ, job.ActorAccountID, idempotencyKey).Scan(&existingHash, &raw)
		if err == nil {
			if existingHash != payloadHash {
				return nil, "", false, ErrOperationKeyReused
			}
			var ref CreateReportAcceptedResponse
			if err := json.Unmarshal(raw, &ref); err == nil && ref.ReportID != "" {
				existingJob, err := loadReportJobQuerier(ctx, tx, job.ProfileID, ref.ReportID)
				if err != nil {
					return nil, "", false, err
				}
				if err := tx.Commit(); err != nil {
					return nil, "", false, err
				}
				return existingJob, ref.OperationID, true, nil
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, "", false, fmt.Errorf("lookup operation: %w", err)
		}
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}

	snapJSON, err := json.Marshal(job.Snapshot)
	if err != nil {
		return nil, "", false, err
	}
	srcJSON, err := json.Marshal(job.SourceIDs)
	if err != nil {
		return nil, "", false, err
	}

	const ins = `
		INSERT INTO report_jobs (
			id, profile_id, actor_account_id, period_days, from_date, to_date, timezone, default_locale,
			include_health, include_medication, status, snapshot_payload, source_ids, version, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, 1, $14, $14)
	`
	if _, err := tx.ExecContext(ctx, ins,
		job.ID, job.ProfileID, job.ActorAccountID, job.PeriodDays, job.FromDate, job.ToDate,
		job.Timezone, job.DefaultLocale, job.IncludeHealth, job.IncludeMedication,
		StatusQueued, snapJSON, srcJSON, job.CreatedAt,
	); err != nil {
		return nil, "", false, fmt.Errorf("insert report_job: %w", err)
	}

	opPayload, _ := json.Marshal(CreateReportAcceptedResponse{
		OperationID: opID,
		ReportID:    job.ID,
		ProfileID:   job.ProfileID,
		Status:      StatusQueued,
		PeriodDays:  job.PeriodDays,
		FromDate:    job.FromDate,
		ToDate:      job.ToDate,
		Locale:      job.DefaultLocale,
	})
	const insOp = `
		INSERT INTO operations (id, actor_account_id, resource_scope, command_type, payload_hash, status, response_payload)
		VALUES ($1, $2, $3, $4, $5, 'SUCCEEDED', $6)
		ON CONFLICT (actor_account_id, id) DO NOTHING
	`
	if _, err := tx.ExecContext(ctx, insOp, opID, job.ActorAccountID, OperationScopeReport, CommandCreateReport, payloadHash, opPayload); err != nil {
		return nil, "", false, fmt.Errorf("insert operation: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, "", false, err
	}
	job.Status = StatusQueued
	job.Version = 1
	return &job, opID, false, nil
}

func loadReportJobQuerier(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, profileID, reportID string) (*ReportJob, error) {
	const sel = `
		SELECT id, profile_id, actor_account_id, period_days, from_date, to_date, timezone, default_locale,
			include_health, include_medication, status, snapshot_payload::text, source_ids::text,
			error_code, error_message, version, created_at, updated_at, completed_at
		FROM report_jobs
		WHERE id = $1 AND profile_id = $2
	`
	var j ReportJob
	var snapRaw, srcRaw string
	err := q.QueryRowContext(ctx, sel, reportID, profileID).Scan(
		&j.ID, &j.ProfileID, &j.ActorAccountID, &j.PeriodDays, &j.FromDate, &j.ToDate,
		&j.Timezone, &j.DefaultLocale, &j.IncludeHealth, &j.IncludeMedication,
		&j.Status, &snapRaw, &srcRaw, &j.ErrorCode, &j.ErrorMessage,
		&j.Version, &j.CreatedAt, &j.UpdatedAt, &j.CompletedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query report_job: %w", err)
	}
	if err := json.Unmarshal([]byte(snapRaw), &j.Snapshot); err != nil {
		return nil, fmt.Errorf("decode snapshot_payload: %w", err)
	}
	_ = json.Unmarshal([]byte(srcRaw), &j.SourceIDs)
	return &j, nil
}

func (r *pgReportRepository) GetReportJob(ctx context.Context, profileID, reportID string) (*ReportJob, error) {
	return loadReportJobQuerier(ctx, r.db, profileID, reportID)
}

func (r *pgReportRepository) ListReportJobs(ctx context.Context, profileID string, cursorTime *time.Time, cursorID string, limit int) ([]ReportSummaryItem, *string, bool, error) {
	args := []any{profileID}
	conds := []string{"profile_id = $1"}
	if cursorTime != nil && cursorID != "" {
		args = append(args, *cursorTime, cursorID)
		conds = append(conds, fmt.Sprintf("(created_at, id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	args = append(args, limit+1)
	q := fmt.Sprintf(`
		SELECT id, period_days, from_date, to_date, status, default_locale,
			include_health, include_medication, created_at, completed_at
		FROM report_jobs
		WHERE %s
		ORDER BY created_at DESC, id DESC
		LIMIT $%d
	`, strings.Join(conds, " AND "), len(args))

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, nil, false, fmt.Errorf("list report jobs: %w", err)
	}
	defer rows.Close()

	items := make([]ReportSummaryItem, 0, limit)
	for rows.Next() {
		var it ReportSummaryItem
		if err := rows.Scan(
			&it.ReportID, &it.PeriodDays, &it.FromDate, &it.ToDate, &it.Status,
			&it.DefaultLocale, &it.IncludeHealth, &it.IncludeMedication, &it.CreatedAt, &it.CompletedAt,
		); err != nil {
			return nil, nil, false, fmt.Errorf("scan report summary: %w", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, false, err
	}

	hasMore := false
	var nextCursor *string
	if len(items) > limit {
		hasMore = true
		items = items[:limit]
		last := items[len(items)-1]
		c := EncodeCursor(last.CreatedAt, last.ReportID)
		nextCursor = &c
	}
	return items, nextCursor, hasMore, nil
}

func (r *pgReportRepository) ClaimReportJob(ctx context.Context, reportID string, staleBefore, nowUTC time.Time) (*ReportJob, bool, error) {
	const upd = `
		UPDATE report_jobs
		SET status = $1, updated_at = $2
		WHERE id = $3
			AND (status = $4 OR (status IN ($5, $6) AND updated_at < $7))
		RETURNING id, profile_id, actor_account_id, period_days, from_date, to_date, timezone, default_locale,
			include_health, include_medication, status, snapshot_payload::text, source_ids::text,
			error_code, error_message, version, created_at, updated_at, completed_at
	`
	var j ReportJob
	var snapRaw, srcRaw string
	err := r.db.QueryRowContext(ctx, upd,
		StatusGenerating, nowUTC, reportID,
		StatusQueued, StatusGenerating, StatusValidating, staleBefore,
	).Scan(
		&j.ID, &j.ProfileID, &j.ActorAccountID, &j.PeriodDays, &j.FromDate, &j.ToDate,
		&j.Timezone, &j.DefaultLocale, &j.IncludeHealth, &j.IncludeMedication,
		&j.Status, &snapRaw, &srcRaw, &j.ErrorCode, &j.ErrorMessage,
		&j.Version, &j.CreatedAt, &j.UpdatedAt, &j.CompletedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("claim report job: %w", err)
	}
	if err := json.Unmarshal([]byte(snapRaw), &j.Snapshot); err != nil {
		return nil, false, err
	}
	_ = json.Unmarshal([]byte(srcRaw), &j.SourceIDs)
	return &j, true, nil
}

func (r *pgReportRepository) MarkJobValidating(ctx context.Context, reportID string, nowUTC time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE report_jobs SET status = $1, updated_at = $2 WHERE id = $3`, StatusValidating, nowUTC, reportID)
	return err
}

func (r *pgReportRepository) SaveGeneration(ctx context.Context, gen AIReportGeneration) error {
	secJSON, err := json.Marshal(gen.Sections)
	if err != nil {
		return err
	}
	valJSON, err := json.Marshal(gen.Validation)
	if err != nil {
		return err
	}
	const ins = `
		INSERT INTO ai_report_generations (
			id, report_id, locale, generation_source, model_version, prompt_version, schema_version,
			input_hash, sections_payload, validation_result, created_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (report_id, locale) DO UPDATE SET
			generation_source = EXCLUDED.generation_source,
			model_version = EXCLUDED.model_version,
			prompt_version = EXCLUDED.prompt_version,
			schema_version = EXCLUDED.schema_version,
			input_hash = EXCLUDED.input_hash,
			sections_payload = EXCLUDED.sections_payload,
			validation_result = EXCLUDED.validation_result,
			created_at = EXCLUDED.created_at
	`
	_, err = r.db.ExecContext(ctx, ins,
		gen.ID, gen.ReportID, gen.Locale, gen.GenerationSource, gen.ModelVersion,
		gen.PromptVersion, gen.SchemaVersion, gen.InputHash, secJSON, valJSON, gen.CreatedAt,
	)
	return err
}

func (r *pgReportRepository) SaveGenerationAndMarkReadyTx(ctx context.Context, gen AIReportGeneration, nowUTC time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	secJSON, err := json.Marshal(gen.Sections)
	if err != nil {
		return err
	}
	valJSON, err := json.Marshal(gen.Validation)
	if err != nil {
		return err
	}
	const insGen = `
		INSERT INTO ai_report_generations (
			id, report_id, locale, generation_source, model_version, prompt_version, schema_version,
			input_hash, sections_payload, validation_result, created_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (report_id, locale) DO UPDATE SET
			generation_source = EXCLUDED.generation_source,
			model_version = EXCLUDED.model_version,
			prompt_version = EXCLUDED.prompt_version,
			schema_version = EXCLUDED.schema_version,
			input_hash = EXCLUDED.input_hash,
			sections_payload = EXCLUDED.sections_payload,
			validation_result = EXCLUDED.validation_result,
			created_at = EXCLUDED.created_at
	`
	if _, err := tx.ExecContext(ctx, insGen,
		gen.ID, gen.ReportID, gen.Locale, gen.GenerationSource, gen.ModelVersion,
		gen.PromptVersion, gen.SchemaVersion, gen.InputHash, secJSON, valJSON, gen.CreatedAt,
	); err != nil {
		return fmt.Errorf("save ai generation: %w", err)
	}

	const updJob = `
		UPDATE report_jobs
		SET status = $1, error_code = '', error_message = '', updated_at = $2, completed_at = COALESCE(completed_at, $2)
		WHERE id = $3
	`
	if _, err := tx.ExecContext(ctx, updJob, StatusReady, nowUTC, gen.ReportID); err != nil {
		return fmt.Errorf("mark report ready: %w", err)
	}
	return tx.Commit()
}

func (r *pgReportRepository) MarkJobFailed(ctx context.Context, reportID, errCode, errMsg string, nowUTC time.Time) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE report_jobs SET status = $1, error_code = $2, error_message = $3, updated_at = $4 WHERE id = $5`,
		StatusFailed, errCode, errMsg, nowUTC, reportID,
	)
	return err
}

func (r *pgReportRepository) ResetJobForRetryTx(ctx context.Context, actorID, profileID, reportID, idempotencyKey, payloadHash string, staleBefore, nowUTC time.Time) (*ReportJob, string, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", false, err
	}
	defer func() { _ = tx.Rollback() }()

	trimmedKey := strings.TrimSpace(idempotencyKey)
	if trimmedKey != "" {
		const opQ = `SELECT payload_hash, response_payload FROM operations WHERE actor_account_id = $1 AND id = $2`
		var existingHash string
		var raw []byte
		err := tx.QueryRowContext(ctx, opQ, actorID, trimmedKey).Scan(&existingHash, &raw)
		if err == nil {
			if existingHash != payloadHash {
				return nil, "", false, ErrOperationKeyReused
			}
			var ref CreateReportAcceptedResponse
			if err := json.Unmarshal(raw, &ref); err == nil && ref.ReportID != "" {
				existingJob, err := loadReportJobQuerier(ctx, tx, profileID, ref.ReportID)
				if err != nil {
					return nil, "", false, err
				}
				if err := tx.Commit(); err != nil {
					return nil, "", false, err
				}
				return existingJob, ref.OperationID, true, nil
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, "", false, fmt.Errorf("lookup retry operation: %w", err)
		}
	}

	const lockQ = `SELECT status, updated_at FROM report_jobs WHERE id = $1 AND profile_id = $2 FOR UPDATE`
	var status string
	var updatedAt time.Time
	err = tx.QueryRowContext(ctx, lockQ, reportID, profileID).Scan(&status, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, ErrNotFound
	}
	if err != nil {
		return nil, "", false, err
	}
	isStale := (status == StatusGenerating || status == StatusValidating || status == StatusQueued) && updatedAt.Before(staleBefore)
	if status != StatusFailed && !isStale {
		return nil, "", false, ErrRetryNotAllowed
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE report_jobs SET status = $1, error_code = '', error_message = '', version = version + 1, updated_at = $2 WHERE id = $3`,
		StatusQueued, nowUTC, reportID,
	); err != nil {
		return nil, "", false, err
	}
	job, err := loadReportJobQuerier(ctx, tx, profileID, reportID)
	if err != nil {
		return nil, "", false, err
	}

	opID := trimmedKey
	if opID == "" {
		opID = id.NewUUID()
	}
	opPayload, _ := json.Marshal(CreateReportAcceptedResponse{
		OperationID: opID,
		ReportID:    job.ID,
		ProfileID:   job.ProfileID,
		Status:      job.Status,
		PeriodDays:  job.PeriodDays,
		FromDate:    job.FromDate,
		ToDate:      job.ToDate,
		Locale:      job.DefaultLocale,
	})
	const insOp = `
		INSERT INTO operations (id, actor_account_id, resource_scope, command_type, payload_hash, status, response_payload)
		VALUES ($1, $2, $3, $4, $5, 'SUCCEEDED', $6)
		ON CONFLICT (actor_account_id, id) DO NOTHING
	`
	if _, err := tx.ExecContext(ctx, insOp, opID, actorID, OperationScopeReport, CommandRetryReport, payloadHash, opPayload); err != nil {
		return nil, "", false, fmt.Errorf("insert retry operation: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, "", false, err
	}
	return job, opID, false, nil
}

func (r *pgReportRepository) GetGeneration(ctx context.Context, reportID, loc string) (*AIReportGeneration, error) {
	const sel = `
		SELECT id, report_id, locale, generation_source, model_version, prompt_version, schema_version,
			input_hash, sections_payload::text, validation_result::text, created_at
		FROM ai_report_generations
		WHERE report_id = $1 AND locale = $2
	`
	var gen AIReportGeneration
	var secRaw, valRaw string
	err := r.db.QueryRowContext(ctx, sel, reportID, loc).Scan(
		&gen.ID, &gen.ReportID, &gen.Locale, &gen.GenerationSource, &gen.ModelVersion,
		&gen.PromptVersion, &gen.SchemaVersion, &gen.InputHash, &secRaw, &valRaw, &gen.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ai generation: %w", err)
	}
	if err := json.Unmarshal([]byte(secRaw), &gen.Sections); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(valRaw), &gen.Validation)
	return &gen, nil
}

func (r *pgReportRepository) ListStaleOrQueuedJobs(ctx context.Context, staleBefore time.Time, limit int) ([]ReportJob, error) {
	const sel = `
		SELECT id, profile_id, default_locale
		FROM report_jobs
		WHERE status = $1 OR (status IN ($2, $3) AND updated_at < $4)
		ORDER BY created_at ASC
		LIMIT $5
	`
	rows, err := r.db.QueryContext(ctx, sel, StatusQueued, StatusGenerating, StatusValidating, staleBefore, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []ReportJob
	for rows.Next() {
		var j ReportJob
		if err := rows.Scan(&j.ID, &j.ProfileID, &j.DefaultLocale); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}
