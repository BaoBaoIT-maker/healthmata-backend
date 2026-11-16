package auth_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
	"golang.org/x/crypto/bcrypt"

	"healthmata/internal/auth"
	"healthmata/internal/auth/dto"
	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/middleware"
	"healthmata/internal/auth/model"
	"healthmata/internal/auth/repository"
	"healthmata/internal/auth/service"
	"healthmata/internal/auth/strategy"
	"healthmata/internal/auth/token"
	pkgmiddleware "healthmata/pkg/middleware"
	"healthmata/pkg/response"
)

const (
	healthPath       = auth.RouteGroupPrefix + auth.HealthRoutePath
	signInEmailPath  = auth.RouteGroupPrefix + auth.SignInEmailRoutePath
	signInSocialPath = auth.RouteGroupPrefix + auth.SignInSocialRoutePath
	recoveryPath     = auth.RouteGroupPrefix + auth.RecoveryRoutePath
	restorePath      = auth.RouteGroupPrefix + auth.RestoreSessionRoutePath
	linkProviderPath = auth.RouteGroupPrefix + auth.LinkProviderRoutePath
	sessionPath      = auth.RouteGroupPrefix + auth.SessionRoutePath
	guardedRoutePath = auth.RouteGroupPrefix + "/test-guarded"

	// testJWTSecret is a fixed secret used across all unit tests.
	// Not a real secret — test-only, never deployed.
	testJWTSecret = "test_jwt_secret_32_characters_long!"
)

// mockAuthRepository implements repository.AuthRepository strictly for unit testing.
type mockAuthRepository struct {
	mu             sync.RWMutex
	users          map[string]*model.User
	usersByID      map[string]*model.User
	socialAccounts map[string]*model.SocialAccount
	refreshTokens  map[string]*model.RefreshToken
	userSessions   map[string]*model.UserSession
}

func newMockAuthRepo() *mockAuthRepository {
	activeHash := "$2a$10$k/pr6VuOZDu/Zitj8HNIB.fbbbBGYOdWnPaor0ray0i1Da.CDFAPe"
	disabledHash := "$2a$10$jvPxPuPTFgtxW3D.pHiUMuyrCtHqQPrA33n.nIL7s/KTXNEg6ValO"
	activeEmail := "test@example.com"
	disabledEmail := "disabled@example.com"
	activeID := "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"
	disabledID := "b0eebc99-9c0b-4ef8-bb6d-6bb9bd380a22"

	activeUser := &model.User{
		ID:                  activeID,
		Email:               &activeEmail,
		PasswordHash:        &activeHash,
		Status:              model.UserStatusActive,
		FirstSetupCompleted: false,
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	disabledUser := &model.User{
		ID:                  disabledID,
		Email:               &disabledEmail,
		PasswordHash:        &disabledHash,
		Status:              model.UserStatusDisabled,
		FirstSetupCompleted: false,
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	// Pre-link activeUser with google-linked-uid and disabledUser with google-disabled-uid
	return &mockAuthRepository{
		users: map[string]*model.User{
			activeEmail:   activeUser,
			disabledEmail: disabledUser,
		},
		usersByID: map[string]*model.User{
			activeID:   activeUser,
			disabledID: disabledUser,
		},
		socialAccounts: map[string]*model.SocialAccount{
			"google:google-linked-uid": {
				ID:             "sa-111",
				UserID:         activeID,
				Provider:       "google",
				ProviderUserID: "google-linked-uid",
				ProviderEmail:  &activeEmail,
				CreatedAt:      time.Now(),
			},
			"google:google-disabled-uid": {
				ID:             "sa-222",
				UserID:         disabledID,
				Provider:       "google",
				ProviderUserID: "google-disabled-uid",
				ProviderEmail:  &disabledEmail,
				CreatedAt:      time.Now(),
			},
		},
		refreshTokens: make(map[string]*model.RefreshToken),
		userSessions:  make(map[string]*model.UserSession),
	}
}

func (m *mockAuthRepository) Ping(_ context.Context) error {
	return nil
}

func (m *mockAuthRepository) FindByEmail(_ context.Context, normalizedEmail string) (*model.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.users[normalizedEmail]
	if !ok {
		return nil, repository.ErrUserNotFound
	}
	clone := *u
	return &clone, nil
}

func (m *mockAuthRepository) FindUserByID(_ context.Context, userID string) (*model.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.usersByID[userID]
	if !ok {
		return nil, repository.ErrUserNotFound
	}
	clone := *u
	return &clone, nil
}

func (m *mockAuthRepository) ExistsByEmail(_ context.Context, normalizedEmail string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.users[normalizedEmail]
	return ok, nil
}

func (m *mockAuthRepository) CreateUser(_ context.Context, user *model.User) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if user.ID == "" {
		user.ID = fmt.Sprintf("u-%d", time.Now().UnixNano())
	}
	if user.Email != nil {
		m.users[*user.Email] = user
		m.usersByID[user.ID] = user
	}
	return nil
}

func (m *mockAuthRepository) FindSocialAccount(_ context.Context, provider, providerUserID string) (*model.SocialAccount, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	key := provider + ":" + providerUserID
	sa, ok := m.socialAccounts[key]
	if !ok {
		return nil, repository.ErrSocialAccountNotFound
	}
	clone := *sa
	return &clone, nil
}

func (m *mockAuthRepository) CreateSocialAccount(_ context.Context, account *model.SocialAccount) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if account.ID == "" {
		account.ID = fmt.Sprintf("sa-%d", time.Now().UnixNano())
	}
	key := account.Provider + ":" + account.ProviderUserID
	m.socialAccounts[key] = account
	return nil
}

func (m *mockAuthRepository) CreateUserWithSocialAccount(ctx context.Context, user *model.User, account *model.SocialAccount) error {
	if err := m.CreateUser(ctx, user); err != nil {
		return err
	}
	account.UserID = user.ID
	return m.CreateSocialAccount(ctx, account)
}

