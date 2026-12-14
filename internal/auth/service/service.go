package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"healthmata/internal/auth/dto"
	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/model"
	"healthmata/internal/auth/otp"
	"healthmata/internal/auth/repository"
	"healthmata/internal/auth/strategy"
	"healthmata/internal/auth/token"
	"healthmata/internal/auth/validator"
	"healthmata/internal/config"
)

// Dummy bcrypt hash used when an email is not found or has no password hash.
// Pre-computed with bcrypt.DefaultCost (10) for timing equalization (~80-100ms) to defeat user enumeration.
const dummyBcryptHash = "$2a$10$OC0fIiPJTgEUX6.SIaCxK.yd4bC1LOujg0fE0BXCfwfOZCXEnsHCW"

const (
	// Audit log identifiers and status values complying with AGENTS.md zero-magic-string policy
	AuditEventLogName       = "audit_event"
	AuditEventAccountLinked = "account_linked"
	AuditEventLinkFailed    = "account_link_failed"

	AuditReasonInvalidToken   = "invalid_provider_token"
	AuditReasonEmailConflict  = "email_conflict"
	AuditReasonProviderLinked = "provider_already_linked"
	AuditReasonEmailMissing   = "email_missing"

	AuditStatusSuccess    = "success"
	AuditStatusIdempotent = "idempotent_already_linked"
)

// AuthService defines the business logic contract for the auth module.
type AuthService interface {
	HealthCheck(ctx context.Context) dto.HealthResponse
	NormalizeEmail(rawEmail string) string
	CheckEmailExists(ctx context.Context, rawEmail string) (bool, error)
	RegisterByEmail(ctx context.Context, req dto.RegisterRequest) (*dto.RegisterData, error)
	RequestEmailVerification(ctx context.Context, rawEmail string) (*dto.RecoveryData, error)
	ConfirmEmailVerification(ctx context.Context, req dto.ConfirmEmailVerificationRequest) (*dto.EmailVerifiedData, error)
	RequestPasswordRecovery(ctx context.Context, rawEmail string) (*dto.RecoveryData, error)
	ConfirmPasswordRecovery(ctx context.Context, req dto.ConfirmRecoveryRequest) (*dto.PasswordResetData, error)
	AuthenticateByEmail(ctx context.Context, email, password string) (*model.User, error)
	AuthenticateBySocial(ctx context.Context, req dto.SocialSignInRequest) (*model.User, error)
	CreateUserSession(ctx context.Context, user *model.User, deviceID, platform, ip, userAgent string) (*dto.SessionData, error)
	RestoreSession(ctx context.Context, req dto.RestoreSessionRequest, ip, userAgent string) (*dto.AuthSuccessData, error)
	LinkProvider(ctx context.Context, currentUser *model.User, req dto.LinkProviderRequest) (*dto.LinkProviderData, error)
	Logout(ctx context.Context, currentUser *model.User, req dto.LogoutRequest) (*dto.LogoutData, error)
}

// OTPPolicy configures expiration, attempt limits, and resend cooldown for verification codes.
type OTPPolicy struct {
	Expiry      time.Duration
	MaxAttempts int
	Cooldown    time.Duration
}

type authService struct {
	repo           repository.AuthRepository
	strategies     strategy.Registry
	otpProvider    otp.OTPProvider
	mailer         otp.EmailSender
	jwtSecret      string
	accessExpiry   time.Duration
	refreshExpiry  time.Duration
	otpExpiry      time.Duration
	otpMaxAttempts int
	otpCooldown    time.Duration
}

// NewAuthService creates a new AuthService using default OTP and log-fallback mail settings.
func NewAuthService(
	repo repository.AuthRepository,
	strategies strategy.Registry,
	jwtSecret string,
	accessExpiry time.Duration,
	refreshExpiry time.Duration,
) AuthService {
	return NewAuthServiceWithOTP(
		repo,
		strategies,
		jwtSecret,
		accessExpiry,
		refreshExpiry,
		otp.NewDefaultOTPProvider(config.DefaultOTPLength),
		&otp.LogEmailSender{},
		OTPPolicy{
			Expiry:      config.DefaultOTPExpiry,
			MaxAttempts: config.DefaultOTPMaxAttempts,
			Cooldown:    config.DefaultOTPCooldown,
		},
	)
}

