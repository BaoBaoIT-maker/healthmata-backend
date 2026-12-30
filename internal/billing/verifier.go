package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"healthmata/internal/config"
)

// VerifyInput carries purchase verification arguments sent to a channel adapter.
type VerifyInput struct {
	OfferCode              string
	Receipt                string
	ExternalSubscriptionID string
	ExternalTxID           string
	BillingPeriod          string
	NowUTC                 time.Time
}

// VerifiedPurchase is the authoritative verification result returned by a store/channel adapter.
type VerifiedPurchase struct {
	Channel                string
	OfferCode              string
	ExternalSubscriptionID string
	ExternalTxID           string
	IsSandbox              bool
	Status                 string // ACTIVE, PENDING_VERIFICATION, REFUNDED, REVOKED
	AutoRenew              bool
	PeriodStart            time.Time
	PeriodEnd              time.Time
	OccurredAt             time.Time
	ReceiptHash            string
}

// ChannelEvent is a normalized webhook event parsed and authenticated by a channel adapter.
type ChannelEvent struct {
	Channel                string
	OfferCode              string
	ExternalSubscriptionID string
	ExternalTxID           string
	TxType                 string // PURCHASE, RENEWAL, CANCEL_RENEWAL, REFUND, REVOKE
	TargetSubStatus        string // ACTIVE, CANCEL_SCHEDULED, GRACE_PERIOD, EXPIRED, REFUNDED, REVOKED
	TxStatus               string // VERIFIED, REFUNDED, REVOKED
	AutoRenew              *bool
	PeriodStart            *time.Time
	PeriodEnd              *time.Time
	OccurredAt             time.Time
}

// BillingVerifier abstracts platform billing verification (Strategy/Adapter pattern).
type BillingVerifier interface {
	Channel() string
	VerifyPurchase(ctx context.Context, in VerifyInput) (*VerifiedPurchase, error)
	VerifyRestore(ctx context.Context, in VerifyInput) (*VerifiedPurchase, error)
	ParseWebhook(ctx context.Context, headers http.Header, body []byte) (*ChannelEvent, error)
}

// VerifierRegistry maps channel constants to configured BillingVerifier implementations.
type VerifierRegistry struct {
	adapters map[string]BillingVerifier
}

// NewVerifierRegistry builds a registry containing only enabled/configured adapters.
func NewVerifierRegistry(adapters ...BillingVerifier) *VerifierRegistry {
	m := make(map[string]BillingVerifier, len(adapters))
	for _, a := range adapters {
		if a != nil {
			m[a.Channel()] = a
		}
	}
	return &VerifierRegistry{adapters: m}
}

// Get returns the verifier registered for channel, or ErrChannelNotConfigured.
func (r *VerifierRegistry) Get(channel string) (BillingVerifier, error) {
	if r == nil {
		return nil, ErrChannelNotConfigured
	}
	v, ok := r.adapters[channel]
	if !ok {
		return nil, ErrChannelNotConfigured
	}
	return v, nil
}

// sha256Hex returns the lowercase hex SHA-256 digest of b.
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func periodDuration(billingPeriod string) time.Duration {
	if billingPeriod == PeriodYearly {
		return config.BillingYearlyDuration
	}
	return config.BillingMonthlyDuration
}

// DeriveSandboxSecret derives a dedicated HMAC key from BILLING_SANDBOX_SECRET or falls back to HMAC(jwtSecret, SandboxHMACDomainSeparator).
func DeriveSandboxSecret(explicitSecret, jwtSecret string) []byte {
	if s := strings.TrimSpace(explicitSecret); s != "" {
		return []byte(s)
	}
	mac := hmac.New(sha256.New, []byte(jwtSecret))
	mac.Write([]byte(SandboxHMACDomainSeparator))
	return mac.Sum(nil)
}

type sandboxReceiptPayload struct {
	OfferCode              string `json:"offer_code"`
	BillingPeriod          string `json:"billing_period,omitempty"`
	ExternalSubscriptionID string `json:"external_subscription_id"`
	ExternalTxID           string `json:"external_tx_id"`
	Outcome                string `json:"outcome"`
	IssuedAtUnix           int64  `json:"issued_at_unix"`
}

// SandboxSimulatorVerifier verifies HMAC-signed receipt tokens and webhooks without external store keys.
// Disabled in production unless BILLING_ENABLE_SANDBOX_SIMULATOR=true.
type SandboxSimulatorVerifier struct {
	secret []byte
}

// NewSandboxSimulatorVerifier constructs a SandboxSimulatorVerifier using secret.
func NewSandboxSimulatorVerifier(secret []byte) *SandboxSimulatorVerifier {
	cp := make([]byte, len(secret))
	copy(cp, secret)
	return &SandboxSimulatorVerifier{secret: cp}
}

