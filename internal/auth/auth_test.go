package auth_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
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
	guardedRoutePath = auth.RouteGroupPrefix + "/test-guarded"
)

// mockAuthRepository implements repository.AuthRepository strictly for unit testing.
type mockAuthRepository struct {
	mu    sync.RWMutex
	users map[string]*model.User
}

func newMockAuthRepo() *mockAuthRepository {
	activeHash := "$2a$10$k/pr6VuOZDu/Zitj8HNIB.fbbbBGYOdWnPaor0ray0i1Da.CDFAPe"
	disabledHash := "$2a$10$jvPxPuPTFgtxW3D.pHiUMuyrCtHqQPrA33n.nIL7s/KTXNEg6ValO"
	activeEmail := "test@example.com"
	disabledEmail := "disabled@example.com"

	return &mockAuthRepository{
		users: map[string]*model.User{
			activeEmail: {
				ID:                  "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
				Email:               &activeEmail,
				PasswordHash:        &activeHash,
				Status:              model.UserStatusActive,
				FirstSetupCompleted: false,
				CreatedAt:           time.Now(),
				UpdatedAt:           time.Now(),
			},
			disabledEmail: {
				ID:                  "b0eebc99-9c0b-4ef8-bb6d-6bb9bd380a22",
				Email:               &disabledEmail,
				PasswordHash:        &disabledHash,
				Status:              model.UserStatusDisabled,
				FirstSetupCompleted: false,
				CreatedAt:           time.Now(),
				UpdatedAt:           time.Now(),
			},
		},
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

func (m *mockAuthRepository) ExistsByEmail(_ context.Context, normalizedEmail string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.users[normalizedEmail]
	return ok, nil
}

func (m *mockAuthRepository) CreateUser(_ context.Context, user *model.User) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if user.Email != nil {
		m.users[*user.Email] = user
	}
	return nil
}

func setupTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(pkgmiddleware.CorrelationID())

	repo := newMockAuthRepo()
	svc := service.NewAuthService(repo)
	auth.InitModuleWithService(r, svc)
	return r
}

func postJSON(r *gin.Engine, path string, payload any) *httptest.ResponseRecorder {
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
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
	svc := service.NewAuthService(repo)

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
	svc := service.NewAuthService(repo)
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

// TestSocialSignInContract verifies happy path and conflict errors for social sign-in.
func TestSocialSignInContract(t *testing.T) {
	router := setupTestRouter()

	// 1. Happy path (200 OK)
	rec := postJSON(router, signInSocialPath, dto.SocialSignInRequest{
		Provider:      "google",
		IdentityToken: "valid_google_token",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	// 2. Account link required (409 ACCOUNT_LINK_REQUIRED)
	recConflict := postJSON(router, signInSocialPath, dto.SocialSignInRequest{
		Provider:      "google",
		IdentityToken: "conflict",
	})
	if recConflict.Code != http.StatusConflict {
		t.Fatalf("expected status 409, got %d", recConflict.Code)
	}
	var errResp response.ErrorResponse
	_ = json.Unmarshal(recConflict.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.ACCOUNT_LINK_REQUIRED) {
		t.Errorf("expected error code %s, got %s", autherrors.ACCOUNT_LINK_REQUIRED, errResp.Error.Code)
	}
}

// TestAccountRecoveryContract verifies anti-user enumeration generic response and rate limiting.
func TestAccountRecoveryContract(t *testing.T) {
	router := setupTestRouter()

	// 1. Generic response (200 OK)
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

	// 2. Rate limited (429 RATE_LIMITED)
	recRate := postJSON(router, recoveryPath, dto.AccountRecoveryRequest{
		Email: "ratelimit@example.com",
	})
	if recRate.Code != http.StatusTooManyRequests {
		t.Fatalf("expected status 429, got %d", recRate.Code)
	}
}

// TestRestoreSessionContract verifies session restore and session expired error.
func TestRestoreSessionContract(t *testing.T) {
	router := setupTestRouter()

	// 1. Happy path (200 OK)
	rec := postJSON(router, restorePath, dto.RestoreSessionRequest{
		RefreshToken: "valid_refresh_token",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	// 2. Expired session (401 SESSION_EXPIRED)
	recExpired := postJSON(router, restorePath, dto.RestoreSessionRequest{
		RefreshToken: "expired",
	})
	if recExpired.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", recExpired.Code)
	}
	var errResp response.ErrorResponse
	_ = json.Unmarshal(recExpired.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.SESSION_EXPIRED) {
		t.Errorf("expected error code %s, got %s", autherrors.SESSION_EXPIRED, errResp.Error.Code)
	}
}

// TestRequireAuthFailsClosed ensures the placeholder guard rejects requests.
func TestRequireAuthFailsClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	reached := false
	router.GET(guardedRoutePath, middleware.RequireAuth(), func(c *gin.Context) { reached = true })

	req := httptest.NewRequest(http.MethodGet, guardedRoutePath, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized || reached {
		t.Errorf("guard must reject: status=%d handlerReached=%v", rec.Code, reached)
	}
}

// TestLivePostgresEmailLookup runs full end-to-end repository queries against PostgreSQL if DATABASE_URL is available.
func TestLivePostgresEmailLookup(t *testing.T) {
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

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("skipping live postgres test: database unreachable: %v", err)
	}

	repo := repository.NewAuthRepository(db)
	svc := service.NewAuthService(repo)

	// Create test user in live PostgreSQL
	testEmail := "live_test_user@example.com"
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
	exists, err := svc.CheckEmailExists(ctx, "   LIVE_TEST_USER@example.com   ")
	if err != nil || !exists {
		t.Errorf("expected CheckEmailExists to find user, exists=%v err=%v", exists, err)
	}

	// 2. AuthenticateByEmail with correct password & mixed case
	authUser, err := svc.AuthenticateByEmail(ctx, "Live_Test_User@example.com", rawPassword)
	if err != nil {
		t.Fatalf("expected successful live auth, got error: %v", err)
	}
	if authUser.ID != newUser.ID {
		t.Errorf("expected user ID %s, got %s", newUser.ID, authUser.ID)
	}

	// 3. AuthenticateByEmail with wrong password
	_, errWrong := svc.AuthenticateByEmail(ctx, testEmail, "WrongPassword456!")
	if errWrong != autherrors.ErrInvalidCredentials {
		t.Errorf("expected ErrInvalidCredentials, got %v", errWrong)
	}

	// 4. AuthenticateByEmail with non-existent user
	_, errNonExistent := svc.AuthenticateByEmail(ctx, "does_not_exist@example.com", "SomePass123!")
	if errNonExistent != autherrors.ErrInvalidCredentials {
		t.Errorf("expected ErrInvalidCredentials for non-existent user, got %v", errNonExistent)
	}
}
