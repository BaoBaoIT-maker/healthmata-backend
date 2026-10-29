package strategy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	autherrors "healthmata/internal/auth/errors"
)

const (
	// FacebookGraphMeEndpoint retrieves the user's basic profile and email.
	FacebookGraphMeEndpoint = "https://graph.facebook.com/me"
	// FacebookGraphDebugTokenEndpoint inspects access tokens to prevent confused deputy token reuse.
	FacebookGraphDebugTokenEndpoint = "https://graph.facebook.com/debug_token"
)

type facebookStrategy struct {
	appID      string
	appSecret  string
	httpClient *http.Client
}

// NewFacebookStrategy creates a Facebook Graph API token verification strategy.
func NewFacebookStrategy(appID, appSecret string, client *http.Client) ProviderStrategy {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	return &facebookStrategy{
		appID:      strings.TrimSpace(appID),
		appSecret:  strings.TrimSpace(appSecret),
		httpClient: client,
	}
}

type facebookDebugTokenResponse struct {
	Data struct {
		AppID     string `json:"app_id"`
		Type      string `json:"type"`
		IsValid   bool   `json:"is_valid"`
		UserID    string `json:"user_id"`
		ExpiresAt int64  `json:"expires_at"`
		Error     *struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
		} `json:"error"`
	} `json:"data"`
}

type facebookProfile struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Error *struct {
		Message string `json:"message"`
		Code    int    `json:"code"`
	} `json:"error"`
}

func (s *facebookStrategy) Verify(ctx context.Context, token, nonce string) (*ProviderIdentity, error) {
	cleanToken := strings.TrimSpace(token)
	if cleanToken == "" {
		return nil, autherrors.ErrInvalidProviderToken
	}

	// 1. Fail-closed: Server must be configured with Facebook App ID & Secret
	if s.appID == "" || s.appSecret == "" {
		return nil, autherrors.ErrInvalidProviderToken
	}

	// 2. Validate token ownership via debug_token endpoint (prevents Confused Deputy attack)
	appAccessToken := s.appID + "|" + s.appSecret
	debugURL := FacebookGraphDebugTokenEndpoint + "?input_token=" + url.QueryEscape(cleanToken) + "&access_token=" + url.QueryEscape(appAccessToken)
	debugReq, err := http.NewRequestWithContext(ctx, http.MethodGet, debugURL, nil)
	if err != nil {
		return nil, err
	}

	debugResp, err := s.httpClient.Do(debugReq)
	if err != nil {
		return nil, autherrors.ErrInvalidProviderToken
	}
	defer debugResp.Body.Close()

	if debugResp.StatusCode != http.StatusOK {
		return nil, autherrors.ErrInvalidProviderToken
	}

	debugBody, err := io.ReadAll(io.LimitReader(debugResp.Body, maxResponseBytes))
	if err != nil {
		return nil, err
	}

	var debugData facebookDebugTokenResponse
	if err := json.Unmarshal(debugBody, &debugData); err != nil {
		return nil, autherrors.ErrInvalidProviderToken
	}

	// Verify token validity, matching app ID, and optional expiration
	if !debugData.Data.IsValid || debugData.Data.AppID != s.appID || strings.TrimSpace(debugData.Data.UserID) == "" {
		return nil, autherrors.ErrInvalidProviderToken
	}
	if debugData.Data.ExpiresAt > 0 && time.Now().Unix() > debugData.Data.ExpiresAt {
		return nil, autherrors.ErrInvalidProviderToken
	}

	// 3. Fetch user profile from /me endpoint
	meURL := FacebookGraphMeEndpoint + "?fields=id,name,email&access_token=" + url.QueryEscape(cleanToken)
	meReq, err := http.NewRequestWithContext(ctx, http.MethodGet, meURL, nil)
	if err != nil {
		return nil, err
	}

	meResp, err := s.httpClient.Do(meReq)
	if err != nil {
		return nil, autherrors.ErrInvalidProviderToken
	}
	defer meResp.Body.Close()

	if meResp.StatusCode != http.StatusOK {
		return nil, autherrors.ErrInvalidProviderToken
	}

	meBody, err := io.ReadAll(io.LimitReader(meResp.Body, maxResponseBytes))
	if err != nil {
		return nil, err
	}

	var profile facebookProfile
	if err := json.Unmarshal(meBody, &profile); err != nil {
		return nil, autherrors.ErrInvalidProviderToken
	}

	if profile.Error != nil || strings.TrimSpace(profile.ID) == "" {
		return nil, autherrors.ErrInvalidProviderToken
	}

	cleanEmail := strings.ToLower(strings.TrimSpace(profile.Email))
	if cleanEmail == "" {
		// AUTH-05: Facebook accounts without verified email (phone-only sign up or denied email permission)
		return nil, autherrors.ErrEmailMissing
	}

	return &ProviderIdentity{
		Provider:       "facebook",
		ProviderUserID: profile.ID,
		Email:          cleanEmail,
		EmailVerified:  true,
		FullName:       profile.Name,
	}, nil
}
