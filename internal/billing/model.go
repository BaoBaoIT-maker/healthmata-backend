package billing

import (
	"context"
	"time"
)

const (
	ChannelStripe           = "STRIPE"
	ChannelAppleAppStore    = "APPLE_APP_STORE"
	ChannelGooglePlay       = "GOOGLE_PLAY"
	ChannelSandboxSimulator = "SANDBOX_SIMULATOR"

	PeriodMonthly = "MONTHLY"
	PeriodYearly  = "YEARLY"

	StatusFree                = "FREE"
	StatusPendingVerification = "PENDING_VERIFICATION"
	StatusActive              = "ACTIVE"
	StatusCancelScheduled     = "CANCEL_SCHEDULED"
	StatusGracePeriod         = "GRACE_PERIOD"
	StatusExpired             = "EXPIRED"
	StatusRefunded            = "REFUNDED"
	StatusRevoked             = "REVOKED"

	TxPurchase      = "PURCHASE"
	TxRenewal       = "RENEWAL"
	TxCancelRenewal = "CANCEL_RENEWAL"
	TxRefund        = "REFUND"
	TxRevoke        = "REVOKE"
	TxReconcile     = "RECONCILE"

	TxStatusPendingVerification = "PENDING_VERIFICATION"
	TxStatusVerified            = "VERIFIED"
	TxStatusFailed              = "FAILED"
	TxStatusRefunded            = "REFUNDED"
	TxStatusRevoked             = "REVOKED"

	RestoreResultRestored            = "RESTORED"
	RestoreResultNoValidPurchase     = "NO_VALID_PURCHASE"
	RestoreResultBindingConflict     = "BINDING_CONFLICT"
	RestoreResultPendingVerification = "PENDING_VERIFICATION"

	SandboxOutcomeVerified = "VERIFIED"
	SandboxOutcomePending  = "PENDING"
	SandboxOutcomeRevoked  = "REVOKED"

	WebhookResultProcessed        = "PROCESSED"
	WebhookResultIgnoredDuplicate = "IGNORED_DUPLICATE"
	WebhookResultIgnoredStale     = "IGNORED_STALE"

	SandboxHMACDomainSeparator = "healmata-billing-sandbox-v1"

	OperationScopeBilling    = "BILLING"
	OpStatusSucceeded        = "SUCCEEDED"
	CommandVerifyPurchase    = "VERIFY_PURCHASE"
	CommandCancelRenewal     = "CANCEL_RENEWAL"
	CommandRestorePurchase   = "RESTORE_PURCHASE"
	CommandReconcile         = "RECONCILE_SUBSCRIPTION"
	ContextKeyUserID         = "userID"
	ContextKeyUser           = "user"
	HeaderIdempotencyKey     = "Idempotency-Key"
	HeaderWebhookSignature   = "X-Billing-Signature"
	CoreFeaturesNoticeVI     = "Các tính năng cơ bản (lịch thuốc, ghi nhận sức khỏe, chia sẻ gia đình theo quyền và xuất dữ liệu gốc) luôn miễn phí và tách biệt khỏi Family Plus."
	CoreFeaturesNoticeEN     = "Core features (medication schedules, health logging, authorized family sharing, and raw data export) always remain free and separate from Family Plus."
)

// EntitlementChecker exposes feature gating to sibling modules (e.g. Flow 12 report template gating) via SOLID DIP.
type EntitlementChecker interface {
	HasFeature(ctx context.Context, accountID, featureCode string) (bool, error)
}

// Offer represents a canonical Family Plus catalog item in billing_offers.
type Offer struct {
	ID            string              `json:"id"`
	Code          string              `json:"code"`
	BillingPeriod string              `json:"billing_period"`
	PriceMinor    int64               `json:"price_minor"`
	Currency      string              `json:"currency"`
	FeatureCodes  []string            `json:"feature_codes"`
	TitleI18n     map[string]string   `json:"-"`
	FeaturesI18n  map[string][]string `json:"-"`
	IsActive      bool                `json:"is_active"`
	Version       int                 `json:"version"`
	UpdatedAt     time.Time           `json:"updated_at"`
}

// Subscription represents a row in billing_subscriptions.
type Subscription struct {
	ID                     string     `json:"subscription_id"`
	PayerAccountID         *string    `json:"payer_account_id,omitempty"`
	BeneficiaryProfileID   *string    `json:"beneficiary_profile_id,omitempty"`
	OfferID                string     `json:"offer_id"`
	OfferCode              string     `json:"offer_code"`
	Channel                string     `json:"channel"`
	ExternalSubscriptionID string     `json:"external_subscription_id"`
	IsSandbox              bool       `json:"is_sandbox"`
	Status                 string     `json:"status"`
	AutoRenew              bool       `json:"auto_renew"`
	CurrentPeriodStart     *time.Time `json:"current_period_start,omitempty"`
	CurrentPeriodEnd       *time.Time `json:"current_period_end,omitempty"`
	LastSourceEventAt      time.Time  `json:"last_source_event_at"`
	Version                int        `json:"version"`
	CreatedAt              time.Time  `json:"created_at"`
	UpdatedAt              time.Time  `json:"updated_at"`
	FeatureCodes           []string   `json:"-"`
}

// Transaction represents an immutable append-only ledger entry in billing_transactions.
// Notice strict 3NF: payer, channel, and is_sandbox are derived via JOIN billing_subscriptions.
type Transaction struct {
	ID                     string    `json:"transaction_id"`
	SubscriptionID         string    `json:"subscription_id"`
	OfferID                string    `json:"offer_id"`
	OfferCode              string    `json:"offer_code"`
	Channel                string    `json:"channel"`
	IsSandbox              bool      `json:"is_sandbox"`
	ExternalSubscriptionID string    `json:"external_subscription_id"`
	ActorAccountID         *string   `json:"actor_account_id,omitempty"`
	ExternalTxID           string    `json:"external_tx_id"`
	TxType                 string    `json:"tx_type"`
	Status                 string    `json:"status"`
	AmountMinor            int64     `json:"amount_minor"`
	Currency               string    `json:"currency"`
	ReceiptHash            string    `json:"-"`
	Note                   string    `json:"note,omitempty"`
	OccurredAt             time.Time `json:"occurred_at"`
	CreatedAt              time.Time `json:"created_at"`
}

// IsActiveStatus reports whether a persisted subscription status grants Plus features before expiration.
func IsActiveStatus(status string) bool {
	return status == StatusActive || status == StatusCancelScheduled || status == StatusGracePeriod
}

// EffectiveStatus computes the authoritative time-aware status without any background expiry cron.
func EffectiveStatus(sub *Subscription, nowUTC time.Time) (string, bool) {
	if sub == nil {
		return StatusFree, false
	}
	if IsActiveStatus(sub.Status) {
		if sub.CurrentPeriodEnd != nil && !nowUTC.Before(*sub.CurrentPeriodEnd) {
			return StatusExpired, false
		}
		return sub.Status, true
	}
	return sub.Status, false
}

// IsValidChannel reports whether channel is one of the 4 supported billing channels.
func IsValidChannel(channel string) bool {
	return channel == ChannelStripe || channel == ChannelAppleAppStore || channel == ChannelGooglePlay || channel == ChannelSandboxSimulator
}
