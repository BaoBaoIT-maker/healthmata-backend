package payout

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	authmodel "healthmata/internal/auth/model"
	"healthmata/pkg/response"
)

// Handler exposes HTTP endpoints for Flow 18 and Flow 09.
type Handler struct {
	svc Service
}

// NewHandler constructs a payout HTTP Handler.
func NewHandler(svc Service) *Handler {
	return &Handler{svc: svc}
}

func writePayoutError(c *gin.Context, err error) {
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

func currentSystemRole(c *gin.Context) string {
	raw, exists := c.Get(ContextKeyUser)
	if !exists {
		return ""
	}
	u, ok := raw.(*authmodel.User)
	if !ok || u == nil {
		return ""
	}
	return u.SystemRole
}

func parseLimit(c *gin.Context) int {
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			return n
		}
	}
	return 0
}

func (h *Handler) EnsurePayable(c *gin.Context) {
	var req EnsurePayableRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.EnsurePayable(c.Request.Context(), currentSystemRole(c), req)
	if err != nil {
		writePayoutError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) ListPayables(c *gin.Context) {
	out, err := h.svc.ListPayables(c.Request.Context(), currentSystemRole(c), c.Query("payout_status"), c.Query("proposal_status"), parseLimit(c))
	if err != nil {
		writePayoutError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) GetPayableDetail(c *gin.Context) {
	out, err := h.svc.GetPayableDetail(c.Request.Context(), currentSystemRole(c), c.Param("payableId"))
	if err != nil {
		writePayoutError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) MatchLedger(c *gin.Context) {
	out, err := h.svc.MatchLedger(c.Request.Context(), c.GetString(ContextKeyUserID), currentSystemRole(c), c.Param("payableId"))
	if err != nil {
		writePayoutError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) AddAdjustment(c *gin.Context) {
	var req AddAdjustmentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.AddAdjustment(c.Request.Context(), c.GetString(ContextKeyUserID), currentSystemRole(c), c.Param("payableId"), req)
	if err != nil {
		writePayoutError(c, err)
		return
	}
	response.Success(c, http.StatusCreated, response.DefaultMessageSuccess, out)
}

func (h *Handler) SetHold(c *gin.Context) {
	var req SetHoldRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.SetHold(c.Request.Context(), c.GetString(ContextKeyUserID), currentSystemRole(c), c.Param("payableId"), req)
	if err != nil {
		writePayoutError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) VerifyPayeeAccount(c *gin.Context) {
	var req VerifyPayeeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.VerifyPayeeAccount(c.Request.Context(), c.GetString(ContextKeyUserID), currentSystemRole(c), c.Param("doctorId"), req)
	if err != nil {
		writePayoutError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) ProposePayout(c *gin.Context) {
	out, err := h.svc.ProposePayout(c.Request.Context(), c.GetString(ContextKeyUserID), currentSystemRole(c), c.Param("payableId"))
	if err != nil {
		writePayoutError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) ReviewProposal(c *gin.Context) {
	var req ReviewProposalRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.ReviewProposal(c.Request.Context(), c.GetString(ContextKeyUserID), currentSystemRole(c), c.Param("payableId"), req)
	if err != nil {
		writePayoutError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) ExecutePayout(c *gin.Context) {
	out, err := h.svc.ExecutePayout(c.Request.Context(), c.GetString(ContextKeyUserID), currentSystemRole(c), c.Param("payableId"))
	if err != nil {
		writePayoutError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) CheckPayoutStatus(c *gin.Context) {
	out, err := h.svc.CheckPayoutStatus(c.Request.Context(), currentSystemRole(c), c.Param("payableId"))
	if err != nil {
		writePayoutError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) ListDoctorStatements(c *gin.Context) {
	out, err := h.svc.ListDoctorStatements(c.Request.Context(), c.GetString(ContextKeyUserID), currentSystemRole(c), parseLimit(c))
	if err != nil {
		writePayoutError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

// GetOperationReceipt implements Flow 09 sync receipt lookup scoped to the authenticated actor.
func (h *Handler) GetOperationReceipt(c *gin.Context) {
	out, err := h.svc.GetOperationReceipt(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param("operationId"))
	if err != nil {
		writePayoutError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}
