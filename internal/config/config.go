package config

import (
	"os"

	"github.com/joho/godotenv"
)

const (
	EnvPort          = "PORT"
	EnvAPIPrefix     = "API_PREFIX"
	EnvDatabaseURL   = "DATABASE_URL"
	DefaultPort      = "8080"
	DefaultAPIPrefix = "/api/v1"
)

// Config holds server, API, and database configuration loaded from environment variables.
type Config struct {
	Port        string
	APIPrefix   string
	DatabaseURL string
}

// Load populates environment variables from .env (if present) and returns Config.
func Load() Config {
	_ = godotenv.Load()

	port := os.Getenv(EnvPort)
	if port == "" {
		port = DefaultPort
	}

	apiPrefix := os.Getenv(EnvAPIPrefix)
	if apiPrefix == "" {
		apiPrefix = DefaultAPIPrefix
	}

	return Config{
		Port:        port,
		APIPrefix:   apiPrefix,
		DatabaseURL: os.Getenv(EnvDatabaseURL),
	}
}
