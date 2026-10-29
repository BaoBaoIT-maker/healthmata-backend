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
}

type authService struct {
	repo repository.AuthRepository
}

// NewAuthService creates a new AuthService wired with an AuthRepository.
func NewAuthService(repo repository.AuthRepository) AuthService {
	return &authService{
		repo: repo,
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
	if s.repo == nil {
		return false, nil
	}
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

	if s.repo == nil {
		_ = bcrypt.CompareHashAndPassword([]byte(dummyBcryptHash), []byte(password))
		return nil, autherrors.ErrInvalidCredentials
	}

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
