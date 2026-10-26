package auth_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"healthmata/internal/auth"
	"healthmata/internal/auth/dto"
	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/middleware"
)

const (
	healthPath       = auth.RouteGroupPrefix + auth.HealthRoutePath
	errorRoutePath   = auth.RouteGroupPrefix + "/test-error"
	guardedRoutePath = auth.RouteGroupPrefix + "/test-guarded"
	errorMessage     = "TEST_ERROR_MESSAGE"
)

func serve(r *gin.Engine, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// TestAuthHealthRoute verifies TC-BE-GO-001-002 (GET /auth/health) and the success wrapper of TC-BE-GO-001-003.
func TestAuthHealthRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	auth.InitModule(router)

	rec := serve(router, healthPath)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	var resp dto.SuccessResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	data, ok := resp.Data.(map[string]any)
	if !resp.Success || resp.Message != dto.MessageHealthOK || !ok || data["status"] != dto.StatusOK {
		t.Errorf("unexpected health response: %s", rec.Body.String())
	}
}

// TestErrorResponseWrapper verifies the error wrapper of TC-BE-GO-001-003.
func TestErrorResponseWrapper(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET(errorRoutePath, func(c *gin.Context) {
		dto.SendError(c, autherrors.AUTH_FORBIDDEN, errorMessage)
	})

	rec := serve(router, errorRoutePath)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, rec.Code)
	}

	var resp dto.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if resp.Success || resp.Error.Code != autherrors.AUTH_FORBIDDEN || resp.Error.Message != errorMessage {
		t.Errorf("unexpected error response: %s", rec.Body.String())
	}
}

// TestRequireAuthFailsClosed ensures the placeholder guard rejects requests and never reaches the handler.
func TestRequireAuthFailsClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	reached := false
	router.GET(guardedRoutePath, middleware.RequireAuth(), func(c *gin.Context) { reached = true })

	rec := serve(router, guardedRoutePath)
	if rec.Code != http.StatusUnauthorized || reached {
		t.Errorf("guard must reject: status=%d handlerReached=%v", rec.Code, reached)
	}
}