// NewAuthServiceWithOTP constructs an AuthService with injected OTP provider and email delivery adapter.
func NewAuthServiceWithOTP(
	repo repository.AuthRepository,
	strategies strategy.Registry,
	jwtSecret string,
	accessExpiry time.Duration,
	refreshExpiry time.Duration,
	otpProvider otp.OTPProvider,
	mailer otp.EmailSender,
	otpPolicy OTPPolicy,
) AuthService {
	if repo == nil {
		panic("auth: NewAuthService requires a non-nil AuthRepository")
	}
	if strategies == nil {
		strategies = make(strategy.Registry)
	}
	if strings.TrimSpace(jwtSecret) == "" {
		panic("auth: NewAuthService requires a non-empty JWT secret — set JWT_SECRET env var")
	}
	if accessExpiry <= 0 {
		accessExpiry = config.DefaultJWTAccessExp
	}
	if refreshExpiry <= 0 {
		refreshExpiry = config.DefaultJWTRefreshExp
	}
	if otpProvider == nil {
		otpProvider = otp.NewDefaultOTPProvider(config.DefaultOTPLength)
	}
	if mailer == nil {
		mailer = &otp.LogEmailSender{}
	}
	if otpPolicy.Expiry <= 0 {
		otpPolicy.Expiry = config.DefaultOTPExpiry
	}
	if otpPolicy.MaxAttempts <= 0 {
		otpPolicy.MaxAttempts = config.DefaultOTPMaxAttempts
	}
	if otpPolicy.Cooldown <= 0 {
		otpPolicy.Cooldown = config.DefaultOTPCooldown
	}
	return &authService{
		repo:           repo,
		strategies:     strategies,
		otpProvider:    otpProvider,
		mailer:         mailer,
		jwtSecret:      jwtSecret,
		accessExpiry:   accessExpiry,
		refreshExpiry:  refreshExpiry,
		otpExpiry:      otpPolicy.Expiry,
		otpMaxAttempts: otpPolicy.MaxAttempts,
		otpCooldown:    otpPolicy.Cooldown,
	}
}

func (s *authService) HealthCheck(_ context.Context) dto.HealthResponse {
	return dto.HealthResponse{
		Status: dto.StatusOK,
	}
}

// NormalizeEmail normalizes email according to HM-SCR-02 Section 7:
// 1. Trims leading/trailing whitespace
// 2. Converts to lowercase for case-insensitive comparison
// 3. Strictly preserves dots and +tags (no Gmail/provider-specific rules)
func (s *authService) NormalizeEmail(rawEmail string) string {
	return NormalizeEmail(rawEmail)
}

// NormalizeEmail is also exposed as a package-level pure function for shared reuse across registration & auth.
func NormalizeEmail(rawEmail string) string {
	return strings.ToLower(strings.TrimSpace(rawEmail))
}

// CheckEmailExists checks whether a normalized email exists in the users table.
// Shared with registration duplicate check to prevent duplicate account creation without auto-merging.
func (s *authService) CheckEmailExists(ctx context.Context, rawEmail string) (bool, error) {
	normalized := NormalizeEmail(rawEmail)
	return s.repo.ExistsByEmail(ctx, normalized)
}

// AuthenticateByEmail performs safe email authentication against password hash:
// - Normalizes client email input
// - Queries database for user by normalized email
// - On user not found (or user has no password_hash), performs dummy bcrypt comparison to neutralize timing attacks
// - On password mismatch, returns generic INVALID_CREDENTIALS
// - On disabled/deleted status, returns ACCOUNT_DISABLED
func (s *authService) AuthenticateByEmail(ctx context.Context, email, password string) (*model.User, error) {
	normalized := NormalizeEmail(email)

	user, err := s.repo.FindByEmail(ctx, normalized)
	if err != nil {
		if errors.Is(err, repository.ErrUserNotFound) {
			// Anti-enumeration: execute dummy bcrypt check to equalize timing before returning generic error
			_ = bcrypt.CompareHashAndPassword([]byte(dummyBcryptHash), []byte(password))
			return nil, autherrors.ErrInvalidCredentials
		}
		return nil, err
	}

	// If account has no password set (e.g. social-only sign-up), run dummy bcrypt check
	if user.PasswordHash == nil || *user.PasswordHash == "" {
		_ = bcrypt.CompareHashAndPassword([]byte(dummyBcryptHash), []byte(password))
		return nil, autherrors.ErrInvalidCredentials
	}

	// Verify real password hash
	if err := bcrypt.CompareHashAndPassword([]byte(*user.PasswordHash), []byte(password)); err != nil {
		return nil, autherrors.ErrInvalidCredentials
	}

	// Check account status
	if user.Status == model.UserStatusDisabled || user.Status == model.UserStatusDeleted {
		return nil, autherrors.ErrAccountDisabled
	}

	// Enforce AUTH-03 Option B: email sign-in requires verified email
	if user.EmailVerifiedAt == nil {
		return nil, autherrors.ErrEmailNotVerified
	}

	return user, nil
}

