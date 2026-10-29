package auth

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"healthmata/internal/auth/handler"
	"healthmata/internal/auth/repository"
	"healthmata/internal/auth/service"
	"healthmata/internal/auth/strategy"
	"healthmata/internal/config"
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

// InitModule wires the auth repository, strategies, service, and handler layers using the provided DB connection pool and config.
func InitModule(router gin.IRouter, db *sql.DB, cfg config.Config) {
	repo := repository.NewAuthRepository(db)
	strategies := strategy.NewDefaultRegistry(cfg.GoogleClientID, cfg.FacebookAppID, cfg.FacebookAppSecret, nil)
	svc := service.NewAuthService(repo, strategies)
	RegisterRoutes(router, handler.NewAuthHandler(svc))
}

// InitModuleWithService allows mounting routes with a custom AuthService (supports Dependency Inversion in tests).
func InitModuleWithService(router gin.IRouter, svc service.AuthService) {
	RegisterRoutes(router, handler.NewAuthHandler(svc))
}
