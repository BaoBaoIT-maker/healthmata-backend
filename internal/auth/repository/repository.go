package repository

import (
	"context"
	"database/sql"
	"errors"

	"healthmata/internal/auth/model"
)

var (
	ErrUserNotFound          = errors.New("user not found")
	ErrSocialAccountNotFound = errors.New("social account not found")
	ErrNilDB                 = errors.New("database connection is not initialized")
)

// AuthRepository defines the database access contract for the auth module.
type AuthRepository interface {
	Ping(ctx context.Context) error
	FindByEmail(ctx context.Context, normalizedEmail string) (*model.User, error)
	FindUserByID(ctx context.Context, userID string) (*model.User, error)
	ExistsByEmail(ctx context.Context, normalizedEmail string) (bool, error)
	CreateUser(ctx context.Context, user *model.User) error
	FindSocialAccount(ctx context.Context, provider, providerUserID string) (*model.SocialAccount, error)
	CreateSocialAccount(ctx context.Context, account *model.SocialAccount) error
	CreateUserWithSocialAccount(ctx context.Context, user *model.User, account *model.SocialAccount) error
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

func (r *authRepository) FindUserByID(ctx context.Context, userID string) (*model.User, error) {
	if r.db == nil {
		return nil, ErrNilDB
	}

	query := `
		SELECT id, full_name, email, phone, password_hash, status, first_setup_completed, created_at, updated_at
		FROM users
		WHERE id = $1::uuid
		LIMIT 1
	`
	var u model.User
	var statusStr string
	err := r.db.QueryRowContext(ctx, query, userID).Scan(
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

func (r *authRepository) FindSocialAccount(ctx context.Context, provider, providerUserID string) (*model.SocialAccount, error) {
	if r.db == nil {
		return nil, ErrNilDB
	}

	query := `
		SELECT id, user_id, provider, provider_user_id, provider_email, created_at
		FROM social_accounts
		WHERE provider = $1 AND provider_user_id = $2
		LIMIT 1
	`
	var sa model.SocialAccount
	err := r.db.QueryRowContext(ctx, query, provider, providerUserID).Scan(
		&sa.ID,
		&sa.UserID,
		&sa.Provider,
		&sa.ProviderUserID,
		&sa.ProviderEmail,
		&sa.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrSocialAccountNotFound
		}
		return nil, err
	}
	return &sa, nil
}

func (r *authRepository) CreateSocialAccount(ctx context.Context, account *model.SocialAccount) error {
	if r.db == nil {
		return ErrNilDB
	}

	query := `
		INSERT INTO social_accounts (id, user_id, provider, provider_user_id, provider_email, created_at)
		VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2::uuid, $3, $4, $5, NOW())
		RETURNING id, created_at
	`
	return r.db.QueryRowContext(
		ctx, query,
		account.ID,
		account.UserID,
		account.Provider,
		account.ProviderUserID,
		account.ProviderEmail,
	).Scan(&account.ID, &account.CreatedAt)
}

// CreateUserWithSocialAccount atomically creates a brand-new user and binds their social account in a single transaction.
func (r *authRepository) CreateUserWithSocialAccount(ctx context.Context, user *model.User, account *model.SocialAccount) error {
	if r.db == nil {
		return ErrNilDB
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	userQuery := `
		INSERT INTO users (id, full_name, email, phone, password_hash, status, first_setup_completed, created_at, updated_at)
		VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2, $3, $4, $5, $6, $7, NOW(), NOW())
		RETURNING id, created_at, updated_at
	`
	status := string(user.Status)
	if status == "" {
		status = string(model.UserStatusActive)
	}

	if err := tx.QueryRowContext(
		ctx, userQuery,
		user.ID,
		user.FullName,
		user.Email,
		user.Phone,
		user.PasswordHash,
		status,
		user.FirstSetupCompleted,
	).Scan(&user.ID, &user.CreatedAt, &user.UpdatedAt); err != nil {
		return err
	}

	account.UserID = user.ID
	socialQuery := `
		INSERT INTO social_accounts (id, user_id, provider, provider_user_id, provider_email, created_at)
		VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2::uuid, $3, $4, $5, NOW())
		RETURNING id, created_at
	`
	if err := tx.QueryRowContext(
		ctx, socialQuery,
		account.ID,
		account.UserID,
		account.Provider,
		account.ProviderUserID,
		account.ProviderEmail,
	).Scan(&account.ID, &account.CreatedAt); err != nil {
		return err
	}

	return tx.Commit()
}
