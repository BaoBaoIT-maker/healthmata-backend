package family

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"healthmata/pkg/response"
)

func setupFamilyHTTP() (*gin.Engine, *memFamilyRepo, Service, string, string, string, string) {
	gin.SetMode(gin.TestMode)
	svc, repo, maiID, minhID, lanID, maiProfileID := setupFamilyTest()
	r := gin.New()
	authMW := func(c *gin.Context) {
		if uid := c.GetHeader("X-Test-User-ID"); uid != "" {
			c.Set(ContextKeyUserID, uid)
		}
		c.Next()
	}
	RegisterRoutes(r, NewHandler(svc), authMW)
	return r, repo, svc, maiID, minhID, lanID, maiProfileID
}

func TestFamilyHTTP_HandlerStatusAndErrorEnvelope(t *testing.T) {
	router, _, svc, maiID, minhID, lanID, maiProfileID := setupFamilyHTTP()

	// 1. Invalid email format -> 422 with error.fields.recipient_email
	badBody := `{"recipient_name":"Minh","recipient_email":"Minh <minh@example.com>","scopes":{"medicine":true}}`
	req := httptest.NewRequest(http.MethodPost, "/profiles/"+maiProfileID+"/family/invitations", bytes.NewBufferString(badBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", maiID)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for display-name email, got %d: %s", w.Code, w.Body.String())
	}
	var errResp response.ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("invalid error JSON: %v", err)
	}
	if errResp.Error.Fields["recipient_email"] != string(VALIDATION_FAILED) {
		t.Fatalf("expected error.fields.recipient_email=%s, got %+v", VALIDATION_FAILED, errResp.Error.Fields)
	}

	// 2. Valid create with Idempotency-Key -> 201 Created
	goodBody := `{"recipient_name":"Minh","recipient_email":"minh@example.com","scopes":{"schedule":true,"medicine":true}}`
	reqOK := httptest.NewRequest(http.MethodPost, "/profiles/"+maiProfileID+"/family/invitations", bytes.NewBufferString(goodBody))
	reqOK.Header.Set("Content-Type", "application/json")
	reqOK.Header.Set("X-Test-User-ID", maiID)
	reqOK.Header.Set(HeaderIdempotencyKey, "http-idem-create-1")
	wOK := httptest.NewRecorder()
	router.ServeHTTP(wOK, reqOK)
	if wOK.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", wOK.Code, wOK.Body.String())
	}
	var createResp struct {
		Success bool                     `json:"success"`
		Data    InvitationActionResponse `json:"data"`
	}
	if err := json.Unmarshal(wOK.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("invalid create JSON: %v", err)
	}
	if createResp.Data.OperationID != "http-idem-create-1" || !strings.HasPrefix(createResp.Data.Invitation.InviteCode, "HM-") {
		t.Fatalf("unexpected create response: %+v", createResp.Data)
	}
	invID := createResp.Data.Invitation.InvitationID
	invCode := createResp.Data.Invitation.InviteCode

	// 3. Third party preview -> 403 Forbidden
	req403 := httptest.NewRequest(http.MethodGet, "/family/invitations/"+invCode, nil)
	req403.Header.Set("X-Test-User-ID", lanID)
	w403 := httptest.NewRecorder()
	router.ServeHTTP(w403, req403)
	if w403.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden, got %d", w403.Code)
	}

	// 4. Stale expected_version on Accept -> 409 Conflict
	req409 := httptest.NewRequest(http.MethodPost, "/family/invitations/"+invID+"/accept", bytes.NewBufferString(`{"expected_version":9}`))
	req409.Header.Set("Content-Type", "application/json")
	req409.Header.Set("X-Test-User-ID", minhID)
	w409 := httptest.NewRecorder()
	router.ServeHTTP(w409, req409)
	if w409.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict, got %d: %s", w409.Code, w409.Body.String())
	}

	// 5. Expired invitation preview -> 410 Gone
	svc.(*serviceImpl).nowFn = func() time.Time { return time.Now().UTC().Add(100 * time.Hour) }
	req410 := httptest.NewRequest(http.MethodGet, "/family/invitations/"+invCode, nil)
	req410.Header.Set("X-Test-User-ID", minhID)
	w410 := httptest.NewRecorder()
	router.ServeHTTP(w410, req410)
	if w410.Code != http.StatusGone {
		t.Fatalf("expected 410 Gone for expired invitation, got %d: %s", w410.Code, w410.Body.String())
	}
}
