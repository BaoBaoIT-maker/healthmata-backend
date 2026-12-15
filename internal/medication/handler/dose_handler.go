package handler

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"healthmata/internal/medication/dto"
	mederrors "healthmata/internal/medication/errors"
	"healthmata/internal/medication/service"
	"healthmata/pkg/response"
)

const (
	ParamOccurrenceID = "occurrenceId"
	ParamOperationID  = "operationId"
	QueryParamDate    = "date"
	QueryParamFrom    = "from"
	QueryParamTo      = "to"
	QueryParamCursor  = "cursor"

	MsgTodayFound        = "TODAY_SCHEDULE_FOUND"
	MsgOccurrenceFound   = "DOSE_OCCURRENCE_FOUND"
	MsgDoseEventRecorded = "DOSE_EVENT_RECORDED"
	MsgDoseHistoryFound  = "DOSE_HISTORY_FOUND"
	MsgOperationFound    = "OPERATION_FOUND"
)

// DoseHandler manages Flow 03 (today, dose occurrences, dose events, history) and Flow 09 operation lookup HTTP requests.
type DoseHandler struct {
	svc service.DoseService
}

// NewDoseHandler constructs a DoseHandler with the provided DoseService.
func NewDoseHandler(svc service.DoseService) *DoseHandler {
	return &DoseHandler{svc: svc}
}

func requireProfileActor(c *gin.Context) (string, string, bool) {
	actorID := c.GetString(ContextKeyUserID)
	if actorID == "" {
		response.Error(c, http.StatusUnauthorized, string(mederrors.AUTH_REQUIRED), mederrors.MsgFor(mederrors.AUTH_REQUIRED))
		return "", "", false
	}
	profileID := c.Param(ParamProfileID)
	if profileID == "" {
		response.Error(c, http.StatusUnprocessableEntity, string(mederrors.VALIDATION_FAILED), mederrors.MsgFor(mederrors.VALIDATION_FAILED))
		return "", "", false
	}
	return actorID, profileID, true
}

func writeMedError(c *gin.Context, err error) {
	code, status := mederrors.FromError(err)
	msg := err.Error()
	if code == mederrors.INTERNAL_ERROR {
		msg = mederrors.MsgFor(mederrors.INTERNAL_ERROR)
	}
	response.Error(c, status, string(code), msg)
}

// GetToday handles GET /v1/profiles/:profileId/today
func (h *DoseHandler) GetToday(c *gin.Context) {
	actorID, profileID, ok := requireProfileActor(c)
	if !ok {
		return
	}

	result, err := h.svc.GetToday(c.Request.Context(), actorID, profileID, c.Query(QueryParamDate))
	if err != nil {
		writeMedError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgTodayFound, result)
}

// GetOccurrenceDetail handles GET /v1/profiles/:profileId/dose-occurrences/:occurrenceId
func (h *DoseHandler) GetOccurrenceDetail(c *gin.Context) {
	actorID, profileID, ok := requireProfileActor(c)
	if !ok {
		return
	}

	result, err := h.svc.GetOccurrenceDetail(c.Request.Context(), actorID, profileID, c.Param(ParamOccurrenceID))
	if err != nil {
		writeMedError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgOccurrenceFound, result)
}

// RecordDoseEvent handles POST /v1/profiles/:profileId/dose-occurrences/:occurrenceId/events
func (h *DoseHandler) RecordDoseEvent(c *gin.Context) {
	actorID, profileID, ok := requireProfileActor(c)
	if !ok {
		return
	}

	var req dto.RecordDoseEventRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusUnprocessableEntity, string(mederrors.VALIDATION_FAILED), err.Error())
		return
	}

	result, err := h.svc.RecordDoseEvent(
		c.Request.Context(),
		actorID,
		profileID,
		c.Param(ParamOccurrenceID),
		c.GetHeader(HeaderIdempotencyKey),
		req,
	)
	if err != nil {
		writeMedError(c, err)
		return
	}
	response.Success(c, http.StatusCreated, MsgDoseEventRecorded, result)
}

// GetDoseHistory handles GET /v1/profiles/:profileId/dose-history
func (h *DoseHandler) GetDoseHistory(c *gin.Context) {
	actorID, profileID, ok := requireProfileActor(c)
	if !ok {
		return
	}

	limit := 0
	if rawLimit := c.Query(QueryParamLimit); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 {
			response.Error(c, http.StatusUnprocessableEntity, string(mederrors.VALIDATION_FAILED), ErrMsgInvalidLimit)
			return
		}
		limit = parsed
	}

	result, err := h.svc.GetDoseHistory(
		c.Request.Context(),
		actorID,
		profileID,
		c.Query(QueryParamFrom),
		c.Query(QueryParamTo),
		c.Query(QueryParamCursor),
		limit,
	)
	if err != nil {
		writeMedError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgDoseHistoryFound, result)
}

// GetOperationStatus handles GET /v1/operations/:operationId
func (h *DoseHandler) GetOperationStatus(c *gin.Context) {
	actorID := c.GetString(ContextKeyUserID)
	if actorID == "" {
		response.Error(c, http.StatusUnauthorized, string(mederrors.AUTH_REQUIRED), mederrors.MsgFor(mederrors.AUTH_REQUIRED))
		return
	}

	result, err := h.svc.GetOperationStatus(c.Request.Context(), actorID, c.Param(ParamOperationID))
	if err != nil {
		writeMedError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgOperationFound, result)
}
