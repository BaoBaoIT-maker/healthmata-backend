package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"healthmata/internal/auth/dto"
	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/model"
	"healthmata/internal/auth/repository"
	"healthmata/internal/auth/strategy"
	"healthmata/internal/auth/token"
	"healthmata/internal/config"
)

// Dummy bcrypt hash used when an email is not found or has no password hash.
// Pre-computed with bcrypt.DefaultCost (10) for timing equalization (~80-100ms) to defeat user enumeration.
const dummyBcryptHash = "$2a$10$OC0fIiPJTgEUX6.SIaCxK.yd4bC1LOujg0fE0BXCfwfOZCXEnsHCW"

// AuthService defines the business logic contract for the auth module.
type AuthService interface {
	HealthCheck(ctx context.Context) dto.HealthResponse
	NormalizeEmail(rawEmail string) string
	CheckEmailExists(ctx context.Context, rawEmail string) (bool, error)
	AuthenticateByEmail(ctx context.Context, email, password string) (*model.User, error)
	AuthenticateBySocial(ctx context.Context, req dto.SocialSignInRequest) (*model.User, error)
	CreateUserSession(ctx context.Context, user *model.User, deviceID, platform, ip, userAgent string) (*dto.SessionData, error)
	RestoreSession(ctx context.Context, req dto.RestoreSessionRequest, ip, userAgent string) (*dto.AuthSuccessData, error)
}

type authService struct {
	repo          repository.AuthRepository
	strategies    strategy.Registry
	jwtSecret     string
	accessExpiry  time.Duration
	refreshExpiry time.Duration
}

// NewAuthService creates a new AuthService wired with an AuthRepository, a Registry of token strategies, and JWT session configuration.
// Panics if repo is nil — a nil repository is a programmer error, not a runtime condition.
func NewAuthService(
	repo repository.AuthRepository,
	strategies strategy.Registry,
	jwtSecret string,
	accessExpiry time.Duration,
	refreshExpiry time.Duration,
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
	return &authService{
		repo:          repo,
		strategies:    strategies,
		jwtSecret:     jwtSecret,
		accessExpiry:  accessExpiry,
		refreshExpiry: refreshExpiry,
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

	return user, nil
}

// AuthenticateBySocial performs server-side identity verification for Google/Facebook (HM-SCR-02-BE-03):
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

	newUser := &model.User{
		FullName:            fullName,
		Email:               &normalizedEmail,
		Status:              model.UserStatusActive,
		FirstSetupCompleted: false, // triggers s03 onboarding flow in client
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
