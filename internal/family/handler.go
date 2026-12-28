package family

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"healthmata/pkg/response"
)

const (
	ContextKeyUserID     = "userID"
	HeaderIdempotencyKey = "Idempotency-Key"

	ParamProfileID    = "profileId"
	ParamInviteCode   = "inviteCode"
	ParamInvitationID = "invitationId"
	ParamGrantID      = "grantId"

	MsgOverviewFound      = "FAMILY_OVERVIEW_FOUND"
	MsgInvitationCreated  = "FAMILY_INVITATION_CREATED"
	MsgInvitationFound    = "FAMILY_INVITATION_FOUND"
	MsgInvitationAccepted = "FAMILY_INVITATION_ACCEPTED"
	MsgInvitationDeclined = "FAMILY_INVITATION_DECLINED"
	MsgInvitationActive   = "FAMILY_GRANT_ACTIVATED"
	MsgInvitationCanceled = "FAMILY_INVITATION_CANCELED"
	MsgGrantDetailFound   = "FAMILY_GRANT_FOUND"
	MsgGrantReduced       = "FAMILY_GRANT_REDUCED"
	MsgGrantRevoked       = "FAMILY_GRANT_REVOKED"
	MsgGrantLeft          = "FAMILY_GRANT_LEFT"
)

// Handler exposes HTTP endpoints for Flow 05 and Flow 07.
type Handler struct {
	svc Service
}

// NewHandler constructs a Gin HTTP Handler for the family module.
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

func (h *Handler) GetOverview(c *gin.Context) {
	res, err := h.svc.GetOverview(c.Request.Context(), c.GetString(ContextKeyUserID))
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgOverviewFound, res)
}

func (h *Handler) CreateInvitation(c *gin.Context) {
	var req CreateInvitationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), err.Error(), nil)
		return
	}
	res, err := h.svc.CreateInvitation(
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
	response.Success(c, http.StatusCreated, MsgInvitationCreated, res)
}

func (h *Handler) GetInvitationByCode(c *gin.Context) {
	res, err := h.svc.GetInvitationByCode(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamInviteCode))
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgInvitationFound, res)
}

func (h *Handler) bindVersioned(c *gin.Context) (VersionedActionRequest, bool) {
	var req VersionedActionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), err.Error(), nil)
		return req, false
	}
	return req, true
}

func (h *Handler) AcceptInvitation(c *gin.Context) {
	req, ok := h.bindVersioned(c)
	if !ok {
		return
	}
	res, err := h.svc.AcceptInvitation(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamInvitationID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgInvitationAccepted, res)
}

func (h *Handler) DeclineInvitation(c *gin.Context) {
	req, ok := h.bindVersioned(c)
	if !ok {
		return
	}
	res, err := h.svc.DeclineInvitation(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamInvitationID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgInvitationDeclined, res)
}

func (h *Handler) ActivateInvitation(c *gin.Context) {
	req, ok := h.bindVersioned(c)
	if !ok {
		return
	}
	res, err := h.svc.ActivateInvitation(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamInvitationID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgInvitationActive, res)
}

func (h *Handler) CancelInvitation(c *gin.Context) {
	req, ok := h.bindVersioned(c)
	if !ok {
		return
	}
	res, err := h.svc.CancelInvitation(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamInvitationID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgInvitationCanceled, res)
}

func (h *Handler) GetGrantDetail(c *gin.Context) {
	res, err := h.svc.GetGrantDetail(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamGrantID))
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgGrantDetailFound, res)
}

func (h *Handler) ReduceGrant(c *gin.Context) {
	var req ReduceGrantRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ValidationError(c, string(VALIDATION_FAILED), err.Error(), nil)
		return
	}
	res, err := h.svc.ReduceGrant(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamGrantID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgGrantReduced, res)
}

func (h *Handler) RevokeGrant(c *gin.Context) {
	req, ok := h.bindVersioned(c)
	if !ok {
		return
	}
	res, err := h.svc.RevokeGrant(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamGrantID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgGrantRevoked, res)
}

func (h *Handler) LeaveGrant(c *gin.Context) {
	req, ok := h.bindVersioned(c)
	if !ok {
		return
	}
	res, err := h.svc.LeaveGrant(c.Request.Context(), c.GetString(ContextKeyUserID), c.Param(ParamGrantID), c.GetHeader(HeaderIdempotencyKey), req)
	if err != nil {
		respondError(c, err)
		return
	}
	response.Success(c, http.StatusOK, MsgGrantLeft, res)
}
