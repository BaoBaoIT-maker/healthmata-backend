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
	HeaderIdempotencyKey = "Idempotency-Key"
	ParamProfileID       = "profileId"
	ParamScheduleID      = "scheduleId"
	ContextKeyUserID     = "userID"
	QueryParamPage       = "page"
	QueryParamLimit      = "limit"
	QueryParamStatus     = "status"
	ErrMsgInvalidPage    = "page must be a positive integer"
	ErrMsgInvalidLimit   = "limit must be a positive integer"
	MsgScheduleCreated   = "MEDICATION_SCHEDULE_CREATED"
	MsgScheduleFound     = "MEDICATION_SCHEDULE_FOUND"
	MsgSchedulesFound    = "MEDICATION_SCHEDULES_FOUND"
	MsgScheduleUpdated   = "MEDICATION_SCHEDULE_UPDATED"
	MsgScheduleStopped   = "MEDICATION_SCHEDULE_STOPPED"
)

// MedicationHandler manages HTTP requests for the medication module.
type MedicationHandler struct {
	svc service.MedicationService
}

// NewMedicationHandler constructs a MedicationHandler with the provided service.
func NewMedicationHandler(svc service.MedicationService) *MedicationHandler {
	return &MedicationHandler{svc: svc}
}

// CreateSchedule handles POST /v1/profiles/:profileId/medication-schedules
func (h *MedicationHandler) CreateSchedule(c *gin.Context) {
	actorAccountID := c.GetString(ContextKeyUserID)
	if actorAccountID == "" {
		response.Error(
			c,
			http.StatusUnauthorized,
			string(mederrors.AUTH_REQUIRED),
			mederrors.MsgFor(mederrors.AUTH_REQUIRED),
		)
		return
	}

	profileID := c.Param(ParamProfileID)
	if profileID == "" {
		response.Error(
			c,
			http.StatusUnprocessableEntity,
			string(mederrors.VALIDATION_FAILED),
			mederrors.MsgFor(mederrors.VALIDATION_FAILED),
		)
		return
	}

	var req dto.CreateScheduleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(
			c,
			http.StatusUnprocessableEntity,
			string(mederrors.VALIDATION_FAILED),
			err.Error(),
		)
		return
	}

	idempotencyKey := c.GetHeader(HeaderIdempotencyKey)

	result, err := h.svc.CreateSchedule(c.Request.Context(), actorAccountID, profileID, idempotencyKey, req)
	if err != nil {
		code, status := mederrors.FromError(err)
		msg := err.Error()
		if code == mederrors.INTERNAL_ERROR {
			msg = mederrors.MsgFor(mederrors.INTERNAL_ERROR)
		}
		response.Error(c, status, string(code), msg)
		return
	}

	response.Success(c, http.StatusCreated, MsgScheduleCreated, result)
}

// ListSchedules handles GET /v1/profiles/:profileId/medication-schedules
func (h *MedicationHandler) ListSchedules(c *gin.Context) {
	actorAccountID := c.GetString(ContextKeyUserID)
	if actorAccountID == "" {
		response.Error(
			c,
			http.StatusUnauthorized,
			string(mederrors.AUTH_REQUIRED),
			mederrors.MsgFor(mederrors.AUTH_REQUIRED),
		)
		return
	}

	profileID := c.Param(ParamProfileID)
	if profileID == "" {
		response.Error(
			c,
			http.StatusUnprocessableEntity,
			string(mederrors.VALIDATION_FAILED),
			mederrors.MsgFor(mederrors.VALIDATION_FAILED),
		)
		return
	}

	page := service.DefaultPaginationPage
	if pageStr := c.Query(QueryParamPage); pageStr != "" {
		p, err := strconv.Atoi(pageStr)
		if err != nil || p < 1 {
			response.Error(
				c,
				http.StatusUnprocessableEntity,
				string(mederrors.VALIDATION_FAILED),
				ErrMsgInvalidPage,
			)
			return
		}
		page = p
	}

	limit := service.DefaultPaginationLimit
	if limitStr := c.Query(QueryParamLimit); limitStr != "" {
		l, err := strconv.Atoi(limitStr)
		if err != nil || l < 1 {
			response.Error(
				c,
				http.StatusUnprocessableEntity,
				string(mederrors.VALIDATION_FAILED),
				ErrMsgInvalidLimit,
			)
			return
		}
		limit = l
	}

	statusFilter := c.Query(QueryParamStatus)

	result, err := h.svc.ListSchedules(c.Request.Context(), actorAccountID, profileID, page, limit, statusFilter)
	if err != nil {
		code, status := mederrors.FromError(err)
		msg := err.Error()
		if code == mederrors.INTERNAL_ERROR {
			msg = mederrors.MsgFor(mederrors.INTERNAL_ERROR)
		}
		response.Error(c, status, string(code), msg)
		return
	}

	response.Success(c, http.StatusOK, MsgSchedulesFound, result)
}

