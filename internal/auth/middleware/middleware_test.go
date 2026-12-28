package middleware

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/model"
	"healthmata/internal/auth/repository"
	"healthmata/internal/auth/token"
)

type stubAuthRepo struct {
	repository.AuthRepository
	calls atomic.Int32
	user  *model.User
	err   error
}

func (s *stubAuthRepo) FindUserByID(_ context.Context, _ string) (*model.User, error) {
	s.calls.Add(1)
	if s.err != nil {
		return nil, s.err
	}
	u := *s.user
	return &u, nil
}

func newTestRouter(mw gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/protected", mw, func(c *gin.Context) {
		id, _ := GetUserID(c)
		c.JSON(http.StatusOK, gin.H{"user_id": id})
	})
	return r
}

func issueTestToken(t *testing.T, secret, userID string, expiry time.Duration) string {
	t.Helper()
	tok, err := token.IssueAccessToken(secret, userID, "test@example.com", string(model.UserStatusActive), expiry)
	if err != nil {
		t.Fatalf("IssueAccessToken failed: %v", err)
	}
	return tok
}

func TestRequireAuthWithCache_HitExpiryAndInvalidate(t *testing.T) {
	const secret = "test-secret-key-for-auth-middleware"
	const userID = "11111111-1111-4111-8111-111111111111"

	verifiedAt := time.Date(2026, 12, 28, 11, 0, 0, 0, time.UTC)
	repo := &stubAuthRepo{user: &model.User{
		ID:                  userID,
		Status:              model.UserStatusActive,
		FirstSetupCompleted: true,
		EmailVerifiedAt:     &verifiedAt,
	}}
	cache := NewUserStatusCache(30*time.Second, 10)
	currentTime := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	cache.nowFn = func() time.Time { return currentTime }

	router := newTestRouter(RequireAuthWithCache(secret, repo, cache))
	tok := issueTestToken(t, secret, userID, 15*time.Minute)

	doReq := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set(HeaderAuthorization, BearerPrefix+tok)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	if w := doReq(); w.Code != http.StatusOK {
		t.Fatalf("expected 200 on first request, got %d: %s", w.Code, w.Body.String())
	}
	if w := doReq(); w.Code != http.StatusOK {
		t.Fatalf("expected 200 on cached request, got %d: %s", w.Code, w.Body.String())
	}
	if got := repo.calls.Load(); got != 1 {
		t.Fatalf("expected 1 DB lookup on cache hit, got %d", got)
	}

	// Expire TTL -> forces a fresh DB lookup.
	currentTime = currentTime.Add(31 * time.Second)
	if w := doReq(); w.Code != http.StatusOK {
		t.Fatalf("expected 200 after TTL expiry, got %d", w.Code)
	}
	if got := repo.calls.Load(); got != 2 {
		t.Fatalf("expected 2 DB lookups after TTL expiry, got %d", got)
	}

	// Invalidate forces immediate re-query and respects DISABLED status.
	repo.user.Status = model.UserStatusDisabled
	cache.Invalidate(userID)
	w := doReq()
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 after invalidation for disabled user, got %d: %s", w.Code, w.Body.String())
	}
	if got := repo.calls.Load(); got != 3 {
		t.Fatalf("expected 3 DB lookups after explicit invalidate, got %d", got)
	}
	if body := w.Body.String(); len(body) == 0 || !contains(body, string(autherrors.ACCOUNT_DISABLED)) {
		t.Fatalf("expected %s in body, got %s", autherrors.ACCOUNT_DISABLED, body)
	}
}

func TestRequireAuthWithCache_MissingExpiredAndNotFound(t *testing.T) {
	const secret = "test-secret-key-for-auth-middleware"
	const userID = "22222222-2222-4222-8222-222222222222"

	verifiedAt := time.Date(2026, 12, 28, 11, 0, 0, 0, time.UTC)
	repo := &stubAuthRepo{user: &model.User{
		ID:                  userID,
		Status:              model.UserStatusActive,
		FirstSetupCompleted: true,
		EmailVerifiedAt:     &verifiedAt,
	}}
	router := newTestRouter(RequireAuthWithCache(secret, repo, NewUserStatusCache(time.Minute, 10)))

	// Missing header
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", w.Code)
	}

	// Expired token
	expiredTok := issueTestToken(t, secret, userID, -1*time.Minute)
	req = httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set(HeaderAuthorization, BearerPrefix+expiredTok)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized || !contains(w.Body.String(), string(autherrors.SESSION_EXPIRED)) {
		t.Fatalf("expected 401 %s for expired token, got %d: %s", autherrors.SESSION_EXPIRED, w.Code, w.Body.String())
	}

	// Deleted user in DB
	repo.err = sql.ErrNoRows
	validTok := issueTestToken(t, secret, userID, 5*time.Minute)
	req = httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set(HeaderAuthorization, BearerPrefix+validTok)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when repo returns ErrNoRows, got %d", w.Code)
	}
}

func contains(s, substr string) bool {
	return len(substr) == 0 || (len(s) >= len(substr) && search(s, substr))
}

func search(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
