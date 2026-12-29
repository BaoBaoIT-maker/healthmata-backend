package privacy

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

func TestPrivacyHTTP_RoutesAndEnvelopes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc, _, worker, _, ownerID, _, profileID := setupPrivacyTest()
	r := gin.New()
	authMW := func(c *gin.Context) {
		if uid := c.GetHeader("X-Test-User-ID"); uid != "" {
			c.Set(ContextKeyUserID, uid)
		}
		c.Next()
	}
	RegisterRoutes(r, NewHandler(svc), authMW)

	today := time.Now().UTC().Format("2006-01-02")

	// 1. Invalid format -> 422 with error.fields.format
	badReq := httptest.NewRequest(http.MethodPost, RoutePrivacyExports, bytes.NewBufferString(`{"profile_id":"`+profileID+`","scope":"ALL","format":"CSV","from_date":"`+today+`","to_date":"`+today+`"}`))
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set("X-Test-User-ID", ownerID)
	w422 := httptest.NewRecorder()
	r.ServeHTTP(w422, badReq)
	if w422.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d: %s", w422.Code, w422.Body.String())
	}
	var errResp response.ErrorResponse
	_ = json.Unmarshal(w422.Body.Bytes(), &errResp)
	if errResp.Error.Fields["format"] != string(VALIDATION_FAILED) {
		t.Fatalf("expected format in error.fields, got %+v", errResp.Error.Fields)
	}

	// 2. Valid export -> 202 Accepted
	okReq := httptest.NewRequest(http.MethodPost, RoutePrivacyExports, bytes.NewBufferString(`{"profile_id":"`+profileID+`","scope":"ALL","format":"JSON","locale":"vi","from_date":"`+today+`","to_date":"`+today+`"}`))
	okReq.Header.Set("Content-Type", "application/json")
	okReq.Header.Set("X-Test-User-ID", ownerID)
	okReq.Header.Set(HeaderIdempotencyKey, "http-exp-1")
	w202 := httptest.NewRecorder()
	r.ServeHTTP(w202, okReq)
	if w202.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted, got %d: %s", w202.Code, w202.Body.String())
	}
	var expResp struct {
		Data ExportItem `json:"data"`
	}
	_ = json.Unmarshal(w202.Body.Bytes(), &expResp)

	// 3. List exports -> 200 OK
	listReq := httptest.NewRequest(http.MethodGet, RoutePrivacyExports, nil)
	listReq.Header.Set("X-Test-User-ID", ownerID)
	wList := httptest.NewRecorder()
	r.ServeHTTP(wList, listReq)
	if wList.Code != http.StatusOK {
		t.Fatalf("expected 200 list exports, got %d", wList.Code)
	}

	// 4. Process & download -> 200 OK with X-Content-SHA256
	worker.ProcessExportJob(okReq.Context(), expResp.Data.ExportID)
	dlReq := httptest.NewRequest(http.MethodGet, "/privacy/exports/"+expResp.Data.ExportID+"/download", nil)
	dlReq.Header.Set("X-Test-User-ID", ownerID)
	wDL := httptest.NewRecorder()
	r.ServeHTTP(wDL, dlReq)
	if wDL.Code != http.StatusOK || wDL.Header().Get(HeaderContentSHA256) == "" {
		t.Fatalf("expected 200 download with SHA256 header, got %d", wDL.Code)
	}

	// 5. Deletion impact -> 200 OK
	impReq := httptest.NewRequest(http.MethodGet, RoutePrivacyDeletionImpact, nil)
	impReq.Header.Set("X-Test-User-ID", ownerID)
	wImp := httptest.NewRecorder()
	r.ServeHTTP(wImp, impReq)
	if wImp.Code != http.StatusOK {
		t.Fatalf("expected 200 deletion impact, got %d", wImp.Code)
	}

	// 6. Wrong password on deletion -> 401 REAUTH_FAILED
	badDelReq := httptest.NewRequest(http.MethodPost, RoutePrivacyDeletionCreate, bytes.NewBufferString(`{"password":"WrongPassword!"}`))
	badDelReq.Header.Set("Content-Type", "application/json")
	badDelReq.Header.Set("X-Test-User-ID", ownerID)
	w401 := httptest.NewRecorder()
	r.ServeHTTP(w401, badDelReq)
	if w401.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong reauth password, got %d", w401.Code)
	}

	// 7. Deletion request -> 202 Accepted + public status lookup without auth header -> 200 OK
	delReq := httptest.NewRequest(http.MethodPost, RoutePrivacyDeletionCreate, bytes.NewBufferString(`{"password":"StrongPass123!"}`))
	delReq.Header.Set("Content-Type", "application/json")
	delReq.Header.Set("X-Test-User-ID", ownerID)
	wDel := httptest.NewRecorder()
	r.ServeHTTP(wDel, delReq)
	if wDel.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted on deletion, got %d: %s", wDel.Code, wDel.Body.String())
	}
	var delResp struct {
		Data DeletionReceiptResponse `json:"data"`
	}
	_ = json.Unmarshal(wDel.Body.Bytes(), &delResp)

	stReq := httptest.NewRequest(http.MethodPost, RoutePrivacyDeletionStatus, bytes.NewBufferString(`{"tracking_code":"`+delResp.Data.TrackingCode+`","tracking_token":"`+delResp.Data.TrackingToken+`"}`))
	stReq.Header.Set("Content-Type", "application/json")
	wSt := httptest.NewRecorder()
	r.ServeHTTP(wSt, stReq)
	if wSt.Code != http.StatusOK {
		t.Fatalf("expected 200 public deletion status lookup, got %d: %s", wSt.Code, wSt.Body.String())
	}
}
