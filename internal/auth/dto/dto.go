package dto

const (
	MessageSuccess             = "SUCCESS"
	MessageHealthOK            = "AUTH_HEALTH_OK"
	StatusOK                   = "ok"
	MessageSignInSuccess       = "SIGN_IN_SUCCESS"
	MessageSocialSignInSuccess = "SOCIAL_SIGN_IN_SUCCESS"
	MessageRecoverySent         = "RECOVERY_INSTRUCTIONS_SENT"
	MessagePasswordResetSuccess = "PASSWORD_RESET_SUCCESS"
	MessageEmailVerifySent      = "EMAIL_VERIFICATION_SENT"
	MessageEmailVerified        = "EMAIL_VERIFIED"
	MessageSessionRestored      = "SESSION_RESTORED"
	MessageSessionValid         = "SESSION_VALID"
	MessageProviderLinked       = "PROVIDER_LINKED_SUCCESS"
	MessageLogoutSuccess        = "LOGOUT_SUCCESS"
	MessageRegistrationSuccess  = "REGISTRATION_VERIFICATION_REQUIRED"
	DeliveryChannelEmail        = "email"

	NextStepVerifyEmail     = "VERIFY_EMAIL"
	NextStepCompleteProfile = "COMPLETE_PROFILE"
	NextStepReady           = "READY"
)

// HealthResponse represents the payload returned by GET /auth/health.
type HealthResponse struct {
	Status string `json:"status"`
}

// EmailSignInRequest represents input for POST /auth/sign-in/email.
type EmailSignInRequest struct {
	Email    string `json:"email" binding:"required"`
	Password string `json:"password" binding:"required"`
	DeviceID string `json:"device_id,omitempty"`
	Platform string `json:"platform,omitempty"`
}

// SocialSignInRequest represents input for POST /auth/sign-in/social.
type SocialSignInRequest struct {
	Provider      string `json:"provider" binding:"required"`
	IdentityToken string `json:"identity_token" binding:"required"`
	AuthCode      string `json:"auth_code,omitempty"`
	Nonce         string `json:"nonce,omitempty"`
	DeviceID      string `json:"device_id,omitempty"`
	Platform      string `json:"platform,omitempty"`
}

// AccountRecoveryRequest represents input for POST /auth/recovery.
type AccountRecoveryRequest struct {
	Email string `json:"email" binding:"required"`
}

// RestoreSessionRequest represents input for POST /auth/session/restore.
type RestoreSessionRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required"`
	DeviceID     string `json:"device_id,omitempty"`
}

// LinkProviderRequest represents input for POST /auth/providers/link.
type LinkProviderRequest struct {
	Provider      string `json:"provider" binding:"required"`
	IdentityToken string `json:"identity_token" binding:"required"`
}

// SessionData represents issued token details.
type SessionData struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
}

// UserData represents user identity and onboarding status.
type UserData struct {
	ID                  string `json:"id"`
	Email               string `json:"email"`
	AccountStatus       string `json:"account_status"`
	FirstSetupCompleted bool   `json:"first_setup_completed"`
}

// AuthSuccessData represents the standard response payload for successful sign-in.
type AuthSuccessData struct {
	Session SessionData `json:"session"`
	User    UserData    `json:"user"`
}

// CurrentSessionData represents the current authenticated session and gate status for GET /auth/session.
type CurrentSessionData struct {
	Authenticated bool     `json:"authenticated"`
	EmailVerified bool     `json:"email_verified"`
	NextStep      string   `json:"next_step"`
	User          UserData `json:"user"`
}

// RecoveryData represents the generic response payload for account recovery.
type RecoveryData struct {
	DeliveryChannel          string `json:"delivery_channel"`
	ResendAvailableInSeconds int    `json:"resend_available_in_seconds"`
}

// LinkProviderData represents the response payload for successful provider linking.
type LinkProviderData struct {
	Provider string `json:"provider"`
	LinkedAt string `json:"linked_at"`
}

// LogoutRequest represents input for DELETE /auth/session.
type LogoutRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required"`
	AllDevices   bool   `json:"all_devices,omitempty"`
}

// LogoutData represents the response payload for successful session revocation.
type LogoutData struct {
	LoggedOutAt string `json:"logged_out_at"`
}

// RegisterRequest represents input for POST /auth/registrations.
type RegisterRequest struct {
	Email    string `json:"email" binding:"required"`
	Password string `json:"password" binding:"required"`
	FullName string `json:"full_name,omitempty"`
}

// RegisterData represents the response payload for s23 email registration pending s24 verification.
type RegisterData struct {
	Email                string `json:"email"`
	VerificationRequired bool   `json:"verification_required"`
}

// EmailVerificationRequest represents input for POST /auth/email-verifications.
type EmailVerificationRequest struct {
	Email string `json:"email" binding:"required"`
}

// ConfirmEmailVerificationRequest represents input for POST /auth/email-verifications/confirm.
type ConfirmEmailVerificationRequest struct {
	Email string `json:"email" binding:"required"`
	Code  string `json:"code" binding:"required"`
}

// EmailVerifiedData represents the response payload after successful s24 verification.
type EmailVerifiedData struct {
	Email    string `json:"email"`
	Verified bool   `json:"verified"`
}

// ConfirmRecoveryRequest represents input for POST /auth/recoveries/confirm.
type ConfirmRecoveryRequest struct {
	Email       string `json:"email" binding:"required"`
	Code        string `json:"code" binding:"required"`
	NewPassword string `json:"new_password" binding:"required"`
}

// PasswordResetData represents the response payload after successful s25 password reset.
type PasswordResetData struct {
	Email           string `json:"email"`
	SessionsRevoked bool   `json:"sessions_revoked"`
}
