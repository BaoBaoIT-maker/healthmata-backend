package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"

	"healthmata/internal/auth/model"
)

const pgUniqueViolationCode = "23505"

var (
	ErrUserNotFound          = errors.New("user not found")
	ErrEmailAlreadyExists    = errors.New("email already exists")
	ErrSocialAccountNotFound = errors.New("social account not found")
	ErrRefreshTokenNotFound  = errors.New("refresh token not found")
	ErrOTPNotFound           = errors.New("otp request not found")
	ErrOTPAlreadyConsumed    = errors.New("otp request already consumed")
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
	CreateSession(ctx context.Context, session *model.UserSession, token *model.RefreshToken) error
	FindRefreshTokenByHash(ctx context.Context, tokenHash string) (*model.RefreshToken, error)
	RotateSession(ctx context.Context, oldTokenID string, newSession *model.UserSession, newToken *model.RefreshToken) error
	RevokeSession(ctx context.Context, tokenID string) error
	RevokeAllUserTokens(ctx context.Context, userID string) error
	CreateOTPRequest(ctx context.Context, otpReq *model.OTPRequest) error
	FindLatestOTPRequest(ctx context.Context, identifier, purpose string) (*model.OTPRequest, error)
	DeleteOTPRequest(ctx context.Context, otpID string) error
	IncrementOTPAttempts(ctx context.Context, otpID string) (int, error)
	VerifyEmailAndConsumeOTP(ctx context.Context, userID, otpID string) error
	ResetPasswordAndConsumeOTP(ctx context.Context, userID, otpID, newPasswordHash string) error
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

const userSelectColumns = `id, full_name, email, phone, password_hash, status, system_role, first_setup_completed, email_verified_at, created_at, updated_at`

func scanUserRow(row *sql.Row) (*model.User, error) {
	var u model.User
	var statusStr string
	err := row.Scan(
		&u.ID,
		&u.FullName,
		&u.Email,
		&u.Phone,
		&u.PasswordHash,
		&statusStr,
		&u.SystemRole,
		&u.FirstSetupCompleted,
		&u.EmailVerifiedAt,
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

func (r *authRepository) FindByEmail(ctx context.Context, normalizedEmail string) (*model.User, error) {
	if r.db == nil {
		return nil, ErrNilDB
	}
	query := `SELECT ` + userSelectColumns + ` FROM users WHERE email = $1 LIMIT 1`
	return scanUserRow(r.db.QueryRowContext(ctx, query, normalizedEmail))
}

func (r *authRepository) FindUserByID(ctx context.Context, userID string) (*model.User, error) {
	if r.db == nil {
		return nil, ErrNilDB
	}
	query := `SELECT ` + userSelectColumns + ` FROM users WHERE id = $1::uuid LIMIT 1`
	return scanUserRow(r.db.QueryRowContext(ctx, query, userID))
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
		INSERT INTO users (id, full_name, email, phone, password_hash, status, first_setup_completed, email_verified_at, created_at, updated_at)
		VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2, $3, $4, $5, $6, $7, $8, NOW(), NOW())
		RETURNING id, created_at, updated_at
	`
	status := string(user.Status)
	if status == "" {
		status = string(model.UserStatusActive)
	}

	err := r.db.QueryRowContext(
		ctx, query,
		user.ID,
		user.FullName,
		user.Email,
		user.Phone,
		user.PasswordHash,
		status,
		user.FirstSetupCompleted,
		user.EmailVerifiedAt,
	).Scan(&user.ID, &user.CreatedAt, &user.UpdatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			return ErrEmailAlreadyExists
		}
		return err
	}
	return nil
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
		INSERT INTO users (id, full_name, email, phone, password_hash, status, first_setup_completed, email_verified_at, created_at, updated_at)
		VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2, $3, $4, $5, $6, $7, $8, NOW(), NOW())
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
		user.EmailVerifiedAt,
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

func (r *authRepository) CreateSession(ctx context.Context, session *model.UserSession, token *model.RefreshToken) error {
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

	tokenQuery := `
		INSERT INTO refresh_tokens (id, user_id, token_hash, device_id, expires_at, created_at)
		VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2::uuid, $3, $4, $5, NOW())
		RETURNING id, created_at
	`
	if err := tx.QueryRowContext(
		ctx, tokenQuery,
		token.ID,
		token.UserID,
		token.TokenHash,
		token.DeviceID,
		token.ExpiresAt,
	).Scan(&token.ID, &token.CreatedAt); err != nil {
		return err
	}

	session.RefreshTokenID = token.ID
	sessionQuery := `
		INSERT INTO user_sessions (id, user_id, refresh_token_id, device_id, platform, ip_address, user_agent, last_active_at, created_at)
		VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2::uuid, $3::uuid, $4, $5, $6, $7, NOW(), NOW())
		RETURNING id, created_at
	`
	if err := tx.QueryRowContext(
		ctx, sessionQuery,
		session.ID,
		session.UserID,
		session.RefreshTokenID,
		session.DeviceID,
		session.Platform,
		session.IPAddress,
		session.UserAgent,
	).Scan(&session.ID, &session.CreatedAt); err != nil {
		return err
	}

	return tx.Commit()
}

func (r *authRepository) FindRefreshTokenByHash(ctx context.Context, tokenHash string) (*model.RefreshToken, error) {
	if r.db == nil {
		return nil, ErrNilDB
	}

	query := `
		SELECT id, user_id, token_hash, device_id, expires_at, revoked_at, created_at
		FROM refresh_tokens
		WHERE token_hash = $1
		LIMIT 1
	`
	var t model.RefreshToken
	err := r.db.QueryRowContext(ctx, query, tokenHash).Scan(
		&t.ID,
		&t.UserID,
		&t.TokenHash,
		&t.DeviceID,
		&t.ExpiresAt,
		&t.RevokedAt,
		&t.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrRefreshTokenNotFound
		}
		return nil, err
	}
	return &t, nil
}

func (r *authRepository) RotateSession(ctx context.Context, oldTokenID string, newSession *model.UserSession, newToken *model.RefreshToken) error {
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

	// 1. Revoke previous refresh token
	revokeTokenQuery := `UPDATE refresh_tokens SET revoked_at = NOW() WHERE id = $1::uuid`
	if _, err := tx.ExecContext(ctx, revokeTokenQuery, oldTokenID); err != nil {
		return err
	}

	// 2. Mark previous session associated with the old token as revoked
	revokeSessionQuery := `UPDATE user_sessions SET revoked_at = NOW() WHERE refresh_token_id = $1::uuid`
	if _, err := tx.ExecContext(ctx, revokeSessionQuery, oldTokenID); err != nil {
		return err
	}

	// 3. Insert newly rotated refresh token
	insertTokenQuery := `
		INSERT INTO refresh_tokens (id, user_id, token_hash, device_id, expires_at, created_at)
		VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2::uuid, $3, $4, $5, NOW())
		RETURNING id, created_at
	`
	if err := tx.QueryRowContext(
		ctx, insertTokenQuery,
		newToken.ID,
		newToken.UserID,
		newToken.TokenHash,
		newToken.DeviceID,
		newToken.ExpiresAt,
	).Scan(&newToken.ID, &newToken.CreatedAt); err != nil {
		return err
	}

	// 4. Insert new user session with updated last_active_at
	newSession.RefreshTokenID = newToken.ID
	insertSessionQuery := `
		INSERT INTO user_sessions (id, user_id, refresh_token_id, device_id, platform, ip_address, user_agent, last_active_at, created_at)
		VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2::uuid, $3::uuid, $4, $5, $6, $7, NOW(), NOW())
		RETURNING id, created_at
	`
	if err := tx.QueryRowContext(
		ctx, insertSessionQuery,
		newSession.ID,
		newSession.UserID,
		newSession.RefreshTokenID,
		newSession.DeviceID,
		newSession.Platform,
		newSession.IPAddress,
		newSession.UserAgent,
	).Scan(&newSession.ID, &newSession.CreatedAt); err != nil {
		return err
	}

	return tx.Commit()
}

func (r *authRepository) RevokeSession(ctx context.Context, tokenID string) error {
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

	if _, err := tx.ExecContext(ctx, `UPDATE refresh_tokens SET revoked_at = NOW() WHERE id = $1::uuid AND revoked_at IS NULL`, tokenID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE user_sessions SET revoked_at = NOW() WHERE refresh_token_id = $1::uuid AND revoked_at IS NULL`, tokenID); err != nil {
		return err
	}

	return tx.Commit()
}

