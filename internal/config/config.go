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

	// HTTP server timeouts and payload limits (stdlib http.Server + MaxBytesReader)
	DefaultReadHeaderTimeout   = 5 * time.Second
	DefaultReadTimeout         = 15 * time.Second
	DefaultWriteTimeout        = 30 * time.Second
	DefaultIdleTimeout         = 60 * time.Second
	DefaultMaxRequestBodyBytes = int64(1 << 20) // 1 MB

	// In-memory rate limit policy bounds and route thresholds (zero hard-coded magic numbers in handlers/routes)
	DefaultRateLimitMaxEntries = 20000

	RateLimitAuthSignInEmailRequests = 5
	RateLimitAuthSignInEmailWindow   = 1 * time.Minute

	RateLimitAuthRecoveryRequests = 3
	RateLimitAuthRecoveryWindow   = 5 * time.Minute

	RateLimitAuthSocialRequests = 10
	RateLimitAuthSocialWindow   = 1 * time.Minute

	RateLimitAuthRestoreRequests = 10
	RateLimitAuthRestoreWindow   = 1 * time.Minute

	RateLimitAuthSensitiveRequests = 10
	RateLimitAuthSensitiveWindow   = 1 * time.Minute

	RateLimitMedicationReadRequests = 60
	RateLimitMedicationReadWindow   = 1 * time.Minute

	RateLimitMedicationWriteRequests = 20
	RateLimitMedicationWriteWindow   = 1 * time.Minute
)

// RateLimitRule defines threshold parameters for a single route rate-limit bucket.
type RateLimitRule struct {
	MaxRequests int
	Window      time.Duration
}

// SecurityPolicy centralizes server timeouts, body size caps, CORS origins, and rate limits in code.
// ponytail: CORSAllowedOrigins defaults to ["*"] during frontend integration; replace with explicit domains before web GA.
type SecurityPolicy struct {
	ReadHeaderTimeout   time.Duration
	ReadTimeout         time.Duration
	WriteTimeout        time.Duration
	IdleTimeout         time.Duration
	MaxRequestBodyBytes int64
	CORSAllowedOrigins  []string
	RateLimitMaxEntries int
	AuthSignInEmail     RateLimitRule
	AuthRecovery        RateLimitRule
	AuthSocial          RateLimitRule
	AuthRestore         RateLimitRule
	AuthSensitive       RateLimitRule
	MedicationRead      RateLimitRule
	MedicationWrite     RateLimitRule
}

// DefaultSecurityPolicy returns the canonical code-defined security configuration for HealMata.
func DefaultSecurityPolicy() SecurityPolicy {
	return SecurityPolicy{
		ReadHeaderTimeout:   DefaultReadHeaderTimeout,
		ReadTimeout:         DefaultReadTimeout,
		WriteTimeout:        DefaultWriteTimeout,
		IdleTimeout:         DefaultIdleTimeout,
		MaxRequestBodyBytes: DefaultMaxRequestBodyBytes,
		CORSAllowedOrigins:  []string{"*"},
		RateLimitMaxEntries: DefaultRateLimitMaxEntries,
		AuthSignInEmail:     RateLimitRule{MaxRequests: RateLimitAuthSignInEmailRequests, Window: RateLimitAuthSignInEmailWindow},
		AuthRecovery:        RateLimitRule{MaxRequests: RateLimitAuthRecoveryRequests, Window: RateLimitAuthRecoveryWindow},
		AuthSocial:          RateLimitRule{MaxRequests: RateLimitAuthSocialRequests, Window: RateLimitAuthSocialWindow},
		AuthRestore:         RateLimitRule{MaxRequests: RateLimitAuthRestoreRequests, Window: RateLimitAuthRestoreWindow},
		AuthSensitive:       RateLimitRule{MaxRequests: RateLimitAuthSensitiveRequests, Window: RateLimitAuthSensitiveWindow},
		MedicationRead:      RateLimitRule{MaxRequests: RateLimitMedicationReadRequests, Window: RateLimitMedicationReadWindow},
		MedicationWrite:     RateLimitRule{MaxRequests: RateLimitMedicationWriteRequests, Window: RateLimitMedicationWriteWindow},
	}
}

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
