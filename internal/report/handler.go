package report

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/pkg/locale"
	"healthmata/pkg/response"
)

const (
	ContextKeyUserID     = "userID"
	HeaderIdempotencyKey = "Idempotency-Key"
	HeaderAcceptLanguage = "Accept-Language"

	ParamProfileID = "profileId"
	ParamReportID  = "reportId"

	QueryLocale = "locale"
	QueryCursor = "cursor"
	QueryLimit  = "limit"

	MsgReportAccepted = "REPORT_GENERATION_ACCEPTED"
	MsgReportsFound   = "REPORTS_FOUND"
	MsgReportFound    = "REPORT_FOUND"
	MsgReportRetried  = "REPORT_RETRY_ACCEPTED"
)

// Handler handles HTTP endpoints for Flow 12 AI reports.
type Handler struct {
	svc Service
}

// NewHandler constructs a report Handler.
func NewHandler(svc Service) *Handler {
	return &Handler{svc: svc}
}

func resolveLocale(c *gin.Context, explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return locale.Normalize(explicit)
	}
	if q := strings.TrimSpace(c.Query(QueryLocale)); q != "" {
		return locale.Normalize(q)
	}
	if hdr := strings.TrimSpace(c.GetHeader(HeaderAcceptLanguage)); hdr != "" {
		return locale.Normalize(hdr)
	}
	return ""
}

func respondError(c *gin.Context, err error) {
	code, status := FromError(err)
	msg := err.Error()
	if code == INTERNAL_ERROR {
		msg = MsgInternalError
	}
	response.Error(c, status, string(code), msg)
}

// CreateReport handles POST /api/v1/profiles/:profileId/reports
func (h *Handler) CreateReport(c *gin.Context) {
	var req CreateReportRequest
	if c.Request.Body != nil && c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			response.Error(c, http.StatusUnprocessableEntity, string(VALIDATION_FAILED), err.Error())
			return
		}
	}
	req.Locale = resolveLocale(c, req.Locale)

	res, err := h.svc.CreateReport(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		c.GetHeader(HeaderIdempotencyKey),
		req,
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusAccepted, MsgReportAccepted, res)
}

// ListReports handles GET /api/v1/profiles/:profileId/reports
func (h *Handler) ListReports(c *gin.Context) {
	limit := config.DefaultReportHistoryLimit
	if raw := strings.TrimSpace(c.Query(QueryLimit)); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			response.Error(c, http.StatusUnprocessableEntity, string(VALIDATION_FAILED), "limit must be a positive integer")
			return
		}
		limit = parsed
	}

	res, err := h.svc.ListReports(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		c.Query(QueryCursor),
		limit,
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgReportsFound, res)
}

// GetReportDetail handles GET /api/v1/profiles/:profileId/reports/:reportId
func (h *Handler) GetReportDetail(c *gin.Context) {
	res, err := h.svc.GetReportDetail(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		c.Param(ParamReportID),
		resolveLocale(c, ""),
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgReportFound, res)
}

// RetryReport handles POST /api/v1/profiles/:profileId/reports/:reportId/retry
func (h *Handler) RetryReport(c *gin.Context) {
	res, err := h.svc.RetryReport(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		c.Param(ParamReportID),
		c.GetHeader(HeaderIdempotencyKey),
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusAccepted, MsgReportRetried, res)
}

// DownloadReportFile handles GET /api/v1/profiles/:profileId/reports/:reportId/file
func (h *Handler) DownloadReportFile(c *gin.Context) {
	htmlContent, filename, err := h.svc.RenderReportFile(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		c.Param(ParamReportID),
		resolveLocale(c, ""),
	)
	if err != nil {
		respondError(c, err)
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, filename))
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(htmlContent))
}
