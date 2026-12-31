package config

import (
	"log"
	"os"
	"strings"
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

	EnvAIProvider    = "AI_PROVIDER"
	EnvGeminiAPIKey  = "GEMINI_API_KEY"
	EnvGeminiModel   = "GEMINI_MODEL"
	EnvGeminiBaseURL = "GEMINI_BASE_URL"

	EnvBillingEnableSandboxSimulator = "BILLING_ENABLE_SANDBOX_SIMULATOR"
	EnvBillingSandboxSecret          = "BILLING_SANDBOX_SECRET"
	EnvBillingAppleIssuerID          = "BILLING_APPLE_ISSUER_ID"
	EnvBillingAppleKeyID             = "BILLING_APPLE_KEY_ID"
	EnvBillingApplePrivateKey        = "BILLING_APPLE_PRIVATE_KEY"
	EnvBillingGoogleServiceAccount   = "BILLING_GOOGLE_SERVICE_ACCOUNT"
	EnvBillingGooglePackageName      = "BILLING_GOOGLE_PACKAGE_NAME"

	EnvPaymentGateway      = "PAYMENT_GATEWAY"
	EnvStripeSecretKey     = "STRIPE_SECRET_KEY"
	EnvStripeWebhookSecret = "STRIPE_WEBHOOK_SECRET"
	EnvStripeAPIBaseURL    = "STRIPE_API_BASE_URL"

	EnvConsultationRoomProvider = "CONSULTATION_ROOM_PROVIDER"
	EnvLiveKitURL               = "LIVEKIT_URL"
	EnvLiveKitAPIKey            = "LIVEKIT_API_KEY"
	EnvLiveKitAPISecret         = "LIVEKIT_API_SECRET"

	DefaultPaymentGateway   = "SANDBOX"
	PaymentGatewayStripe    = "STRIPE"
	DefaultStripeAPIBaseURL = "https://api.stripe.com"

	DefaultRoomProvider = "SANDBOX"
	RoomProviderLiveKit = "LIVEKIT"

	DefaultPort          = "8080"
	DefaultAPIPrefix     = "/api/v1"
	DefaultJWTAccessExp  = 15 * time.Minute
	DefaultJWTRefreshExp = 7 * 24 * time.Hour

	DefaultSMTPPort     = "587"
	DefaultMailFromName = "HealMata"
	DefaultBrevoAPIURL  = "https://api.brevo.com/v3/smtp/email"
	AIProviderGemini     = "GEMINI"
	AIProviderRule       = "RULE"
	DefaultGeminiModel   = "gemini-flash-lite-latest"
	DefaultGeminiBaseURL = "https://generativelanguage.googleapis.com/v1beta"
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

	RateLimitHealthReadRequests = 60
	RateLimitHealthReadWindow   = 1 * time.Minute

	RateLimitHealthWriteRequests = 20
	RateLimitHealthWriteWindow   = 1 * time.Minute

	RateLimitReminderReadRequests = 60
	RateLimitReminderReadWindow   = 1 * time.Minute

	RateLimitReminderWriteRequests = 20
	RateLimitReminderWriteWindow   = 1 * time.Minute

	RateLimitReportReadRequests = 60
	RateLimitReportReadWindow   = 1 * time.Minute

	RateLimitReportWriteRequests = 10
	RateLimitReportWriteWindow   = 1 * time.Minute

	RateLimitFamilyReadRequests = 60
	RateLimitFamilyReadWindow   = 1 * time.Minute

	RateLimitFamilyWriteRequests = 20
	RateLimitFamilyWriteWindow   = 1 * time.Minute

	RateLimitCareTaskReadRequests = 60
	RateLimitCareTaskReadWindow   = 1 * time.Minute

	RateLimitCareTaskWriteRequests = 20
	RateLimitCareTaskWriteWindow   = 1 * time.Minute

	RateLimitPrivacyReadRequests = 60
	RateLimitPrivacyReadWindow   = 1 * time.Minute

	RateLimitPrivacyWriteRequests = 10
	RateLimitPrivacyWriteWindow   = 1 * time.Minute

	RateLimitPrivacyStatusLookupRequests = 10
	RateLimitPrivacyStatusLookupWindow   = 1 * time.Minute

	RateLimitBillingReadRequests = 60
	RateLimitBillingReadWindow   = 1 * time.Minute

	RateLimitBillingWriteRequests = 15
	RateLimitBillingWriteWindow   = 1 * time.Minute

	RateLimitBillingWebhookRequests = 60
	RateLimitBillingWebhookWindow   = 1 * time.Minute

	RateLimitConsultationReadRequests  = 60
	RateLimitConsultationReadWindow    = 1 * time.Minute
	RateLimitConsultationWriteRequests = 15
	RateLimitConsultationWriteWindow   = 1 * time.Minute
	RateLimitPaymentWebhookRequests    = 60
	RateLimitPaymentWebhookWindow      = 1 * time.Minute

	RateLimitSupportReadRequests  = 60
	RateLimitSupportReadWindow    = 1 * time.Minute
	RateLimitSupportWriteRequests = 15
	RateLimitSupportWriteWindow   = 1 * time.Minute

	RateLimitPayoutReadRequests  = 60
	RateLimitPayoutReadWindow    = 1 * time.Minute
	RateLimitPayoutWriteRequests = 15
	RateLimitPayoutWriteWindow   = 1 * time.Minute

	// Flow 18 ledger reconciliation, doctor payout accounts & payouts bounds
	PayoutPayableCodePrefix    = "PAYABLE-"
	PayoutReferencePrefix      = "PAYOUT-"
	PayoutAdjustmentCodePrefix = "AUD-"
	PayoutListDefaultLimit     = 20
	PayoutListMaxLimit         = 100
	PayoutMaxReasonRunes       = 500
	PayoutMaxEvidenceRunes     = 255
	PayoutMaxNameRunes         = 120

	// Flow 17 support cases & appeals bounds
	SupportCaseCodePrefix     = "CASE-"
	SupportMaxDescriptionRunes = 2000
	SupportMaxAttachmentRunes  = 255
	SupportMaxSupplementRunes  = 1000
	SupportMaxDecisionRunes    = 2000
	SupportListDefaultLimit    = 20
	SupportListMaxLimit        = 100

	// Flow 14 & 15 consultation booking bounds
	ConsultationHoldDuration           = 5 * time.Minute
	ConsultationDefaultCancelCutoffHrs = 2
	ConsultationMaxReasonRunes         = 500
	ConsultationMaxCancelReasonRunes   = 255
	ConsultationListDefaultLimit       = 20
	ConsultationListMaxLimit           = 100
	ConsultationStripeTimeout          = 10 * time.Second
	ConsultationMaxBookingDaysAhead    = 90
	ConsultationBookingCodePrefix      = "HM-"
	ConsultationPaymentRefPrefix       = "PAY-"
	ConsultationRefundRefPrefix        = "REF-"

	// Flow 16 packet, live room session & post-consultation document bounds
	ConsultationRoomNamePrefix             = "hm-room-"
	ConsultationSandboxRoomURLBase         = "wss://sandbox.healmata.local/rooms/"
	ConsultationJoinTokenTTL               = 15 * time.Minute
	ConsultationJoinEarlyWindow            = 15 * time.Minute
	ConsultationJoinLateWindow             = 30 * time.Minute
	ConsultationPacketExpiryAfterSlot      = 24 * time.Hour
	ConsultationPacketHealthDays           = 7
	ConsultationPacketMedLimit             = 50
	ConsultationPacketHealthLimit          = 100
	ConsultationPacketReportLimit          = 3
	ConsultationDocMaxTitleRunes           = 200
	ConsultationDocMaxBodyRunes            = 10000
	ConsultationDocMaxAmendmentReasonRunes = 500

	// Flow 13 billing bounds and canonical feature codes
	BillingOfferCacheTTL            = 60 * time.Second
	BillingTxListDefaultLimit       = 20
	BillingTxListMaxLimit           = 100
	BillingMaxNoteRunes             = 255
	BillingMaxExternalIDLen         = 128
	BillingMaxReceiptLen            = 8192
	BillingMonthlyDuration          = 30 * 24 * time.Hour
	BillingYearlyDuration           = 365 * 24 * time.Hour
	FeatureReportTemplateFamilyPlus = "REPORT_TEMPLATE_FAMILY_PLUS"

	// Flow 11 care task bounds
	CareTaskMaxTitleRunes = 160
	CareTaskMaxNoteRunes  = 1000
	CareTaskDefaultLimit  = 50
	CareTaskMaxLimit      = 100

	// Flow 10 privacy export & deletion bounds
	PrivacyExportTTL                  = 72 * time.Hour
	PrivacyMaxConcurrentExports       = 2
	PrivacyExportMaxRangeDays         = 365
	PrivacyExportListLimit            = 50
	PrivacyWorkerConcurrency          = 2
	PrivacyWorkerJobTimeout           = 2 * time.Minute
	PrivacyStaleJobTimeout            = 3 * time.Minute
	PrivacyRecoveryBatchLimit         = 20
	PrivacyStartupRecoveryTimeout     = 5 * time.Second
	PrivacyDeletionTrackingCodePrefix = "DEL-"
	PrivacyDeletionTrackingCodeLength = 8
	PrivacyDeletionTrackingTokenBytes = 32
	PrivacyDeletionConfirmPhrase      = "DELETE"

	// Flow 03 dose event & history bounds (zero hard-coded magic numbers in medication service)
	DoseMaxFutureClockSkew     = 5 * time.Minute
	DoseEarlyConfirmWindow     = 2 * time.Hour
	DoseBackfillAndAmendWindow = 7 * 24 * time.Hour
	MaxDoseEventNoteRunes      = 255
	DefaultDoseHistoryLimit    = 20
	MaxDoseHistoryLimit        = 100
	DefaultDoseHistoryDays     = 30
	MaxDoseHistoryRangeDays    = 90

	// Flow 04 health check-in, manual measurements & analysis bounds
	HealthMaxFutureClockSkew    = 5 * time.Minute
	HealthMaxNoteRunes          = 500
	HealthMaxReasonRunes        = 255
	DefaultHealthHistoryLimit   = 20
	MaxHealthHistoryLimit       = 100
	DefaultAnalysisPeriodDays    = 30
	MinComparisonDays            = 3
	ActivityTargetMinutes         = 30.0
	HighStressThreshold           = 4.0
	HighSeverityThreshold         = 4.0
	ShortSleepThresholdHours      = 5.0
	LowSleepQualityThreshold      = 2.0
	LikertMinScore                = 1.0
	LikertMaxScore                = 5.0
	ScoreScaleStep                = 25.0
	TrackingScoreTotalComponents  = 4
	RecentContextWindowDays       = 7
	GeminiSelectorTimeout         = 3 * time.Second
	GeminiSelectorTemperature     = 0.1
	GeminiSelectorMaxTokens       = 256
	MaxIdempotencyKeyLength      = 64
	BloodPressureSystolicMin    = 50.0
	BloodPressureSystolicMax    = 300.0
	BloodPressureDiastolicMin   = 30.0
	BloodPressureDiastolicMax   = 200.0
	HeartRateMinBPM             = 25.0
	HeartRateMaxBPM             = 250.0
	WeightMinKG                 = 1.0
	WeightMaxKG                 = 500.0
	TemperatureMinCelsius       = 30.0
	TemperatureMaxCelsius       = 45.0

	// Flow 08 reminder preferences & device registration bounds
	DefaultReminderLeadTimeMinutes = 10
	MinReminderLeadTimeMinutes     = 0
	MaxReminderLeadTimeMinutes     = 120
	DefaultReminderSnoozeMinutes   = 10
	MinReminderSnoozeMinutes       = 1
	MaxReminderSnoozeMinutes       = 60
	MaxDeviceIDLength              = 128
	MaxPushTokenLength             = 1024

	// Flow 12 AI report generation, worker, and validation bounds
	GeminiReportTimeout           = 20 * time.Second
	GeminiReportTemperature       = 0.1
	GeminiReportMaxTokens         = 2048
	ReportWorkerMaxConcurrency    = 2
	ReportWorkerMaxGeminiAttempts = 2
	ReportWorkerJobTimeoutPadding = 10 * time.Second
	ReportRecoveryBatchLimit      = 20
	ReportStartupRecoveryTimeout  = 5 * time.Second
	ReportOnDemandTimeout         = 20 * time.Second
	ReportStaleJobTimeout         = 60 * time.Second
	DefaultReportHistoryLimit     = 20
	MaxReportHistoryLimit         = 50
	ReportMetricMatchTolerance    = 0.15
	ServerShutdownTimeout         = 10 * time.Second

	// Database connection pool & auth status cache tuning (Phase 4.0)
	DefaultDBMaxOpenConns          = 20
	DefaultDBMaxIdleConns          = 10
	DefaultDBConnMaxLifetime       = 30 * time.Minute
	DefaultDBConnMaxIdleTime       = 5 * time.Minute
	DefaultDBStartupPingTimeout    = 5 * time.Second
	AuthStatusCacheTTL             = 30 * time.Second
	AuthStatusCacheMaxEntries      = 5000
	MedicationBatchInsertChunkSize = 500

	// Flow 05–07 family invitations and access grants bounds (Phase 4.1)
	FamilyInviteTTL                  = 72 * time.Hour
	FamilyInviteCodeLength           = 8
	FamilyInviteCodePrefix           = "HM-"
	FamilyInviteCodeAlphabet         = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	FamilyMaxPendingInvitesPerProfile = 20
	FamilyMaxRecipientNameRunes      = 120
)

