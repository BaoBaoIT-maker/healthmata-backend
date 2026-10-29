package auth_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"healthmata/internal/auth"
	"healthmata/internal/auth/dto"
	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/middleware"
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
	errorRoutePath   = auth.RouteGroupPrefix + "/test-error"
	guardedRoutePath = auth.RouteGroupPrefix + "/test-guarded"
	errorMessage     = "TEST_ERROR_MESSAGE"
)

func setupTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(pkgmiddleware.CorrelationID())
	auth.InitModule(r)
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

// TestEmailSignInContract verifies happy path and normalized errors for email sign-in.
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

	// 3. Disabled account (403 ACCOUNT_DISABLED)
	recDisabled := postJSON(router, signInEmailPath, dto.EmailSignInRequest{
		Email:    "disabled@example.com",
		Password: "disabled_account",
	})
	if recDisabled.Code != http.StatusForbidden {
		t.Fatalf("expected status 403, got %d", recDisabled.Code)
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
