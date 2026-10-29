package service

import (
	"context"
	"errors"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"healthmata/internal/auth/dto"
	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/model"
	"healthmata/internal/auth/repository"
	"healthmata/internal/auth/strategy"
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
}

type authService struct {
	repo       repository.AuthRepository
	strategies strategy.Registry
}

// NewAuthService creates a new AuthService wired with an AuthRepository and a Registry of token strategies.
// Panics if repo is nil — a nil repository is a programmer error, not a runtime condition.
func NewAuthService(repo repository.AuthRepository, strategies strategy.Registry) AuthService {
	if repo == nil {
		panic("auth: NewAuthService requires a non-nil AuthRepository")
	}
	if strategies == nil {
		strategies = make(strategy.Registry)
	}
	return &authService{
		repo:       repo,
		strategies: strategies,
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