// RegisterByEmail creates a new unverified email/password account complying with AUTH-02 and AUTH-03 Option B.
func (s *authService) RegisterByEmail(ctx context.Context, req dto.RegisterRequest) (*dto.RegisterData, error) {
	normalized := NormalizeEmail(req.Email)

	if err := validator.ValidatePassword(req.Password); err != nil {
		return nil, autherrors.ErrWeakPassword
	}

	exists, err := s.repo.ExistsByEmail(ctx, normalized)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, autherrors.ErrEmailAlreadyExists
	}

	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	passwordHash := string(hashedBytes)

	var fullName *string
	if trimmedName := strings.TrimSpace(req.FullName); trimmedName != "" {
		if err := validator.ValidateFullName(trimmedName); err != nil {
			return nil, autherrors.ErrValidationFailed
		}
		fullName = &trimmedName
	}

	newUser := &model.User{
		FullName:            fullName,
		Email:               &normalized,
		PasswordHash:        &passwordHash,
		Status:              model.UserStatusActive,
		FirstSetupCompleted: false,
		EmailVerifiedAt:     nil, // Requires OTP verification in s24 before login
	}

	if err := s.repo.CreateUser(ctx, newUser); err != nil {
		if errors.Is(err, repository.ErrEmailAlreadyExists) {
			return nil, autherrors.ErrEmailAlreadyExists
		}
		return nil, err
	}

	if err := s.issueAndSendOTP(ctx, normalized, model.OTPPurposeEmailVerify); err != nil {
		// User exists; log safe metadata and error cause without OTP/email PII so s24 resend can recover.
		slog.WarnContext(ctx, "otp_initial_delivery_failed", "purpose", model.OTPPurposeEmailVerify, "error", err)
	}

	return &dto.RegisterData{
		Email:                normalized,
		VerificationRequired: true,
	}, nil
}

// RequestEmailVerification dispatches a verification OTP when the account exists, is active, and is unverified.
func (s *authService) RequestEmailVerification(ctx context.Context, rawEmail string) (*dto.RecoveryData, error) {
	normalized := NormalizeEmail(rawEmail)
	user, err := s.repo.FindByEmail(ctx, normalized)
	if err == nil && user != nil && user.Status == model.UserStatusActive && user.EmailVerifiedAt == nil {
		if sendErr := s.issueAndSendOTP(ctx, normalized, model.OTPPurposeEmailVerify); sendErr != nil {
			slog.WarnContext(ctx, "otp_delivery_failed", "purpose", model.OTPPurposeEmailVerify, "error", sendErr)
		}
	}

	return &dto.RecoveryData{
		DeliveryChannel:          dto.DeliveryChannelEmail,
		ResendAvailableInSeconds: int(s.otpCooldown.Seconds()),
	}, nil
}

// ConfirmEmailVerification validates the s24 OTP code and marks the user's email verified atomically.
func (s *authService) ConfirmEmailVerification(ctx context.Context, req dto.ConfirmEmailVerificationRequest) (*dto.EmailVerifiedData, error) {
	normalized := NormalizeEmail(req.Email)
	otpReq, err := s.verifyOTPChallenge(ctx, normalized, model.OTPPurposeEmailVerify, req.Code)
	if err != nil {
		return nil, err
	}

	user, err := s.repo.FindByEmail(ctx, normalized)
	if err != nil {
		return nil, autherrors.ErrInvalidOrExpiredOTP
	}
	if user.Status == model.UserStatusDisabled || user.Status == model.UserStatusDeleted {
		return nil, autherrors.ErrAccountDisabled
	}

	if err := s.repo.VerifyEmailAndConsumeOTP(ctx, user.ID, otpReq.ID); err != nil {
		if errors.Is(err, repository.ErrOTPAlreadyConsumed) {
			return nil, autherrors.ErrInvalidOrExpiredOTP
		}
		return nil, err
	}

	return &dto.EmailVerifiedData{
		Email:    normalized,
		Verified: true,
	}, nil
}