func (m *mockAuthRepository) CreateSession(_ context.Context, session *model.UserSession, token *model.RefreshToken) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if token.ID == "" {
		token.ID = fmt.Sprintf("rt-%d", time.Now().UnixNano())
	}
	session.RefreshTokenID = token.ID
	if session.ID == "" {
		session.ID = fmt.Sprintf("sess-%d", time.Now().UnixNano())
	}
	m.refreshTokens[token.TokenHash] = token
	m.userSessions[session.ID] = session
	return nil
}

func (m *mockAuthRepository) FindRefreshTokenByHash(_ context.Context, tokenHash string) (*model.RefreshToken, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rt, ok := m.refreshTokens[tokenHash]
	if !ok {
		return nil, repository.ErrRefreshTokenNotFound
	}
	clone := *rt
	return &clone, nil
}

func (m *mockAuthRepository) RotateSession(_ context.Context, oldTokenID string, newSession *model.UserSession, newToken *model.RefreshToken) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for _, rt := range m.refreshTokens {
		if rt.ID == oldTokenID {
			rt.RevokedAt = &now
		}
	}
	if newToken.ID == "" {
		newToken.ID = fmt.Sprintf("rt-%d", time.Now().UnixNano())
	}
	newSession.RefreshTokenID = newToken.ID
	if newSession.ID == "" {
		newSession.ID = fmt.Sprintf("sess-%d", time.Now().UnixNano())
	}
	m.refreshTokens[newToken.TokenHash] = newToken
	m.userSessions[newSession.ID] = newSession
	return nil
}

func (m *mockAuthRepository) RevokeSession(_ context.Context, tokenID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for _, rt := range m.refreshTokens {
		if rt.ID == tokenID {
			rt.RevokedAt = &now
		}
	}
	for _, s := range m.userSessions {
		if s.RefreshTokenID == tokenID {
			s.RevokedAt = &now
		}
	}
	return nil
}

func (m *mockAuthRepository) RevokeAllUserTokens(_ context.Context, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for _, rt := range m.refreshTokens {
		if rt.UserID == userID {
			rt.RevokedAt = &now
		}
	}
	return nil
}

// mockProviderStrategy simulates third-party provider responses for unit testing.
type mockProviderStrategy struct {
	provider   string
	identities map[string]*strategy.ProviderIdentity
	errs       map[string]error
}

func newMockStrategies() strategy.Registry {
	googleStrategy := &mockProviderStrategy{
		provider: "google",
		identities: map[string]*strategy.ProviderIdentity{
			"valid_google_token": {
				Provider:       "google",
				ProviderUserID: "google-linked-uid",
				Email:          "test@example.com",
				EmailVerified:  true,
				FullName:       "Test User",
			},
			"conflict": {
				Provider:       "google",
				ProviderUserID: "google-unlinked-uid-111",
				Email:          "test@example.com",
				EmailVerified:  true,
				FullName:       "Test User",
			},
			"new_user": {
				Provider:       "google",
				ProviderUserID: "google-brand-new-uid-222",
				Email:          "brandnew.user@example.com",
				EmailVerified:  true,
				FullName:       "Brand New User",
			},
			"disabled_user": {
				Provider:       "google",
				ProviderUserID: "google-disabled-uid",
				Email:          "disabled@example.com",
				EmailVerified:  true,
				FullName:       "Disabled User",
			},
			"already_linked_other": {
				Provider:       "google",
				ProviderUserID: "google-disabled-uid",
				Email:          "test@example.com",
				EmailVerified:  true,
				FullName:       "Other User Linked",
			},
		},
		errs: map[string]error{
			"invalid":       autherrors.ErrInvalidProviderToken,
			"missing_email": autherrors.ErrEmailMissing,
		},
	}

	facebookStrategy := &mockProviderStrategy{
		provider: "facebook",
		identities: map[string]*strategy.ProviderIdentity{
			"valid_facebook_token": {
				Provider:       "facebook",
				ProviderUserID: "fb-uid-12345",
				Email:          "test@example.com",
				EmailVerified:  true,
				FullName:       "Test Facebook User",
			},
		},
		errs: map[string]error{
			"invalid":       autherrors.ErrInvalidProviderToken,
			"missing_email": autherrors.ErrEmailMissing,
		},
	}

	return strategy.Registry{
		"google":   googleStrategy,
		"facebook": facebookStrategy,
	}
}

func (m *mockProviderStrategy) Verify(_ context.Context, token string, nonce string) (*strategy.ProviderIdentity, error) {
	if err, ok := m.errs[token]; ok {
		return nil, err
	}
	if id, ok := m.identities[token]; ok {
		return id, nil
	}
	return nil, autherrors.ErrInvalidProviderToken
}

func setupTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(pkgmiddleware.CorrelationID())

	repo := newMockAuthRepo()
	strategies := newMockStrategies()
	svc := service.NewAuthService(repo, strategies, testJWTSecret, 15*time.Minute, 7*24*time.Hour)
	authMW := middleware.RequireAuth(testJWTSecret, repo)
	auth.InitModuleWithService(r, svc, authMW)
	return r
}

func postJSON(r *gin.Engine, path string, payload any) *httptest.ResponseRecorder {
	return postJSONWithAuth(r, path, "", payload)
}

