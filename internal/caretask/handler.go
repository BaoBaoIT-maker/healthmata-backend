package caretask

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"healthmata/pkg/response"
)

const (
	ContextKeyUserID     = "userID"
	HeaderIdempotencyKey = "Idempotency-Key"

	ParamProfileID = "profileId"
	ParamTaskID    = "taskId"
	ParamHandoffID = "handoffId"

	MsgTasksFound        = "CARE_TASKS_FOUND"
	MsgBoardFound        = "CARE_TASK_BOARD_FOUND"
	MsgTaskFound         = "CARE_TASK_FOUND"
	MsgTaskCreated       = "CARE_TASK_CREATED"
	MsgTaskUpdated       = "CARE_TASK_UPDATED"
	MsgTaskAccepted      = "CARE_TASK_ACCEPTED"
	MsgTaskDeclined      = "CARE_TASK_DECLINED"
	MsgTaskReassigned    = "CARE_TASK_REASSIGNED"
	MsgTaskCompleted     = "CARE_TASK_COMPLETED"
	MsgTaskCanceled      = "CARE_TASK_CANCELED"
	MsgHandoffCreated    = "CARE_TASK_HANDOFF_CREATED"
	MsgHandoffAccepted   = "CARE_TASK_HANDOFF_ACCEPTED"
	MsgHandoffDeclined   = "CARE_TASK_HANDOFF_DECLINED"
	MsgHandoffCanceled   = "CARE_TASK_HANDOFF_CANCELED"
	MsgReminderPrefsLoad = "CARE_TASK_REMINDER_PREFERENCES_FOUND"
	MsgReminderPrefsSave = "CARE_TASK_REMINDER_PREFERENCES_UPDATED"
)

// Handler exposes HTTP endpoints for Flow 11 (Care Tasks & Handoffs).
type Handler struct {
	svc Service
}

// NewHandler constructs a Gin HTTP Handler for the caretask module.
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

func (h *Handler) bindVersioned(c *gin.Context) (VersionedActionRequest, bool) {
	var req VersionedActionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), err.Error(), nil)
		return req, false
	}
	return req, true
}

func (h *Handler) ListTasks(c *gin.Context) {
	res, err := h.svc.ListTasks(c.Request.Context(), c.GetString(ContextKeyUserID), c.Query("profile_id"), c.Query("status"), c.Query("limit"))
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgTasksFound, res)
}

func (h *Handler) GetBoard(c *gin.Context) {
	res, err := h.svc.GetBoard(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamProfileID))
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgBoardFound, res)
}

func (h *Handler) GetTaskDetail(c *gin.Context) {
	loc := c.Query("locale")
	if loc == "" {
		loc = c.GetHeader("Accept-Language")
	}
	res, err := h.svc.GetTaskDetail(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamTaskID), loc)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgTaskFound, res)
}

func (h *Handler) CreateTask(c *gin.Context) {
	var req CreateTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), err.Error(), nil)
		return
	}
	res, err := h.svc.CreateTask(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamProfileID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusCreated, MsgTaskCreated, res)
}

func (h *Handler) UpdateTask(c *gin.Context) {
	var req UpdateTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), err.Error(), nil)
		return
	}
	res, err := h.svc.UpdateTask(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamTaskID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgTaskUpdated, res)
}

func (h *Handler) AcceptTask(c *gin.Context) {
	req, ok := h.bindVersioned(c)
	if !ok {
		return
	}
	res, err := h.svc.AcceptTask(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamTaskID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgTaskAccepted, res)
}

func (h *Handler) DeclineTask(c *gin.Context) {
	req, ok := h.bindVersioned(c)
	if !ok {
		return
	}
	res, err := h.svc.DeclineTask(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamTaskID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgTaskDeclined, res)
}

func (h *Handler) ReassignTask(c *gin.Context) {
	var req ReassignTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), err.Error(), nil)
		return
	}
	res, err := h.svc.ReassignTask(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamTaskID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgTaskReassigned, res)
}

func (h *Handler) CompleteTask(c *gin.Context) {
	req, ok := h.bindVersioned(c)
	if !ok {
		return
	}
	res, err := h.svc.CompleteTask(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamTaskID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgTaskCompleted, res)
}

func (h *Handler) CancelTask(c *gin.Context) {
	req, ok := h.bindVersioned(c)
	if !ok {
		return
	}
	res, err := h.svc.CancelTask(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamTaskID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgTaskCanceled, res)
}

func (h *Handler) CreateHandoff(c *gin.Context) {
	var req CreateHandoffRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), err.Error(), nil)
		return
	}
	res, err := h.svc.CreateHandoff(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamTaskID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusCreated, MsgHandoffCreated, res)
}

func (h *Handler) AcceptHandoff(c *gin.Context) {
	req, ok := h.bindVersioned(c)
	if !ok {
		return
	}
	res, err := h.svc.AcceptHandoff(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamTaskID), c.Param(ParamHandoffID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgHandoffAccepted, res)
}

func (h *Handler) DeclineHandoff(c *gin.Context) {
	req, ok := h.bindVersioned(c)
	if !ok {
		return
	}
	res, err := h.svc.DeclineHandoff(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamTaskID), c.Param(ParamHandoffID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgHandoffDeclined, res)
}

func (h *Handler) CancelHandoff(c *gin.Context) {
	req, ok := h.bindVersioned(c)
	if !ok {
		return
	}
	res, err := h.svc.CancelHandoff(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamTaskID), c.Param(ParamHandoffID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgHandoffCanceled, res)
}

func (h *Handler) GetReminderPreferences(c *gin.Context) {
	res, err := h.svc.GetReminderPreferences(c.Request.Context(), c.GetString(ContextKeyUserID))
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgReminderPrefsLoad, res)
}

func (h *Handler) UpdateReminderPreferences(c *gin.Context) {
	var req UpdateReminderPreferencesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), err.Error(), nil)
		return
	}
	res, err := h.svc.UpdateReminderPreferences(c.Request.Context(), c.GetString(ContextKeyUserID), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgReminderPrefsSave, res)
}
