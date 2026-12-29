package privacy

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"healthmata/pkg/response"
)

const (
	ContextKeyUserID     = "userID"
	HeaderIdempotencyKey = "Idempotency-Key"
	HeaderContentSHA256  = "X-Content-SHA256"

	ParamExportID = "exportId"

	MsgExportAccepted     = "PRIVACY_EXPORT_ACCEPTED"
	MsgExportsFound       = "PRIVACY_EXPORTS_FOUND"
	MsgExportFound        = "PRIVACY_EXPORT_FOUND"
	MsgDeletionImpactLoad = "DELETION_IMPACT_FOUND"
	MsgDeletionAccepted   = "DELETION_REQUEST_ACCEPTED"
	MsgDeletionStatusLoad = "DELETION_STATUS_FOUND"
)

// Handler exposes HTTP endpoints for Flow 10 (Raw Data Export & Account Deletion).
type Handler struct {
	svc Service
}

// NewHandler constructs a Gin HTTP Handler for the privacy module.
func NewHandler(svc Service) *Handler {
	return &Handler{svc: svc}
}

func respondError(c *gin.Context, err error) {
	code, status := FromError(err)
	msg := err.Error()
	if code == INTERNAL_ERROR {
		msg = MsgInternalError
	}
	if status == http.StatusUnprocessableEntity {
		response.ValidationError(c, string(code), msg, response.ExtractValidationFields(string(code), msg))
		return
	}
	response.Error(c, status, string(code), msg)
}

func (h *Handler) CreateExport(c *gin.Context) {
	var req CreateExportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), err.Error(), nil)
		return
	}
	if req.Locale == "" {
		req.Locale = c.Query("locale")
	}
	if req.Locale == "" {
		req.Locale = c.GetHeader("Accept-Language")
	}
	res, err := h.svc.CreateExport(c.Request.Context(), c.GetString(ContextKeyUserID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusAccepted, MsgExportAccepted, res)
}

func (h *Handler) ListExports(c *gin.Context) {
	res, err := h.svc.ListExports(c.Request.Context(), c.GetString(ContextKeyUserID))
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgExportsFound, res)
}

func (h *Handler) GetExportDetail(c *gin.Context) {
	res, err := h.svc.GetExportDetail(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamExportID))
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgExportFound, res)
}

func (h *Handler) DownloadExport(c *gin.Context) {
	item, payload, err := h.svc.DownloadExport(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamExportID))
	if err != nil {
		respondError(c, err)
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="healmata-export-%s.json"`, item.ExportID))
	if item.ArtifactSHA256 != "" {
		c.Header(HeaderContentSHA256, item.ArtifactSHA256)
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", payload)
}

func (h *Handler) GetDeletionImpact(c *gin.Context) {
	res, err := h.svc.GetDeletionImpact(c.Request.Context(), c.GetString(ContextKeyUserID))
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgDeletionImpactLoad, res)
}

func (h *Handler) CreateDeletionRequest(c *gin.Context) {
	var req CreateDeletionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), err.Error(), nil)
		return
	}
	res, err := h.svc.CreateDeletionRequest(c.Request.Context(), c.GetString(ContextKeyUserID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusAccepted, MsgDeletionAccepted, res)
}

func (h *Handler) LookupDeletionStatus(c *gin.Context) {
	var req DeletionStatusLookupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), err.Error(), nil)
		return
	}
	res, err := h.svc.LookupDeletionStatus(c.Request.Context(), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgDeletionStatusLoad, res)
}
