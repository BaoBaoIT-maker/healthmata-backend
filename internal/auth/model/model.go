package model

import "time"

// UserStatus represents allowed values for the users.status column.
type UserStatus string

const (
	UserStatusActive   UserStatus = "active"
	UserStatusDisabled UserStatus = "disabled"
	UserStatusDeleted  UserStatus = "deleted"

	RoleUser            = "USER"
	RoleDoctor          = "DOCTOR"
	RoleSupport         = "SUPPORT"
	RolePrivacy         = "PRIVACY"
	RoleClinical        = "CLINICAL"
	RoleFinance         = "FINANCE"
	RoleFinanceReviewer = "FINANCE_REVIEWER"
	RoleFinanceExecutor = "FINANCE_EXECUTOR"

	OTPPurposeEmailVerify      = "email_verification"
	OTPPurposePasswordRecovery = "password_recovery"
)

// User represents a row in the users table.
type User struct {
	ID                  string     `json:"id" db:"id"`
	FullName            *string    `json:"full_name,omitempty" db:"full_name"`
	Email               *string    `json:"email,omitempty" db:"email"`
	Phone               *string    `json:"phone,omitempty" db:"phone"`
	PasswordHash        *string    `json:"-" db:"password_hash"`
	Status              UserStatus `json:"status" db:"status"`
	SystemRole          string     `json:"system_role" db:"system_role"`
	FirstSetupCompleted bool       `json:"first_setup_completed" db:"first_setup_completed"`
	EmailVerifiedAt     *time.Time `json:"email_verified_at,omitempty" db:"email_verified_at"`
	CreatedAt           time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at" db:"updated_at"`
}

// SocialAccount represents a row in the social_accounts table.
type SocialAccount struct {
	ID             string    `json:"id" db:"id"`
	UserID         string    `json:"user_id" db:"user_id"`
	Provider       string    `json:"provider" db:"provider"`
	ProviderUserID string    `json:"provider_user_id" db:"provider_user_id"`
	ProviderEmail  *string   `json:"provider_email,omitempty" db:"provider_email"`
	CreatedAt      time.Time `json:"created_at" db:"created_at"`
}

// RefreshToken represents a row in the refresh_tokens table (stores token_hash only, never raw token).
type RefreshToken struct {
	ID        string     `json:"id" db:"id"`
	UserID    string     `json:"user_id" db:"user_id"`
	TokenHash string     `json:"-" db:"token_hash"`
	DeviceID  *string    `json:"device_id,omitempty" db:"device_id"`
	ExpiresAt time.Time  `json:"expires_at" db:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty" db:"revoked_at"`
	CreatedAt time.Time  `json:"created_at" db:"created_at"`
}

// OTPRequest represents a row in the otp_requests table (stores otp_hash only, never raw OTP).
type OTPRequest struct {
	ID         string     `json:"id" db:"id"`
	Identifier string     `json:"identifier" db:"identifier"`
	OTPHash    string     `json:"-" db:"otp_hash"`
	Purpose    string     `json:"purpose" db:"purpose"`
	Attempts   int        `json:"attempts" db:"attempts"`
	ExpiresAt  time.Time  `json:"expires_at" db:"expires_at"`
	VerifiedAt *time.Time `json:"verified_at,omitempty" db:"verified_at"`
	CreatedAt  time.Time  `json:"created_at" db:"created_at"`
}

// UserSession represents a row in the user_sessions table.
type UserSession struct {
	ID             string     `json:"id" db:"id"`
	UserID         string     `json:"user_id" db:"user_id"`
	RefreshTokenID string     `json:"refresh_token_id" db:"refresh_token_id"`
	DeviceID       *string    `json:"device_id,omitempty" db:"device_id"`
	Platform       *string    `json:"platform,omitempty" db:"platform"`
	IPAddress      *string    `json:"ip_address,omitempty" db:"ip_address"`
	UserAgent      *string    `json:"user_agent,omitempty" db:"user_agent"`
	LastActiveAt   time.Time  `json:"last_active_at" db:"last_active_at"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty" db:"revoked_at"`
	CreatedAt      time.Time  `json:"created_at" db:"created_at"`
}
