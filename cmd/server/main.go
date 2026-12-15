package main

import (
	"database/sql"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib"

	"healthmata/internal/auth"
	authmw "healthmata/internal/auth/middleware"
	authrepo "healthmata/internal/auth/repository"
	"healthmata/internal/config"
	"healthmata/internal/health"
	"healthmata/internal/medication"
	"healthmata/internal/profile"
	"healthmata/internal/reminder"
	"healthmata/pkg/authz"
	"healthmata/pkg/gemini"
	"healthmata/pkg/middleware"
)

const RootRoute = "/"

func main() {
	cfg := config.Load()
	sec := config.DefaultSecurityPolicy()

	var db *sql.DB
	var authMW gin.HandlerFunc
	if cfg.DatabaseURL != "" {
		var err error
		db, err = sql.Open("pgx", cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("failed to open database: %v", err)
		}
		defer db.Close()
		log.Println("Database connection pool initialized")

		authRepository := authrepo.NewAuthRepository(db)
		authMW = authmw.RequireAuth(cfg.JWTSecret, authRepository)
	}

	router := gin.Default()
	isRelease := gin.Mode() == gin.ReleaseMode

	// Prevent X-Forwarded-For / CF-Connecting-IP spoofing against IP rate limits.
	// ponytail: trusts Cloudflare edge header only in release mode (Render runs behind Cloudflare).
	// Upgrade path: switch to router.SetTrustedProxies(cidrList) if moving off Cloudflare.
	if isRelease {
		router.TrustedPlatform = gin.PlatformCloudflare
	} else if err := router.SetTrustedProxies(nil); err != nil {
		log.Fatalf("failed to configure trusted proxies: %v", err)
	}

	router.Use(middleware.CorrelationID())
	router.Use(middleware.SecurityHeaders(isRelease))
	router.Use(middleware.CORSWithOrigins(sec.CORSAllowedOrigins))
	router.Use(middleware.MaxBodySize(sec.MaxRequestBodyBytes))

	// Mount all API routes under the single configured prefix (e.g. /api/v1)
	if cfg.APIPrefix != "" {
		apiGroup := router.Group(cfg.APIPrefix)
		authHandler := auth.InitModule(apiGroup, db, cfg)
		profile.InitModule(apiGroup, db, authMW)
		medication.InitModule(apiGroup, db, authMW)
		profileAuthz := authz.NewSQLProfileAuthorizer(db)
		geminiClient := gemini.NewClient(cfg.Gemini.APIKey, cfg.Gemini.Model, cfg.Gemini.BaseURL, cfg.Gemini.Timeout)
		health.InitModule(apiGroup, db, authMW, profileAuthz, geminiClient, cfg.Gemini.Provider)
		reminder.InitModule(apiGroup, db, authMW, profileAuthz)

		// Root domain health check reusing authHandler.Health (Option B)
		router.GET(RootRoute, authHandler.Health)
		router.HEAD(RootRoute, authHandler.Health)
	}

	addr := ":" + cfg.Port
	srv := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: sec.ReadHeaderTimeout,
		ReadTimeout:       sec.ReadTimeout,
		WriteTimeout:      sec.WriteTimeout,
		IdleTimeout:       sec.IdleTimeout,
	}

	log.Printf("Starting HealthMata API server on %s (prefix: %s, mode: %s)", addr, cfg.APIPrefix, gin.Mode())
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server failed to start: %v", err)
	}
}