func postJSONWithAuth(r *gin.Engine, path, bearerToken string, payload any) *httptest.ResponseRecorder {
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func deleteJSONWithAuth(r *gin.Engine, path, bearerToken string, payload any) *httptest.ResponseRecorder {
	var body []byte
	if payload != nil {
		body, _ = json.Marshal(payload)
	}
	req := httptest.NewRequest(http.MethodDelete, path, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// TestAuthHealthRoute verifies GET /auth/health and the success wrapper.
func TestAuthHealthRoute(t *testing.T) {
	router := setupTestRouter()
	req := httptest.NewRequest(http.MethodGet, healthPath, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	var resp response.SuccessResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	data, ok := resp.Data.(map[string]any)
	if !resp.Success || resp.Message != dto.MessageHealthOK || !ok || data["status"] != dto.StatusOK {
		t.Errorf("unexpected health response: %s", rec.Body.String())
	}
}

// TestAuthRootHealthRoute verifies GET / reuses auth health check.
func TestAuthRootHealthRoute(t *testing.T) {
	router := setupTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	var resp response.SuccessResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	data, ok := resp.Data.(map[string]any)
	if !resp.Success || resp.Message != dto.MessageHealthOK || !ok || data["status"] != dto.StatusOK {
		t.Errorf("unexpected health response: %s", rec.Body.String())
	}
}

// TestAuthHealthHeadRoutes verifies HEAD / and HEAD /auth/health return 200 OK with empty body.
func TestAuthHealthHeadRoutes(t *testing.T) {
	router := setupTestRouter()
	paths := []string{"/", healthPath}

	for _, p := range paths {
		req := httptest.NewRequest(http.MethodHead, p, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("expected status %d for HEAD %s, got %d", http.StatusOK, p, rec.Code)
		}
	}
}

// TestCorrelationIDMiddleware ensures X-Correlation-ID header is always generated and returned.
func TestCorrelationIDMiddleware(t *testing.T) {
	router := setupTestRouter()
	req := httptest.NewRequest(http.MethodGet, healthPath, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	corrID := rec.Header().Get(pkgmiddleware.HeaderCorrelationID)
	if corrID == "" {
		t.Errorf("expected header %s in response, got empty", pkgmiddleware.HeaderCorrelationID)
	}
}

// TestEmailNormalization verifies Section 7 normalization business rules:
// - Trim leading/trailing whitespace
// - Case-insensitive lowercase
// - Strictly preserve dots and +tags (no Gmail/provider-specific rules)
func TestEmailNormalization(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "Trims leading and trailing whitespace",
			input:    "   user@example.com   ",
			expected: "user@example.com",
		},
		{
			name:     "Converts uppercase domain and local part to lowercase",
			input:    "USER.Name@EXAMPLE.COM",
			expected: "user.name@example.com",
		},
		{
			name:     "Preserves dots in local part (no Gmail dot stripping)",
			input:    "john.doe.personal@gmail.com",
			expected: "john.doe.personal@gmail.com",
		},
		{
			name:     "Preserves plus tags in local part (no Gmail plus stripping)",
			input:    "john.doe+work@gmail.com",
			expected: "john.doe+work@gmail.com",
		},
		{
			name:     "Handles tabs and newline whitespace around email",
			input:    "\t  hello.world+test@sub.domain.org \n",
			expected: "hello.world+test@sub.domain.org",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			actual := service.NormalizeEmail(tc.input)
			if actual != tc.expected {
				t.Errorf("NormalizeEmail(%q) = %q; want %q", tc.input, actual, tc.expected)
			}
		})
	}
}

// TestEmailSignInContract verifies happy path, invalid credentials, and disabled account.
func TestEmailSignInContract(t *testing.T) {
	router := setupTestRouter()

	// 1. Happy path (200 OK)
	rec := postJSON(router, signInEmailPath, dto.EmailSignInRequest{
		Email:    "test@example.com",
		Password: "CorrectPassword123!",
		Platform: "ios",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var successResp response.SuccessResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &successResp)
	if successResp.Message != dto.MessageSignInSuccess {
		t.Errorf("expected message %s, got %s", dto.MessageSignInSuccess, successResp.Message)
	}

	// 2. Wrong credentials (401 INVALID_CREDENTIALS)
	recWrong := postJSON(router, signInEmailPath, dto.EmailSignInRequest{
		Email:    "test@example.com",
		Password: "wrong_password",
	})
	if recWrong.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", recWrong.Code)
	}
	var errResp response.ErrorResponse
	_ = json.Unmarshal(recWrong.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.INVALID_CREDENTIALS) {
		t.Errorf("expected error code %s, got %s", autherrors.INVALID_CREDENTIALS, errResp.Error.Code)
	}

	// 3. Non-existent email must return identical generic 401 INVALID_CREDENTIALS (anti-enumeration)
	recNonExistent := postJSON(router, signInEmailPath, dto.EmailSignInRequest{
		Email:    "nobody_exists@example.com",
		Password: "random_password",
	})
	if recNonExistent.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401 for non-existent email, got %d", recNonExistent.Code)
	}
	var errNonExistent response.ErrorResponse
	_ = json.Unmarshal(recNonExistent.Body.Bytes(), &errNonExistent)
	if errNonExistent.Error.Code != string(autherrors.INVALID_CREDENTIALS) {
		t.Errorf("expected generic error code %s, got %s", autherrors.INVALID_CREDENTIALS, errNonExistent.Error.Code)
	}

	// 4. Disabled account (403 ACCOUNT_DISABLED)
	recDisabled := postJSON(router, signInEmailPath, dto.EmailSignInRequest{
		Email:    "disabled@example.com",
		Password: "disabled_account",
	})
	if recDisabled.Code != http.StatusForbidden {
		t.Fatalf("expected status 403, got %d", recDisabled.Code)
	}
	var errDisabled response.ErrorResponse
	_ = json.Unmarshal(recDisabled.Body.Bytes(), &errDisabled)
	if errDisabled.Error.Code != string(autherrors.ACCOUNT_DISABLED) {
		t.Errorf("expected error code %s, got %s", autherrors.ACCOUNT_DISABLED, errDisabled.Error.Code)
	}
}

// TestTimingAttackMitigation verifies that non-existent email authentication incurs bcrypt CPU work
// to neutralize user enumeration via response timing differences.
func TestTimingAttackMitigation(t *testing.T) {
	repo := newMockAuthRepo()
	svc := service.NewAuthService(repo, nil, testJWTSecret, 15*time.Minute, 7*24*time.Hour)

	ctx := context.Background()

	// Authentication against a non-existent email must run dummy bcrypt comparison
	start := time.Now()
	_, err := svc.AuthenticateByEmail(ctx, "nonexistent_timing_probe@example.com", "any_password_123")
	duration := time.Since(start)

	if err != autherrors.ErrInvalidCredentials {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}

	// Bcrypt DefaultCost (10) derivation takes at least 25ms on modern hardware
	if duration < 25*time.Millisecond {
		t.Errorf("expected bcrypt timing delay (>25ms), but completed in %v (dummy bcrypt may not be executing)", duration)
	}
}

// TestCheckEmailExists verifies duplicate email check logic.
func TestCheckEmailExists(t *testing.T) {
	repo := newMockAuthRepo()
	svc := service.NewAuthService(repo, nil, testJWTSecret, 15*time.Minute, 7*24*time.Hour)
	ctx := context.Background()

	// Existing email (with uppercase and whitespace to check normalization)
	exists, err := svc.CheckEmailExists(ctx, "  TEST@example.com  ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !exists {
		t.Errorf("expected email to exist")
	}

	// Non-existent email
	notExists, err := svc.CheckEmailExists(ctx, "unique_new_email@example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if notExists {
		t.Errorf("expected email not to exist")
	}
}

// TestSocialSignInContract verifies HM-SCR-02-BE-03 happy path, new user, conflict, and missing email.
func TestSocialSignInContract(t *testing.T) {
	router := setupTestRouter()

	// 1. Happy path: linked Google user (200 OK)
	rec := postJSON(router, signInSocialPath, dto.SocialSignInRequest{
		Provider:      "google",
		IdentityToken: "valid_google_token",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var successResp response.SuccessResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &successResp)
	if successResp.Message != dto.MessageSocialSignInSuccess {
		t.Errorf("expected message %s, got %s", dto.MessageSocialSignInSuccess, successResp.Message)
	}

	// 2. Brand new Google user (200 OK with first_setup_completed = false)
	recNew := postJSON(router, signInSocialPath, dto.SocialSignInRequest{
		Provider:      "google",
		IdentityToken: "new_user",
	})
	if recNew.Code != http.StatusOK {
		t.Fatalf("expected status 200 for new user, got %d: %s", recNew.Code, recNew.Body.String())
	}
	var newResp response.SuccessResponse
	_ = json.Unmarshal(recNew.Body.Bytes(), &newResp)
	userData, ok := newResp.Data.(map[string]any)["user"].(map[string]any)
	if !ok || userData["first_setup_completed"] != false {
		t.Errorf("expected first_setup_completed=false for new user, got %v", userData)
	}

	// 3. Email conflict: email exists in HealMata but unlinked to this Google ID (409 ACCOUNT_LINK_REQUIRED)
	recConflict := postJSON(router, signInSocialPath, dto.SocialSignInRequest{
		Provider:      "google",
		IdentityToken: "conflict",
	})
	if recConflict.Code != http.StatusConflict {
		t.Fatalf("expected status 409, got %d: %s", recConflict.Code, recConflict.Body.String())
	}
	var errResp response.ErrorResponse
	_ = json.Unmarshal(recConflict.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.ACCOUNT_LINK_REQUIRED) {
		t.Errorf("expected error code %s, got %s", autherrors.ACCOUNT_LINK_REQUIRED, errResp.Error.Code)
	}

	// 4. Missing / unverified email (AUTH-05 -> 422 EMAIL_MISSING)
	recMissing := postJSON(router, signInSocialPath, dto.SocialSignInRequest{
		Provider:      "google",
		IdentityToken: "missing_email",
	})
	if recMissing.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected status 422 for missing email, got %d", recMissing.Code)
	}

	// 5. Invalid provider token (401 INVALID_PROVIDER_TOKEN)
	recInvalid := postJSON(router, signInSocialPath, dto.SocialSignInRequest{
		Provider:      "google",
		IdentityToken: "invalid",
	})
	if recInvalid.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401 for invalid token, got %d", recInvalid.Code)
	}

	// 6. Unsupported provider (e.g. twitter) -> 400 AUTH_VALIDATION_ERROR
	recUnsupported := postJSON(router, signInSocialPath, dto.SocialSignInRequest{
		Provider:      "twitter",
		IdentityToken: "any_token",
	})
	if recUnsupported.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400 for unsupported provider, got %d", recUnsupported.Code)
	}

	// 7. Disabled social account (403 ACCOUNT_DISABLED)
	recDisabled := postJSON(router, signInSocialPath, dto.SocialSignInRequest{
		Provider:      "google",
		IdentityToken: "disabled_user",
	})
	if recDisabled.Code != http.StatusForbidden {
		t.Fatalf("expected status 403 for disabled account, got %d", recDisabled.Code)
	}
}

