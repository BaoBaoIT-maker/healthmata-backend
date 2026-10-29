package strategy

import (
	"context"
	"net/http"
)

const (
	maxResponseBytes = 1 << 20 // 1 MB limit to prevent response body exhaustion
)

// ProviderIdentity encapsulates verified profile information returned from an external provider.
type ProviderIdentity struct {
	Provider       string `json:"provider"`
	ProviderUserID string `json:"provider_user_id"`
	Email          string `json:"email"`
	EmailVerified  bool   `json:"email_verified"`
	FullName       string `json:"full_name,omitempty"`
}

// ProviderStrategy defines the strategy interface for validating third-party identity tokens.
type ProviderStrategy interface {
	Verify(ctx context.Context, token string, nonce string) (*ProviderIdentity, error)
}

// Registry maps provider names ("google", "facebook") to their respective strategy implementations.
type Registry map[string]ProviderStrategy

// NewDefaultRegistry builds the production strategy registry wired with environment credentials.
func NewDefaultRegistry(googleClientID, facebookAppID, facebookAppSecret string, client *http.Client) Registry {
	return Registry{
		"google":   NewGoogleStrategy(googleClientID, client),
		"facebook": NewFacebookStrategy(facebookAppID, facebookAppSecret, client),
	}
}