// AllowedAnalysisPeriodDays returns the supported Flow 04/12 report/analysis periods in days.
func AllowedAnalysisPeriodDays() []int {
	return []int{3, 7, 30, 60, 90}
}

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
	HealthRead          RateLimitRule
	HealthWrite         RateLimitRule
	ReminderRead        RateLimitRule
	ReminderWrite       RateLimitRule
	ReportRead          RateLimitRule
	ReportWrite         RateLimitRule
	FamilyRead          RateLimitRule
	FamilyWrite         RateLimitRule
	CareTaskRead        RateLimitRule
	CareTaskWrite       RateLimitRule
	PrivacyRead         RateLimitRule
	PrivacyWrite        RateLimitRule
	PrivacyStatusLookup RateLimitRule
	BillingRead         RateLimitRule
	BillingWrite        RateLimitRule
	BillingWebhook      RateLimitRule
	ConsultationRead    RateLimitRule
	ConsultationWrite   RateLimitRule
	PaymentWebhook      RateLimitRule
	SupportRead         RateLimitRule
	SupportWrite        RateLimitRule
	PayoutRead          RateLimitRule
	PayoutWrite         RateLimitRule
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
		HealthRead:          RateLimitRule{MaxRequests: RateLimitHealthReadRequests, Window: RateLimitHealthReadWindow},
		HealthWrite:         RateLimitRule{MaxRequests: RateLimitHealthWriteRequests, Window: RateLimitHealthWriteWindow},
		ReminderRead:        RateLimitRule{MaxRequests: RateLimitReminderReadRequests, Window: RateLimitReminderReadWindow},
		ReminderWrite:       RateLimitRule{MaxRequests: RateLimitReminderWriteRequests, Window: RateLimitReminderWriteWindow},
		ReportRead:          RateLimitRule{MaxRequests: RateLimitReportReadRequests, Window: RateLimitReportReadWindow},
		ReportWrite:         RateLimitRule{MaxRequests: RateLimitReportWriteRequests, Window: RateLimitReportWriteWindow},
		FamilyRead:          RateLimitRule{MaxRequests: RateLimitFamilyReadRequests, Window: RateLimitFamilyReadWindow},
		FamilyWrite:         RateLimitRule{MaxRequests: RateLimitFamilyWriteRequests, Window: RateLimitFamilyWriteWindow},
		CareTaskRead:        RateLimitRule{MaxRequests: RateLimitCareTaskReadRequests, Window: RateLimitCareTaskReadWindow},
		CareTaskWrite:       RateLimitRule{MaxRequests: RateLimitCareTaskWriteRequests, Window: RateLimitCareTaskWriteWindow},
		PrivacyRead:         RateLimitRule{MaxRequests: RateLimitPrivacyReadRequests, Window: RateLimitPrivacyReadWindow},
		PrivacyWrite:        RateLimitRule{MaxRequests: RateLimitPrivacyWriteRequests, Window: RateLimitPrivacyWriteWindow},
		PrivacyStatusLookup: RateLimitRule{MaxRequests: RateLimitPrivacyStatusLookupRequests, Window: RateLimitPrivacyStatusLookupWindow},
		BillingRead:         RateLimitRule{MaxRequests: RateLimitBillingReadRequests, Window: RateLimitBillingReadWindow},
		SupportRead:         RateLimitRule{MaxRequests: RateLimitSupportReadRequests, Window: RateLimitSupportReadWindow},
		SupportWrite:        RateLimitRule{MaxRequests: RateLimitSupportWriteRequests, Window: RateLimitSupportWriteWindow},
		PayoutRead:          RateLimitRule{MaxRequests: RateLimitPayoutReadRequests, Window: RateLimitPayoutReadWindow},
		PayoutWrite:         RateLimitRule{MaxRequests: RateLimitPayoutWriteRequests, Window: RateLimitPayoutWriteWindow},
		BillingWrite:        RateLimitRule{MaxRequests: RateLimitBillingWriteRequests, Window: RateLimitBillingWriteWindow},
		BillingWebhook:      RateLimitRule{MaxRequests: RateLimitBillingWebhookRequests, Window: RateLimitBillingWebhookWindow},
		ConsultationRead:    RateLimitRule{MaxRequests: RateLimitConsultationReadRequests, Window: RateLimitConsultationReadWindow},
		ConsultationWrite:   RateLimitRule{MaxRequests: RateLimitConsultationWriteRequests, Window: RateLimitConsultationWriteWindow},
		PaymentWebhook:      RateLimitRule{MaxRequests: RateLimitPaymentWebhookRequests, Window: RateLimitPaymentWebhookWindow},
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

