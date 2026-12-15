package reminder

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"healthmata/pkg/response"
)

const (
	ContextKeyUserID = "userID"
	ParamProfileID   = "profileId"
	ParamDeviceID    = "deviceId"

	MsgPreferenceFound   = "REMINDER_PREFERENCE_FOUND"
	MsgPreferenceUpdated = "REMINDER_PREFERENCE_UPDATED"
	MsgDeviceRegistered  = "DEVICE_REGISTERED"
	MsgDeviceRevoked     = "DEVICE_REVOKED"
)

// Handler handles HTTP endpoints for Flow 08 reminder preferences and device registrations.
type Handler struct {
	svc Service
}

// NewHandler constructs a reminder Handler.
func NewHandler(svc Service) *Handler {
	return &Handler{svc: svc}
}

func respondError(c *gin.Context, err error) {
	code, status := FromError(err)
	msg := err.Error()
	if code == INTERNAL_ERROR {
		msg = MsgInternalError
	}
	response.Error(c, status, string(code), msg)
}

// GetPreference handles GET /api/v1/profiles/:profileId/reminder-preferences
func (h *Handler) GetPreference(c *gin.Context) {
	res, err := h.svc.GetPreference(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgPreferenceFound, res)
}

// UpdatePreference handles PUT /api/v1/profiles/:profileId/reminder-preferences
func (h *Handler) UpdatePreference(c *gin.Context) {
	var req UpdatePreferenceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusUnprocessableEntity, string(VALIDATION_FAILED), err.Error())
		return
	}

	res, err := h.svc.UpdatePreference(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamProfileID),
		req,
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgPreferenceUpdated, res)
}

// UpsertDevice handles PUT /api/v1/devices/:deviceId
func (h *Handler) UpsertDevice(c *gin.Context) {
	var req UpsertDeviceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusUnprocessableEntity, string(VALIDATION_FAILED), err.Error())
		return
	}

	res, err := h.svc.UpsertDevice(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamDeviceID),
		req,
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgDeviceRegistered, res)
}

// RevokeDevice handles DELETE /api/v1/devices/:deviceId
func (h *Handler) RevokeDevice(c *gin.Context) {
	err := h.svc.RevokeDevice(
		c.Request.Context(),
		c.GetString(ContextKeyUserID),
		c.Param(ParamDeviceID),
	)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgDeviceRevoked, gin.H{"revoked": true, "device_id": c.Param(ParamDeviceID)})
}
