package handler

import (
	"net/http"
	"net/mail"

	"github.com/gin-gonic/gin"

	"healthmata/internal/auth/dto"
	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/middleware"
	"healthmata/internal/auth/model"
	"healthmata/internal/auth/service"
	"healthmata/pkg/response"
)

// AuthHandler handles HTTP requests for the authentication module.
type AuthHandler struct {
	service service.AuthService
}

// recoveryCooldownSeconds is the number of seconds before a client may re-request a recovery email (HM-SCR-02 Section 15.4).
const recoveryCooldownSeconds = 60

// NewAuthHandler constructs a new AuthHandler wired with an AuthService.
func NewAuthHandler(svc service.AuthService) *AuthHandler {
	return &AuthHandler{
		service: svc,
	}
}

// Health handles GET /auth/health requests.
func (h *AuthHandler) Health(c *gin.Context) {
	result := h.service.HealthCheck(c.Request.Context())
	response.Success(c, http.StatusOK, dto.MessageHealthOK, result)
}

// SignInEmail handles POST /auth/sign-in/email.
// Implements HM-SCR-02-BE-02 email lookup, password comparison, status check, and anti-enumeration.
// Session is issued via CreateUserSession (HM-SCR-02-BE-05).
func (h *AuthHandler) SignInEmail(c *gin.Context) {
	var req dto.EmailSignInRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	normalizedEmail := service.NormalizeEmail(req.Email)
	if _, err := mail.ParseAddress(normalizedEmail); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	user, err := h.service.AuthenticateByEmail(c.Request.Context(), normalizedEmail, req.Password)
	if err != nil {
		code := autherrors.CodeFor(err)
		response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgFor(code))
		return
	}

	userEmail := ""
	if user.Email != nil {
		userEmail = *user.Email
	}

	// ponytail: Idempotency-Key header is accepted but not persisted.
	// Ceiling: duplicate submissions possible on mobile retry.
	// Upgrade path: store key+response_hash in Redis/DB (scope: AUTH-08).
	_ = c.GetHeader("Idempotency-Key")

	session, err := h.service.CreateUserSession(c.Request.Context(), user, req.DeviceID, req.Platform, c.ClientIP(), c.Request.UserAgent())
	if err != nil {
		code := autherrors.CodeFor(err)
		response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgFor(code))
		return
	}

	data := dto.AuthSuccessData{
		Session: *session,
		User: dto.UserData{
			ID:                  user.ID,
			Email:               userEmail,
			AccountStatus:       string(user.Status),
			FirstSetupCompleted: user.FirstSetupCompleted,
		},
	}
	response.Success(c, http.StatusOK, dto.MessageSignInSuccess, data)
}

// SignInSocial handles POST /auth/sign-in/social.
// Implements HM-SCR-02-BE-03 server-side token verification, allowlist, subject lookup, and conflict checks.
// Session is issued via CreateUserSession (HM-SCR-02-BE-05).
func (h *AuthHandler) SignInSocial(c *gin.Context) {
	var req dto.SocialSignInRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	user, err := h.service.AuthenticateBySocial(c.Request.Context(), req)
	if err != nil {
		code := autherrors.CodeFor(err)
		response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgFor(code))
		return
	}

	userEmail := ""
	if user.Email != nil {
		userEmail = *user.Email
	}

	// ponytail: Idempotency-Key header is accepted but not persisted.
	// Ceiling: duplicate submissions possible on mobile retry.
	// Upgrade path: store key+response_hash in Redis/DB (scope: AUTH-08).
	_ = c.GetHeader("Idempotency-Key")

	session, err := h.service.CreateUserSession(c.Request.Context(), user, req.DeviceID, req.Platform, c.ClientIP(), c.Request.UserAgent())
	if err != nil {
		code := autherrors.CodeFor(err)
		response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgFor(code))
		return
	}

	data := dto.AuthSuccessData{
		Session: *session,
		User: dto.UserData{
			ID:                  user.ID,
			Email:               userEmail,
			AccountStatus:       string(user.Status),
			FirstSetupCompleted: user.FirstSetupCompleted,
		},
	}
	response.Success(c, http.StatusOK, dto.MessageSocialSignInSuccess, data)
}