func revokeUserTokensTx(ctx context.Context, tx *sql.Tx, userID string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE refresh_tokens SET revoked_at = NOW() WHERE user_id = $1::uuid AND revoked_at IS NULL`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE user_sessions SET revoked_at = NOW() WHERE user_id = $1::uuid AND revoked_at IS NULL`, userID); err != nil {
		return err
	}
	return nil
}

func (r *authRepository) RevokeAllUserTokens(ctx context.Context, userID string) error {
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

	if err := revokeUserTokensTx(ctx, tx, userID); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *authRepository) CreateOTPRequest(ctx context.Context, otpReq *model.OTPRequest) error {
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

	// Invalidate prior active codes for the same identifier/purpose so only the latest code remains usable.
	const invalidateQ = `
		UPDATE otp_requests
		SET expires_at = NOW()
		WHERE identifier = $1 AND purpose = $2 AND verified_at IS NULL AND expires_at > NOW()
	`
	if _, err := tx.ExecContext(ctx, invalidateQ, otpReq.Identifier, otpReq.Purpose); err != nil {
		return err
	}

	const insertQ = `
		INSERT INTO otp_requests (id, identifier, otp_hash, purpose, attempts, expires_at, created_at)
		VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2, $3, $4, 0, $5, NOW())
		RETURNING id, created_at
	`
	if err := tx.QueryRowContext(ctx, insertQ, otpReq.ID, otpReq.Identifier, otpReq.OTPHash, otpReq.Purpose, otpReq.ExpiresAt).
		Scan(&otpReq.ID, &otpReq.CreatedAt); err != nil {
		return err
	}

	return tx.Commit()
}