func (v *SandboxSimulatorVerifier) Channel() string { return ChannelSandboxSimulator }

func (v *SandboxSimulatorVerifier) sign(raw []byte) string {
	mac := hmac.New(sha256.New, v.secret)
	mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}

// SignReceipt creates an HMAC-signed sandbox receipt token (format: base64url(payload).hex(hmac)).
func (v *SandboxSimulatorVerifier) SignReceipt(offerCode, billingPeriod, extSubID, extTxID, outcome string, issuedAt time.Time) (string, error) {
	if outcome == "" {
		outcome = SandboxOutcomeVerified
	}
	b, err := json.Marshal(sandboxReceiptPayload{
		OfferCode:              offerCode,
		BillingPeriod:          billingPeriod,
		ExternalSubscriptionID: extSubID,
		ExternalTxID:           extTxID,
		Outcome:                outcome,
		IssuedAtUnix:           issuedAt.UTC().Unix(),
	})
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(b)
	return encoded + "." + v.sign(b), nil
}

// SignWebhook computes the X-Billing-Signature header for sandbox webhook payloads.
func (v *SandboxSimulatorVerifier) SignWebhook(body []byte) string {
	return v.sign(body)
}

func (v *SandboxSimulatorVerifier) parseSignedReceipt(receipt string) (*sandboxReceiptPayload, error) {
	parts := strings.Split(strings.TrimSpace(receipt), ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, ErrInvalidReceipt
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, ErrInvalidReceipt
	}
	expected := v.sign(raw)
	if !hmac.Equal([]byte(strings.ToLower(parts[1])), []byte(expected)) {
		return nil, ErrInvalidReceipt
	}
	var p sandboxReceiptPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, ErrInvalidReceipt
	}
	return &p, nil
}

func (v *SandboxSimulatorVerifier) VerifyPurchase(_ context.Context, in VerifyInput) (*VerifiedPurchase, error) {
	p, err := v.parseSignedReceipt(in.Receipt)
	if err != nil {
		return nil, err
	}
	if p.OfferCode != in.OfferCode || p.ExternalSubscriptionID != in.ExternalSubscriptionID || p.ExternalTxID != in.ExternalTxID {
		return nil, fmt.Errorf("%w: receipt payload does not match request", ErrInvalidReceipt)
	}
	return v.buildVerified(p, in), nil
}

func (v *SandboxSimulatorVerifier) VerifyRestore(_ context.Context, in VerifyInput) (*VerifiedPurchase, error) {
	p, err := v.parseSignedReceipt(in.Receipt)
	if err != nil {
		return nil, err
	}
	if p.ExternalSubscriptionID != in.ExternalSubscriptionID {
		return nil, fmt.Errorf("%w: receipt subscription does not match request", ErrInvalidReceipt)
	}
	return v.buildVerified(p, in), nil
}

func (v *SandboxSimulatorVerifier) buildVerified(p *sandboxReceiptPayload, in VerifyInput) *VerifiedPurchase {
	issuedAt := time.Unix(p.IssuedAtUnix, 0).UTC()
	bp := p.BillingPeriod
	if bp == "" {
		bp = in.BillingPeriod
	}
	out := &VerifiedPurchase{
		Channel:                ChannelSandboxSimulator,
		OfferCode:              p.OfferCode,
		ExternalSubscriptionID: p.ExternalSubscriptionID,
		ExternalTxID:           p.ExternalTxID,
		IsSandbox:              true,
		AutoRenew:              true,
		PeriodStart:            issuedAt,
		PeriodEnd:              issuedAt.Add(periodDuration(bp)),
		OccurredAt:             issuedAt,
		ReceiptHash:            sha256Hex([]byte(in.Receipt)),
	}
	switch strings.ToUpper(p.Outcome) {
	case SandboxOutcomePending:
		out.Status = StatusPendingVerification
		out.AutoRenew = false
	case SandboxOutcomeRevoked:
		out.Status = StatusRevoked
		out.AutoRenew = false
	default:
		out.Status = StatusActive
	}
	return out
}

