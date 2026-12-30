package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"healthmata/internal/config"
	"healthmata/pkg/stripeutil"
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

// StripeBillingVerifier adapts Stripe PaymentIntents / Subscriptions (Credit/Debit Card) to BillingVerifier
// using stdlib net/http and shared Stripe-Signature HMAC-SHA256 verification (zero new dependencies).
type StripeBillingVerifier struct {
	secretKey     string
	webhookSecret string
	baseURL       string
	httpClient    *http.Client
	nowFn         func() time.Time
}

// NewStripeBillingVerifier constructs the Stripe adapter from shared PaymentConfig.
func NewStripeBillingVerifier(cfg config.PaymentConfig) *StripeBillingVerifier {
	base := strings.TrimRight(strings.TrimSpace(cfg.StripeAPIBaseURL), "/")
	if base == "" {
		base = config.DefaultStripeAPIBaseURL
	}
	return &StripeBillingVerifier{
		secretKey:     strings.TrimSpace(cfg.StripeSecretKey),
		webhookSecret: strings.TrimSpace(cfg.StripeWebhookSecret),
		baseURL:       base,
		httpClient:    &http.Client{Timeout: config.ConsultationStripeTimeout},
		nowFn:         func() time.Time { return time.Now().UTC() },
	}
}

func (s *StripeBillingVerifier) Channel() string { return ChannelStripe }

func (s *StripeBillingVerifier) fetchStripePaymentIntent(ctx context.Context, intentID string) (id string, status string, created int64, meta map[string]string, err error) {
	endpoint := s.baseURL + "/v1/payment_intents/" + url.PathEscape(intentID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "", 0, nil, err
	}
	req.SetBasicAuth(s.secretKey, "")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", "", 0, nil, fmt.Errorf("stripe verify payment_intent: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", 0, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", 0, nil, fmt.Errorf("%w: stripe returned status %d", ErrInvalidReceipt, resp.StatusCode)
	}
	var parsed struct {
		ID       string            `json:"id"`
		Status   string            `json:"status"`
		Created  int64             `json:"created"`
		Metadata map[string]string `json:"metadata"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.ID == "" {
		return "", "", 0, nil, ErrInvalidReceipt
	}
	return parsed.ID, parsed.Status, parsed.Created, parsed.Metadata, nil
}

func (s *StripeBillingVerifier) VerifyPurchase(ctx context.Context, in VerifyInput) (*VerifiedPurchase, error) {
	if s.secretKey == "" {
		return nil, ErrChannelNotConfigured
	}
	ref := strings.TrimSpace(in.Receipt)
	if ref == "" {
		ref = strings.TrimSpace(in.ExternalTxID)
	}
	if ref == "" {
		return nil, fmt.Errorf("%w: stripe payment_intent id is required", ErrInvalidReceipt)
	}
	if strings.HasPrefix(ref, "sub_") {
		return s.verifySubscription(ctx, ref, in)
	}
	if !strings.HasPrefix(ref, "pi_") {
		return nil, fmt.Errorf("%w: unsupported stripe receipt reference", ErrInvalidReceipt)
	}

	piID, status, created, meta, err := s.fetchStripePaymentIntent(ctx, ref)
	if err != nil {
		return nil, err
	}
	if status != "succeeded" {
		return nil, fmt.Errorf("%w: payment_intent status is %s", ErrInvalidReceipt, status)
	}

	offerCode := strings.TrimSpace(meta["offer_code"])
	if offerCode == "" {
		offerCode = strings.TrimSpace(in.OfferCode)
	}
	extSubID := strings.TrimSpace(in.ExternalSubscriptionID)
	if extSubID == "" {
		extSubID = strings.TrimSpace(meta["subscription_id"])
	}
	if extSubID == "" {
		extSubID = piID
	}
	occurredAt := s.nowFn()
	if created > 0 {
		occurredAt = time.Unix(created, 0).UTC()
	}
	return &VerifiedPurchase{
		Channel:                ChannelStripe,
		OfferCode:              offerCode,
		ExternalSubscriptionID: extSubID,
		ExternalTxID:           piID,
		IsSandbox:              false,
		Status:                 StatusActive,
		AutoRenew:              false,
		PeriodStart:            occurredAt,
		PeriodEnd:              occurredAt.Add(periodDuration(in.BillingPeriod)),
		OccurredAt:             occurredAt,
		ReceiptHash:            sha256Hex([]byte(ref)),
	}, nil
}

func (s *StripeBillingVerifier) verifySubscription(ctx context.Context, subID string, in VerifyInput) (*VerifiedPurchase, error) {
	endpoint := s.baseURL + "/v1/subscriptions/" + url.PathEscape(subID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(s.secretKey, "")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("stripe verify subscription: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: stripe returned status %d", ErrInvalidReceipt, resp.StatusCode)
	}
	var parsed struct {
		ID                 string            `json:"id"`
		Status             string            `json:"status"`
		CancelAtPeriodEnd  bool              `json:"cancel_at_period_end"`
		CurrentPeriodStart int64             `json:"current_period_start"`
		CurrentPeriodEnd   int64             `json:"current_period_end"`
		LatestInvoice      string            `json:"latest_invoice"`
		Metadata           map[string]string `json:"metadata"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.ID == "" {
		return nil, ErrInvalidReceipt
	}
	if parsed.Status != "active" && parsed.Status != "trialing" {
		return nil, fmt.Errorf("%w: subscription status is %s", ErrInvalidReceipt, parsed.Status)
	}
	offerCode := strings.TrimSpace(parsed.Metadata["offer_code"])
	if offerCode == "" {
		offerCode = strings.TrimSpace(in.OfferCode)
	}
	extTxID := strings.TrimSpace(in.ExternalTxID)
	if extTxID == "" {
		extTxID = parsed.LatestInvoice
	}
	if extTxID == "" {
		extTxID = parsed.ID
	}
	start := s.nowFn()
	if parsed.CurrentPeriodStart > 0 {
		start = time.Unix(parsed.CurrentPeriodStart, 0).UTC()
	}
	end := start.Add(periodDuration(in.BillingPeriod))
	if parsed.CurrentPeriodEnd > 0 {
		end = time.Unix(parsed.CurrentPeriodEnd, 0).UTC()
	}
	return &VerifiedPurchase{
		Channel:                ChannelStripe,
		OfferCode:              offerCode,
		ExternalSubscriptionID: parsed.ID,
		ExternalTxID:           extTxID,
		IsSandbox:              false,
		Status:                 StatusActive,
		AutoRenew:              !parsed.CancelAtPeriodEnd,
		PeriodStart:            start,
		PeriodEnd:              end,
		OccurredAt:             start,
		ReceiptHash:            sha256Hex([]byte(subID)),
	}, nil
}

