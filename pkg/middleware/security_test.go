package middleware_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"healthmata/pkg/middleware"
	"healthmata/pkg/response"
)

func TestSecurityHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)

	rNoHSTS := gin.New()
	rNoHSTS.Use(middleware.SecurityHeaders(false))
	rNoHSTS.GET("/ping", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	rNoHSTS.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ping", nil))

	expected := map[string]string{
		middleware.HeaderXContentTypeOptions: middleware.ValNoSniff,
		middleware.HeaderXFrameOptions:       middleware.ValFrameDeny,
		middleware.HeaderReferrerPolicy:      middleware.ValNoReferrer,
		middleware.HeaderCacheControl:        middleware.ValNoStore,
		middleware.HeaderContentSecurity:     middleware.ValStrictJSONCP,
	}
	for k, v := range expected {
		if got := w.Header().Get(k); got != v {
			t.Errorf("header %s: expected %q, got %q", k, v, got)
		}
	}
	if hsts := w.Header().Get(middleware.HeaderStrictTransport); hsts != "" {
		t.Errorf("expected no HSTS when enableHSTS=false, got %q", hsts)
	}

	rHSTS := gin.New()
	rHSTS.Use(middleware.SecurityHeaders(true))
	rHSTS.GET("/ping", func(c *gin.Context) { c.Status(http.StatusOK) })

	wHSTS := httptest.NewRecorder()
	rHSTS.ServeHTTP(wHSTS, httptest.NewRequest(http.MethodGet, "/ping", nil))
	if got := wHSTS.Header().Get(middleware.HeaderStrictTransport); got != middleware.ValHSTS {
		t.Errorf("expected HSTS %q when enableHSTS=true, got %q", middleware.ValHSTS, got)
	}
}

func TestMaxBodySize(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.MaxBodySize(16))
	router.POST("/echo", func(c *gin.Context) {
		if _, err := io.ReadAll(c.Request.Body); err != nil {
			c.Status(http.StatusRequestEntityTooLarge)
			return
		}
		c.Status(http.StatusOK)
	})

	// Within limit
	wOK := httptest.NewRecorder()
	router.ServeHTTP(wOK, httptest.NewRequest(http.MethodPost, "/echo", bytes.NewBufferString(`{"ok":true}`)))
	if wOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for small body, got %d", wOK.Code)
	}

	// Exceeds Content-Length limit
	wLarge := httptest.NewRecorder()
	router.ServeHTTP(wLarge, httptest.NewRequest(http.MethodPost, "/echo", bytes.NewBufferString(`{"payload":"this_exceeds_16_bytes"}`)))
	if wLarge.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized body, got %d", wLarge.Code)
	}

	var errResp response.ErrorResponse
	if err := json.Unmarshal(wLarge.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("expected JSON error envelope: %v", err)
	}
	if errResp.Error.Code != middleware.ErrCodePayloadTooLarge {
		t.Errorf("expected error code %s, got %s", middleware.ErrCodePayloadTooLarge, errResp.Error.Code)
	}
}

