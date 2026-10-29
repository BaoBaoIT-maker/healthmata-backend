package main

import (
	"database/sql"
	"log"

	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib"

	"healthmata/internal/auth"
	"healthmata/internal/config"
	"healthmata/pkg/middleware"
)

func main() {
	cfg := config.Load()

	var db *sql.DB
	if cfg.DatabaseURL != "" {
		var err error
		db, err = sql.Open("pgx", cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("failed to open database: %v", err)
		}
		defer db.Close()
		log.Println("Database connection pool initialized")
	}

	router := gin.Default()
	router.Use(middleware.CorrelationID())

	// Mount versioned API routes under cfg.APIPrefix (e.g. /api/v1/auth)
	if cfg.APIPrefix != "" {
		apiGroup := router.Group(cfg.APIPrefix)
		auth.InitModule(apiGroup, db, cfg)
	}
	// Mount root /auth group for backward compatibility and direct testing
	auth.InitModule(router, db, cfg)

	addr := ":" + cfg.Port
	log.Printf("Starting HealthMata API server on %s (prefix: %s)", addr, cfg.APIPrefix)
	if err := router.Run(addr); err != nil {
		log.Fatalf("server failed to start: %v", err)
	}
}
