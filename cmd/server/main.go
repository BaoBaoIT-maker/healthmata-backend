package main

import (
	"database/sql"
	"log"

	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib"

	"healthmata/internal/auth"
	authrepo "healthmata/internal/auth/repository"
	authmw "healthmata/internal/auth/middleware"
	"healthmata/internal/config"
	"healthmata/internal/medication"
	"healthmata/pkg/middleware"
)

func main() {
	cfg := config.Load()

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
	router.Use(middleware.CORS())
	router.Use(middleware.CorrelationID())

	// Mount versioned API routes under cfg.APIPrefix (e.g. /api/v1)
	if cfg.APIPrefix != "" {
		apiGroup := router.Group(cfg.APIPrefix)
		auth.InitModule(apiGroup, db, cfg)
		medication.InitModule(apiGroup, db, authMW)
	}
	// Mount root /auth group for backward compatibility and direct testing
	auth.InitModule(router, db, cfg)

	// Mount /v1 for direct Handoff contract compliance (/v1/profiles/...)
	v1Group := router.Group("/v1")
	medication.InitModule(v1Group, db, authMW)

	addr := ":" + cfg.Port
	log.Printf("Starting HealthMata API server on %s (prefix: %s)", addr, cfg.APIPrefix)
	if err := router.Run(addr); err != nil {
		log.Fatalf("server failed to start: %v", err)
	}
}
