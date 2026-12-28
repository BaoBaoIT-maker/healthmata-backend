package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"healthmata/internal/medication/dto"
	mederrors "healthmata/internal/medication/errors"
	"healthmata/internal/medication/model"
)

// MedicationRepository abstracts all database persistence for the medication module.
type MedicationRepository interface {
	FindProfileByID(ctx context.Context, profileID string) (*model.Profile, error)
	CreateProfile(ctx context.Context, profile *model.Profile) error
	GetOperation(ctx context.Context, actorAccountID, operationID string) (*model.Operation, error)
	CreateScheduleTx(
		ctx context.Context,
		op *model.Operation,
		schedule *model.MedicationSchedule,
		rev *model.ScheduleRevision,
		occurrences []model.DoseOccurrence,
	) error
	FindScheduleDetail(ctx context.Context, profileID, scheduleID string) (*dto.ScheduleDetailResponse, error)
	ListSchedulesByProfile(ctx context.Context, profileID string, statusFilter string, offset, limit int) ([]dto.ScheduleDetailResponse, int, error)
	UpdateScheduleStatus(ctx context.Context, scheduleID, status string) error
	UpdateScheduleTx(
		ctx context.Context,
		op *model.Operation,
		scheduleID, profileID string,
		expectedVersion int,
		newRev *model.ScheduleRevision,
		newOccurrences []model.DoseOccurrence,
		effectiveAt time.Time,
	) error
	StopScheduleTx(
		ctx context.Context,
		op *model.Operation,
		scheduleID, profileID string,
		expectedVersion int,
		newRev *model.ScheduleRevision,
		effectiveAt time.Time,
	) error
}

type pgMedicationRepository struct {
	db *sql.DB
}

// NewMedicationRepository constructs a PostgreSQL-backed MedicationRepository.
func NewMedicationRepository(db *sql.DB) MedicationRepository {
	return &pgMedicationRepository{db: db}
}

func (r *pgMedicationRepository) FindProfileByID(ctx context.Context, profileID string) (*model.Profile, error) {
	if !model.IsValidUUID(profileID) {
		return nil, mederrors.ErrProfileNotFound
	}
	query := `
		SELECT id, owner_account_id, display_name, timezone, created_at, updated_at
		FROM profiles
		WHERE id = $1
	`
	var p model.Profile
	err := r.db.QueryRowContext(ctx, query, profileID).Scan(
		&p.ID,
		&p.OwnerAccountID,
		&p.DisplayName,
		&p.Timezone,
		&p.CreatedAt,
		&p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, mederrors.ErrProfileNotFound
		}
		return nil, fmt.Errorf("find profile failed: %w", err)
	}
	return &p, nil
}

func (r *pgMedicationRepository) CreateProfile(ctx context.Context, profile *model.Profile) error {
	query := `
		INSERT INTO profiles (id, owner_account_id, display_name, timezone, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`
	_, err := r.db.ExecContext(ctx, query,
		profile.ID,
		profile.OwnerAccountID,
		profile.DisplayName,
		profile.Timezone,
		profile.CreatedAt,
		profile.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("create profile failed: %w", err)
	}
	return nil
}

func (r *pgMedicationRepository) GetOperation(ctx context.Context, actorAccountID, operationID string) (*model.Operation, error) {
	query := `
		SELECT id, actor_account_id, profile_id, resource_scope, command_type, payload_hash, status, response_payload, created_at
		FROM operations
		WHERE actor_account_id = $1 AND id = $2
	`
	var op model.Operation
	var profileID sql.NullString
	err := r.db.QueryRowContext(ctx, query, actorAccountID, operationID).Scan(
		&op.ID,
		&op.ActorAccountID,
		&profileID,
		&op.ResourceScope,
		&op.CommandType,
		&op.PayloadHash,
		&op.Status,
		&op.ResponsePayload,
		&op.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil // Operation not found
		}
		return nil, fmt.Errorf("get operation failed: %w", err)
	}
	if profileID.Valid {
		v := profileID.String
		op.ProfileID = &v
	}
	return &op, nil
}

