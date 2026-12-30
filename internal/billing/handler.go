package billing

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	authmodel "healthmata/internal/auth/model"
	"healthmata/pkg/response"
)

// Handler exposes HTTP endpoints for Flow 13 (Family Plus Billing).
type Handler struct {
	svc Service
}

// NewHandler constructs a billing HTTP Handler.
func NewHandler(svc Service) *Handler {
	return &Handler{svc: svc}
}

func writeBillingError(c *gin.Context, err error) {
	code, status := FromError(err)
	msg := err.Error()
	if code == INTERNAL_ERROR {
		msg = MsgInternalError
	}
	if code == VALIDATION_FAILED {
		response.ValidationError(c, string(code), msg, response.ExtractValidationFields(string(code), msg))
		return
	}
	response.Error(c, status, string(code), msg)
}

func (h *Handler) ListOffers(c *gin.Context) {
	loc := c.Query("locale")
	if loc == "" {
		loc = c.GetHeader("Accept-Language")
	}
	out, err := h.svc.ListOffers(c.Request.Context(), loc)
	if err != nil {
		writeBillingError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) GetEntitlement(c *gin.Context) {
	out, err := h.svc.GetEntitlement(c.Request.Context(), c.GetString(ContextKeyUserID))
	if err != nil {
		writeBillingError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) IssueSandboxCheckoutToken(c *gin.Context) {
	var req SandboxCheckoutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.IssueSandboxCheckoutToken(c.Request.Context(), c.GetString(ContextKeyUserID), req)
	if err != nil {
		writeBillingError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) VerifyPurchase(c *gin.Context) {
	var req VerifyPurchaseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.VerifyPurchase(c.Request.Context(), c.GetString(ContextKeyUserID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		writeBillingError(c, err)
		return
	}
	if out.Subscription.Status == StatusPendingVerification {
		response.Success(c, http.StatusAccepted, response.DefaultMessageSuccess, out)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) CancelRenewal(c *gin.Context) {
	var req CancelRenewalRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.CancelRenewal(c.Request.Context(), c.GetString(ContextKeyUserID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		writeBillingError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) RestorePurchase(c *gin.Context) {
	var req RestorePurchaseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.RestorePurchase(c.Request.Context(), c.GetString(ContextKeyUserID), req)
	if err != nil {
		writeBillingError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) ListTransactions(c *gin.Context) {
	limit := 0
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	out, err := h.svc.ListTransactions(c.Request.Context(), c.GetString(ContextKeyUserID), limit)
	if err != nil {
		writeBillingError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) HandleWebhook(c *gin.Context) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		response.Error(c, http.StatusBadRequest, string(VALIDATION_FAILED), "unable to read webhook body")
		return
	}
	out, err := h.svc.HandleWebhook(c.Request.Context(), c.Param("channel"), c.Request.Header, body)
	if err != nil {
		writeBillingError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) ReconcileSubscription(c *gin.Context) {
	rawUser, exists := c.Get(ContextKeyUser)
	if !exists {
		response.Error(c, http.StatusForbidden, string(ACCESS_DENIED), "FINANCE role required")
		return
	}
	user, ok := rawUser.(*authmodel.User)
	if !ok || user == nil || user.SystemRole != authmodel.RoleFinance {
		response.Error(c, http.StatusForbidden, string(ACCESS_DENIED), "FINANCE role required")
		return
	}
	var req ReconcileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.ReconcileSubscription(c.Request.Context(), user.ID, req)
	if err != nil {
		writeBillingError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) ListOpsTransactions(c *gin.Context) {
	rawUser, exists := c.Get(ContextKeyUser)
	if !exists {
		response.Error(c, http.StatusForbidden, string(ACCESS_DENIED), "FINANCE or SUPPORT role required")
		return
	}
	user, ok := rawUser.(*authmodel.User)
	if !ok || user == nil || (user.SystemRole != authmodel.RoleFinance && user.SystemRole != authmodel.RoleSupport) {
		response.Error(c, http.StatusForbidden, string(ACCESS_DENIED), "FINANCE or SUPPORT role required")
		return
	}
	var isSandbox *bool
	if raw := strings.TrimSpace(c.Query("is_sandbox")); raw != "" {
		if b, err := strconv.ParseBool(raw); err == nil {
			isSandbox = &b
		} else {
			response.ValidationError(c, string(VALIDATION_FAILED), "is_sandbox must be true or false", nil)
			return
		}
	}
	limit := 0
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	out, err := h.svc.ListOpsTransactions(c.Request.Context(), isSandbox, limit)
	if err != nil {
		writeBillingError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}
