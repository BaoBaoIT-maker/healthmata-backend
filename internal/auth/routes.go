package auth

import (
	"database/sql"
	"time"

	"github.com/gin-gonic/gin"

	"healthmata/internal/auth/handler"
	"healthmata/internal/auth/middleware"
	"healthmata/internal/auth/repository"
	"healthmata/internal/auth/service"
	"healthmata/internal/auth/strategy"
	"healthmata/internal/config"
)

const (
	RouteGroupPrefix        = "/auth"
	HealthRoutePath         = "/health"
	RootHealthRoutePath     = "/"
	SignInEmailRoutePath    = "/sign-in/email"
	SignInSocialRoutePath   = "/sign-in/social"
	RecoveryRoutePath       = "/recovery"
	RestoreSessionRoutePath = "/session/restore"
	LinkProviderRoutePath   = "/providers/link"
	SessionRoutePath        = "/session"

	DefaultRateLimitRequests = 5
	DefaultRateLimitWindow   = 1 * time.Minute
)

// RegisterRoutes mounts all authentication contract routes onto the provided Gin router with rate limiting.
func RegisterRoutes(router gin.IRouter, authHandler *handler.AuthHandler, authMW gin.HandlerFunc) {
	rateLimiter := middleware.RateLimitMiddleware(DefaultRateLimitRequests, DefaultRateLimitWindow)
	RegisterRoutesWithMiddleware(router, authHandler, rateLimiter, authMW)
}

// RegisterRoutesWithMiddleware mounts auth routes with custom middleware (supports Dependency Inversion in tests).
func RegisterRoutesWithMiddleware(
	router gin.IRouter,
	authHandler *handler.AuthHandler,
	rateLimiter gin.HandlerFunc,
	authMW gin.HandlerFunc,
) {
	// Mount root health check reusing authHandler.Health (enables GET / and GET /api/v1 health probes)
	router.GET(RootHealthRoutePath, authHandler.Health)
	router.HEAD(RootHealthRoutePath, authHandler.Health)

	authGroup := router.Group(RouteGroupPrefix)
	{
		authGroup.GET(HealthRoutePath, authHandler.Health)
		authGroup.HEAD(HealthRoutePath, authHandler.Health)
		if rateLimiter != nil {
			authGroup.POST(SignInEmailRoutePath, rateLimiter, authHandler.SignInEmail)
			authGroup.POST(RecoveryRoutePath, rateLimiter, authHandler.Recovery)
		} else {
			authGroup.POST(SignInEmailRoutePath, authHandler.SignInEmail)
			authGroup.POST(RecoveryRoutePath, authHandler.Recovery)
		}
		authGroup.POST(SignInSocialRoutePath, authHandler.SignInSocial)
		authGroup.POST(RestoreSessionRoutePath, authHandler.RestoreSession)
		if authMW != nil {
			authGroup.POST(LinkProviderRoutePath, authMW, authHandler.LinkProvider)
			authGroup.DELETE(SessionRoutePath, authMW, authHandler.Logout)
		} else {
			authGroup.POST(LinkProviderRoutePath, authHandler.LinkProvider)
			authGroup.DELETE(SessionRoutePath, authHandler.Logout)
		}
	}
}

// InitModule wires the auth repository, strategies, service, and handler layers using the provided DB connection pool and config.
func InitModule(router gin.IRouter, db *sql.DB, cfg config.Config) *handler.AuthHandler {
	repo := repository.NewAuthRepository(db)
	strategies := strategy.NewDefaultRegistry(cfg.GoogleClientID, cfg.FacebookAppID, cfg.FacebookAppSecret, nil)
	svc := service.NewAuthService(repo, strategies, cfg.JWTSecret, cfg.JWTAccessExpiry, cfg.JWTRefreshExpiry)
	rateLimiter := middleware.RateLimitMiddleware(DefaultRateLimitRequests, DefaultRateLimitWindow)
	authMW := middleware.RequireAuth(cfg.JWTSecret, repo)
	h := handler.NewAuthHandler(svc)
	RegisterRoutesWithMiddleware(router, h, rateLimiter, authMW)
	return h
}

// InitModuleWithService allows mounting routes with a custom AuthService (supports Dependency Inversion in tests).
func InitModuleWithService(router gin.IRouter, svc service.AuthService, authMW gin.HandlerFunc) {
	RegisterRoutesWithMiddleware(router, handler.NewAuthHandler(svc), nil, authMW)
}