func TestRateLimit_IsolatedBucketsAndUserKeying(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	// Auth simulator injecting X-Test-User
	router.Use(func(c *gin.Context) {
		if uid := c.GetHeader("X-Test-User"); uid != "" {
			c.Set("userID", uid)
		}
		c.Next()
	})

	limiterA := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        "bucket-a",
		MaxRequests: 1,
		Window:      time.Minute,
		MaxEntries:  100,
		KeyFunc:     middleware.KeyByClientIP,
	})
	limiterB := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        "bucket-b",
		MaxRequests: 1,
		Window:      time.Minute,
		MaxEntries:  100,
		KeyFunc:     middleware.KeyByClientIP,
	})
	limiterUser := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        "user-bucket",
		MaxRequests: 1,
		Window:      time.Minute,
		MaxEntries:  100,
		KeyFunc:     middleware.KeyByContextKeyOrIP("userID"),
	})

	router.POST("/a", limiterA, func(c *gin.Context) { c.Status(http.StatusOK) })
	router.POST("/b", limiterB, func(c *gin.Context) { c.Status(http.StatusOK) })
	router.GET("/u", limiterUser, func(c *gin.Context) { c.Status(http.StatusOK) })

	// Hit /a twice from same IP -> 1st ok, 2nd 429
	reqA1 := httptest.NewRequest(http.MethodPost, "/a", nil)
	reqA1.RemoteAddr = "10.0.0.1:1234"
	wA1 := httptest.NewRecorder()
	router.ServeHTTP(wA1, reqA1)
	if wA1.Code != http.StatusOK {
		t.Fatalf("expected 200 on first /a, got %d", wA1.Code)
	}

	reqA2 := httptest.NewRequest(http.MethodPost, "/a", nil)
	reqA2.RemoteAddr = "10.0.0.1:1234"
	wA2 := httptest.NewRecorder()
	router.ServeHTTP(wA2, reqA2)
	if wA2.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on second /a, got %d", wA2.Code)
	}

	// Same IP hitting /b must still succeed (buckets isolated)
	reqB := httptest.NewRequest(http.MethodPost, "/b", nil)
	reqB.RemoteAddr = "10.0.0.1:1234"
	wB := httptest.NewRecorder()
	router.ServeHTTP(wB, reqB)
	if wB.Code != http.StatusOK {
		t.Fatalf("expected 200 on /b despite /a exhausted, got %d", wB.Code)
	}

	// Two users sharing the same CGNAT IP must have separate quotas
	reqU1 := httptest.NewRequest(http.MethodGet, "/u", nil)
	reqU1.RemoteAddr = "10.0.0.99:5555"
	reqU1.Header.Set("X-Test-User", "user-1")
	wU1 := httptest.NewRecorder()
	router.ServeHTTP(wU1, reqU1)
	if wU1.Code != http.StatusOK {
		t.Fatalf("expected 200 for user-1, got %d", wU1.Code)
	}

	reqU2 := httptest.NewRequest(http.MethodGet, "/u", nil)
	reqU2.RemoteAddr = "10.0.0.99:5555"
	reqU2.Header.Set("X-Test-User", "user-2")
	wU2 := httptest.NewRecorder()
	router.ServeHTTP(wU2, reqU2)
	if wU2.Code != http.StatusOK {
		t.Fatalf("expected 200 for user-2 on shared NAT IP, got %d", wU2.Code)
	}
}

func TestRateLimit_LRUEvictionRetainsActiveAbuserAndResetsAfterWindow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/limited", middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        "lru-test",
		MaxRequests: 2,
		Window:      50 * time.Millisecond,
		MaxEntries:  2,
		KeyFunc:     middleware.KeyByClientIP,
	}), func(c *gin.Context) { c.Status(http.StatusOK) })

	send := func(ip string) int {
		req := httptest.NewRequest(http.MethodPost, "/limited", nil)
		req.RemoteAddr = ip + ":1000"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}

	// Sequence: IP1 (1), IP2 (1), IP1 (2 -> moved to front), IP3 (1 -> evicts LRU IP2)
	if code := send("1.1.1.1"); code != http.StatusOK {
		t.Fatalf("step 1 expected 200, got %d", code)
	}
	if code := send("2.2.2.2"); code != http.StatusOK {
		t.Fatalf("step 2 expected 200, got %d", code)
	}
	if code := send("1.1.1.1"); code != http.StatusOK {
		t.Fatalf("step 3 expected 200, got %d", code)
	}
	if code := send("3.3.3.3"); code != http.StatusOK {
		t.Fatalf("step 4 expected 200, got %d", code)
	}

	// IP1 must still be retained at front and blocked with 429 on 3rd request
	if code := send("1.1.1.1"); code != http.StatusTooManyRequests {
		t.Fatalf("expected active IP1 to remain tracked and receive 429, got %d", code)
	}

	// After window expires, IP1 must recover cleanly
	time.Sleep(65 * time.Millisecond)
	if code := send("1.1.1.1"); code != http.StatusOK {
		t.Fatalf("expected 200 after window reset, got %d", code)
	}
}