// RequestPasswordRecovery sends a recovery OTP if the account is active, always returning a generic response.
func (s *authService) RequestPasswordRecovery(ctx context.Context, rawEmail string) (*dto.RecoveryData, error) {
	normalized := NormalizeEmail(rawEmail)
	user, err := s.repo.FindByEmail(ctx, normalized)
	if err == nil && user != nil && user.Status == model.UserStatusActive {
		if sendErr := s.issueAndSendOTP(ctx, normalized, model.OTPPurposePasswordRecovery); sendErr != nil {
			slog.WarnContext(ctx, "otp_delivery_failed", "purpose", model.OTPPurposePasswordRecovery, "error", sendErr)
		}
	}

	return &dto.RecoveryData{
		DeliveryChannel:          dto.DeliveryChannelEmail,
		ResendAvailableInSeconds: int(s.otpCooldown.Seconds()),
	}, nil
}

// ConfirmPasswordRecovery validates the s25 OTP and new password, updates password_hash, and revokes all active sessions.
func (s *authService) ConfirmPasswordRecovery(ctx context.Context, req dto.ConfirmRecoveryRequest) (*dto.PasswordResetData, error) {
	normalized := NormalizeEmail(req.Email)
	if err := validator.ValidatePassword(req.NewPassword); err != nil {
		return nil, autherrors.ErrWeakPassword
	}

	otpReq, err := s.verifyOTPChallenge(ctx, normalized, model.OTPPurposePasswordRecovery, req.Code)
	if err != nil {
		return nil, err
	}

	user, err := s.repo.FindByEmail(ctx, normalized)
	if err != nil {
		return nil, autherrors.ErrInvalidOrExpiredOTP
	}
	if user.Status == model.UserStatusDisabled || user.Status == model.UserStatusDeleted {
		return nil, autherrors.ErrAccountDisabled
	}

	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	if err := s.repo.ResetPasswordAndConsumeOTP(ctx, user.ID, otpReq.ID, string(hashedBytes)); err != nil {
		if errors.Is(err, repository.ErrOTPAlreadyConsumed) {
			return nil, autherrors.ErrInvalidOrExpiredOTP
		}
		return nil, err
	}

	return &dto.PasswordResetData{
		Email:           normalized,
		SessionsRevoked: true,
	}, nil
}

func (s *authService) issueAndSendOTP(ctx context.Context, normalizedEmail, purpose string) error {
	now := time.Now().UTC()
	// Anti-abuse cooldown: silently avoid resending only while an unexpired code was recently delivered.
	latest, err := s.repo.FindLatestOTPRequest(ctx, normalizedEmail, purpose)
	if err == nil && latest != nil && latest.VerifiedAt == nil && now.Before(latest.ExpiresAt) && now.Sub(latest.CreatedAt) < s.otpCooldown {
		return nil
	}
	if err != nil && !errors.Is(err, repository.ErrOTPNotFound) {
		return err
	}

	rawCode, err := s.otpProvider.Generate(ctx)
	if err != nil {
		return err
	}
	codeHash, err := s.otpProvider.Hash(rawCode)
	if err != nil {
		return err
	}

	otpModel := &model.OTPRequest{
		Identifier: normalizedEmail,
		OTPHash:    codeHash,
		Purpose:    purpose,
		ExpiresAt:  now.Add(s.otpExpiry),
	}
	if err := s.repo.CreateOTPRequest(ctx, otpModel); err != nil {
		return err
	}

	subject, body := formatOTPEmail(purpose, rawCode, int(s.otpExpiry.Minutes()))
	if err := s.mailer.Send(ctx, normalizedEmail, subject, body); err != nil {
		// Remove undelivered OTP so failed mail transport does not trap the user in a 60s resend cooldown.
		_ = s.repo.DeleteOTPRequest(ctx, otpModel.ID)
		return err
	}
	return nil
}

