package config

import (
	"log"
	"os"
	"time"

	"github.com/joho/godotenv"
)

const (
	EnvPort              = "PORT"
	EnvAPIPrefix         = "API_PREFIX"
	EnvDatabaseURL       = "DATABASE_URL"
	EnvGoogleClientID    = "GOOGLE_CLIENT_ID"
	EnvFacebookAppID     = "FACEBOOK_APP_ID"
	EnvFacebookAppSecret = "FACEBOOK_APP_SECRET"
	EnvJWTSecret         = "JWT_SECRET"
	EnvJWTAccessExpiry   = "JWT_ACCESS_EXPIRY"
	EnvJWTRefreshExpiry  = "JWT_REFRESH_EXPIRY"

	DefaultPort          = "8080"
	DefaultAPIPrefix     = "/api/v1"
	DefaultJWTAccessExp  = 15 * time.Minute
	DefaultJWTRefreshExp = 7 * 24 * time.Hour
)

// Config holds server, API, database, and OAuth configuration loaded from environment variables.
type Config struct {
	Port              string
	APIPrefix         string
	DatabaseURL       string
	GoogleClientID    string
	FacebookAppID     string
	FacebookAppSecret string
	JWTSecret         string
	JWTAccessExpiry   time.Duration
	JWTRefreshExpiry  time.Duration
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

	jwtSecret := os.Getenv(EnvJWTSecret)
	if jwtSecret == "" {
		log.Fatal("JWT_SECRET env var is required and must not be empty — refusing to start with a predictable secret")
	}

	accessExp := DefaultJWTAccessExp
	if rawExp := os.Getenv(EnvJWTAccessExpiry); rawExp != "" {
		if parsed, err := time.ParseDuration(rawExp); err == nil && parsed > 0 {
			accessExp = parsed
		}
	}

	refreshExp := DefaultJWTRefreshExp
	if rawExp := os.Getenv(EnvJWTRefreshExpiry); rawExp != "" {
		if parsed, err := time.ParseDuration(rawExp); err == nil && parsed > 0 {
			refreshExp = parsed
		}
	}

	return Config{
		Port:              port,
		APIPrefix:         apiPrefix,
		DatabaseURL:       os.Getenv(EnvDatabaseURL),
		GoogleClientID:    os.Getenv(EnvGoogleClientID),
		FacebookAppID:     os.Getenv(EnvFacebookAppID),
		FacebookAppSecret: os.Getenv(EnvFacebookAppSecret),
		JWTSecret:         jwtSecret,
		JWTAccessExpiry:   accessExp,
		JWTRefreshExpiry:  refreshExp,
	}
}
