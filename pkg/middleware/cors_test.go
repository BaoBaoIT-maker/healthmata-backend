package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"healthmata/pkg/middleware"
)

func TestCORS_PreflightOptions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.CORS())
	router.POST("/test", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodOptions, "/test", nil)
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "Authorization, Idempotency-Key")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("expected status 204 No Content, got %d", w.Code)
	}

	if origin := w.Header().Get("Access-Control-Allow-Origin"); origin != "*" {
		t.Errorf("expected Access-Control-Allow-Origin to be '*', got %q", origin)
	}

	allowedHeaders := w.Header().Get("Access-Control-Allow-Headers")
	if allowedHeaders == "" {
		t.Errorf("expected Access-Control-Allow-Headers to not be empty")
	}
}

func TestCORS_ActualRequestHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.CORS())
	router.GET("/test", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d", w.Code)
	}

	if origin := w.Header().Get("Access-Control-Allow-Origin"); origin != "*" {
		t.Errorf("expected Access-Control-Allow-Origin to be '*', got %q", origin)
	}

	// Fetch spec requires Allow-Credentials NOT to be "true" when Allow-Origin is "*".
	if creds := w.Header().Get("Access-Control-Allow-Credentials"); creds == "true" {
		t.Errorf("expected Access-Control-Allow-Credentials not to be 'true' when origin is '*'")
	}
}

func TestCORSWithOrigins_Whitelist(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.CORSWithOrigins([]string{"https://app.healmata.com"}))
	router.GET("/test", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})

	// Allowed origin gets echoed origin + Allow-Credentials + Vary: Origin
	reqAllowed := httptest.NewRequest(http.MethodGet, "/test", nil)
	reqAllowed.Header.Set("Origin", "https://app.healmata.com")
	wAllowed := httptest.NewRecorder()
	router.ServeHTTP(wAllowed, reqAllowed)

	if got := wAllowed.Header().Get("Access-Control-Allow-Origin"); got != "https://app.healmata.com" {
		t.Errorf("expected echoed allowed origin, got %q", got)
	}
	if got := wAllowed.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Errorf("expected Allow-Credentials=true for whitelisted origin, got %q", got)
	}
	if got := wAllowed.Header().Get("Vary"); got != "Origin" {
		t.Errorf("expected Vary=Origin, got %q", got)
	}

	// Untrusted origin must not receive Access-Control-Allow-Origin
	reqBlocked := httptest.NewRequest(http.MethodGet, "/test", nil)
	reqBlocked.Header.Set("Origin", "https://evil.example")
	wBlocked := httptest.NewRecorder()
	router.ServeHTTP(wBlocked, reqBlocked)

	if got := wBlocked.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("expected empty Access-Control-Allow-Origin for untrusted origin, got %q", got)
	}
}
