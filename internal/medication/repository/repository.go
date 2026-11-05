package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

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
}

type pgMedicationRepository struct {
	db *sql.DB
}

// NewMedicationRepository constructs a PostgreSQL-backed MedicationRepository.
func NewMedicationRepository(db *sql.DB) MedicationRepository {
	return &pgMedicationRepository{db: db}
}

func (r *pgMedicationRepository) FindProfileByID(ctx context.Context, profileID string) (*model.Profile, error) {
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
