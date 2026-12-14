package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"healthmata/internal/auth/dto"
	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/middleware"
	"healthmata/internal/auth/model"
	"healthmata/internal/auth/service"
	"healthmata/internal/auth/validator"
	"healthmata/pkg/response"
)

// AuthHandler handles HTTP requests for the authentication module.
type AuthHandler struct {
	service service.AuthService
}

const HeaderIdempotencyKey = "Idempotency-Key"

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

// Register handles POST /auth/registrations (s23 email sign-up).
func (h *AuthHandler) Register(c *gin.Context) {
	var req dto.RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	normalizedEmail := service.NormalizeEmail(req.Email)
	if err := validator.ValidateEmail(normalizedEmail); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	// ponytail: Idempotency-Key header accepted; concurrent duplicates blocked via DB unique constraint.
	_ = c.GetHeader(HeaderIdempotencyKey)

	data, err := h.service.RegisterByEmail(c.Request.Context(), req)
	if err != nil {
		code := autherrors.CodeFor(err)
		response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgFor(code))
		return
	}

	response.Success(c, http.StatusCreated, dto.MessageRegistrationSuccess, data)
}

// RequestEmailVerification handles POST /auth/email-verifications (s24 OTP send/resend).
func (h *AuthHandler) RequestEmailVerification(c *gin.Context) {
	var req dto.EmailVerificationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	normalizedEmail := service.NormalizeEmail(req.Email)
	if err := validator.ValidateEmail(normalizedEmail); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	data, err := h.service.RequestEmailVerification(c.Request.Context(), normalizedEmail)
	if err != nil {
		code := autherrors.CodeFor(err)
		response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgFor(code))
		return
	}

	response.Success(c, http.StatusOK, dto.MessageEmailVerifySent, data)
}

// ConfirmEmailVerification handles POST /auth/email-verifications/confirm (s24 OTP verify).
func (h *AuthHandler) ConfirmEmailVerification(c *gin.Context) {
	var req dto.ConfirmEmailVerificationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	normalizedEmail := service.NormalizeEmail(req.Email)
	if err := validator.ValidateEmail(normalizedEmail); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	data, err := h.service.ConfirmEmailVerification(c.Request.Context(), req)
	if err != nil {
		code := autherrors.CodeFor(err)
		response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgFor(code))
		return
	}

	response.Success(c, http.StatusOK, dto.MessageEmailVerified, data)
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
	if err := validator.ValidateEmail(normalizedEmail); err != nil {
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
	_ = c.GetHeader(HeaderIdempotencyKey)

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
	_ = c.GetHeader(HeaderIdempotencyKey)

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

// Recovery handles POST /auth/recovery (s25 password recovery OTP dispatch).
func (h *AuthHandler) Recovery(c *gin.Context) {
	var req dto.AccountRecoveryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	normalizedEmail := service.NormalizeEmail(req.Email)
	if err := validator.ValidateEmail(normalizedEmail); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	// ponytail: Idempotency-Key header accepted; OTP resend cooldown prevents duplicate email flooding.
	_ = c.GetHeader(HeaderIdempotencyKey)

	data, err := h.service.RequestPasswordRecovery(c.Request.Context(), normalizedEmail)
	if err != nil {
		code := autherrors.CodeFor(err)
		response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgFor(code))
		return
	}

	response.Success(c, http.StatusOK, dto.MessageRecoverySent, data)
}

// ConfirmRecovery handles POST /auth/recoveries/confirm (s25 OTP verify + password reset + session revocation).
func (h *AuthHandler) ConfirmRecovery(c *gin.Context) {
	var req dto.ConfirmRecoveryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	normalizedEmail := service.NormalizeEmail(req.Email)
	if err := validator.ValidateEmail(normalizedEmail); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	data, err := h.service.ConfirmPasswordRecovery(c.Request.Context(), req)
	if err != nil {
		code := autherrors.CodeFor(err)
		response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgFor(code))
		return
	}

	response.Success(c, http.StatusOK, dto.MessagePasswordResetSuccess, data)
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

// authenticatedUser extracts the verified *model.User injected by RequireAuth middleware.
func authenticatedUser(c *gin.Context) (*model.User, bool) {
	val, exists := c.Get(middleware.ContextKeyUser)
	if !exists || val == nil {
		response.Error(c, http.StatusUnauthorized, string(autherrors.AUTH_UNAUTHORIZED), autherrors.MsgFor(autherrors.AUTH_UNAUTHORIZED))
		return nil, false
	}
	currentUser, ok := val.(*model.User)
	if !ok || currentUser == nil {
		response.Error(c, http.StatusUnauthorized, string(autherrors.AUTH_UNAUTHORIZED), autherrors.MsgFor(autherrors.AUTH_UNAUTHORIZED))
		return nil, false
	}
	return currentUser, true
}

// GetSession handles GET /auth/session (sta01 light session/gate check without rotating refresh tokens).
func (h *AuthHandler) GetSession(c *gin.Context) {
	currentUser, ok := authenticatedUser(c)
	if !ok {
		return
	}

	userEmail := ""
	if currentUser.Email != nil {
		userEmail = *currentUser.Email
	}

	emailVerified := currentUser.EmailVerifiedAt != nil
	nextStep := dto.NextStepReady
	if !emailVerified {
		nextStep = dto.NextStepVerifyEmail
	} else if !currentUser.FirstSetupCompleted {
		nextStep = dto.NextStepCompleteProfile
	}

	data := dto.CurrentSessionData{
		Authenticated: true,
		EmailVerified: emailVerified,
		NextStep:      nextStep,
		User: dto.UserData{
			ID:                  currentUser.ID,
			Email:               userEmail,
			AccountStatus:       string(currentUser.Status),
			FirstSetupCompleted: currentUser.FirstSetupCompleted,
		},
	}
	response.Success(c, http.StatusOK, dto.MessageSessionValid, data)
}

// LinkProvider handles POST /auth/providers/link.
// Implements HM-SCR-02-BE-04: proof of existing account (RequireAuth) and proof of provider identity.
func (h *AuthHandler) LinkProvider(c *gin.Context) {
	currentUser, ok := authenticatedUser(c)
	if !ok {
		return
	}

	// ponytail: Idempotency-Key header is accepted but not persisted.
	// Ceiling: duplicate submissions possible on mobile retry.
	// Upgrade path: store key+response_hash in Redis/DB (scope: AUTH-08).
	_ = c.GetHeader(HeaderIdempotencyKey)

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
	currentUser, ok := authenticatedUser(c)
	if !ok {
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