func (s *StripeBillingVerifier) VerifyRestore(ctx context.Context, in VerifyInput) (*VerifiedPurchase, error) {
	return s.VerifyPurchase(ctx, in)
}

func (s *StripeBillingVerifier) ParseWebhook(_ context.Context, headers http.Header, body []byte) (*ChannelEvent, error) {
	if s.webhookSecret == "" {
		return nil, ErrChannelNotConfigured
	}
	if err := stripeutil.VerifySignature(body, headers.Get("Stripe-Signature"), s.webhookSecret, s.nowFn(), stripeutil.DefaultWebhookTolerance); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidReceipt, err)
	}
	var raw struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Created int64  `json:"created"`
		Data    struct {
			Object struct {
				ID            string            `json:"id"`
				Subscription  string            `json:"subscription"`
				PaymentIntent string            `json:"payment_intent"`
				PeriodStart   int64             `json:"period_start"`
				PeriodEnd     int64             `json:"period_end"`
				Metadata      map[string]string `json:"metadata"`
			} `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("%w: invalid stripe webhook JSON", ErrValidationFailed)
	}
	obj := raw.Data.Object
	occurredAt := s.nowFn()
	if raw.Created > 0 {
		occurredAt = time.Unix(raw.Created, 0).UTC()
	}
	extSubID := strings.TrimSpace(obj.Subscription)
	if extSubID == "" {
		extSubID = strings.TrimSpace(obj.Metadata["subscription_id"])
	}
	if extSubID == "" {
		extSubID = strings.TrimSpace(obj.PaymentIntent)
	}
	if extSubID == "" {
		extSubID = strings.TrimSpace(obj.ID)
	}
	extTxID := strings.TrimSpace(raw.ID)
	if extTxID == "" {
		extTxID = strings.TrimSpace(obj.ID)
	}
	ev := &ChannelEvent{
		Channel:                ChannelStripe,
		OfferCode:              strings.TrimSpace(obj.Metadata["offer_code"]),
		ExternalSubscriptionID: extSubID,
		ExternalTxID:           extTxID,
		OccurredAt:             occurredAt,
	}
	if obj.PeriodStart > 0 {
		ps := time.Unix(obj.PeriodStart, 0).UTC()
		ev.PeriodStart = &ps
	}
	if obj.PeriodEnd > 0 {
		pe := time.Unix(obj.PeriodEnd, 0).UTC()
		ev.PeriodEnd = &pe
	}
	switch raw.Type {
	case "payment_intent.succeeded":
		f := false
		ev.TxType = TxPurchase
		ev.AutoRenew = &f
		ev.TargetSubStatus = StatusActive
		ev.TxStatus = TxStatusVerified
	case "invoice.paid":
		t := true
		ev.TxType = TxRenewal
		ev.AutoRenew = &t
		ev.TargetSubStatus = StatusActive
		ev.TxStatus = TxStatusVerified
	case "charge.refunded":
		f := false
		ev.TxType = TxRefund
		ev.AutoRenew = &f
		ev.TargetSubStatus = StatusRefunded
		ev.TxStatus = TxStatusRefunded
	case "customer.subscription.deleted":
		f := false
		ev.TxType = TxRevoke
		ev.AutoRenew = &f
		ev.TargetSubStatus = StatusExpired
		ev.TxStatus = TxStatusRevoked
	default:
		return nil, fmt.Errorf("%w: unsupported stripe event %s", ErrValidationFailed, raw.Type)
	}
	return ev, nil
}