func (r *authRepository) FindLatestOTPRequest(ctx context.Context, identifier, purpose string) (*model.OTPRequest, error) {
	if r.db == nil {
		return nil, ErrNilDB
	}

	const query = `
		SELECT id, identifier, otp_hash, purpose, attempts, expires_at, verified_at, created_at
		FROM otp_requests
		WHERE identifier = $1 AND purpose = $2
		ORDER BY created_at DESC
		LIMIT 1
	`
	var o model.OTPRequest
	err := r.db.QueryRowContext(ctx, query, identifier, purpose).Scan(
		&o.ID,
		&o.Identifier,
		&o.OTPHash,
		&o.Purpose,
		&o.Attempts,
		&o.ExpiresAt,
		&o.VerifiedAt,
		&o.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrOTPNotFound
		}
		return nil, err
	}
	return &o, nil
}

func (r *authRepository) DeleteOTPRequest(ctx context.Context, otpID string) error {
	if r.db == nil {
		return ErrNilDB
	}
	_, err := r.db.ExecContext(ctx, `DELETE FROM otp_requests WHERE id = $1::uuid AND verified_at IS NULL`, otpID)
	return err
}

func (r *authRepository) IncrementOTPAttempts(ctx context.Context, otpID string) (int, error) {
	if r.db == nil {
		return 0, ErrNilDB
	}

	var attempts int
	err := r.db.QueryRowContext(ctx, `UPDATE otp_requests SET attempts = attempts + 1 WHERE id = $1::uuid RETURNING attempts`, otpID).Scan(&attempts)
	return attempts, err
}

func consumeOTPTx(ctx context.Context, tx *sql.Tx, otpID string) error {
	res, err := tx.ExecContext(ctx, `UPDATE otp_requests SET verified_at = NOW() WHERE id = $1::uuid AND verified_at IS NULL`, otpID)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrOTPAlreadyConsumed
	}
	return nil
}

func (r *authRepository) VerifyEmailAndConsumeOTP(ctx context.Context, userID, otpID string) error {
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

	if err := consumeOTPTx(ctx, tx, otpID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET email_verified_at = COALESCE(email_verified_at, NOW()), updated_at = NOW() WHERE id = $1::uuid`, userID); err != nil {
		return err
	}

	return tx.Commit()
}

func (r *authRepository) ResetPasswordAndConsumeOTP(ctx context.Context, userID, otpID, newPasswordHash string) error {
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

	if err := consumeOTPTx(ctx, tx, otpID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = $1, email_verified_at = COALESCE(email_verified_at, NOW()), updated_at = NOW() WHERE id = $2::uuid`, newPasswordHash, userID); err != nil {
		return err
	}
	if err := revokeUserTokensTx(ctx, tx, userID); err != nil {
		return err
	}

	return tx.Commit()
}
