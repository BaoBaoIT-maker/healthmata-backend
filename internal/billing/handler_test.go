package billing

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	authmodel "healthmata/internal/auth/model"
)

func TestBillingHTTP_RoutesAndFinanceRBAC(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc, _, _, ownerID, _, profileID := setupBillingTest()
	r := gin.New()
	authMW := func(c *gin.Context) {
		uid := c.GetHeader("X-Test-User-ID")
		role := c.GetHeader("X-Test-Role")
		if role == "" {
			role = authmodel.RoleUser
		}
		if uid != "" {
			c.Set(ContextKeyUserID, uid)
			c.Set(ContextKeyUser, &authmodel.User{ID: uid, SystemRole: role})
		}
		c.Next()
	}
	RegisterRoutes(r, NewHandler(svc), authMW, true)

	// 1. Offers -> 200 OK
	reqOffers := httptest.NewRequest(http.MethodGet, RouteBillingOffers+"?locale=vi", nil)
	reqOffers.Header.Set("X-Test-User-ID", ownerID)
	wOffers := httptest.NewRecorder()
	r.ServeHTTP(wOffers, reqOffers)
	if wOffers.Code != http.StatusOK {
		t.Fatalf("expected 200 offers, got %d: %s", wOffers.Code, wOffers.Body.String())
	}

	// 2. Issue sandbox checkout token -> 200 OK
	reqTok := httptest.NewRequest(http.MethodPost, RouteBillingSandboxCheckout, bytes.NewBufferString(`{"offer_code":"family_plus_monthly","outcome":"VERIFIED"}`))
	reqTok.Header.Set("Content-Type", "application/json")
	reqTok.Header.Set("X-Test-User-ID", ownerID)
	wTok := httptest.NewRecorder()
	r.ServeHTTP(wTok, reqTok)
	if wTok.Code != http.StatusOK {
		t.Fatalf("expected 200 sandbox checkout token, got %d: %s", wTok.Code, wTok.Body.String())
	}
	var tokResp struct {
		Data SandboxCheckoutResponse `json:"data"`
	}
	_ = json.Unmarshal(wTok.Body.Bytes(), &tokResp)

	// 3. Verify purchase -> 200 OK
	body, _ := json.Marshal(VerifyPurchaseRequest{
		BeneficiaryProfileID:   profileID,
		OfferCode:              tokResp.Data.OfferCode,
		OfferVersion:           tokResp.Data.OfferVersion,
		Channel:                ChannelSandboxSimulator,
		Receipt:                tokResp.Data.Receipt,
		ExternalSubscriptionID: tokResp.Data.ExternalSubscriptionID,
		ExternalTxID:           tokResp.Data.ExternalTxID,
	})
	reqVer := httptest.NewRequest(http.MethodPost, RouteBillingVerifyPurchase, bytes.NewBuffer(body))
	reqVer.Header.Set("Content-Type", "application/json")
	reqVer.Header.Set("X-Test-User-ID", ownerID)
	reqVer.Header.Set(HeaderIdempotencyKey, "http-bill-1")
	wVer := httptest.NewRecorder()
	r.ServeHTTP(wVer, reqVer)
	if wVer.Code != http.StatusOK {
		t.Fatalf("expected 200 verify purchase, got %d: %s", wVer.Code, wVer.Body.String())
	}
	var verResp struct {
		Data PurchaseActionResponse `json:"data"`
	}
	_ = json.Unmarshal(wVer.Body.Bytes(), &verResp)

	// 4. OPS06 reconcile as normal USER -> 403 Forbidden
	recBody, _ := json.Marshal(ReconcileRequest{
		SubscriptionID:  verResp.Data.Subscription.SubscriptionID,
		TargetStatus:    StatusRefunded,
		Note:            "unauthorized",
		ExpectedVersion: verResp.Data.Subscription.Version,
	})
	reqRecUser := httptest.NewRequest(http.MethodPost, RouteBillingOpsReconcile, bytes.NewBuffer(recBody))
	reqRecUser.Header.Set("Content-Type", "application/json")
	reqRecUser.Header.Set("X-Test-User-ID", ownerID)
	reqRecUser.Header.Set("X-Test-Role", authmodel.RoleUser)
	wRecUser := httptest.NewRecorder()
	r.ServeHTTP(wRecUser, reqRecUser)
	if wRecUser.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for USER on ops06 reconcile, got %d: %s", wRecUser.Code, wRecUser.Body.String())
	}

	// 5. OPS06 reconcile as FINANCE -> 200 OK
	reqRecFin := httptest.NewRequest(http.MethodPost, RouteBillingOpsReconcile, bytes.NewBuffer(recBody))
	reqRecFin.Header.Set("Content-Type", "application/json")
	reqRecFin.Header.Set("X-Test-User-ID", ownerID)
	reqRecFin.Header.Set("X-Test-Role", authmodel.RoleFinance)
	wRecFin := httptest.NewRecorder()
	r.ServeHTTP(wRecFin, reqRecFin)
	if wRecFin.Code != http.StatusOK {
		t.Fatalf("expected 200 for FINANCE on ops06 reconcile, got %d: %s", wRecFin.Code, wRecFin.Body.String())
	}

	// 6. OPS06 list transactions RBAC: USER -> 403, SUPPORT/FINANCE -> 200
	reqOpsUser := httptest.NewRequest(http.MethodGet, RouteBillingOpsTransactions+"?is_sandbox=true", nil)
	reqOpsUser.Header.Set("X-Test-User-ID", ownerID)
	reqOpsUser.Header.Set("X-Test-Role", authmodel.RoleUser)
	wOpsUser := httptest.NewRecorder()
	r.ServeHTTP(wOpsUser, reqOpsUser)
	if wOpsUser.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for USER on ops transactions, got %d", wOpsUser.Code)
	}

	reqOpsSup := httptest.NewRequest(http.MethodGet, RouteBillingOpsTransactions+"?is_sandbox=true", nil)
	reqOpsSup.Header.Set("X-Test-User-ID", ownerID)
	reqOpsSup.Header.Set("X-Test-Role", authmodel.RoleSupport)
	wOpsSup := httptest.NewRecorder()
	r.ServeHTTP(wOpsSup, reqOpsSup)
	if wOpsSup.Code != http.StatusOK {
		t.Fatalf("expected 200 for SUPPORT on ops transactions, got %d: %s", wOpsSup.Code, wOpsSup.Body.String())
	}
}