// Recovery handles POST /auth/recovery.
// ponytail: Contract stub for HM-SCR-02-BE-01. Returns generic anti-user enumeration 200 response.
// Rate limiting (429) and real SMTP delivery will be implemented in a dedicated task (background worker + Redis/DB counter).
func (h *AuthHandler) Recovery(c *gin.Context) {
	var req dto.AccountRecoveryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	normalizedEmail := service.NormalizeEmail(req.Email)
	if _, err := mail.ParseAddress(normalizedEmail); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	// ponytail: Idempotency-Key header is accepted but not persisted.
	// Ceiling: duplicate submissions possible on mobile retry.
	// Upgrade path: store key+response_hash in Redis/DB (scope: AUTH-08).
	_ = c.GetHeader("Idempotency-Key")

	// Anti-User Enumeration: Generic success response regardless of account existence
	data := dto.RecoveryData{
		DeliveryChannel:          "email",
		ResendAvailableInSeconds: recoveryCooldownSeconds,
	}
	response.Success(c, http.StatusOK, dto.MessageRecoverySent, data)
}

// RestoreSession handles POST /auth/session/restore.
// Implements HM-SCR-02-BE-05 refresh token rotation, expiry validation, and reuse detection.
func (h *AuthHandler) RestoreSession(c *gin.Context) {
	var req dto.RestoreSessionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	data, err := h.service.RestoreSession(c.Request.Context(), req, c.ClientIP(), c.Request.UserAgent())
	if err != nil {
		code := autherrors.CodeFor(err)
		response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgFor(code))
		return
	}

	response.Success(c, http.StatusOK, dto.MessageSessionRestored, data)
}

// LinkProvider handles POST /auth/providers/link.
// Implements HM-SCR-02-BE-04: proof of existing account (RequireAuth) and proof of provider identity.
func (h *AuthHandler) LinkProvider(c *gin.Context) {
	// 1. Get authenticated user from Context (injected by RequireAuth — no extra DB query)
	val, exists := c.Get(middleware.ContextKeyUser)
	if !exists || val == nil {
		response.Error(c, http.StatusUnauthorized, string(autherrors.AUTH_UNAUTHORIZED), autherrors.MsgFor(autherrors.AUTH_UNAUTHORIZED))
		return
	}
	currentUser, ok := val.(*model.User)
	if !ok || currentUser == nil {
		response.Error(c, http.StatusUnauthorized, string(autherrors.AUTH_UNAUTHORIZED), autherrors.MsgFor(autherrors.AUTH_UNAUTHORIZED))
		return
	}

	// ponytail: Idempotency-Key header is accepted but not persisted.
	// Ceiling: duplicate submissions possible on mobile retry.
	// Upgrade path: store key+response_hash in Redis/DB (scope: AUTH-08).
	_ = c.GetHeader("Idempotency-Key")

	var req dto.LinkProviderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	data, err := h.service.LinkProvider(c.Request.Context(), currentUser, req)
	if err != nil {
		code := autherrors.CodeFor(err)
		response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgFor(code))
		return
	}

	response.Success(c, http.StatusOK, dto.MessageProviderLinked, data)
}

// Logout handles DELETE /auth/session.
// Implements HM-SCR-02-BE-05 and Flow 01 (s19): revokes session in DB and stops active refresh tokens.
func (h *AuthHandler) Logout(c *gin.Context) {
	val, exists := c.Get(middleware.ContextKeyUser)
	if !exists || val == nil {
		response.Error(c, http.StatusUnauthorized, string(autherrors.AUTH_UNAUTHORIZED), autherrors.MsgFor(autherrors.AUTH_UNAUTHORIZED))
		return
	}
	currentUser, ok := val.(*model.User)
	if !ok || currentUser == nil {
		response.Error(c, http.StatusUnauthorized, string(autherrors.AUTH_UNAUTHORIZED), autherrors.MsgFor(autherrors.AUTH_UNAUTHORIZED))
		return
	}

	var req dto.LogoutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	data, err := h.service.Logout(c.Request.Context(), currentUser, req)
	if err != nil {
		code := autherrors.CodeFor(err)
		response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgFor(code))
		return
	}

	response.Success(c, http.StatusOK, dto.MessageLogoutSuccess, data)
}
