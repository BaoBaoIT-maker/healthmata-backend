package response

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSuccessEnvelope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	Success(c, http.StatusOK, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var got SuccessResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if !got.Success || got.Message != DefaultMessageSuccess {
		t.Fatalf("unexpected success envelope: %+v", got)
	}
}

func TestErrorEnvelope_RequestIDResolution(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// From Gin context
	w1 := httptest.NewRecorder()
	c1, _ := gin.CreateTestContext(w1)
	c1.Set(ContextCorrelationID, "req-ctx-123")
	Error(c1, http.StatusForbidden, "ACCESS_DENIED", "Forbidden")

	var r1 ErrorResponse
	if err := json.Unmarshal(w1.Body.Bytes(), &r1); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if r1.Error.RequestID != "req-ctx-123" || r1.Success {
		t.Fatalf("unexpected error envelope from context: %+v", r1)
	}

	// From request header fallback
	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c2.Request.Header.Set(HeaderCorrelationID, "req-hdr-456")
	Error(c2, http.StatusUnauthorized, "AUTH_REQUIRED", "Unauthorized")

	var r2 ErrorResponse
	if err := json.Unmarshal(w2.Body.Bytes(), &r2); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if r2.Error.RequestID != "req-hdr-456" {
		t.Fatalf("unexpected request_id from header: %+v", r2)
	}

	// Omitted when absent
	w3 := httptest.NewRecorder()
	c3, _ := gin.CreateTestContext(w3)
	Error(c3, http.StatusInternalServerError, "INTERNAL_ERROR", "Oops")
	var raw struct {
		Error map[string]any `json:"error"`
	}
	if err := json.Unmarshal(w3.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal raw failed: %v", err)
	}
	if _, exists := raw.Error["request_id"]; exists {
		t.Fatalf("expected request_id to be omitted when empty, got %v", raw)
	}
}

func TestValidationErrorEnvelope_Fields(t *testing.T) {
	gin.SetMode(gin.TestMode)

	w1 := httptest.NewRecorder()
	c1, _ := gin.CreateTestContext(w1)
	c1.Set(ContextCorrelationID, "req-val-1")
	ValidationError(c1, "VALIDATION_FAILED", "Invalid input", map[string]string{"reported_taken_at": "INVALID_DATETIME"})
	if w1.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", w1.Code)
	}
	var r1 ErrorResponse
	if err := json.Unmarshal(w1.Body.Bytes(), &r1); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if r1.Error.Fields["reported_taken_at"] != "INVALID_DATETIME" || r1.Error.RequestID != "req-val-1" {
		t.Fatalf("unexpected validation error envelope: %+v", r1)
	}

	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	ValidationError(c2, "VALIDATION_FAILED", "Invalid input", map[string]string{})
	var raw struct {
		Error map[string]any `json:"error"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal raw failed: %v", err)
	}
	if _, exists := raw.Error["fields"]; exists {
		t.Fatalf("expected empty fields map to be omitted, got %v", raw)
	}
}
