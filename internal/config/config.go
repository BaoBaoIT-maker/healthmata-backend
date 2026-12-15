package config

import (
	"log"
	"os"
	"time"

	"github.com/joho/godotenv"
)

const (
	EnvPort             = "PORT"
	EnvAPIPrefix        = "API_PREFIX"
	EnvDatabaseURL      = "DATABASE_URL"
	EnvGoogleClientID   = "GOOGLE_CLIENT_ID"
	EnvJWTSecret        = "JWT_SECRET"
	EnvJWTAccessExpiry  = "JWT_ACCESS_EXPIRY"
	EnvJWTRefreshExpiry = "JWT_REFRESH_EXPIRY"

	EnvMailAPIKey    = "MAIL_API_KEY"
	EnvMailAPIURL    = "MAIL_API_URL"
	EnvMailFromEmail = "MAIL_FROM_EMAIL"
	EnvMailFromName  = "MAIL_FROM_NAME"
	EnvSMTPHost      = "SMTP_HOST"
	EnvSMTPPort      = "SMTP_PORT"
	EnvSMTPUsername  = "SMTP_USERNAME"
	EnvSMTPPassword  = "SMTP_PASSWORD"

	DefaultPort          = "8080"
	DefaultAPIPrefix     = "/api/v1"
	DefaultJWTAccessExp  = 15 * time.Minute
	DefaultJWTRefreshExp = 7 * 24 * time.Hour

	DefaultSMTPPort     = "587"
	DefaultMailFromName = "HealMata"
	DefaultBrevoAPIURL  = "https://api.brevo.com/v3/smtp/email"
	DefaultOTPLength     = 6
	DefaultOTPExpiry     = 10 * time.Minute
	DefaultOTPMaxAttempts = 5
	DefaultOTPCooldown   = 60 * time.Second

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

	RateLimitAuthRegisterRequests = 5
	RateLimitAuthRegisterWindow   = 1 * time.Minute

	RateLimitAuthRecoveryRequests = 3
	RateLimitAuthRecoveryWindow   = 5 * time.Minute

	RateLimitAuthEmailVerifyRequests = 5
	RateLimitAuthEmailVerifyWindow   = 5 * time.Minute

	RateLimitAuthOTPConfirmRequests = 10
	RateLimitAuthOTPConfirmWindow   = 1 * time.Minute

	RateLimitAuthSocialRequests = 10
	RateLimitAuthSocialWindow   = 1 * time.Minute

	RateLimitAuthRestoreRequests = 10
	RateLimitAuthRestoreWindow   = 1 * time.Minute

	RateLimitAuthSensitiveRequests = 10
	RateLimitAuthSensitiveWindow   = 1 * time.Minute

	RateLimitAuthSessionReadRequests = 60
	RateLimitAuthSessionReadWindow   = 1 * time.Minute

	RateLimitMedicationReadRequests = 60
	RateLimitMedicationReadWindow   = 1 * time.Minute

	RateLimitMedicationWriteRequests = 20
	RateLimitMedicationWriteWindow   = 1 * time.Minute

	RateLimitProfileReadRequests = 60
	RateLimitProfileReadWindow   = 1 * time.Minute

	RateLimitProfileWriteRequests = 20
	RateLimitProfileWriteWindow   = 1 * time.Minute

	// Flow 03 dose event & history bounds (zero hard-coded magic numbers in medication service)
	DoseMaxFutureClockSkew     = 5 * time.Minute
	DoseEarlyConfirmWindow     = 2 * time.Hour
	DoseBackfillAndAmendWindow = 7 * 24 * time.Hour
	MaxDoseEventNoteRunes      = 255
	DefaultDoseHistoryLimit    = 20
	MaxDoseHistoryLimit        = 100
	DefaultDoseHistoryDays     = 30
	MaxDoseHistoryRangeDays    = 90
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
	AuthRegister        RateLimitRule
	AuthRecovery        RateLimitRule
	AuthEmailVerify     RateLimitRule
	AuthOTPConfirm      RateLimitRule
	AuthSocial          RateLimitRule
	AuthRestore         RateLimitRule
	AuthSensitive       RateLimitRule
	AuthSessionRead     RateLimitRule
	MedicationRead      RateLimitRule
	MedicationWrite     RateLimitRule
	ProfileRead         RateLimitRule
	ProfileWrite        RateLimitRule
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
		AuthRegister:        RateLimitRule{MaxRequests: RateLimitAuthRegisterRequests, Window: RateLimitAuthRegisterWindow},
		AuthRecovery:        RateLimitRule{MaxRequests: RateLimitAuthRecoveryRequests, Window: RateLimitAuthRecoveryWindow},
		AuthEmailVerify:     RateLimitRule{MaxRequests: RateLimitAuthEmailVerifyRequests, Window: RateLimitAuthEmailVerifyWindow},
		AuthOTPConfirm:      RateLimitRule{MaxRequests: RateLimitAuthOTPConfirmRequests, Window: RateLimitAuthOTPConfirmWindow},
		AuthSocial:          RateLimitRule{MaxRequests: RateLimitAuthSocialRequests, Window: RateLimitAuthSocialWindow},
		AuthRestore:         RateLimitRule{MaxRequests: RateLimitAuthRestoreRequests, Window: RateLimitAuthRestoreWindow},
		AuthSensitive:       RateLimitRule{MaxRequests: RateLimitAuthSensitiveRequests, Window: RateLimitAuthSensitiveWindow},
		AuthSessionRead:     RateLimitRule{MaxRequests: RateLimitAuthSessionReadRequests, Window: RateLimitAuthSessionReadWindow},
		MedicationRead:      RateLimitRule{MaxRequests: RateLimitMedicationReadRequests, Window: RateLimitMedicationReadWindow},
		MedicationWrite:     RateLimitRule{MaxRequests: RateLimitMedicationWriteRequests, Window: RateLimitMedicationWriteWindow},
		ProfileRead:         RateLimitRule{MaxRequests: RateLimitProfileReadRequests, Window: RateLimitProfileReadWindow},
		ProfileWrite:        RateLimitRule{MaxRequests: RateLimitProfileWriteRequests, Window: RateLimitProfileWriteWindow},
	}
}