func (s *authService) verifyOTPChallenge(ctx context.Context, normalizedEmail, purpose, rawCode string) (*model.OTPRequest, error) {
	otpReq, err := s.repo.FindLatestOTPRequest(ctx, normalizedEmail, purpose)
	if err != nil {
		return nil, autherrors.ErrInvalidOrExpiredOTP
	}

	now := time.Now().UTC()
	if otpReq.VerifiedAt != nil || now.After(otpReq.ExpiresAt) || otpReq.Attempts >= s.otpMaxAttempts {
		return nil, autherrors.ErrInvalidOrExpiredOTP
	}

	if !s.otpProvider.Verify(rawCode, otpReq.OTPHash) {
		_, _ = s.repo.IncrementOTPAttempts(ctx, otpReq.ID)
		return nil, autherrors.ErrInvalidOrExpiredOTP
	}

	return otpReq, nil
}

func formatOTPEmail(purpose, code string, expiryMinutes int) (string, string) {
	if purpose == model.OTPPurposeEmailVerify {
		return "HealMata - Verify your email address",
			fmt.Sprintf("Your HealMata verification code is: %s\n\nThis code expires in %d minutes.", code, expiryMinutes)
	}
	return "HealMata - Password recovery code",
		fmt.Sprintf("Your HealMata password recovery code is: %s\n\nThis code expires in %d minutes.", code, expiryMinutes)
}

// AuthenticateBySocial performs server-side identity verification for Google (HM-SCR-02-BE-03):
// 1. Resolves provider strategy from Registry - rejects unknown providers with ErrUnsupportedProvider.
// 2. Verifies token via provider strategy (issuer, audience, expiry, signature, email_verified).
// 3. Resolves user by provider subject ID (sub/id) - not email alone.
// 4. If account unlinked but email exists in users -> returns ErrAccountLinkRequired (409) to prevent auto-merge.
// 5. If new user -> creates user with active status, first_setup_completed = false, and links social_accounts atomically.
func (s *authService) AuthenticateBySocial(ctx context.Context, req dto.SocialSignInRequest) (*model.User, error) {
	providerName := strings.ToLower(strings.TrimSpace(req.Provider))
	providerStrategy, ok := s.strategies[providerName]
	if !ok || providerStrategy == nil {
		return nil, autherrors.ErrUnsupportedProvider
	}

	// Verify token with provider (validates signature, iss, aud, exp, and extracts verified email)
	identity, err := providerStrategy.Verify(ctx, req.IdentityToken, req.Nonce)
	if err != nil {
		return nil, err
	}

	// 1. Look up existing social account link by (provider, provider_user_id)
	socialAccount, err := s.repo.FindSocialAccount(ctx, identity.Provider, identity.ProviderUserID)
	if err == nil && socialAccount != nil {
		// Existing linked account found -> fetch user
		user, err := s.repo.FindUserByID(ctx, socialAccount.UserID)
		if err != nil {
			return nil, err
		}
		if user.Status == model.UserStatusDisabled || user.Status == model.UserStatusDeleted {
			return nil, autherrors.ErrAccountDisabled
		}
		return user, nil
	}

	if !errors.Is(err, repository.ErrSocialAccountNotFound) {
		return nil, err
	}

	// 2. Not linked yet. Check if email already exists in users table (Section 7 duplicate email policy)
	normalizedEmail := NormalizeEmail(identity.Email)
	emailExists, err := s.repo.ExistsByEmail(ctx, normalizedEmail)
	if err != nil {
		return nil, err
	}

	if emailExists {
		// Section 7 Rule 5: If email belongs to an existing account but provider is not linked, NEVER auto-merge.
		// Direct user to authenticate existing account before linking.
		return nil, autherrors.ErrAccountLinkRequired
	}

	// 3. Brand new user: create new user row and link social account
	var fullName *string
	if strings.TrimSpace(identity.FullName) != "" {
		name := strings.TrimSpace(identity.FullName)
		fullName = &name
	}

	now := time.Now().UTC()
	newUser := &model.User{
		FullName:            fullName,
		Email:               &normalizedEmail,
		Status:              model.UserStatusActive,
		FirstSetupCompleted: false, // triggers s03 onboarding flow in client
		EmailVerifiedAt:     &now,  // Google OIDC asserts verified email
	}

	newSocial := &model.SocialAccount{
		Provider:       identity.Provider,
		ProviderUserID: identity.ProviderUserID,
		ProviderEmail:  &normalizedEmail,
	}

	// Atomically insert user and social_account within a single database transaction.
	// Prevents orphaned user records that could permanently lock out users on partial failure.
	if err := s.repo.CreateUserWithSocialAccount(ctx, newUser, newSocial); err != nil {
		return nil, err
	}

	return newUser, nil
}

