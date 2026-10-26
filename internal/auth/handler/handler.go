package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"healthmata/internal/auth/dto"
	"healthmata/internal/auth/service"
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
	dto.SendSuccess(c, http.StatusOK, dto.MessageHealthOK, result)
}
