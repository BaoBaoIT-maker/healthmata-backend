package handler

import (
	"net/http"
	"net/mail"
	"time"

	"github.com/gin-gonic/gin"

	"healthmata/internal/auth/dto"
	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/service"
	"healthmata/pkg/response"
)

// AuthHandler handles HTTP requests for the authentication module.
type AuthHandler struct {
	service service.AuthService
}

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
// ponytail: JWT generation & persistent user_sessions table insert will be implemented in HM-SCR-02-BE-05.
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

	data := dto.AuthSuccessData{
		Session: dto.SessionData{
			AccessToken:  "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.mock_access_token",
			RefreshToken: "mock_refresh_token_7c82a17a65d14308821b15e03643b520",
			TokenType:    "Bearer",
			ExpiresIn:    900,
		},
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
// ponytail: JWT generation & persistent user_sessions table insert will be implemented in HM-SCR-02-BE-05.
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

	data := dto.AuthSuccessData{
		Session: dto.SessionData{
			AccessToken:  "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.mock_social_access_token",
			RefreshToken: "mock_social_refresh_token_8821b15e03643b520",
			TokenType:    "Bearer",
			ExpiresIn:    900,
		},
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

	// Anti-User Enumeration: Generic success response regardless of account existence
	data := dto.RecoveryData{
		DeliveryChannel:          "email",
		ResendAvailableInSeconds: 60,
	}
	response.Success(c, http.StatusOK, dto.MessageRecoverySent, data)
}

// RestoreSession handles POST /auth/session/restore.
// ponytail: Contract stub for HM-SCR-02-BE-05. Simulates token rotation, expired, and revoked scenarios.
// Upgrade path: HM-SCR-02-BE-05 will verify SHA-256 token_hash in PostgreSQL refresh_tokens table.
func (h *AuthHandler) RestoreSession(c *gin.Context) {
	var req dto.RestoreSessionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	if req.RefreshToken == "expired" {
		code := autherrors.SESSION_EXPIRED
		response.Error(c, code.HTTPStatus(), string(code), "Session has expired. Please sign in again.")
		return
	}
	if req.RefreshToken == "revoked" {
		code := autherrors.SESSION_REVOKED
		response.Error(c, code.HTTPStatus(), string(code), "Session has been revoked. Please sign in again.")
		return
	}

	// ponytail: stub response — real implementation will decode the refresh token, look up the session,
	// rotate token pair, and return actual user data from DB. Placeholder values signal stub state clearly.
	data := dto.AuthSuccessData{
		Session: dto.SessionData{
			AccessToken:  "stub.access_token",
			RefreshToken: "stub.refresh_token",
			TokenType:    "Bearer",
			ExpiresIn:    900,
		},
		User: dto.UserData{
			ID:                  "00000000-0000-0000-0000-000000000000",
			Email:               "",
			AccountStatus:       "stub",
			FirstSetupCompleted: false,
		},
	}
	response.Success(c, http.StatusOK, dto.MessageSessionRestored, data)
}

// LinkProvider handles POST /auth/providers/link.
// ponytail: Contract stub for HM-SCR-02-BE-01. Mock hooks simulate 200, 409 already linked, and 409 email conflict.
// Upgrade path: HM-SCR-02-BE-04 will verify authenticated session and attach provider to social_accounts table.
func (h *AuthHandler) LinkProvider(c *gin.Context) {
	var req dto.LinkProviderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), autherrors.MsgValidationError)
		return
	}

	if req.IdentityToken == "already_linked" {
		code := autherrors.PROVIDER_ALREADY_LINKED
		response.Error(c, code.HTTPStatus(), string(code), "This social account is already linked to another HealMata user.")
		return
	}
	if req.IdentityToken == "email_conflict" {
		code := autherrors.EMAIL_CONFLICT
		response.Error(c, code.HTTPStatus(), string(code), "The social provider email does not match the authenticated account email.")
		return
	}

	data := dto.LinkProviderData{
		Provider: req.Provider,
		LinkedAt: time.Now().UTC().Format(time.RFC3339),
	}
	response.Success(c, http.StatusOK, dto.MessageProviderLinked, data)
}
