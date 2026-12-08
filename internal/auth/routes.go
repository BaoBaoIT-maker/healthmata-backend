package auth

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"healthmata/internal/auth/handler"
	"healthmata/internal/auth/middleware"
	"healthmata/internal/auth/repository"
	"healthmata/internal/auth/service"
	"healthmata/internal/auth/strategy"
	"healthmata/internal/config"
	pkgmiddleware "healthmata/pkg/middleware"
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

	BucketSignInEmail  = "auth-sign-in-email"
	BucketRecovery     = "auth-recovery"
	BucketSignInSocial = "auth-sign-in-social"
	BucketRestore      = "auth-restore"
	BucketSensitive    = "auth-sensitive"
)

// AuthRateLimiters holds per-route rate limiters for auth endpoints.
type AuthRateLimiters struct {
	SignInEmail  gin.HandlerFunc
	Recovery     gin.HandlerFunc
	SignInSocial gin.HandlerFunc
	Restore      gin.HandlerFunc
	Sensitive    gin.HandlerFunc
}

func defaultAuthRateLimiters(sec config.SecurityPolicy) AuthRateLimiters {
	return AuthRateLimiters{
		SignInEmail:  middleware.NewAuthRateLimiter(BucketSignInEmail, sec.AuthSignInEmail.MaxRequests, sec.AuthSignInEmail.Window, sec.RateLimitMaxEntries, false),
		Recovery:     middleware.NewAuthRateLimiter(BucketRecovery, sec.AuthRecovery.MaxRequests, sec.AuthRecovery.Window, sec.RateLimitMaxEntries, false),
		SignInSocial: middleware.NewAuthRateLimiter(BucketSignInSocial, sec.AuthSocial.MaxRequests, sec.AuthSocial.Window, sec.RateLimitMaxEntries, false),
		Restore:      middleware.NewAuthRateLimiter(BucketRestore, sec.AuthRestore.MaxRequests, sec.AuthRestore.Window, sec.RateLimitMaxEntries, false),
		Sensitive:    middleware.NewAuthRateLimiter(BucketSensitive, sec.AuthSensitive.MaxRequests, sec.AuthSensitive.Window, sec.RateLimitMaxEntries, true),
	}
}

// RegisterRoutes mounts all authentication contract routes onto the provided Gin router with rate limiting.
func RegisterRoutes(router gin.IRouter, authHandler *handler.AuthHandler, authMW gin.HandlerFunc) {
	RegisterRoutesWithLimiters(router, authHandler, defaultAuthRateLimiters(config.DefaultSecurityPolicy()), authMW)
}

// RegisterRoutesWithLimiters mounts auth routes with explicit rate limiters and auth middleware.
func RegisterRoutesWithLimiters(
	router gin.IRouter,
	authHandler *handler.AuthHandler,
	limiters AuthRateLimiters,
	authMW gin.HandlerFunc,
) {
	// Mount root health check reusing authHandler.Health (enables GET/HEAD / and /api/v1 health probes without rate limiting)
	router.GET(RootHealthRoutePath, authHandler.Health)
	router.HEAD(RootHealthRoutePath, authHandler.Health)

	authGroup := router.Group(RouteGroupPrefix)
	{
		authGroup.GET(HealthRoutePath, authHandler.Health)
		authGroup.HEAD(HealthRoutePath, authHandler.Health)

		authGroup.POST(SignInEmailRoutePath, pkgmiddleware.NonNilHandlers(limiters.SignInEmail, authHandler.SignInEmail)...)
		authGroup.POST(RecoveryRoutePath, pkgmiddleware.NonNilHandlers(limiters.Recovery, authHandler.Recovery)...)
		authGroup.POST(SignInSocialRoutePath, pkgmiddleware.NonNilHandlers(limiters.SignInSocial, authHandler.SignInSocial)...)
		authGroup.POST(RestoreSessionRoutePath, pkgmiddleware.NonNilHandlers(limiters.Restore, authHandler.RestoreSession)...)

		// Protected endpoints run authMW first so rate limiting keys off verified userID rather than shared NAT IP.
		authGroup.POST(LinkProviderRoutePath, pkgmiddleware.NonNilHandlers(authMW, limiters.Sensitive, authHandler.LinkProvider)...)
		authGroup.DELETE(SessionRoutePath, pkgmiddleware.NonNilHandlers(authMW, limiters.Sensitive, authHandler.Logout)...)
	}
}

// InitModule wires the auth repository, strategies, service, and handler layers using the provided DB connection pool and config.
func InitModule(router gin.IRouter, db *sql.DB, cfg config.Config) *handler.AuthHandler {
	repo := repository.NewAuthRepository(db)
	strategies := strategy.NewDefaultRegistry(cfg.GoogleClientID, cfg.FacebookAppID, cfg.FacebookAppSecret, nil)
	svc := service.NewAuthService(repo, strategies, cfg.JWTSecret, cfg.JWTAccessExpiry, cfg.JWTRefreshExpiry)
	authMW := middleware.RequireAuth(cfg.JWTSecret, repo)
	h := handler.NewAuthHandler(svc)
	RegisterRoutesWithLimiters(router, h, defaultAuthRateLimiters(config.DefaultSecurityPolicy()), authMW)
	return h
}

// InitModuleWithService allows mounting routes with a custom AuthService (supports Dependency Inversion in tests).
func InitModuleWithService(router gin.IRouter, svc service.AuthService, authMW gin.HandlerFunc) {
	RegisterRoutesWithLimiters(router, handler.NewAuthHandler(svc), AuthRateLimiters{}, authMW)
}
