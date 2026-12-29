package caretask

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"healthmata/pkg/response"
)

func TestCareTaskHTTP_RoutesAndErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc, _, ownerID, cg1, _, stranger, profileID := setupCareTaskTest()
	r := gin.New()
	authMW := func(c *gin.Context) {
		if uid := c.GetHeader("X-Test-User-ID"); uid != "" {
			c.Set(ContextKeyUserID, uid)
		}
		c.Next()
	}
	RegisterRoutes(r, NewHandler(svc), authMW)

	due := time.Now().UTC().Add(12 * time.Hour).Format(time.RFC3339)
	body := `{"title":"Mua thuốc","due_at":"` + due + `","invited_assignee_account_id":"` + cg1 + `"}`
	req := httptest.NewRequest(http.MethodPost, "/profiles/"+profileID+"/care-tasks", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", ownerID)
	req.Header.Set(HeaderIdempotencyKey, "http-ct-1")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", w.Code, w.Body.String())
	}
	var created struct {
		Data TaskActionResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("bad JSON: %v", err)
	}
	taskID := created.Data.Task.TaskID

	// Caregiver views detail with ?locale=en -> 200 OK
	reqDet := httptest.NewRequest(http.MethodGet, "/care-tasks/"+taskID+"?locale=en", nil)
	reqDet.Header.Set("X-Test-User-ID", cg1)
	wDet := httptest.NewRecorder()
	r.ServeHTTP(wDet, reqDet)
	if wDet.Code != http.StatusOK {
		t.Fatalf("expected 200 detail, got %d", wDet.Code)
	}

	// Caregiver accepts -> 200 OK
	reqAcc := httptest.NewRequest(http.MethodPost, "/care-tasks/"+taskID+"/accept", bytes.NewBufferString(`{"expected_version":1}`))
	reqAcc.Header.Set("Content-Type", "application/json")
	reqAcc.Header.Set("X-Test-User-ID", cg1)
	wAcc := httptest.NewRecorder()
	r.ServeHTTP(wAcc, reqAcc)
	if wAcc.Code != http.StatusOK {
		t.Fatalf("expected 200 accept, got %d: %s", wAcc.Code, wAcc.Body.String())
	}

	// Caregiver views s44 board -> 200 OK
	reqBoard := httptest.NewRequest(http.MethodGet, "/profiles/"+profileID+"/care-tasks/board", nil)
	reqBoard.Header.Set("X-Test-User-ID", cg1)
	wBoard := httptest.NewRecorder()
	r.ServeHTTP(wBoard, reqBoard)
	if wBoard.Code != http.StatusOK {
		t.Fatalf("expected 200 board for caregiver, got %d", wBoard.Code)
	}

	// Stranger cannot view detail -> 403
	req403 := httptest.NewRequest(http.MethodGet, "/care-tasks/"+taskID, nil)
	req403.Header.Set("X-Test-User-ID", stranger)
	w403 := httptest.NewRecorder()
	r.ServeHTTP(w403, req403)
	if w403.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden, got %d", w403.Code)
	}

	// Bad quiet_hours_start -> 422 with error.fields.quiet_hours_start
	req422 := httptest.NewRequest(http.MethodPut, RouteCareTaskPrefs, bytes.NewBufferString(`{"invite_enabled":true,"quiet_hours_start":"99:00"}`))
	req422.Header.Set("Content-Type", "application/json")
	req422.Header.Set("X-Test-User-ID", cg1)
	w422 := httptest.NewRecorder()
	r.ServeHTTP(w422, req422)
	if w422.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d: %s", w422.Code, w422.Body.String())
	}
	var errResp response.ErrorResponse
	_ = json.Unmarshal(w422.Body.Bytes(), &errResp)
	if errResp.Error.Fields["quiet_hours_start"] != string(VALIDATION_FAILED) {
		t.Fatalf("expected quiet_hours_start in error.fields, got %+v", errResp.Error.Fields)
	}
}
