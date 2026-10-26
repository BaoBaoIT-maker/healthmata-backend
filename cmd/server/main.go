package main

import (
	"log"

	"github.com/gin-gonic/gin"

	"healthmata/internal/auth"
	"healthmata/internal/config"
)

func main() {
	cfg := config.Load()

	router := gin.Default()
	auth.InitModule(router)

	addr := ":" + cfg.Port
	log.Printf("Starting HealthMata API server on %s", addr)
	if err := router.Run(addr); err != nil {
		log.Fatalf("server failed to start: %v", err)
	}
}