func (v *SandboxSimulatorVerifier) ParseWebhook(_ context.Context, headers http.Header, body []byte) (*ChannelEvent, error) {
	sig := strings.TrimSpace(headers.Get(HeaderWebhookSignature))
	if sig == "" || !hmac.Equal([]byte(strings.ToLower(sig)), []byte(v.sign(body))) {
		return nil, ErrInvalidReceipt
	}
	var raw struct {
		OfferCode              string     `json:"offer_code"`
		ExternalSubscriptionID string     `json:"external_subscription_id"`
		ExternalTxID           string     `json:"external_tx_id"`
		TxType                 string     `json:"tx_type"`
		PeriodStart            *time.Time `json:"period_start,omitempty"`
		PeriodEnd              *time.Time `json:"period_end,omitempty"`
		OccurredAt             time.Time  `json:"occurred_at"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("%w: invalid webhook JSON", ErrValidationFailed)
	}
	if strings.TrimSpace(raw.ExternalSubscriptionID) == "" || strings.TrimSpace(raw.ExternalTxID) == "" || raw.OccurredAt.IsZero() {
		return nil, fmt.Errorf("%w: external_subscription_id, external_tx_id, and occurred_at are required", ErrValidationFailed)
	}
	ev := &ChannelEvent{
		Channel:                ChannelSandboxSimulator,
		OfferCode:              strings.TrimSpace(raw.OfferCode),
		ExternalSubscriptionID: strings.TrimSpace(raw.ExternalSubscriptionID),
		ExternalTxID:           strings.TrimSpace(raw.ExternalTxID),
		TxType:                 strings.ToUpper(strings.TrimSpace(raw.TxType)),
		PeriodStart:            raw.PeriodStart,
		PeriodEnd:              raw.PeriodEnd,
		OccurredAt:             raw.OccurredAt.UTC(),
	}
	switch ev.TxType {
	case TxPurchase, TxRenewal:
		t := true
		ev.AutoRenew = &t
		ev.TargetSubStatus = StatusActive
		ev.TxStatus = TxStatusVerified
	case TxCancelRenewal:
		f := false
		ev.AutoRenew = &f
		ev.TargetSubStatus = StatusCancelScheduled
		ev.TxStatus = TxStatusVerified
	case TxRefund:
		f := false
		ev.AutoRenew = &f
		ev.TargetSubStatus = StatusRefunded
		ev.TxStatus = TxStatusRefunded
	case TxRevoke:
		f := false
		ev.AutoRenew = &f
		ev.TargetSubStatus = StatusRevoked
		ev.TxStatus = TxStatusRevoked
	default:
		return nil, fmt.Errorf("%w: unsupported tx_type %s", ErrValidationFailed, ev.TxType)
	}
	return ev, nil
}

// AppleAppStoreVerifier is the adapter placeholder for App Store Server API v2 (JWS verification).
// ponytail: returns ErrChannelNotConfigured until Apple Developer keys (.p8, issuer/key IDs) are provisioned.
// Upgrade path: verify JWS with Apple Root CA G3 and call GET /inApps/v1/subscriptions/{transactionId}.
type AppleAppStoreVerifier struct {
	configured bool
}

// NewAppleAppStoreVerifier constructs the Apple App Store adapter from config credentials.
func NewAppleAppStoreVerifier(cfg config.BillingConfig) *AppleAppStoreVerifier {
	ok := cfg.AppleIssuerID != "" && cfg.AppleKeyID != "" && cfg.ApplePrivateKey != ""
	return &AppleAppStoreVerifier{configured: ok}
}

func (a *AppleAppStoreVerifier) Channel() string { return ChannelAppleAppStore }

func (a *AppleAppStoreVerifier) VerifyPurchase(context.Context, VerifyInput) (*VerifiedPurchase, error) {
	return nil, ErrChannelNotConfigured
}

func (a *AppleAppStoreVerifier) VerifyRestore(context.Context, VerifyInput) (*VerifiedPurchase, error) {
	return nil, ErrChannelNotConfigured
}

func (a *AppleAppStoreVerifier) ParseWebhook(context.Context, http.Header, []byte) (*ChannelEvent, error) {
	return nil, ErrChannelNotConfigured
}

// GooglePlayVerifier is the adapter placeholder for Google Play Developer API (purchases.subscriptionsv2.get).
// ponytail: returns ErrChannelNotConfigured until Google Service Account JSON & package name are provisioned.
// Upgrade path: authenticate OAuth2 service account and verify RTDN Pub/Sub JWT + subscription status API.
type GooglePlayVerifier struct {
	configured bool
}

// NewGooglePlayVerifier constructs the Google Play adapter from config credentials.
func NewGooglePlayVerifier(cfg config.BillingConfig) *GooglePlayVerifier {
	ok := cfg.GoogleServiceAccount != "" && cfg.GooglePackageName != ""
	return &GooglePlayVerifier{configured: ok}
}

func (g *GooglePlayVerifier) Channel() string { return ChannelGooglePlay }

func (g *GooglePlayVerifier) VerifyPurchase(context.Context, VerifyInput) (*VerifiedPurchase, error) {
	return nil, ErrChannelNotConfigured
}

func (g *GooglePlayVerifier) VerifyRestore(context.Context, VerifyInput) (*VerifiedPurchase, error) {
	return nil, ErrChannelNotConfigured
}

func (g *GooglePlayVerifier) ParseWebhook(context.Context, http.Header, []byte) (*ChannelEvent, error) {
	return nil, ErrChannelNotConfigured
}