// CreateUserSession issues a real JWT access token and records a hashed refresh token in database (HM-SCR-02-BE-05).
func (s *authService) CreateUserSession(ctx context.Context, user *model.User, deviceID, platform, ip, userAgent string) (*dto.SessionData, error) {
	if user == nil {
		return nil, autherrors.ErrUnauthorized
	}
	if user.Status == model.UserStatusDisabled || user.Status == model.UserStatusDeleted {
		return nil, autherrors.ErrAccountDisabled
	}

	userEmail := ""
	if user.Email != nil {
		userEmail = *user.Email
	}

	accessToken, err := token.IssueAccessToken(s.jwtSecret, user.ID, userEmail, string(user.Status), s.accessExpiry)
	if err != nil {
		return nil, err
	}

	rawRefresh, refreshHash, err := token.GenerateRefreshToken()
	if err != nil {
		return nil, err
	}

	var dID *string
	if strings.TrimSpace(deviceID) != "" {
		trimmed := strings.TrimSpace(deviceID)
		dID = &trimmed
	}

	var plat *string
	if strings.TrimSpace(platform) != "" {
		trimmed := strings.TrimSpace(platform)
		plat = &trimmed
	}

	var ipAddr *string
	if strings.TrimSpace(ip) != "" {
		trimmed := strings.TrimSpace(ip)
		ipAddr = &trimmed
	}

	var uAgent *string
	if strings.TrimSpace(userAgent) != "" {
		trimmed := strings.TrimSpace(userAgent)
		uAgent = &trimmed
	}

	now := time.Now().UTC()
	refreshTokenModel := &model.RefreshToken{
		UserID:    user.ID,
		TokenHash: refreshHash,
		DeviceID:  dID,
		ExpiresAt: now.Add(s.refreshExpiry),
	}

	userSessionModel := &model.UserSession{
		UserID:    user.ID,
		DeviceID:  dID,
		Platform:  plat,
		IPAddress: ipAddr,
		UserAgent: uAgent,
	}

	if err := s.repo.CreateSession(ctx, userSessionModel, refreshTokenModel); err != nil {
		return nil, err
	}

	return &dto.SessionData{
		AccessToken:  accessToken,
		RefreshToken: rawRefresh,
		TokenType:    "Bearer",
		ExpiresIn:    int64(s.accessExpiry.Seconds()),
	}, nil
}

