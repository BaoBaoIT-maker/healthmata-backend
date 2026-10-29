package config

import (
	"os"

	"github.com/joho/godotenv"
)

const (
	EnvPort              = "PORT"
	EnvAPIPrefix         = "API_PREFIX"
	EnvDatabaseURL       = "DATABASE_URL"
	EnvGoogleClientID    = "GOOGLE_CLIENT_ID"
	EnvFacebookAppID     = "FACEBOOK_APP_ID"
	EnvFacebookAppSecret = "FACEBOOK_APP_SECRET"

	DefaultPort      = "8080"
	DefaultAPIPrefix = "/api/v1"
)

// Config holds server, API, database, and OAuth configuration loaded from environment variables.
type Config struct {
	Port              string
	APIPrefix         string
	DatabaseURL       string
	GoogleClientID    string
	FacebookAppID     string
	FacebookAppSecret string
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
		Port:              port,
		APIPrefix:         apiPrefix,
		DatabaseURL:       os.Getenv(EnvDatabaseURL),
		GoogleClientID:    os.Getenv(EnvGoogleClientID),
		FacebookAppID:     os.Getenv(EnvFacebookAppID),
		FacebookAppSecret: os.Getenv(EnvFacebookAppSecret),
	}
}
