package service

import (
	"context"

	"healthmata/internal/auth/dto"
	"healthmata/internal/auth/repository"
)

// AuthService defines the business logic contract for the auth module.
type AuthService interface {
	HealthCheck(ctx context.Context) dto.HealthResponse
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
