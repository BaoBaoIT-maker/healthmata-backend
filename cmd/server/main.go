package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"syscall"

	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib"

	"healthmata/internal/auth"
	authmw "healthmata/internal/auth/middleware"
	authrepo "healthmata/internal/auth/repository"
	"healthmata/internal/billing"
	"healthmata/internal/caretask"
	"healthmata/internal/config"
	"healthmata/internal/consultation"
	"healthmata/internal/family"
	"healthmata/internal/health"
	"healthmata/internal/medication"
	"healthmata/internal/payout"
	"healthmata/internal/privacy"
	"healthmata/internal/profile"
	"healthmata/internal/reminder"
	"healthmata/internal/report"
	"healthmata/internal/support"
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
	var statusCache *authmw.UserStatusCache
	if cfg.DatabaseURL != "" {
		var err error
		db, err = sql.Open("pgx", cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("failed to open database: %v", err)
		}
		db.SetMaxOpenConns(config.DefaultDBMaxOpenConns)
		db.SetMaxIdleConns(config.DefaultDBMaxIdleConns)
		db.SetConnMaxLifetime(config.DefaultDBConnMaxLifetime)
		db.SetConnMaxIdleTime(config.DefaultDBConnMaxIdleTime)
		defer db.Close()
		log.Println("Database connection pool initialized")

		authRepository := authrepo.NewAuthRepository(db)
		statusCache = authmw.NewUserStatusCache(config.AuthStatusCacheTTL, config.AuthStatusCacheMaxEntries)
		authMW = authmw.RequireAuthWithCache(cfg.JWTSecret, authRepository, statusCache)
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
	var reportWorker *report.BoundedWorker
	var privacyWorker *privacy.BoundedWorker
	if cfg.APIPrefix != "" {
		apiGroup := router.Group(cfg.APIPrefix)
		authHandler := auth.InitModule(apiGroup, db, cfg, authMW)
		profile.InitModule(apiGroup, db, authMW)
		profileAuthz := authz.NewSQLProfileAuthorizer(db)
		family.InitModule(apiGroup, db, authMW, profileAuthz, caretask.OnGrantEndedTx)
		caretask.InitModule(apiGroup, db, authMW, profileAuthz)
		var invalidateStatus privacy.StatusInvalidator
		if statusCache != nil {
			invalidateStatus = statusCache.Invalidate
		}
		billingSvc := billing.InitModule(apiGroup, db, cfg, authMW, profileAuthz)
		consultation.InitModule(apiGroup, db, cfg, authMW, profileAuthz)
		payoutSvc := payout.InitModule(apiGroup, db, authMW)
		support.InitModule(apiGroup, db, authMW, payoutSvc)
		privacyWorker = privacy.InitModule(apiGroup, db, authMW, profileAuthz, invalidateStatus, caretask.OnAccountLockedTx, billing.OnAccountLockedTx, consultation.OnAccountLockedTx, support.OnAccountLockedTx)
		medication.InitModule(apiGroup, db, authMW, profileAuthz)
		geminiClient := gemini.NewClient(cfg.Gemini.APIKey, cfg.Gemini.Model, cfg.Gemini.BaseURL, cfg.Gemini.Timeout)
		reportGeminiClient := gemini.NewClient(cfg.Gemini.APIKey, cfg.Gemini.Model, cfg.Gemini.BaseURL, config.GeminiReportTimeout)
		healthSvc, healthRepo := health.InitModule(apiGroup, db, authMW, profileAuthz, geminiClient, cfg.Gemini.Provider)
		reminder.InitModule(apiGroup, db, authMW, profileAuthz)
		reportWorker = report.InitModule(apiGroup, db, authMW, profileAuthz, healthSvc, healthRepo, reportGeminiClient, cfg.Gemini.Provider, billingSvc)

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

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("Starting HealthMata API server on %s (prefix: %s, mode: %s)", addr, cfg.APIPrefix, gin.Mode())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server failed to start: %v", err)
		}
	}()

	<-sigCtx.Done()
	log.Println("Shutdown signal received; draining HTTP connections and report workers...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), config.ServerShutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP server shutdown error: %v", err)
	}
	if err := reportWorker.Shutdown(shutdownCtx); err != nil {
		log.Printf("report worker shutdown error: %v", err)
	}
	if err := privacyWorker.Shutdown(shutdownCtx); err != nil {
		log.Printf("privacy worker shutdown error: %v", err)
	}
}