// MailConfig holds Brevo HTTPS API (Render Free safe, port 443) and standard SMTP configuration.
type MailConfig struct {
	APIKey    string
	APIURL    string
	SMTPHost  string
	SMTPPort  string
	Username  string
	Password  string
	FromEmail string
	FromName  string
}

// Config holds server, API, database, OAuth, and mail configuration loaded from environment variables.
type Config struct {
	Port             string
	APIPrefix        string
	DatabaseURL      string
	GoogleClientID   string
	JWTSecret        string
	JWTAccessExpiry  time.Duration
	JWTRefreshExpiry time.Duration
	Mail             MailConfig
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

	smtpPort := os.Getenv(EnvSMTPPort)
	if smtpPort == "" {
		smtpPort = DefaultSMTPPort
	}
	fromName := os.Getenv(EnvMailFromName)
	if fromName == "" {
		fromName = DefaultMailFromName
	}
	mailAPIURL := os.Getenv(EnvMailAPIURL)
	if mailAPIURL == "" {
		mailAPIURL = DefaultBrevoAPIURL
	}

	return Config{
		Port:             port,
		APIPrefix:        apiPrefix,
		DatabaseURL:      os.Getenv(EnvDatabaseURL),
		GoogleClientID:   os.Getenv(EnvGoogleClientID),
		JWTSecret:        jwtSecret,
		JWTAccessExpiry:  accessExp,
		JWTRefreshExpiry: refreshExp,
		Mail: MailConfig{
			APIKey:    os.Getenv(EnvMailAPIKey),
			APIURL:    mailAPIURL,
			SMTPHost:  os.Getenv(EnvSMTPHost),
			SMTPPort:  smtpPort,
			Username:  os.Getenv(EnvSMTPUsername),
			Password:  os.Getenv(EnvSMTPPassword),
			FromEmail: os.Getenv(EnvMailFromEmail),
			FromName:  fromName,
		},
	}
}
