package auth

import (
	"github.com/gin-gonic/gin"

	"healthmata/internal/auth/handler"
	"healthmata/internal/auth/repository"
	"healthmata/internal/auth/service"
)

const (
	RouteGroupPrefix        = "/auth"
	HealthRoutePath         = "/health"
	SignInEmailRoutePath    = "/sign-in/email"
	SignInSocialRoutePath   = "/sign-in/social"
	RecoveryRoutePath       = "/recovery"
	RestoreSessionRoutePath = "/session/restore"
	LinkProviderRoutePath   = "/providers/link"
)

// RegisterRoutes mounts all authentication contract routes onto the provided Gin router.
func RegisterRoutes(router gin.IRouter, authHandler *handler.AuthHandler) {
	authGroup := router.Group(RouteGroupPrefix)
	{
		authGroup.GET(HealthRoutePath, authHandler.Health)
		authGroup.POST(SignInEmailRoutePath, authHandler.SignInEmail)
		authGroup.POST(SignInSocialRoutePath, authHandler.SignInSocial)
		authGroup.POST(RecoveryRoutePath, authHandler.Recovery)
		authGroup.POST(RestoreSessionRoutePath, authHandler.RestoreSession)
		authGroup.POST(LinkProviderRoutePath, authHandler.LinkProvider)
	}
}

// InitModule wires the auth repository, service, and handler layers and mounts routes.
func InitModule(router gin.IRouter) {
	repo := repository.NewAuthRepository()
	svc := service.NewAuthService(repo)
	RegisterRoutes(router, handler.NewAuthHandler(svc))
}
