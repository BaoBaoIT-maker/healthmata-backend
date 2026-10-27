package config

import (
	"os"

	"github.com/joho/godotenv"
)

const (
	EnvPort        = "PORT"
	EnvDatabaseURL = "DATABASE_URL"
	DefaultPort    = "8080"
)

// Config holds server and database configuration loaded from environment variables.
type Config struct {
	Port        string
	DatabaseURL string
}

// Load populates environment variables from .env (if present) and returns Config.
func Load() Config {
	_ = godotenv.Load()

	port := os.Getenv(EnvPort)
	if port == "" {
		port = DefaultPort
	}

	return Config{
		Port:        port,
		DatabaseURL: os.Getenv(EnvDatabaseURL),
	}
}
