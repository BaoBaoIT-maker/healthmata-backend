package token

import "context"

// TokenProvider defines the contract for JWT/access/refresh token operations.
type TokenProvider interface {
	GenerateAccessToken(ctx context.Context, subject string) (string, error)
	VerifyToken(ctx context.Context, rawToken string) (string, error)
}
