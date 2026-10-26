package repository

import "context"

// AuthRepository defines the database access contract for the auth module.
type AuthRepository interface {
	Ping(ctx context.Context) error
}

type authRepository struct{}

// NewAuthRepository creates a new AuthRepository placeholder instance.
func NewAuthRepository() AuthRepository {
	return &authRepository{}
}

func (r *authRepository) Ping(_ context.Context) error {
	return nil
}
