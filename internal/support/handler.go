package support

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	authmodel "healthmata/internal/auth/model"
	"healthmata/pkg/response"
)

// Handler exposes HTTP endpoints for Flow 17.
type Handler struct {
	svc Service
}

// NewHandler constructs a support HTTP Handler.
func NewHandler(svc Service) *Handler {
	return &Handler{svc: svc}
}

func writeSupportError(c *gin.Context, err error) {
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

func (h *Handler) SubmitCase(c *gin.Context) {
	var req SubmitCaseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.SubmitCase(c.Request.Context(), c.GetString(ContextKeyUserID), currentSystemRole(c), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		writeSupportError(c, err)
		return
	}
	response.Success(c, http.StatusCreated, response.DefaultMessageSuccess, out)
}

func (h *Handler) ListMyCases(c *gin.Context) {
	out, err := h.svc.ListMyCases(c.Request.Context(), c.GetString(ContextKeyUserID), c.Query("q"), parseLimit(c))
	if err != nil {
		writeSupportError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) GetMyCaseDetail(c *gin.Context) {
	out, err := h.svc.GetMyCaseDetail(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param("caseId"))
	if err != nil {
		writeSupportError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) AddSupplement(c *gin.Context) {
	var req AddSupplementRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.AddSupplement(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param("caseId"), req)
	if err != nil {
		writeSupportError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) AppealCase(c *gin.Context) {
	var req AppealCaseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.AppealCase(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param("caseId"), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		writeSupportError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) ListOpsCases(c *gin.Context) {
	out, err := h.svc.ListOpsCases(c.Request.Context(), currentSystemRole(c), c.Query("team"), c.Query("status"), c.Query("q"), parseLimit(c))
	if err != nil {
		writeSupportError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) GetOpsCaseDetail(c *gin.Context) {
	out, err := h.svc.GetOpsCaseDetail(c.Request.Context(), currentSystemRole(c), c.Param("caseId"))
	if err != nil {
		writeSupportError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) RouteCase(c *gin.Context) {
	var req RouteCaseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.RouteCase(c.Request.Context(), c.GetString(ContextKeyUserID), currentSystemRole(c), c.Param("caseId"), req)
	if err != nil {
		writeSupportError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}

func (h *Handler) DecideCase(c *gin.Context) {
	var req DecideCaseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), "invalid JSON body", nil)
		return
	}
	out, err := h.svc.DecideCase(c.Request.Context(), c.GetString(ContextKeyUserID), currentSystemRole(c), c.Param("caseId"), req)
	if err != nil {
		writeSupportError(c, err)
		return
	}
	response.Success(c, http.StatusOK, response.DefaultMessageSuccess, out)
}
