package handler

import (
	"errors"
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
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), err.Error())
		return
	}

	normalizedEmail := service.NormalizeEmail(req.Email)
	if _, err := mail.ParseAddress(normalizedEmail); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), "invalid email address format")
		return
	}

	user, err := h.service.AuthenticateByEmail(c.Request.Context(), normalizedEmail, req.Password)
	if err != nil {
		if errors.Is(err, autherrors.ErrAccountDisabled) {
			code := autherrors.ACCOUNT_DISABLED
			response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgAccountDisabled)
			return
		}
		if errors.Is(err, autherrors.ErrInvalidCredentials) {
			code := autherrors.INVALID_CREDENTIALS
			response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgInvalidCredentials)
			return
		}
		code := autherrors.AUTH_INTERNAL_ERROR
		response.Error(c, code.HTTPStatus(), string(code), autherrors.MsgInternalError)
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
// ponytail: Contract stub for HM-SCR-02-BE-01. Mock hooks simulate 200, 409 conflict, and 422 missing email.
// Upgrade path: HM-SCR-02-BE-03 and BE-04 will verify provider tokens server-side and handle account linking.
func (h *AuthHandler) SignInSocial(c *gin.Context) {
	var req dto.SocialSignInRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), err.Error())
		return
	}

	if req.Provider != "google" && req.Provider != "facebook" {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), "provider must be google or facebook")
		return
	}

	// Contract Test Hooks
	if req.IdentityToken == "missing_email" {
		code := autherrors.EMAIL_MISSING
		response.Error(c, code.HTTPStatus(), string(code), "Provider account did not return a verified email address.")
		return
	}
	if req.IdentityToken == "conflict" {
		code := autherrors.ACCOUNT_LINK_REQUIRED
		response.Error(c, code.HTTPStatus(), string(code), "This email is already used for a HealMata account. Log in to that account to continue linking.")
		return
	}
	if req.IdentityToken == "invalid" {
		code := autherrors.INVALID_PROVIDER_TOKEN
		response.Error(c, code.HTTPStatus(), string(code), "Invalid provider token.")
		return
	}

	data := dto.AuthSuccessData{
		Session: dto.SessionData{
			AccessToken:  "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.mock_social_access_token",
			RefreshToken: "mock_social_refresh_token_8821b15e03643b520",
			TokenType:    "Bearer",
			ExpiresIn:    900,
		},
		User: dto.UserData{
			ID:                  "c1aebc99-9c0b-4ef8-bb6d-6bb9bd380b22",
			Email:               "user." + req.Provider + "@example.com",
			AccountStatus:       "active",
			FirstSetupCompleted: true,
		},
	}
	response.Success(c, http.StatusOK, dto.MessageSocialSignInSuccess, data)
}

// Recovery handles POST /auth/recovery.
// ponytail: Contract stub for HM-SCR-02-BE-01. Returns generic anti-user enumeration 200 response and 429 hook.
// Upgrade path: Background SMTP worker will send real recovery link/code.
func (h *AuthHandler) Recovery(c *gin.Context) {
	var req dto.AccountRecoveryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), err.Error())
		return
	}

	normalizedEmail := service.NormalizeEmail(req.Email)
	if _, err := mail.ParseAddress(normalizedEmail); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), "invalid email address format")
		return
	}

	if req.Email == "ratelimit@example.com" {
		code := autherrors.RATE_LIMITED
		response.Error(c, code.HTTPStatus(), string(code), "Too many recovery attempts. Please wait before trying again.")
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
// ponytail: Contract stub for HM-SCR-02-BE-01. Mock hooks simulate 200 rotation, 401 expired, and 401 revoked.
// Upgrade path: HM-SCR-02-BE-05 will verify SHA-256 token_hash in PostgreSQL refresh_tokens table.
func (h *AuthHandler) RestoreSession(c *gin.Context) {
	var req dto.RestoreSessionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), err.Error())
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

	data := dto.AuthSuccessData{
		Session: dto.SessionData{
			AccessToken:  "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.new_rotated_access_token",
			RefreshToken: "new_rotated_refresh_token_953d37e15865b742",
			TokenType:    "Bearer",
			ExpiresIn:    900,
		},
		User: dto.UserData{
			ID:                  "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
			Email:               "user@example.com",
			AccountStatus:       "active",
			FirstSetupCompleted: true,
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
		response.Error(c, http.StatusBadRequest, string(autherrors.AUTH_VALIDATION_ERROR), err.Error())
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
