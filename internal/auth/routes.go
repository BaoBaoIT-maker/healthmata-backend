package auth

import (
	"github.com/gin-gonic/gin"

	"healthmata/internal/auth/handler"
	"healthmata/internal/auth/repository"
	"healthmata/internal/auth/service"
)

const (
	RouteGroupPrefix = "/auth"
	HealthRoutePath  = "/health"
)

// RegisterRoutes mounts the /auth route group onto the provided Gin router.
func RegisterRoutes(router gin.IRouter, authHandler *handler.AuthHandler) {
	authGroup := router.Group(RouteGroupPrefix)
	{
		authGroup.GET(HealthRoutePath, authHandler.Health)
	}
}

// InitModule wires the auth repository, service, and handler layers and mounts routes.
func InitModule(router gin.IRouter) {
	repo := repository.NewAuthRepository()
	svc := service.NewAuthService(repo)
	RegisterRoutes(router, handler.NewAuthHandler(svc))
}
