package repository

import (
	"context"
	"database/sql"
	"errors"

	"healthmata/internal/auth/model"
)

var (
	ErrUserNotFound = errors.New("user not found")
	ErrNilDB        = errors.New("database connection is not initialized")
)

// AuthRepository defines the database access contract for the auth module.
type AuthRepository interface {
	Ping(ctx context.Context) error
	FindByEmail(ctx context.Context, normalizedEmail string) (*model.User, error)
	ExistsByEmail(ctx context.Context, normalizedEmail string) (bool, error)
	CreateUser(ctx context.Context, user *model.User) error
}

type authRepository struct {
	db *sql.DB
}

// NewAuthRepository creates a new AuthRepository instance backed by PostgreSQL.
func NewAuthRepository(db *sql.DB) AuthRepository {
	return &authRepository{
		db: db,
	}
}

func (r *authRepository) Ping(ctx context.Context) error {
	if r.db == nil {
		return ErrNilDB
	}
	return r.db.PingContext(ctx)
}

func (r *authRepository) FindByEmail(ctx context.Context, normalizedEmail string) (*model.User, error) {
	if r.db == nil {
		return nil, ErrNilDB
	}

	query := `
		SELECT id, full_name, email, phone, password_hash, status, first_setup_completed, created_at, updated_at
		FROM users
		WHERE email = $1
		LIMIT 1
	`
	var u model.User
	var statusStr string
	err := r.db.QueryRowContext(ctx, query, normalizedEmail).Scan(
		&u.ID,
		&u.FullName,
		&u.Email,
		&u.Phone,
		&u.PasswordHash,
		&statusStr,
		&u.FirstSetupCompleted,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	u.Status = model.UserStatus(statusStr)
	return &u, nil
}

func (r *authRepository) ExistsByEmail(ctx context.Context, normalizedEmail string) (bool, error) {
	if r.db == nil {
		return false, ErrNilDB
	}

	query := `SELECT EXISTS(SELECT 1 FROM users WHERE email = $1)`
	var exists bool
	if err := r.db.QueryRowContext(ctx, query, normalizedEmail).Scan(&exists); err != nil {
		return false, err
	}
	return exists, nil
}

func (r *authRepository) CreateUser(ctx context.Context, user *model.User) error {
	if r.db == nil {
		return ErrNilDB
	}

	query := `
		INSERT INTO users (id, full_name, email, phone, password_hash, status, first_setup_completed, created_at, updated_at)
		VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2, $3, $4, $5, $6, $7, NOW(), NOW())
		RETURNING id, created_at, updated_at
	`
	status := string(user.Status)
	if status == "" {
		status = string(model.UserStatusActive)
	}

	return r.db.QueryRowContext(
		ctx, query,
		user.ID,
		user.FullName,
		user.Email,
		user.Phone,
		user.PasswordHash,
		status,
		user.FirstSetupCompleted,
	).Scan(&user.ID, &user.CreatedAt, &user.UpdatedAt)
}