// TestGoogleVerifierServerSide verifies the HTTP tokeninfo parser, issuer/aud/exp checks using an httptest server.
func TestGoogleVerifierServerSide(t *testing.T) {
	expectedClientID := "my-google-client-id.apps.googleusercontent.com"

	// Mock Google TokenInfo Server
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.URL.Query().Get("id_token")
		switch token {
		case "valid_token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iss":            "https://accounts.google.com",
				"sub":            "108204820482048",
				"aud":            expectedClientID,
				"email":          "user@example.com",
				"email_verified": true,
				"name":           "Google User",
				"exp":            fmt.Sprintf("%d", time.Now().Add(1*time.Hour).Unix()),
			})
		case "wrong_aud":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iss":            "https://accounts.google.com",
				"sub":            "108204820482048",
				"aud":            "foreign-client-id.apps.googleusercontent.com",
				"email":          "user@example.com",
				"email_verified": true,
				"exp":            fmt.Sprintf("%d", time.Now().Add(1*time.Hour).Unix()),
			})
		case "unverified_email":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iss":            "https://accounts.google.com",
				"sub":            "108204820482048",
				"aud":            expectedClientID,
				"email":          "unverified@example.com",
				"email_verified": false,
				"exp":            fmt.Sprintf("%d", time.Now().Add(1*time.Hour).Unix()),
			})
		case "expired_token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iss":            "https://accounts.google.com",
				"sub":            "108204820482048",
				"aud":            expectedClientID,
				"email":          "user@example.com",
				"email_verified": true,
				"exp":            fmt.Sprintf("%d", time.Now().Add(-1*time.Hour).Unix()),
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error_description": "Invalid Value",
			})
		}
	})

	mockServer := httptest.NewServer(handler)
	defer mockServer.Close()

	customClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			newReq, _ := http.NewRequestWithContext(req.Context(), req.Method, mockServer.URL+req.URL.RequestURI(), req.Body)
			return http.DefaultTransport.RoundTrip(newReq)
		}),
		Timeout: 2 * time.Second,
	}

	v := strategy.NewGoogleStrategy(expectedClientID, customClient)
	ctx := context.Background()

	// 1. Valid Token -> Success
	id, err := v.Verify(ctx, "valid_token", "")
	if err != nil || id.ProviderUserID != "108204820482048" || id.Email != "user@example.com" {
		t.Fatalf("expected valid identity, got %v, err=%v", id, err)
	}

	// 2. Confused Deputy (wrong aud) -> Rejected
	_, errAud := v.Verify(ctx, "wrong_aud", "")
	if errAud != autherrors.ErrInvalidProviderToken {
		t.Errorf("expected ErrInvalidProviderToken on wrong aud, got %v", errAud)
	}

	// 3. Unverified email -> Rejected with ErrEmailMissing
	_, errEmail := v.Verify(ctx, "unverified_email", "")
	if errEmail != autherrors.ErrEmailMissing {
		t.Errorf("expected ErrEmailMissing on unverified email, got %v", errEmail)
	}

	// 4. Expired token -> Rejected
	_, errExp := v.Verify(ctx, "expired_token", "")
	if errExp != autherrors.ErrInvalidProviderToken {
		t.Errorf("expected ErrInvalidProviderToken on expired token, got %v", errExp)
	}

	// 5. Invalid token -> Rejected
	_, errBad := v.Verify(ctx, "bad_token", "")
	if errBad != autherrors.ErrInvalidProviderToken {
		t.Errorf("expected ErrInvalidProviderToken on bad token, got %v", errBad)
	}

	// 6. Fail-closed: unconfigured client ID must reject token even if valid
	vUnconfigured := strategy.NewGoogleStrategy("", customClient)
	_, errUnconfigured := vUnconfigured.Verify(ctx, "valid_token", "")
	if errUnconfigured != autherrors.ErrInvalidProviderToken {
		t.Errorf("expected ErrInvalidProviderToken when clientID is unconfigured, got %v", errUnconfigured)
	}
}

