package auth_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/middleware"
	"healthmata/internal/auth/model"
	"healthmata/internal/auth/token"
	"healthmata/pkg/response"
)

// TestJWTTokenLifecycleAndSecurityChecks covers standard JWT issuance, verification,
// fail-closed protection against "alg: none", tampered signatures, and expired tokens.
func TestJWTTokenLifecycleAndSecurityChecks(t *testing.T) {
	secret := "test_super_secure_jwt_secret_32_chars!!"
	userID := "user-uuid-1234"
	email := "test@example.com"
	status := "active"

	// 1. Happy path: Issue and verify
	tok, err := token.IssueAccessToken(secret, userID, email, status, 15*time.Minute)
	if err != nil {
		t.Fatalf("failed to issue access token: %v", err)
	}

	claims, err := token.VerifyAccessToken(secret, tok)
	if err != nil {
		t.Fatalf("failed to verify valid access token: %v", err)
	}
	if claims.Subject != userID || claims.Email != email || claims.Status != status {
		t.Errorf("claims mismatch: got %+v", claims)
	}

	// 2. Security Check: Reject "alg: none" attack
	headerNone := token.Header{Alg: "none", Typ: "JWT"}
	hJSON, _ := json.Marshal(headerNone)
	hB64 := base64.RawURLEncoding.EncodeToString(hJSON)
	claimsJSON, _ := json.Marshal(claims)
	cB64 := base64.RawURLEncoding.EncodeToString(claimsJSON)
	noneToken := hB64 + "." + cB64 + "."
	if _, err := token.VerifyAccessToken(secret, noneToken); err != token.ErrInvalidToken {
		t.Errorf("expected ErrInvalidToken for alg:none attack, got %v", err)
	}

	// 3. Security Check: Reject tampered signature
	tamperedToken := tok + "tampered"
	if _, err := token.VerifyAccessToken(secret, tamperedToken); err != token.ErrInvalidToken {
		t.Errorf("expected ErrInvalidToken for tampered token, got %v", err)
	}

	// 4. Security Check: Reject expired token
	expiredTok, err := token.IssueAccessToken(secret, userID, email, status, -1*time.Minute)
	if err != nil {
		t.Fatalf("failed to issue expired token: %v", err)
	}
	if _, err := token.VerifyAccessToken(secret, expiredTok); err != token.ErrTokenExpired {
		t.Errorf("expected ErrTokenExpired, got %v", err)
	}

	// 5. Refresh token hash consistency
	raw, hash, err := token.GenerateRefreshToken()
	if err != nil {
		t.Fatalf("failed to generate refresh token: %v", err)
	}
	if len(raw) != 64 || len(hash) != 64 {
		t.Errorf("expected 64-char hex strings, got raw=%d hash=%d", len(raw), len(hash))
	}
	if token.HashRefreshToken(raw) != hash {
		t.Errorf("hash mismatch: expected deterministic sha256 output")
	}

	// 6. UUID generator format check
	uuid, err := token.NewUUID()
	if err != nil {
		t.Fatalf("failed to generate uuid: %v", err)
	}
	if len(uuid) != 36 || uuid[14] != '4' {
		t.Errorf("expected valid v4 uuid, got %s", uuid)
	}
}

// TestRateLimitMiddlewareEnforcement verifies brute-force limit (429) triggers on exceeding request threshold.
func TestRateLimitMiddlewareEnforcement(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	// Max 3 requests per 10 seconds for testing
	limiter := middleware.RateLimitMiddleware(3, 10*time.Second)
	router.POST("/test-rate-limit", limiter, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// First 3 requests must succeed (HTTP 200)
	for i := 1; i <= 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/test-rate-limit", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: expected 200, got %d", i, rec.Code)
		}
	}

	// 4th request must be rejected with 429 RATE_LIMITED
	req := httptest.NewRequest(http.MethodPost, "/test-rate-limit", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("request 4: expected 429, got %d", rec.Code)
	}

	retryAfter := rec.Header().Get("Retry-After")
	if retryAfter == "" {
		t.Errorf("expected Retry-After header on 429 response")
	}

	var errResp response.ErrorResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.RATE_LIMITED) {
		t.Errorf("expected error code %s, got %s", autherrors.RATE_LIMITED, errResp.Error.Code)
	}
}

// TestRequireAuthMiddlewarePermissions verifies authentication enforcement and disabled account checking.
func TestRequireAuthMiddlewarePermissions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	secret := "test_super_secure_jwt_secret_32_chars!!"
	repo := newMockAuthRepo()

	router := gin.New()
	router.GET("/protected", middleware.RequireAuth(secret, repo), func(c *gin.Context) {
		userID, ok := middleware.GetUserID(c)
		if !ok {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "user_id not found in context"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"user_id": userID})
	})

	// 1. Missing Authorization header -> 401 AUTH_UNAUTHORIZED
	req1 := httptest.NewRequest(http.MethodGet, "/protected", nil)
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for missing header, got %d", rec1.Code)
	}

	// 2. Valid token for active user -> 200 OK with correct user_id
	activeTok, err := token.IssueAccessToken(secret, "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11", "test@example.com", string(model.UserStatusActive), 15*time.Minute)
	if err != nil {
		t.Fatalf("failed to issue token: %v", err)
	}
	req2 := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req2.Header.Set("Authorization", "Bearer "+activeTok)
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for active user, got %d (body: %s)", rec2.Code, rec2.Body.String())
	}
	if !strings.Contains(rec2.Body.String(), "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11") {
		t.Errorf("expected body to contain user id, got %s", rec2.Body.String())
	}

	// 3. Valid token for disabled user -> 403 ACCOUNT_DISABLED
	disabledTok, err := token.IssueAccessToken(secret, "b0eebc99-9c0b-4ef8-bb6d-6bb9bd380a22", "disabled@example.com", string(model.UserStatusDisabled), 15*time.Minute)
	if err != nil {
		t.Fatalf("failed to issue token: %v", err)
	}
	req3 := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req3.Header.Set("Authorization", "Bearer "+disabledTok)
	rec3 := httptest.NewRecorder()
	router.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for disabled user, got %d", rec3.Code)
	}
	var errResp response.ErrorResponse
	_ = json.Unmarshal(rec3.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.ACCOUNT_DISABLED) {
		t.Errorf("expected error code %s, got %s", autherrors.ACCOUNT_DISABLED, errResp.Error.Code)
	}

	// 4. Expired token -> 401 SESSION_EXPIRED
	expiredTok, err := token.IssueAccessToken(secret, "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11", "test@example.com", string(model.UserStatusActive), -1*time.Minute)
	if err != nil {
		t.Fatalf("failed to issue token: %v", err)
	}
	req4 := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req4.Header.Set("Authorization", "Bearer "+expiredTok)
	rec4 := httptest.NewRecorder()
	router.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for expired token, got %d", rec4.Code)
	}
	_ = json.Unmarshal(rec4.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(autherrors.SESSION_EXPIRED) {
		t.Errorf("expected error code %s, got %s", autherrors.SESSION_EXPIRED, errResp.Error.Code)
	}
}