// GeminiConfig holds AI provider selection, Gemini REST API credentials, and model settings.
type GeminiConfig struct {
	Provider string
	APIKey   string
	Model    string
	BaseURL  string
	Timeout  time.Duration
}

// BillingConfig holds Flow 13 billing adapter settings. Sandbox simulator defaults to false unless explicitly enabled.
type BillingConfig struct {
	EnableSandboxSimulator bool
	SandboxSecret          string
	AppleIssuerID          string
	AppleKeyID             string
	ApplePrivateKey        string
	GoogleServiceAccount   string
	GooglePackageName      string
}

// PaymentConfig holds unified Stripe / Sandbox payment settings for Flows 13, 14, and 15.
type PaymentConfig struct {
	Gateway             string
	StripeSecretKey     string
	StripeWebhookSecret string
	StripeAPIBaseURL    string
}

// RoomConfig holds Flow 16 1-to-1 consultation video room settings (Sandbox or LiveKit).
type RoomConfig struct {
	Provider         string
	LiveKitURL       string
	LiveKitAPIKey    string
	LiveKitAPISecret string
}

// Config holds server, API, database, OAuth, mail, AI, billing, payment, and room configuration loaded from environment variables.
type Config struct {
	Port             string
	APIPrefix        string
	DatabaseURL      string
	GoogleClientID   string
	JWTSecret        string
	JWTAccessExpiry  time.Duration
	JWTRefreshExpiry time.Duration
	Mail             MailConfig
	Gemini           GeminiConfig
	Billing          BillingConfig
	Payment          PaymentConfig
	Room             RoomConfig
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
	aiProvider := strings.ToUpper(strings.TrimSpace(os.Getenv(EnvAIProvider)))
	if aiProvider == "" {
		aiProvider = AIProviderGemini
	}
	geminiModel := os.Getenv(EnvGeminiModel)
	if geminiModel == "" {
		geminiModel = DefaultGeminiModel
	}
	geminiBaseURL := os.Getenv(EnvGeminiBaseURL)
	if geminiBaseURL == "" {
		geminiBaseURL = DefaultGeminiBaseURL
	}

	payGateway := strings.ToUpper(strings.TrimSpace(os.Getenv(EnvPaymentGateway)))
	if payGateway == "" {
		payGateway = DefaultPaymentGateway
	}
	stripeBaseURL := strings.TrimSpace(os.Getenv(EnvStripeAPIBaseURL))
	if stripeBaseURL == "" {
		stripeBaseURL = DefaultStripeAPIBaseURL
	}

	roomProvider := strings.ToUpper(strings.TrimSpace(os.Getenv(EnvConsultationRoomProvider)))
	if roomProvider == "" {
		roomProvider = DefaultRoomProvider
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
		Gemini: GeminiConfig{
			Provider: aiProvider,
			APIKey:   os.Getenv(EnvGeminiAPIKey),
			Model:    geminiModel,
			BaseURL:  geminiBaseURL,
			Timeout:  GeminiSelectorTimeout,
		},
		Billing: BillingConfig{
			EnableSandboxSimulator: strings.EqualFold(strings.TrimSpace(os.Getenv(EnvBillingEnableSandboxSimulator)), "true"),
			SandboxSecret:          strings.TrimSpace(os.Getenv(EnvBillingSandboxSecret)),
			AppleIssuerID:          strings.TrimSpace(os.Getenv(EnvBillingAppleIssuerID)),
			AppleKeyID:             strings.TrimSpace(os.Getenv(EnvBillingAppleKeyID)),
			ApplePrivateKey:        strings.TrimSpace(os.Getenv(EnvBillingApplePrivateKey)),
			GoogleServiceAccount:   strings.TrimSpace(os.Getenv(EnvBillingGoogleServiceAccount)),
			GooglePackageName:      strings.TrimSpace(os.Getenv(EnvBillingGooglePackageName)),
		},
		Payment: PaymentConfig{
			Gateway:             payGateway,
			StripeSecretKey:     strings.TrimSpace(os.Getenv(EnvStripeSecretKey)),
			StripeWebhookSecret: strings.TrimSpace(os.Getenv(EnvStripeWebhookSecret)),
			StripeAPIBaseURL:    stripeBaseURL,
		},
		Room: RoomConfig{
			Provider:         roomProvider,
			LiveKitURL:       strings.TrimSpace(os.Getenv(EnvLiveKitURL)),
			LiveKitAPIKey:    strings.TrimSpace(os.Getenv(EnvLiveKitAPIKey)),
			LiveKitAPISecret: strings.TrimSpace(os.Getenv(EnvLiveKitAPISecret)),
		},
	}
}