// TestFacebookStrategyServerSide tests debug_token validation (confused deputy mitigation) and profile extraction.
func TestFacebookStrategyServerSide(t *testing.T) {
	appID := "123456789012345"
	appSecret := "test_facebook_secret_999"

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch path {
		case "/debug_token":
			inputToken := r.URL.Query().Get("input_token")
			switch inputToken {
			case "valid_fb_token":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": map[string]any{
						"app_id":     appID,
						"type":       "USER",
						"is_valid":   true,
						"user_id":    "fb-user-111222",
						"expires_at": time.Now().Add(1 * time.Hour).Unix(),
					},
				})
			case "confused_deputy_token":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": map[string]any{
						"app_id":     "different_app_9999",
						"type":       "USER",
						"is_valid":   true,
						"user_id":    "fb-user-111222",
						"expires_at": time.Now().Add(1 * time.Hour).Unix(),
					},
				})
			case "missing_email_token":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": map[string]any{
						"app_id":     appID,
						"type":       "USER",
						"is_valid":   true,
						"user_id":    "fb-user-333444",
						"expires_at": time.Now().Add(1 * time.Hour).Unix(),
					},
				})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": map[string]any{
						"is_valid": false,
					},
				})
			}
		case "/me":
			token := r.URL.Query().Get("access_token")
			switch token {
			case "valid_fb_token":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":    "fb-user-111222",
					"name":  "Facebook Verified User",
					"email": "fb_user@example.com",
				})
			case "missing_email_token":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":   "fb-user-333444",
					"name": "Phone Only User",
				})
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	mockServer := httptest.NewServer(handler)
	defer mockServer.Close()

	customClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			newReq, _ := http.NewRequestWithContext(req.Context(), req.Method, mockServer.URL+req.URL.RequestURI(), req.Body)
			return http.DefaultTransport.RoundTrip(newReq)
		}),
		Timeout: 2 * time.Second,
	}

	fb := strategy.NewFacebookStrategy(appID, appSecret, customClient)
	ctx := context.Background()

	// 1. Valid Facebook Token -> Success
	id, err := fb.Verify(ctx, "valid_fb_token", "")
	if err != nil || id.ProviderUserID != "fb-user-111222" || id.Email != "fb_user@example.com" {
		t.Fatalf("expected valid facebook identity, got %v, err=%v", id, err)
	}

	// 2. Confused Deputy Attack (token issued to different App ID) -> Rejected
	_, errDeputy := fb.Verify(ctx, "confused_deputy_token", "")
	if errDeputy != autherrors.ErrInvalidProviderToken {
		t.Errorf("expected ErrInvalidProviderToken on confused deputy token, got %v", errDeputy)
	}

	// 3. Missing Email (AUTH-05) -> ErrEmailMissing
	_, errMissingEmail := fb.Verify(ctx, "missing_email_token", "")
	if errMissingEmail != autherrors.ErrEmailMissing {
		t.Errorf("expected ErrEmailMissing on phone-only facebook account, got %v", errMissingEmail)
	}

	// 4. Fail-closed: unconfigured app credentials -> Rejected
	fbUnconfigured := strategy.NewFacebookStrategy("", "", customClient)
	_, errUnconfigured := fbUnconfigured.Verify(ctx, "valid_fb_token", "")
	if errUnconfigured != autherrors.ErrInvalidProviderToken {
		t.Errorf("expected ErrInvalidProviderToken when appID is missing, got %v", errUnconfigured)
	}
}

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// TestAccountRecoveryContract verifies anti-user enumeration generic response.
// ponytail: rate limiting (429) test will be added when real middleware (Redis/DB counter) is implemented.
func TestAccountRecoveryContract(t *testing.T) {
	router := setupTestRouter()

	// 1. Generic response (200 OK) for any email — existing or not (anti-enumeration)
	rec := postJSON(router, recoveryPath, dto.AccountRecoveryRequest{
		Email: "nonexistent@example.com",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	var successResp response.SuccessResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &successResp)
	if successResp.Message != dto.MessageRecoverySent {
		t.Errorf("expected message %s, got %s", dto.MessageRecoverySent, successResp.Message)
	}
}

// TestRestoreSessionContract verifies session restore and session expired error.
func TestRestoreSessionContract(t *testing.T) {
	router := setupTestRouter()

	// 1. First sign in to obtain a valid session with real refresh token
	signInRec := postJSON(router, signInEmailPath, dto.EmailSignInRequest{
		Email:    "test@example.com",
		Password: "CorrectPassword123!",
	})
	if signInRec.Code != http.StatusOK {
		t.Fatalf("sign-in failed: expected 200, got %d (body: %s)", signInRec.Code, signInRec.Body.String())
	}
	var signInResp struct {
		Success bool                `json:"success"`
		Data    dto.AuthSuccessData `json:"data"`
	}
	if err := json.Unmarshal(signInRec.Body.Bytes(), &signInResp); err != nil {
		t.Fatalf("failed to parse sign in response: %v", err)
	}
	validRefreshToken := signInResp.Data.Session.RefreshToken
	if validRefreshToken == "" {
		t.Fatalf("expected non-empty refresh token from sign in")
	}

	// 2. Happy path: Restore session with real refresh token (200 OK)
	rec := postJSON(router, restorePath, dto.RestoreSessionRequest{
		RefreshToken: validRefreshToken,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	var restoreResp struct {
		Success bool                `json:"success"`
		Data    dto.AuthSuccessData `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &restoreResp)
	rotatedRefreshToken := restoreResp.Data.Session.RefreshToken
	if rotatedRefreshToken == "" || rotatedRefreshToken == validRefreshToken {
		t.Fatalf("expected new rotated refresh token, got %s", rotatedRefreshToken)
	}

	// 3. Token Reuse Detection: re-using the old revoked refresh token triggers reuse detection
	reuseRec := postJSON(router, restorePath, dto.RestoreSessionRequest{
		RefreshToken: validRefreshToken,
	})
	if reuseRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401 for revoked token reuse, got %d", reuseRec.Code)
	}
	var errResp response.ErrorResponse
	_ = json.Unmarshal(reuseRec.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.SESSION_REVOKED) {
		t.Errorf("expected error code %s, got %s", autherrors.SESSION_REVOKED, errResp.Error.Code)
	}

	// 4. Unknown/Expired token (401 SESSION_EXPIRED)
	recExpired := postJSON(router, restorePath, dto.RestoreSessionRequest{
		RefreshToken: "unknown_or_expired_refresh_token_12345",
	})
	if recExpired.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", recExpired.Code)
	}
	_ = json.Unmarshal(recExpired.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.SESSION_EXPIRED) {
		t.Errorf("expected error code %s, got %s", autherrors.SESSION_EXPIRED, errResp.Error.Code)
	}
}

// TestLinkProviderContract verifies HM-SCR-02-BE-04 provider linking:
// 1. Authentication requirement (Bearer access token)
// 2. Happy path linking for unlinked provider
// 3. Idempotent re-linking
// 4. Email conflict rejection (409 EMAIL_CONFLICT)
// 5. Cross-account access rejection (409 PROVIDER_ALREADY_LINKED)
// 6. Invalid provider token rejection (401 INVALID_PROVIDER_TOKEN)
// 7. Unsupported provider rejection (400 AUTH_VALIDATION_ERROR)
func TestLinkProviderContract(t *testing.T) {
	router := setupTestRouter()

	activeID := "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"
	activeEmail := "test@example.com"
	activeTok, err := token.IssueAccessToken(testJWTSecret, activeID, activeEmail, string(model.UserStatusActive), 15*time.Minute)
	if err != nil {
		t.Fatalf("failed to issue active access token: %v", err)
	}

	// 1. Missing Authorization header -> 401 AUTH_UNAUTHORIZED
	recNoAuth := postJSON(router, linkProviderPath, dto.LinkProviderRequest{
		Provider:      "google",
		IdentityToken: "conflict",
	})
	if recNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth header, got %d", recNoAuth.Code)
	}
	var errResp response.ErrorResponse
	_ = json.Unmarshal(recNoAuth.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.AUTH_UNAUTHORIZED) {
		t.Errorf("expected AUTH_UNAUTHORIZED, got %s", errResp.Error.Code)
	}

	// 2. Happy Path: Link unlinked Google account matching user email -> 200 PROVIDER_LINKED_SUCCESS
	recSuccess := postJSONWithAuth(router, linkProviderPath, activeTok, dto.LinkProviderRequest{
		Provider:      "google",
		IdentityToken: "conflict", // maps to ProviderUserID: "google-unlinked-uid-111", email: "test@example.com"
	})
	if recSuccess.Code != http.StatusOK {
		t.Fatalf("expected 200 for successful link, got %d (body: %s)", recSuccess.Code, recSuccess.Body.String())
	}
	var successResp response.SuccessResponse
	_ = json.Unmarshal(recSuccess.Body.Bytes(), &successResp)
	if successResp.Message != dto.MessageProviderLinked {
		t.Errorf("expected message %s, got %s", dto.MessageProviderLinked, successResp.Message)
	}
	linkData, ok := successResp.Data.(map[string]any)
	if !ok || linkData["provider"] != "google" || linkData["linked_at"] == "" {
		t.Errorf("unexpected link data: %v", successResp.Data)
	}

	// 3. Idempotent: Linking the same account again -> 200 PROVIDER_LINKED_SUCCESS
	recIdempotent := postJSONWithAuth(router, linkProviderPath, activeTok, dto.LinkProviderRequest{
		Provider:      "google",
		IdentityToken: "conflict",
	})
	if recIdempotent.Code != http.StatusOK {
		t.Fatalf("expected 200 for idempotent link, got %d", recIdempotent.Code)
	}

	// 4. Email Conflict: Provider returns different verified email -> 409 EMAIL_CONFLICT
	recConflict := postJSONWithAuth(router, linkProviderPath, activeTok, dto.LinkProviderRequest{
		Provider:      "google",
		IdentityToken: "new_user", // maps to email: "brandnew.user@example.com" != "test@example.com"
	})
	if recConflict.Code != http.StatusConflict {
		t.Fatalf("expected 409 for email conflict, got %d", recConflict.Code)
	}
	_ = json.Unmarshal(recConflict.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.EMAIL_CONFLICT) {
		t.Errorf("expected EMAIL_CONFLICT, got %s", errResp.Error.Code)
	}

	// 5. Cross-Account Conflict: Provider account already linked to another user -> 409 PROVIDER_ALREADY_LINKED
	recAlreadyLinked := postJSONWithAuth(router, linkProviderPath, activeTok, dto.LinkProviderRequest{
		Provider:      "google",
		IdentityToken: "already_linked_other", // maps to google-disabled-uid (linked to disabled user)
	})
	if recAlreadyLinked.Code != http.StatusConflict {
		t.Fatalf("expected 409 for already linked provider, got %d", recAlreadyLinked.Code)
	}
	_ = json.Unmarshal(recAlreadyLinked.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.PROVIDER_ALREADY_LINKED) {
		t.Errorf("expected PROVIDER_ALREADY_LINKED, got %s", errResp.Error.Code)
	}

	// 6. Invalid Provider Token -> 401 INVALID_PROVIDER_TOKEN
	recInvalid := postJSONWithAuth(router, linkProviderPath, activeTok, dto.LinkProviderRequest{
		Provider:      "google",
		IdentityToken: "invalid",
	})
	if recInvalid.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for invalid provider token, got %d", recInvalid.Code)
	}
	_ = json.Unmarshal(recInvalid.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.INVALID_PROVIDER_TOKEN) {
		t.Errorf("expected INVALID_PROVIDER_TOKEN, got %s", errResp.Error.Code)
	}

	// 7. Unsupported Provider -> 400 AUTH_VALIDATION_ERROR
	recUnsupported := postJSONWithAuth(router, linkProviderPath, activeTok, dto.LinkProviderRequest{
		Provider:      "unsupported_oauth",
		IdentityToken: "any_token",
	})
	if recUnsupported.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported provider, got %d", recUnsupported.Code)
	}
	_ = json.Unmarshal(recUnsupported.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.AUTH_VALIDATION_ERROR) {
		t.Errorf("expected AUTH_VALIDATION_ERROR, got %s", errResp.Error.Code)
	}
}

// TestRequireAuthFailsClosed ensures the placeholder guard rejects requests.
func TestRequireAuthFailsClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	reached := false
	repo := newMockAuthRepo()
	router.GET(guardedRoutePath, middleware.RequireAuth(testJWTSecret, repo), func(c *gin.Context) { reached = true })

	req := httptest.NewRequest(http.MethodGet, guardedRoutePath, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized || reached {
		t.Errorf("guard must reject: status=%d handlerReached=%v", rec.Code, reached)
	}
}

// TestLivePostgresEmailAndSocialLookup runs full end-to-end repository queries against PostgreSQL if DATABASE_URL is available.
func TestLivePostgresEmailAndSocialLookup(t *testing.T) {
	_ = godotenv.Load("../../.env")
	_ = godotenv.Load("../.env")
	_ = godotenv.Load(".env")

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("skipping live postgres test: DATABASE_URL not set")
	}

	db, err := sql.Open("pgx", dbURL)
	if err != nil {
		t.Skipf("skipping live postgres test: connect failed: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("skipping live postgres test: database unreachable: %v", err)
	}

	repo := repository.NewAuthRepository(db)
	svc := service.NewAuthService(repo, nil, testJWTSecret, 15*time.Minute, 7*24*time.Hour)

	testEmail := "live_test_social_user@example.com"
	rawPassword := "SecurePassword123!"
	pwHashBytes, err := bcrypt.GenerateFromPassword([]byte(rawPassword), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	pwHash := string(pwHashBytes)

	// Clean up any residual test data before and after test
	defer func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM users WHERE email = $1", testEmail)
	}()
	_, _ = db.ExecContext(ctx, "DELETE FROM users WHERE email = $1", testEmail)

	newUser := &model.User{
		Email:        &testEmail,
		PasswordHash: &pwHash,
		Status:       model.UserStatusActive,
	}
	if err := repo.CreateUser(ctx, newUser); err != nil {
		t.Fatalf("failed to create live test user: %v", err)
	}

	// 1. ExistsByEmail with unnormalized case and padding
	exists, err := svc.CheckEmailExists(ctx, "   LIVE_TEST_SOCIAL_USER@example.com   ")
	if err != nil || !exists {
		t.Errorf("expected CheckEmailExists to find user, exists=%v err=%v", exists, err)
	}

	// 2. Create and Find Social Account in PostgreSQL
	socialAcc := &model.SocialAccount{
		UserID:         newUser.ID,
		Provider:       "google",
		ProviderUserID: "live-google-uid-8888",
		ProviderEmail:  &testEmail,
	}
	if err := repo.CreateSocialAccount(ctx, socialAcc); err != nil {
		t.Fatalf("failed to create live social account: %v", err)
	}

	foundSocial, err := repo.FindSocialAccount(ctx, "google", "live-google-uid-8888")
	if err != nil || foundSocial.UserID != newUser.ID {
		t.Fatalf("expected to find live social account, got: %v, err=%v", foundSocial, err)
	}

	// 3. Find User by ID
	foundUser, err := repo.FindUserByID(ctx, foundSocial.UserID)
	if err != nil || foundUser.ID != newUser.ID {
		t.Fatalf("expected to find user by ID, got: %v, err=%v", foundUser, err)
	}

	// 4. Test Atomic Transaction: CreateUserWithSocialAccount
	atomicEmail := "live_atomic_social@example.com"
	defer func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM users WHERE email = $1", atomicEmail)
	}()
	atomicUser := &model.User{
		Email:               &atomicEmail,
		Status:              model.UserStatusActive,
		FirstSetupCompleted: false,
	}
	atomicSocial := &model.SocialAccount{
		Provider:       "facebook",
		ProviderUserID: "live-fb-atomic-112233",
		ProviderEmail:  &atomicEmail,
	}
	if err := repo.CreateUserWithSocialAccount(ctx, atomicUser, atomicSocial); err != nil {
		t.Fatalf("failed to atomically create user with social account: %v", err)
	}
	if atomicUser.ID == "" || atomicSocial.ID == "" || atomicSocial.UserID != atomicUser.ID {
		t.Fatalf("atomic creation failed to link user and social account correctly: user=%+v, social=%+v", atomicUser, atomicSocial)
	}
}

// TestLogoutContract verifies Flow 01 (s19) and HM-SCR-02-BE-05 session revocation contract.
func TestLogoutContract(t *testing.T) {
	router := setupTestRouter()

	// 1. Sign in to obtain access token and refresh token
	signInRec := postJSON(router, signInEmailPath, dto.EmailSignInRequest{
		Email:    "test@example.com",
		Password: "CorrectPassword123!",
	})
	if signInRec.Code != http.StatusOK {
		t.Fatalf("sign in failed with code %d: %s", signInRec.Code, signInRec.Body.String())
	}

	var signInResp struct {
		Success bool `json:"success"`
		Data    struct {
			Session dto.SessionData `json:"session"`
		} `json:"data"`
	}
	if err := json.Unmarshal(signInRec.Body.Bytes(), &signInResp); err != nil {
		t.Fatalf("failed to parse sign in response: %v", err)
	}

	accessToken := signInResp.Data.Session.AccessToken
	refreshToken := signInResp.Data.Session.RefreshToken

	// 2. Reject unauthenticated request (missing Authorization header)
	recNoAuth := deleteJSONWithAuth(router, sessionPath, "", dto.LogoutRequest{
		RefreshToken: refreshToken,
	})
	if recNoAuth.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 Unauthorized for unauthenticated logout, got %d", recNoAuth.Code)
	}

	// 3. Reject missing refresh_token body
	recNoBody := deleteJSONWithAuth(router, sessionPath, accessToken, nil)
	if recNoBody.Code != http.StatusBadRequest {
		t.Errorf("expected 400 Bad Request for missing body, got %d", recNoBody.Code)
	}

	// 4. Reject IDOR attempt: authenticated user cannot revoke another user's token
	otherUserToken, _, _ := token.GenerateRefreshToken()
	recIDOR := deleteJSONWithAuth(router, sessionPath, accessToken, dto.LogoutRequest{
		RefreshToken: otherUserToken,
	})
	if recIDOR.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 Unauthorized for cross-user/unknown token logout attempt, got %d", recIDOR.Code)
	}

	// 5. Happy Path: Successful single device logout
	recSuccess := deleteJSONWithAuth(router, sessionPath, accessToken, dto.LogoutRequest{
		RefreshToken: refreshToken,
	})
	if recSuccess.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for successful logout, got %d: %s", recSuccess.Code, recSuccess.Body.String())
	}

	var logoutResp struct {
		Success bool           `json:"success"`
		Message string         `json:"message"`
		Data    dto.LogoutData `json:"data"`
	}
	if err := json.Unmarshal(recSuccess.Body.Bytes(), &logoutResp); err != nil {
		t.Fatalf("failed to parse logout response: %v", err)
	}
	if !logoutResp.Success || logoutResp.Message != dto.MessageLogoutSuccess || logoutResp.Data.LoggedOutAt == "" {
		t.Errorf("unexpected logout response: %+v", logoutResp)
	}

	// 6. Verify Session is actually Revoked: Subsequent restore attempts MUST fail with 401 SESSION_REVOKED
	recRestore := postJSON(router, restorePath, dto.RestoreSessionRequest{
		RefreshToken: refreshToken,
	})
	if recRestore.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 Unauthorized when restoring revoked session, got %d: %s", recRestore.Code, recRestore.Body.String())
	}
	var restoreErrResp response.ErrorResponse
	_ = json.Unmarshal(recRestore.Body.Bytes(), &restoreErrResp)
	if restoreErrResp.Error.Code != string(autherrors.SESSION_REVOKED) {
		t.Errorf("expected error code %s, got %s", autherrors.SESSION_REVOKED, restoreErrResp.Error.Code)
	}

	// 7. Idempotent check: Logging out again with the same revoked token is safe and succeeds
	recIdempotent := deleteJSONWithAuth(router, sessionPath, accessToken, dto.LogoutRequest{
		RefreshToken: refreshToken,
	})
	if recIdempotent.Code != http.StatusOK {
		t.Errorf("expected 200 OK for idempotent logout, got %d", recIdempotent.Code)
	}

	// 8. All Devices Logout Happy Path
	recAllDevices := deleteJSONWithAuth(router, sessionPath, accessToken, dto.LogoutRequest{
		RefreshToken: refreshToken,
		AllDevices:   true,
	})
	if recAllDevices.Code != http.StatusOK {
		t.Errorf("expected 200 OK for all_devices logout, got %d", recAllDevices.Code)
	}
}
