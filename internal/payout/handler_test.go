package payout

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	authmodel "healthmata/internal/auth/model"
)

func setupTestRouter(role, userID string, repo Repository) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	authMW := func(c *gin.Context) {
		c.Set(ContextKeyUserID, userID)
		c.Set(ContextKeyUser, &authmodel.User{ID: userID, SystemRole: role})
		c.Next()
	}
	svc := NewService(repo)
	h := NewHandler(svc)
	RegisterRoutes(r, h, authMW)
	return r
}

func TestHandlerRBACAndEnvelopes(t *testing.T) {
	repo := &fakeRepo{
		opReceipt: &OperationReceipt{
			ID:              "op-abc",
			ResourceScope:   "SUPPORT",
			CommandType:     "SUBMIT_SUPPORT_CASE",
			Status:          "SUCCEEDED",
			ResponsePayload: json.RawMessage(`{"ok":true}`),
		},
	}

	// USER forbidden on ops payout list.
	userRouter := setupTestRouter(authmodel.RoleUser, "u-1", repo)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, RoutePayables, nil)
	userRouter.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for USER on %s, got %d", RoutePayables, w.Code)
	}

	// Any authenticated user can query Flow 09 own operation receipt.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/operations/op-abc", nil)
	userRouter.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 on Flow 09 operation lookup, got %d: %s", w.Code, w.Body.String())
	}

	// FINANCE can ensure payable with valid UUID.
	finRouter := setupTestRouter(authmodel.RoleFinance, "fin-1", repo)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, RouteEnsurePayable, bytes.NewBufferString(`{"booking_id":"`+testBookingUUID+`"}`))
	req.Header.Set("Content-Type", "application/json")
	finRouter.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for FINANCE on ensure payable, got %d: %s", w.Code, w.Body.String())
	}

	// Invalid UUID returns 422 VALIDATION_FAILED.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, RouteEnsurePayable, bytes.NewBufferString(`{"booking_id":"invalid-uuid"}`))
	req.Header.Set("Content-Type", "application/json")
	finRouter.ServeHTTP(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for invalid booking_id UUID, got %d: %s", w.Code, w.Body.String())
	}

	// FINANCE_EXECUTOR can execute payout with valid UUID.
	execRouter := setupTestRouter(authmodel.RoleFinanceExecutor, "exec-1", repo)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/ops/payouts/payables/"+testPayableUUID+"/execute", nil)
	execRouter.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for FINANCE_EXECUTOR on execute, got %d: %s", w.Code, w.Body.String())
	}

	// DOCTOR can read DOC08 statements.
	docRouter := setupTestRouter(authmodel.RoleDoctor, "doc-u-1", repo)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, RouteDoctorStatements, nil)
	docRouter.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for DOCTOR on statements, got %d: %s", w.Code, w.Body.String())
	}
}
