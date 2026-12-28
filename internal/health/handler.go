package health

import (
	"errors"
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
	ParamSessionID = "sessionId"
	ParamRecordID  = "recordId"

	QueryLocale     = "locale"
	QueryPeriodDays = "period_days"
	QueryEndDate    = "end_date"
	QueryRecordType = "record_type"
	QueryMetricType = "metric_type"
	QueryFrom       = "from"
	QueryTo         = "to"
	QueryCursor     = "cursor"
	QueryLimit      = "limit"

	MsgCheckinCreated      = "CHECKIN_SESSION_CREATED"
	MsgCheckinFound        = "CHECKIN_SESSION_FOUND"
	MsgCheckinAnswerSaved  = "CHECKIN_ANSWER_RECORDED"
	MsgCheckinSubmitted    = "CHECKIN_SUBMITTED"
	MsgMeasurementCreated  = "HEALTH_MEASUREMENT_CREATED"
	MsgHealthRecordsListed = "HEALTH_RECORDS_FOUND"
	MsgHealthRecordDetail  = "HEALTH_RECORD_FOUND"
	MsgMeasurementAmended  = "HEALTH_MEASUREMENT_AMENDED"
	MsgAnalysisFound       = "HEALTH_ANALYSIS_FOUND"
)

// Handler handles HTTP endpoints for Flow 04 health check-ins, manual measurements, and analysis.
type Handler struct {
	svc Service
}

// NewHandler constructs a health Handler.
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
	return locale.Normalize(c.GetHeader(HeaderAcceptLanguage))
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

func bindOptionalJSON(c *gin.Context, target any) error {
	if c.Request.Body == nil {
		return nil
	}
	err := c.ShouldBindJSON(target)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// CreateCheckinSession handles POST /api/v1/profiles/:profileId/check-ins
func (h *Handler) CreateCheckinSession(c *gin.Context) {
	actorID := c.GetString(ContextKeyUserID)
	var req CreateCheckinSessionRequest
	if err := bindOptionalJSON(c, &req); err != nil {
		response.Error(c, http.StatusUnprocessableEntity, string(VALIDATION_FAILED), err.Error())
		return
	}

	res, err := h.svc.CreateCheckinSession(
		c.Request.Context(),
		actorID,
		c.Param(ParamProfileID),
		c.GetHeader(HeaderIdempotencyKey),
		resolveLocale(c, req.Locale),
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusCreated, MsgCheckinCreated, res)
}

// GetCheckinSession handles GET /api/v1/profiles/:profileId/check-ins/:sessionId
func (h *Handler) GetCheckinSession(c *gin.Context) {
	res, err := h.svc.GetCheckinSession(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		c.Param(ParamSessionID),
		resolveLocale(c, ""),
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgCheckinFound, res)
}

// SubmitAnswer handles POST /api/v1/profiles/:profileId/check-ins/:sessionId/answers
func (h *Handler) SubmitAnswer(c *gin.Context) {
	var req SubmitAnswerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusUnprocessableEntity, string(VALIDATION_FAILED), err.Error())
		return
	}
	req.Locale = resolveLocale(c, req.Locale)

	res, err := h.svc.SubmitAnswer(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		c.Param(ParamSessionID),
		c.GetHeader(HeaderIdempotencyKey),
		req,
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgCheckinAnswerSaved, res)
}

// SubmitAnswersBatch handles POST /api/v1/profiles/:profileId/check-ins/:sessionId/answers/batch
func (h *Handler) SubmitAnswersBatch(c *gin.Context) {
	var req SubmitBatchAnswersRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusUnprocessableEntity, string(VALIDATION_FAILED), err.Error())
		return
	}
	req.Locale = resolveLocale(c, req.Locale)

	res, err := h.svc.SubmitAnswersBatch(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		c.Param(ParamSessionID),
		c.GetHeader(HeaderIdempotencyKey),
		req,
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgCheckinAnswerSaved, res)
}

// SubmitCheckin handles POST /api/v1/profiles/:profileId/check-ins/:sessionId/submit
func (h *Handler) SubmitCheckin(c *gin.Context) {
	var req SubmitCheckinRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusUnprocessableEntity, string(VALIDATION_FAILED), err.Error())
		return
	}
	req.Locale = resolveLocale(c, req.Locale)

	res, err := h.svc.SubmitCheckin(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		c.Param(ParamSessionID),
		c.GetHeader(HeaderIdempotencyKey),
		req,
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusCreated, MsgCheckinSubmitted, res)
}

// CreateMeasurement handles POST /api/v1/profiles/:profileId/health-records
func (h *Handler) CreateMeasurement(c *gin.Context) {
	var req CreateMeasurementRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusUnprocessableEntity, string(VALIDATION_FAILED), err.Error())
		return
	}

	res, err := h.svc.CreateMeasurement(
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
	response.Success(c, http.StatusCreated, MsgMeasurementCreated, res)
}

// ListHealthRecords handles GET /api/v1/profiles/:profileId/health-records
func (h *Handler) ListHealthRecords(c *gin.Context) {
	limit := config.DefaultHealthHistoryLimit
	if rawLimit := strings.TrimSpace(c.Query(QueryLimit)); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 {
			response.Error(c, http.StatusUnprocessableEntity, string(VALIDATION_FAILED), "limit must be a positive integer")
			return
		}
		limit = parsed
	}

	res, err := h.svc.ListHealthRecords(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		c.Query(QueryRecordType),
		c.Query(QueryMetricType),
		c.Query(QueryFrom),
		c.Query(QueryTo),
		c.Query(QueryCursor),
		limit,
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgHealthRecordsListed, res)
}

// GetHealthRecordDetail handles GET /api/v1/profiles/:profileId/health-records/:recordId
func (h *Handler) GetHealthRecordDetail(c *gin.Context) {
	res, err := h.svc.GetHealthRecordDetail(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		c.Param(ParamRecordID),
		resolveLocale(c, ""),
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgHealthRecordDetail, res)
}

// AmendMeasurement handles PATCH /api/v1/profiles/:profileId/health-records/:recordId
func (h *Handler) AmendMeasurement(c *gin.Context) {
	var req AmendMeasurementRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusUnprocessableEntity, string(VALIDATION_FAILED), err.Error())
		return
	}

	res, err := h.svc.AmendMeasurement(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		c.Param(ParamRecordID),
		c.GetHeader(HeaderIdempotencyKey),
		req,
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgMeasurementAmended, res)
}

// GetAnalysis handles GET /api/v1/profiles/:profileId/analysis
func (h *Handler) GetAnalysis(c *gin.Context) {
	periodDays := config.DefaultAnalysisPeriodDays
	if raw := strings.TrimSpace(c.Query(QueryPeriodDays)); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			response.Error(c, http.StatusUnprocessableEntity, string(VALIDATION_FAILED), "period_days must be a positive integer (3, 7, 30, 60, 90)")
			return
		}
		periodDays = parsed
	}

	res, err := h.svc.GetAnalysis(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		periodDays,
		c.Query(QueryEndDate),
		resolveLocale(c, ""),
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgAnalysisFound, res)
}