// GetSchedule handles GET /v1/profiles/:profileId/medication-schedules/:scheduleId
func (h *MedicationHandler) GetSchedule(c *gin.Context) {
	actorAccountID := c.GetString(ContextKeyUserID)
	if actorAccountID == "" {
		response.Error(
			c,
			http.StatusUnauthorized,
			string(mederrors.AUTH_REQUIRED),
			mederrors.MsgFor(mederrors.AUTH_REQUIRED),
		)
		return
	}

	profileID := c.Param(ParamProfileID)
	if profileID == "" {
		response.Error(
			c,
			http.StatusUnprocessableEntity,
			string(mederrors.VALIDATION_FAILED),
			mederrors.MsgFor(mederrors.VALIDATION_FAILED),
		)
		return
	}

	scheduleID := c.Param(ParamScheduleID)
	if scheduleID == "" {
		response.Error(
			c,
			http.StatusUnprocessableEntity,
			string(mederrors.VALIDATION_FAILED),
			mederrors.MsgFor(mederrors.VALIDATION_FAILED),
		)
		return
	}

	detail, err := h.svc.GetScheduleDetail(c.Request.Context(), actorAccountID, profileID, scheduleID)
	if err != nil {
		code, status := mederrors.FromError(err)
		msg := err.Error()
		if code == mederrors.INTERNAL_ERROR {
			msg = mederrors.MsgFor(mederrors.INTERNAL_ERROR)
		}
		response.Error(c, status, string(code), msg)
		return
	}

	response.Success(c, http.StatusOK, MsgScheduleFound, detail)
}

// UpdateSchedule handles PATCH /v1/profiles/:profileId/medication-schedules/:scheduleId
func (h *MedicationHandler) UpdateSchedule(c *gin.Context) {
	actorAccountID := c.GetString(ContextKeyUserID)
	if actorAccountID == "" {
		response.Error(
			c,
			http.StatusUnauthorized,
			string(mederrors.AUTH_REQUIRED),
			mederrors.MsgFor(mederrors.AUTH_REQUIRED),
		)
		return
	}

	profileID := c.Param(ParamProfileID)
	if profileID == "" {
		response.Error(
			c,
			http.StatusUnprocessableEntity,
			string(mederrors.VALIDATION_FAILED),
			mederrors.MsgFor(mederrors.VALIDATION_FAILED),
		)
		return
	}

	scheduleID := c.Param(ParamScheduleID)
	if scheduleID == "" {
		response.Error(
			c,
			http.StatusUnprocessableEntity,
			string(mederrors.VALIDATION_FAILED),
			mederrors.MsgFor(mederrors.VALIDATION_FAILED),
		)
		return
	}

	var req dto.UpdateScheduleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(
			c,
			http.StatusUnprocessableEntity,
			string(mederrors.VALIDATION_FAILED),
			err.Error(),
		)
		return
	}

	idempotencyKey := c.GetHeader(HeaderIdempotencyKey)

	result, err := h.svc.UpdateSchedule(c.Request.Context(), actorAccountID, profileID, scheduleID, idempotencyKey, req)
	if err != nil {
		code, status := mederrors.FromError(err)
		msg := err.Error()
		if code == mederrors.INTERNAL_ERROR {
			msg = mederrors.MsgFor(mederrors.INTERNAL_ERROR)
		}
		response.Error(c, status, string(code), msg)
		return
	}

	response.Success(c, http.StatusOK, MsgScheduleUpdated, result)
}

// StopSchedule handles POST /v1/profiles/:profileId/medication-schedules/:scheduleId/stop
func (h *MedicationHandler) StopSchedule(c *gin.Context) {
	actorAccountID := c.GetString(ContextKeyUserID)
	if actorAccountID == "" {
		response.Error(
			c,
			http.StatusUnauthorized,
			string(mederrors.AUTH_REQUIRED),
			mederrors.MsgFor(mederrors.AUTH_REQUIRED),
		)
		return
	}

	profileID := c.Param(ParamProfileID)
	if profileID == "" {
		response.Error(
			c,
			http.StatusUnprocessableEntity,
			string(mederrors.VALIDATION_FAILED),
			mederrors.MsgFor(mederrors.VALIDATION_FAILED),
		)
		return
	}

	scheduleID := c.Param(ParamScheduleID)
	if scheduleID == "" {
		response.Error(
			c,
			http.StatusUnprocessableEntity,
			string(mederrors.VALIDATION_FAILED),
			mederrors.MsgFor(mederrors.VALIDATION_FAILED),
		)
		return
	}

	var req dto.StopScheduleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(
			c,
			http.StatusUnprocessableEntity,
			string(mederrors.VALIDATION_FAILED),
			err.Error(),
		)
		return
	}

	idempotencyKey := c.GetHeader(HeaderIdempotencyKey)

	result, err := h.svc.StopSchedule(c.Request.Context(), actorAccountID, profileID, scheduleID, idempotencyKey, req)
	if err != nil {
		code, status := mederrors.FromError(err)
		msg := err.Error()
		if code == mederrors.INTERNAL_ERROR {
			msg = mederrors.MsgFor(mederrors.INTERNAL_ERROR)
		}
		response.Error(c, status, string(code), msg)
		return
	}

	response.Success(c, http.StatusOK, MsgScheduleStopped, result)
}
