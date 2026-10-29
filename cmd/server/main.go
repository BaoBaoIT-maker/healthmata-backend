package main

import (
	"log"

	"github.com/gin-gonic/gin"

	"healthmata/internal/auth"
	"healthmata/internal/config"
	"healthmata/pkg/middleware"
)

func main() {
	cfg := config.Load()

	router := gin.Default()
	router.Use(middleware.CorrelationID())

	// Mount versioned API routes under cfg.APIPrefix (e.g. /api/v1/auth)
	if cfg.APIPrefix != "" {
		apiGroup := router.Group(cfg.APIPrefix)
		auth.InitModule(apiGroup)
	}
	// Mount root /auth group for backward compatibility and direct testing
	auth.InitModule(router)

	addr := ":" + cfg.Port
	log.Printf("Starting HealthMata API server on %s (prefix: %s)", addr, cfg.APIPrefix)
	if err := router.Run(addr); err != nil {
		log.Fatalf("server failed to start: %v", err)
	}
}