// RestoreSession validates the incoming refresh token hash, enforces token rotation and reuse detection,
// and issues a new access token and rotated refresh token (HM-SCR-02-BE-05).
func (s *authService) RestoreSession(ctx context.Context, req dto.RestoreSessionRequest, ip, userAgent string) (*dto.AuthSuccessData, error) {
	rawToken := strings.TrimSpace(req.RefreshToken)
	if rawToken == "" {
		return nil, autherrors.ErrSessionExpired
	}

	tokenHash := token.HashRefreshToken(rawToken)

	// 1. Look up refresh token record in DB by its hash
	storedToken, err := s.repo.FindRefreshTokenByHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, repository.ErrRefreshTokenNotFound) {
			return nil, autherrors.ErrSessionExpired
		}
		return nil, err
	}

	// 2. Token Reuse Detection: If token was already revoked, an adversary may have stolen it
	if storedToken.RevokedAt != nil {
		// Immediately revoke ALL sessions of this user across all devices
		_ = s.repo.RevokeAllUserTokens(ctx, storedToken.UserID)
		return nil, autherrors.ErrSessionRevoked
	}

	// 3. Check expiration
	if storedToken.ExpiresAt.Before(time.Now().UTC()) {
		return nil, autherrors.ErrSessionExpired
	}

	// 4. Fetch user and verify account status
	user, err := s.repo.FindUserByID(ctx, storedToken.UserID)
	if err != nil {
		if errors.Is(err, repository.ErrUserNotFound) {
			return nil, autherrors.ErrSessionExpired
		}
		return nil, err
	}

	if user.Status == model.UserStatusDisabled || user.Status == model.UserStatusDeleted {
		return nil, autherrors.ErrAccountDisabled
	}

	userEmail := ""
	if user.Email != nil {
		userEmail = *user.Email
	}

	// 5. Generate new pair (Token Rotation)
	newAccessToken, err := token.IssueAccessToken(s.jwtSecret, user.ID, userEmail, string(user.Status), s.accessExpiry)
	if err != nil {
		return nil, err
	}

	newRawRefresh, newRefreshHash, err := token.GenerateRefreshToken()
	if err != nil {
		return nil, err
	}

	var dID *string
	if strings.TrimSpace(req.DeviceID) != "" {
		trimmed := strings.TrimSpace(req.DeviceID)
		dID = &trimmed
	} else if storedToken.DeviceID != nil {
		dID = storedToken.DeviceID
	}

	var ipAddr *string
	if strings.TrimSpace(ip) != "" {
		trimmed := strings.TrimSpace(ip)
		ipAddr = &trimmed
	}

	var uAgent *string
	if strings.TrimSpace(userAgent) != "" {
		trimmed := strings.TrimSpace(userAgent)
		uAgent = &trimmed
	}

	now := time.Now().UTC()
	newRefreshTokenModel := &model.RefreshToken{
		UserID:    user.ID,
		TokenHash: newRefreshHash,
		DeviceID:  dID,
		ExpiresAt: now.Add(s.refreshExpiry),
	}

	newUserSessionModel := &model.UserSession{
		UserID:    user.ID,
		DeviceID:  dID,
		IPAddress: ipAddr,
		UserAgent: uAgent,
	}

	// 6. Atomically revoke old token and insert new rotated token + session
	if err := s.repo.RotateSession(ctx, storedToken.ID, newUserSessionModel, newRefreshTokenModel); err != nil {
		return nil, err
	}

	return &dto.AuthSuccessData{
		Session: dto.SessionData{
			AccessToken:  newAccessToken,
			RefreshToken: newRawRefresh,
			TokenType:    "Bearer",
			ExpiresIn:    int64(s.accessExpiry.Seconds()),
		},
		User: dto.UserData{
			ID:                  user.ID,
			Email:               userEmail,
			AccountStatus:       string(user.Status),
			FirstSetupCompleted: user.FirstSetupCompleted,
		},
	}, nil
}

