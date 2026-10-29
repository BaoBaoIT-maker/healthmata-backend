package strategy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	autherrors "healthmata/internal/auth/errors"
)

const (
	// GoogleTokenInfoEndpoint is Google's official OIDC ID token validation endpoint.
	GoogleTokenInfoEndpoint = "https://oauth2.googleapis.com/tokeninfo"
	// GoogleIssuerStandard is Google's standard OIDC issuer URL.
	GoogleIssuerStandard = "https://accounts.google.com"
	// GoogleIssuerLegacy is Google's legacy OIDC issuer without protocol prefix.
	GoogleIssuerLegacy = "accounts.google.com"
)

type googleStrategy struct {
	clientID   string
	httpClient *http.Client
}

// NewGoogleStrategy creates a Google OIDC token verifier strategy.
func NewGoogleStrategy(clientID string, client *http.Client) ProviderStrategy {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	return &googleStrategy{
		clientID:   strings.TrimSpace(clientID),
		httpClient: client,
	}
}

type googleTokenInfo struct {
	Iss           string `json:"iss"`
	Sub           string `json:"sub"`
	Aud           string `json:"aud"`
	Email         string `json:"email"`
	EmailVerified any    `json:"email_verified"` // Can be bool true or string "true"
	Name          string `json:"name"`
	Exp           string `json:"exp"`
	Error         string `json:"error"`
	ErrorDesc     string `json:"error_description"`
}

func (s *googleStrategy) Verify(ctx context.Context, token, nonce string) (*ProviderIdentity, error) {
	if strings.TrimSpace(token) == "" {
		return nil, autherrors.ErrInvalidProviderToken
	}

	// 1. Fail-closed: Server must be configured with a valid Google Client ID to prevent token spoofing
	if s.clientID == "" {
		return nil, autherrors.ErrInvalidProviderToken
	}

	reqURL := GoogleTokenInfoEndpoint + "?id_token=" + url.QueryEscape(token)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, autherrors.ErrInvalidProviderToken
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, autherrors.ErrInvalidProviderToken
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, err
	}

	var info googleTokenInfo
	if err := json.Unmarshal(body, &info); err != nil {
		return nil, autherrors.ErrInvalidProviderToken
	}

	// 2. Validate Issuer
	if info.Iss != GoogleIssuerStandard && info.Iss != GoogleIssuerLegacy {
		return nil, autherrors.ErrInvalidProviderToken
	}

	// 3. Validate Audience strictly against configured Google Client ID
	if info.Aud != s.clientID {
		return nil, autherrors.ErrInvalidProviderToken
	}

	// 4. Validate Expiry (fail-closed: exp must be present, numeric, and > now)
	if strings.TrimSpace(info.Exp) == "" {
		return nil, autherrors.ErrInvalidProviderToken
	}
	expInt, err := strconv.ParseInt(info.Exp, 10, 64)
	if err != nil || time.Now().Unix() > expInt {
		return nil, autherrors.ErrInvalidProviderToken
	}

	// 5. Validate Provider Subject ID
	if strings.TrimSpace(info.Sub) == "" {
		return nil, autherrors.ErrInvalidProviderToken
	}

	// 6. Validate Email and EmailVerified (AUTH-05 fallback)
	isVerified := false
	switch val := info.EmailVerified.(type) {
	case bool:
		isVerified = val
	case string:
		isVerified = strings.ToLower(val) == "true"
	}

	cleanEmail := strings.ToLower(strings.TrimSpace(info.Email))
	if cleanEmail == "" || !isVerified {
		return nil, autherrors.ErrEmailMissing
	}

	return &ProviderIdentity{
		Provider:       "google",
		ProviderUserID: info.Sub,
		Email:          cleanEmail,
		EmailVerified:  true,
		FullName:       info.Name,
	}, nil
}