func lockProfileRowTx(ctx context.Context, tx *sql.Tx, profileID string) error {
	var lockedID string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM profiles WHERE id = $1::uuid FOR UPDATE`, profileID).Scan(&lockedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return mederrors.ErrProfileNotFound
		}
		return fmt.Errorf("lock profile failed: %w", err)
	}
	return nil
}

func checkOperationReplayTx(ctx context.Context, tx *sql.Tx, op *model.Operation) (bool, error) {
	if op == nil {
		return false, nil
	}
	var existingHash string
	var existingPayload []byte
	err := tx.QueryRowContext(ctx, `
		SELECT payload_hash, response_payload
		FROM operations
		WHERE actor_account_id = $1::uuid AND id = $2
	`, op.ActorAccountID, op.ID).Scan(&existingHash, &existingPayload)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check operation inside tx failed: %w", err)
	}
	if existingHash != op.PayloadHash {
		return true, mederrors.ErrOperationKeyReused
	}
	// Overwrite op.ResponsePayload so the caller returns the exact committed result (no phantom schedule_id).
	op.ResponsePayload = existingPayload
	return true, nil
}

func insertOperationTx(ctx context.Context, tx *sql.Tx, op *model.Operation, profileID string) error {
	if op == nil {
		return nil
	}
	var profileArg any
	if profileID != "" {
		profileArg = profileID
	} else if op.ProfileID != nil && *op.ProfileID != "" {
		profileArg = *op.ProfileID
	}
	const opQuery = `
		INSERT INTO operations (
			id, actor_account_id, profile_id, resource_scope, command_type,
			payload_hash, status, response_payload, created_at
		) VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9)
	`
	if _, err := tx.ExecContext(ctx, opQuery,
		op.ID,
		op.ActorAccountID,
		profileArg,
		op.ResourceScope,
		op.CommandType,
		op.PayloadHash,
		op.Status,
		op.ResponsePayload,
		op.CreatedAt,
	); err != nil {
		return fmt.Errorf("insert operation failed: %w", err)
	}
	return nil
}

func (r *pgMedicationRepository) CreateScheduleTx(
	ctx context.Context,
	op *model.Operation,
	schedule *model.MedicationSchedule,
	rev *model.ScheduleRevision,
	occurrences []model.DoseOccurrence,
) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction failed: %w", err)
	}
	defer tx.Rollback()

	// 0. Serialize concurrent mutations on the profile row, then re-check idempotency inside the transaction.
	if err := lockProfileRowTx(ctx, tx, schedule.ProfileID); err != nil {
		return err
	}
	if replayed, err := checkOperationReplayTx(ctx, tx, op); err != nil {
		return err
	} else if replayed {
		return nil
	}

	// 1. Insert medication_schedules
	scheduleQuery := `
		INSERT INTO medication_schedules (id, profile_id, current_version, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`
	if _, err := tx.ExecContext(ctx, scheduleQuery,
		schedule.ID,
		schedule.ProfileID,
		schedule.CurrentVersion,
		schedule.Status,
		schedule.CreatedAt,
		schedule.UpdatedAt,
	); err != nil {
		return fmt.Errorf("insert schedule failed: %w", err)
	}

	// 2. Insert schedule_revisions
	revQuery := `
		INSERT INTO schedule_revisions (
			id, schedule_id, version, effective_at, medication_name,
			instructions, recurrence_type, recurrence_rule, timezone,
			actor_account_id, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`
	if _, err := tx.ExecContext(ctx, revQuery,
		rev.ID,
		rev.ScheduleID,
		rev.Version,
		rev.EffectiveAt,
		rev.MedicationName,
		rev.Instructions,
		rev.RecurrenceType,
		rev.RecurrenceRule,
		rev.Timezone,
		rev.ActorAccountID,
		rev.CreatedAt,
	); err != nil {
		return fmt.Errorf("insert schedule revision failed: %w", err)
	}

	// 3. Batch insert dose_occurrences in a single multi-row statement per chunk
	if err := batchInsertDoseOccurrencesTx(ctx, tx, occurrences); err != nil {
		return err
	}

	// 4. Insert operation record (if operation provided)
	if err := insertOperationTx(ctx, tx, op, schedule.ProfileID); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction failed: %w", err)
	}

	return nil
}

func (r *pgMedicationRepository) FindScheduleDetail(ctx context.Context, profileID, scheduleID string) (*dto.ScheduleDetailResponse, error) {
	if !model.IsValidUUID(profileID) || !model.IsValidUUID(scheduleID) {
		return nil, mederrors.ErrScheduleNotFound
	}
	query := `
		SELECT 
			s.id,
			s.profile_id,
			s.status,
			s.current_version,
			s.created_at,
			s.updated_at,
			r.medication_name,
			r.instructions,
			r.recurrence_rule,
			r.timezone,
			r.effective_at
		FROM medication_schedules s
		INNER JOIN schedule_revisions r 
			ON r.schedule_id = s.id AND r.version = s.current_version
		WHERE s.id = $1 AND s.profile_id = $2
	`
	var (
		sID, pID, status, medName, instructions, tz string
		version                                     int
		createdAt, updatedAt, effectiveAt           time.Time
		recRuleBytes                                []byte
	)

	err := r.db.QueryRowContext(ctx, query, scheduleID, profileID).Scan(
		&sID,
		&pID,
		&status,
		&version,
		&createdAt,
		&updatedAt,
		&medName,
		&instructions,
		&recRuleBytes,
		&tz,
		&effectiveAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, mederrors.ErrScheduleNotFound
		}
		return nil, fmt.Errorf("find schedule detail failed: %w", err)
	}

	var recRule dto.RecurrenceRule
	if err := json.Unmarshal(recRuleBytes, &recRule); err != nil {
		return nil, fmt.Errorf("unmarshal recurrence rule failed: %w", err)
	}

	return &dto.ScheduleDetailResponse{
		ScheduleID:     sID,
		ProfileID:      pID,
		Status:         status,
		Version:        version,
		MedicationName: medName,
		Instructions:   instructions,
		Recurrence:     recRule,
		EffectivePeriod: dto.EffectivePeriod{
			StartDate: recRule.StartDate,
			EndDate:   recRule.EndDate,
		},
		Timezone:       tz,
		EffectiveAt:    effectiveAt.UTC().Format(time.RFC3339),
		CreatedAt:      createdAt.UTC().Format(time.RFC3339),
		UpdatedAt:      updatedAt.UTC().Format(time.RFC3339),
	}, nil
}

func (r *pgMedicationRepository) UpdateScheduleStatus(ctx context.Context, scheduleID, status string) error {
	if !model.IsValidUUID(scheduleID) {
		return mederrors.ErrScheduleNotFound
	}
	query := `
		UPDATE medication_schedules
		SET status = $1, updated_at = CURRENT_TIMESTAMP
		WHERE id = $2
	`
	res, err := r.db.ExecContext(ctx, query, status, scheduleID)
	if err != nil {
		return fmt.Errorf("update schedule status failed: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return mederrors.ErrScheduleNotFound
	}
	return nil
}

func (r *pgMedicationRepository) UpdateScheduleTx(
	ctx context.Context,
	op *model.Operation,
	scheduleID, profileID string,
	expectedVersion int,
	newRev *model.ScheduleRevision,
	newOccurrences []model.DoseOccurrence,
	effectiveAt time.Time,
) error {
	if !model.IsValidUUID(scheduleID) || !model.IsValidUUID(profileID) {
		return mederrors.ErrScheduleNotFound
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction failed: %w", err)
	}
	defer tx.Rollback()

	// 0. Serialize concurrent mutations on the profile row, then re-check idempotency inside the transaction.
	if err := lockProfileRowTx(ctx, tx, profileID); err != nil {
		return err
	}
	if replayed, err := checkOperationReplayTx(ctx, tx, op); err != nil {
		return err
	} else if replayed {
		return nil
	}

	// 1. Optimistic concurrency check & update medication_schedules
	updateQuery := `
		UPDATE medication_schedules
		SET current_version = current_version + 1, updated_at = $1
		WHERE id = $2 AND profile_id = $3 AND current_version = $4 AND status = $5
	`
	res, err := tx.ExecContext(ctx, updateQuery, newRev.CreatedAt, scheduleID, profileID, expectedVersion, model.ScheduleStatusActive)
	if err != nil {
		return fmt.Errorf("update medication schedule version failed: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		// Identify precise root cause of conflict
		checkQuery := `SELECT current_version, status FROM medication_schedules WHERE id = $1 AND profile_id = $2`
		var currentVer int
		var status string
		scanErr := tx.QueryRowContext(ctx, checkQuery, scheduleID, profileID).Scan(&currentVer, &status)
		if scanErr != nil {
			if errors.Is(scanErr, sql.ErrNoRows) {
				return mederrors.ErrScheduleNotFound
			}
			return fmt.Errorf("verify schedule conflict failed: %w", scanErr)
		}
		if status != model.ScheduleStatusActive {
			return mederrors.ErrResourceStateConflict
		}
		if currentVer != expectedVersion {
			return mederrors.ErrVersionConflict
		}
		return mederrors.ErrScheduleNotFound
	}

	// 2. Insert new immutable schedule_revisions row
	revQuery := `
		INSERT INTO schedule_revisions (
			id, schedule_id, version, effective_at, medication_name,
			instructions, recurrence_type, recurrence_rule, timezone,
			actor_account_id, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`
	if _, err := tx.ExecContext(ctx, revQuery,
		newRev.ID,
		newRev.ScheduleID,
		newRev.Version,
		newRev.EffectiveAt,
		newRev.MedicationName,
		newRev.Instructions,
		newRev.RecurrenceType,
		newRev.RecurrenceRule,
		newRev.Timezone,
		newRev.ActorAccountID,
		newRev.CreatedAt,
	); err != nil {
		return fmt.Errorf("insert new schedule revision failed: %w", err)
	}

	// 3. Clear unrecorded future dose occurrences after effectiveAt
	cleanQuery := `
		DELETE FROM dose_occurrences
		WHERE schedule_id = $1 AND profile_id = $2 AND scheduled_at > $3 AND status = $4
	`
	if _, err := tx.ExecContext(ctx, cleanQuery, scheduleID, profileID, effectiveAt, model.OccurrenceStatusPending); err != nil {
		return fmt.Errorf("clean future occurrences failed: %w", err)
	}

	// 4. Batch insert new dose occurrences in a single multi-row statement per chunk
	if err := batchInsertDoseOccurrencesTx(ctx, tx, newOccurrences); err != nil {
		return err
	}

	// 5. Insert operation record (if provided)
	if err := insertOperationTx(ctx, tx, op, profileID); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit update transaction failed: %w", err)
	}

	return nil
}

func (r *pgMedicationRepository) StopScheduleTx(
	ctx context.Context,
	op *model.Operation,
	scheduleID, profileID string,
	expectedVersion int,
	newRev *model.ScheduleRevision,
	effectiveAt time.Time,
) error {
	if !model.IsValidUUID(scheduleID) || !model.IsValidUUID(profileID) {
		return mederrors.ErrScheduleNotFound
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction failed: %w", err)
	}
	defer tx.Rollback()

	// 0. Serialize concurrent mutations on the profile row, then re-check idempotency inside the transaction.
	if err := lockProfileRowTx(ctx, tx, profileID); err != nil {
		return err
	}
	if replayed, err := checkOperationReplayTx(ctx, tx, op); err != nil {
		return err
	} else if replayed {
		return nil
	}

	// 1. Optimistic Concurrency Control (OCC) & Status update to STOPPED
	schedQuery := `
		UPDATE medication_schedules
		SET status = $1, current_version = current_version + 1, updated_at = $2
		WHERE id = $3 AND profile_id = $4 AND current_version = $5 AND status = $6
	`
	res, err := tx.ExecContext(ctx, schedQuery,
		model.ScheduleStatusStopped,
		effectiveAt,
		scheduleID,
		profileID,
		expectedVersion,
		model.ScheduleStatusActive,
	)
	if err != nil {
		return fmt.Errorf("update schedule status to STOPPED failed: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		// Identify root cause of failure
		checkQuery := `SELECT current_version, status FROM medication_schedules WHERE id = $1 AND profile_id = $2`
		var currentVer int
		var status string
		scanErr := tx.QueryRowContext(ctx, checkQuery, scheduleID, profileID).Scan(&currentVer, &status)
		if scanErr != nil {
			if errors.Is(scanErr, sql.ErrNoRows) {
				return mederrors.ErrScheduleNotFound
			}
			return fmt.Errorf("verify stop schedule conflict failed: %w", scanErr)
		}
		if status != model.ScheduleStatusActive {
			return mederrors.ErrResourceStateConflict
		}
		if currentVer != expectedVersion {
			return mederrors.ErrVersionConflict
		}
		return mederrors.ErrScheduleNotFound
	}

	// 2. Insert new immutable revision snapshot representing the stopped state
	revQuery := `
		INSERT INTO schedule_revisions (
			id, schedule_id, version, effective_at, medication_name,
			instructions, recurrence_type, recurrence_rule, timezone,
			actor_account_id, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`
	if _, err := tx.ExecContext(ctx, revQuery,
		newRev.ID,
		newRev.ScheduleID,
		newRev.Version,
		newRev.EffectiveAt,
		newRev.MedicationName,
		newRev.Instructions,
		newRev.RecurrenceType,
		newRev.RecurrenceRule,
		newRev.Timezone,
		newRev.ActorAccountID,
		newRev.CreatedAt,
	); err != nil {
		return fmt.Errorf("insert stop schedule revision failed: %w", err)
	}

	// 3. Clear unrecorded future pending dose occurrences after effectiveAt
	cleanQuery := `
		DELETE FROM dose_occurrences
		WHERE schedule_id = $1 AND profile_id = $2 AND scheduled_at > $3 AND status = $4
	`
	if _, err := tx.ExecContext(ctx, cleanQuery, scheduleID, profileID, effectiveAt, model.OccurrenceStatusPending); err != nil {
		return fmt.Errorf("clean future occurrences failed: %w", err)
	}

	// 4. Insert operation record (if provided)
	if err := insertOperationTx(ctx, tx, op, profileID); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit stop transaction failed: %w", err)
	}

	return nil
}

func (r *pgMedicationRepository) ListSchedulesByProfile(
	ctx context.Context,
	profileID string,
	statusFilter string,
	offset, limit int,
) ([]dto.ScheduleDetailResponse, int, error) {
	if !model.IsValidUUID(profileID) {
		return nil, 0, mederrors.ErrProfileNotFound
	}

	var countQuery string
	var countArgs []interface{}
	if statusFilter != "" {
		countQuery = `SELECT COUNT(*) FROM medication_schedules WHERE profile_id = $1 AND status = $2`
		countArgs = []interface{}{profileID, statusFilter}
	} else {
		countQuery = `SELECT COUNT(*) FROM medication_schedules WHERE profile_id = $1`
		countArgs = []interface{}{profileID}
	}

	var totalCount int
	if err := r.db.QueryRowContext(ctx, countQuery, countArgs...).Scan(&totalCount); err != nil {
		return nil, 0, fmt.Errorf("count medication schedules failed: %w", err)
	}

	if totalCount == 0 {
		return []dto.ScheduleDetailResponse{}, 0, nil
	}

	var selectQuery string
	var selectArgs []interface{}
	if statusFilter != "" {
		selectQuery = `
			SELECT 
				s.id,
				s.profile_id,
				s.status,
				s.current_version,
				s.created_at,
				s.updated_at,
				r.medication_name,
				r.instructions,
				r.recurrence_rule,
				r.timezone,
				r.effective_at
			FROM medication_schedules s
			INNER JOIN schedule_revisions r 
				ON r.schedule_id = s.id AND r.version = s.current_version
			WHERE s.profile_id = $1 AND s.status = $2
			ORDER BY s.created_at DESC, s.id DESC
			LIMIT $3 OFFSET $4
		`
		selectArgs = []interface{}{profileID, statusFilter, limit, offset}
	} else {
		selectQuery = `
			SELECT 
				s.id,
				s.profile_id,
				s.status,
				s.current_version,
				s.created_at,
				s.updated_at,
				r.medication_name,
				r.instructions,
				r.recurrence_rule,
				r.timezone,
				r.effective_at
			FROM medication_schedules s
			INNER JOIN schedule_revisions r 
				ON r.schedule_id = s.id AND r.version = s.current_version
			WHERE s.profile_id = $1
			ORDER BY s.created_at DESC, s.id DESC
			LIMIT $2 OFFSET $3
		`
		selectArgs = []interface{}{profileID, limit, offset}
	}

	rows, err := r.db.QueryContext(ctx, selectQuery, selectArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("query medication schedules failed: %w", err)
	}
	defer rows.Close()

	items := make([]dto.ScheduleDetailResponse, 0, limit)
	for rows.Next() {
		var (
			sID, pID, status, medName, instructions, tz string
			version                                     int
			createdAt, updatedAt, effectiveAt           time.Time
			recRuleBytes                                []byte
		)

		if err := rows.Scan(
			&sID,
			&pID,
			&status,
			&version,
			&createdAt,
			&updatedAt,
			&medName,
			&instructions,
			&recRuleBytes,
			&tz,
			&effectiveAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan medication schedule row failed: %w", err)
		}

		var recRule dto.RecurrenceRule
		if err := json.Unmarshal(recRuleBytes, &recRule); err != nil {
			return nil, 0, fmt.Errorf("unmarshal recurrence rule failed: %w", err)
		}

		items = append(items, dto.ScheduleDetailResponse{
			ScheduleID:     sID,
			ProfileID:      pID,
			Status:         status,
			Version:        version,
			MedicationName: medName,
			Instructions:   instructions,
			Recurrence:     recRule,
			EffectivePeriod: dto.EffectivePeriod{
				StartDate: recRule.StartDate,
				EndDate:   recRule.EndDate,
			},
			Timezone:    tz,
			EffectiveAt: effectiveAt.UTC().Format(time.RFC3339),
			CreatedAt:   createdAt.UTC().Format(time.RFC3339),
			UpdatedAt:   updatedAt.UTC().Format(time.RFC3339),
		})
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("rows iteration failed: %w", err)
	}

	return items, totalCount, nil
}