// LinkProvider links an external OAuth provider identity to the authenticated user account (HM-SCR-02-BE-04).
// Business Rules:
// 1. Proof of existing account: currentUser must be authenticated and active.
// 2. Proof of provider identity: identity_token must be verified by the appropriate strategy.
// 3. Email conflict: If currentUser has an email and provider returns a different verified email -> EMAIL_CONFLICT.
// 4. Provider already linked: If provider + provider_user_id is linked to another user -> PROVIDER_ALREADY_LINKED.
// 5. Idempotent: If provider + provider_user_id is already linked to currentUser -> return success immediately.
// 6. Audit: Logs all linking outcomes via structured slog omitting tokens/credentials.
func (s *authService) LinkProvider(ctx context.Context, currentUser *model.User, req dto.LinkProviderRequest) (*dto.LinkProviderData, error) {
	if currentUser == nil {
		return nil, autherrors.ErrUnauthorized
	}
	if currentUser.Status == model.UserStatusDisabled || currentUser.Status == model.UserStatusDeleted {
		return nil, autherrors.ErrAccountDisabled
	}

	providerName := strings.ToLower(strings.TrimSpace(req.Provider))
	providerStrategy, ok := s.strategies[providerName]
	if !ok || providerStrategy == nil {
		return nil, autherrors.ErrUnsupportedProvider
	}

	identityToken := strings.TrimSpace(req.IdentityToken)
	if identityToken == "" {
		return nil, autherrors.ErrInvalidProviderToken
	}

	identity, err := providerStrategy.Verify(ctx, identityToken, "")
	if err != nil {
		reason := AuditReasonInvalidToken
		if errors.Is(err, autherrors.ErrEmailMissing) {
			reason = AuditReasonEmailMissing
		}
		slog.WarnContext(ctx, AuditEventLogName,
			"event", AuditEventLinkFailed,
			"user_id", currentUser.ID,
			"provider", providerName,
			"reason", reason,
		)
		return nil, err
	}

	// 1. Check if this provider account is already linked in database (Anti-hijacking & Idempotency)
	existingSocial, err := s.repo.FindSocialAccount(ctx, identity.Provider, identity.ProviderUserID)
	if err == nil && existingSocial != nil {
		if existingSocial.UserID != currentUser.ID {
			slog.WarnContext(ctx, AuditEventLogName,
				"event", AuditEventLinkFailed,
				"user_id", currentUser.ID,
				"provider", identity.Provider,
				"reason", AuditReasonProviderLinked,
			)
			return nil, autherrors.ErrProviderAlreadyLinked
		}

		// Idempotent: Already linked to this user
		slog.InfoContext(ctx, AuditEventLogName,
			"event", AuditEventAccountLinked,
			"user_id", currentUser.ID,
			"provider", identity.Provider,
			"provider_user_id", identity.ProviderUserID,
			"status", AuditStatusIdempotent,
		)
		return &dto.LinkProviderData{
			Provider: identity.Provider,
			LinkedAt: existingSocial.CreatedAt.UTC().Format(time.RFC3339),
		}, nil
	}

	if err != nil && !errors.Is(err, repository.ErrSocialAccountNotFound) {
		return nil, err
	}

	// 2. Email conflict check: If user has an email, verify provider email matches
	if currentUser.Email != nil && strings.TrimSpace(*currentUser.Email) != "" {
		if NormalizeEmail(identity.Email) != NormalizeEmail(*currentUser.Email) {
			slog.WarnContext(ctx, AuditEventLogName,
				"event", AuditEventLinkFailed,
				"user_id", currentUser.ID,
				"provider", identity.Provider,
				"reason", AuditReasonEmailConflict,
			)
			return nil, autherrors.ErrEmailConflict
		}
	} else {
		// If user has no email, ensure provider email isn't already taken by another account
		exists, err := s.repo.ExistsByEmail(ctx, NormalizeEmail(identity.Email))
		if err != nil {
			return nil, err
		}
		if exists {
			slog.WarnContext(ctx, AuditEventLogName,
				"event", AuditEventLinkFailed,
				"user_id", currentUser.ID,
				"provider", identity.Provider,
				"reason", AuditReasonEmailConflict,
			)
			return nil, autherrors.ErrEmailConflict
		}
	}

	// Link provider to user account
	now := time.Now().UTC()
	normalizedEmail := NormalizeEmail(identity.Email)
	newSocial := &model.SocialAccount{
		UserID:         currentUser.ID,
		Provider:       identity.Provider,
		ProviderUserID: identity.ProviderUserID,
		ProviderEmail:  &normalizedEmail,
		CreatedAt:      now,
	}

	if err := s.repo.CreateSocialAccount(ctx, newSocial); err != nil {
		return nil, err
	}

	slog.InfoContext(ctx, AuditEventLogName,
		"event", AuditEventAccountLinked,
		"user_id", currentUser.ID,
		"provider", identity.Provider,
		"provider_user_id", identity.ProviderUserID,
		"status", AuditStatusSuccess,
	)

	return &dto.LinkProviderData{
		Provider: identity.Provider,
		LinkedAt: now.Format(time.RFC3339),
	}, nil
}

// Logout invalidates the active session or all sessions for the user.
// Implements HM-SCR-02-BE-05 and Flow 01 (s19) session revocation.
func (s *authService) Logout(ctx context.Context, currentUser *model.User, req dto.LogoutRequest) (*dto.LogoutData, error) {
	if currentUser == nil || currentUser.ID == "" {
		return nil, autherrors.ErrUnauthorized
	}

	if req.AllDevices {
		if err := s.repo.RevokeAllUserTokens(ctx, currentUser.ID); err != nil {
			return nil, err
		}
		return &dto.LogoutData{
			LoggedOutAt: time.Now().UTC().Format(time.RFC3339),
		}, nil
	}

	tokenHash := token.HashRefreshToken(req.RefreshToken)
	storedToken, err := s.repo.FindRefreshTokenByHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, repository.ErrRefreshTokenNotFound) {
			return nil, autherrors.ErrSessionRevoked
		}
		return nil, err
	}

	// IDOR protection: confirm token ownership
	if storedToken.UserID != currentUser.ID {
		return nil, autherrors.ErrUnauthorized
	}

	// Idempotent: If already revoked, consider logout successfully processed
	if storedToken.RevokedAt != nil {
		return &dto.LogoutData{
			LoggedOutAt: storedToken.RevokedAt.UTC().Format(time.RFC3339),
		}, nil
	}

	if err := s.repo.RevokeSession(ctx, storedToken.ID); err != nil {
		return nil, err
	}

	return &dto.LogoutData{
		LoggedOutAt: time.Now().UTC().Format(time.RFC3339),
	}, nil
}
