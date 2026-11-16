package main

import (
	"database/sql"
	"log"

	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib"

	"healthmata/internal/auth"
	authmw "healthmata/internal/auth/middleware"
	authrepo "healthmata/internal/auth/repository"
	"healthmata/internal/config"
	"healthmata/internal/medication"
	"healthmata/pkg/middleware"
)

const RootRoute = "/"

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

	// Mount all API routes under the single configured prefix (e.g. /api/v1)
	if cfg.APIPrefix != "" {
		apiGroup := router.Group(cfg.APIPrefix)
		authHandler := auth.InitModule(apiGroup, db, cfg)
		medication.InitModule(apiGroup, db, authMW)

		// Root domain health check reusing authHandler.Health (Option B)
		router.GET(RootRoute, authHandler.Health)
		router.HEAD(RootRoute, authHandler.Health)
	}

	addr := ":" + cfg.Port
	log.Printf("Starting HealthMata API server on %s (prefix: %s)", addr, cfg.APIPrefix)
	if err := router.Run(addr); err != nil {
		log.Fatalf("server failed to start: %v", err)
	}
}
