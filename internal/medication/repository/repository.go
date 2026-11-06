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
	UpdateScheduleStatus(ctx context.Context, scheduleID, status string) error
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
		SELECT id, actor_account_id, resource_scope, command_type, payload_hash, status, response_payload, created_at
		FROM operations
		WHERE actor_account_id = $1 AND id = $2
	`
	var op model.Operation
	err := r.db.QueryRowContext(ctx, query, actorAccountID, operationID).Scan(
		&op.ID,
		&op.ActorAccountID,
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
	return &op, nil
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

	// 3. Batch insert dose_occurrences
	if len(occurrences) > 0 {
		occStmt, err := tx.PrepareContext(ctx, `
			INSERT INTO dose_occurrences (
				id, schedule_id, schedule_version, profile_id, scheduled_at,
				timezone, status, version, created_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		`)
		if err != nil {
			return fmt.Errorf("prepare occurrence stmt failed: %w", err)
		}
		defer occStmt.Close()

		for _, occ := range occurrences {
			if _, err := occStmt.ExecContext(ctx,
				occ.ID,
				occ.ScheduleID,
				occ.ScheduleVersion,
				occ.ProfileID,
				occ.ScheduledAt,
				occ.Timezone,
				occ.Status,
				occ.Version,
				occ.CreatedAt,
			); err != nil {
				return fmt.Errorf("insert occurrence failed: %w", err)
			}
		}
	}

	// 4. Insert operation record (if operation provided)
	if op != nil {
		opQuery := `
			INSERT INTO operations (
				id, actor_account_id, resource_scope, command_type,
				payload_hash, status, response_payload, created_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`
		if _, err := tx.ExecContext(ctx, opQuery,
			op.ID,
			op.ActorAccountID,
			op.ResourceScope,
			op.CommandType,
			op.PayloadHash,
			op.Status,
			op.ResponsePayload,
			op.CreatedAt,
		); err != nil {
			return fmt.Errorf("insert operation failed: %w", err)
		}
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
