package consultation

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"healthmata/internal/config"
	"healthmata/pkg/stripeutil"
)

// CheckoutInput carries server-authoritative amount & reference for creating a payment intent.
type CheckoutInput struct {
	ReferenceCode string
	AmountMinor   int64
	Currency      string
	BookingCode   string
}

// CheckoutInstruction is returned by a PaymentGateway adapter to the mobile client.
type CheckoutInstruction struct {
	ActionType   string
	ExternalTxID string
	ClientSecret string
}

// RefundInput carries server-authoritative refund parameters sent to a PaymentGateway adapter.
type RefundInput struct {
	ReferenceCode        string
	PaymentIntentID      string
	BookingID            string
	AmountMinor          int64
}

// RefundOutput is returned by a PaymentGateway adapter after submitting a refund.
type RefundOutput struct {
	ExternalTxID string
	Status       string // PENDING, PROCESSING, VERIFIED
}

// PaymentWebhookEvent is a verified Stripe webhook payload normalized for the repository.
type PaymentWebhookEvent struct {
	EventType       string
	ReferenceCode   string
	ExternalTxID    string
	PaymentIntentID string
	AmountMinor     int64
	RefundStatus    string
}

// PaymentGateway abstracts Credit/Debit Card payment (Stripe) and local/staging sandbox simulation.
type PaymentGateway interface {
	Name() string
	IsSandbox() bool
	CreateCheckout(ctx context.Context, in CheckoutInput) (*CheckoutInstruction, error)
	CreateRefund(ctx context.Context, in RefundInput) (*RefundOutput, error)
	ParseWebhook(ctx context.Context, headers http.Header, body []byte) (*PaymentWebhookEvent, error)
}

// SandboxGateway simulates checkout without external keys when PAYMENT_GATEWAY=SANDBOX.
type SandboxGateway struct{}

// NewSandboxGateway constructs the sandbox payment gateway adapter.
func NewSandboxGateway() *SandboxGateway { return &SandboxGateway{} }

func (s *SandboxGateway) Name() string    { return config.DefaultPaymentGateway }
func (s *SandboxGateway) IsSandbox() bool { return true }

func (s *SandboxGateway) CreateCheckout(_ context.Context, in CheckoutInput) (*CheckoutInstruction, error) {
	return &CheckoutInstruction{
		ActionType:   ActionTypeSandbox,
		ExternalTxID: "pi_sbx_" + strings.ToLower(in.ReferenceCode),
	}, nil
}

func (s *SandboxGateway) CreateRefund(_ context.Context, in RefundInput) (*RefundOutput, error) {
	return &RefundOutput{
		ExternalTxID: "re_sbx_" + strings.ToLower(in.ReferenceCode),
		Status:       TxStatusVerified,
	}, nil
}

func (s *SandboxGateway) ParseWebhook(context.Context, http.Header, []byte) (*PaymentWebhookEvent, error) {
	return nil, ErrGatewayUnconfigured
}

// StripeGateway calls Stripe PaymentIntents & Refunds REST APIs using stdlib net/http (zero new dependencies)
// and verifies Stripe-Signature HMAC-SHA256 webhooks with a 5-minute replay-attack window.
type StripeGateway struct {
	secretKey     string
	webhookSecret string
	baseURL       string
	httpClient    *http.Client
	nowFn         func() time.Time
}

// NewStripeGateway constructs the Stripe adapter from shared PaymentConfig.
func NewStripeGateway(cfg config.PaymentConfig) *StripeGateway {
	base := strings.TrimRight(strings.TrimSpace(cfg.StripeAPIBaseURL), "/")
	if base == "" {
		base = config.DefaultStripeAPIBaseURL
	}
	return &StripeGateway{
		secretKey:     strings.TrimSpace(cfg.StripeSecretKey),
		webhookSecret: strings.TrimSpace(cfg.StripeWebhookSecret),
		baseURL:       base,
		httpClient:    &http.Client{Timeout: config.ConsultationStripeTimeout},
		nowFn:         func() time.Time { return time.Now().UTC() },
	}
}

func (g *StripeGateway) Name() string    { return config.PaymentGatewayStripe }
func (g *StripeGateway) IsSandbox() bool { return false }

func (g *StripeGateway) CreateCheckout(ctx context.Context, in CheckoutInput) (*CheckoutInstruction, error) {
	if g.secretKey == "" {
		return nil, ErrGatewayUnconfigured
	}
	form := url.Values{}
	form.Set("amount", strconv.FormatInt(in.AmountMinor, 10))
	form.Set("currency", strings.ToLower(in.Currency))
	form.Set("payment_method_types[]", "card")
	form.Set("metadata[reference_code]", in.ReferenceCode)
	form.Set("metadata[booking_code]", in.BookingCode)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+"/v1/payment_intents", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(g.secretKey, "")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Idempotency-Key", in.ReferenceCode)

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("stripe create payment intent: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("stripe returned status %d", resp.StatusCode)
	}
	var parsed struct {
		ID           string `json:"id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.ID == "" || parsed.ClientSecret == "" {
		return nil, fmt.Errorf("stripe response missing payment_intent id or client_secret")
	}
	return &CheckoutInstruction{
		ActionType:   ActionTypeStripePaymentSheet,
		ExternalTxID: parsed.ID,
		ClientSecret: parsed.ClientSecret,
	}, nil
}

func (g *StripeGateway) CreateRefund(ctx context.Context, in RefundInput) (*RefundOutput, error) {
	if g.secretKey == "" {
		return nil, ErrGatewayUnconfigured
	}
	if strings.TrimSpace(in.PaymentIntentID) == "" {
		return nil, fmt.Errorf("%w: missing payment_intent id for refund", ErrValidationFailed)
	}
	form := url.Values{}
	form.Set("payment_intent", strings.TrimSpace(in.PaymentIntentID))
	if in.AmountMinor > 0 {
		form.Set("amount", strconv.FormatInt(in.AmountMinor, 10))
	}
	if strings.TrimSpace(in.BookingID) != "" {
		form.Set("metadata[booking_id]", in.BookingID)
	}
	form.Set("metadata[refund_ref]", in.ReferenceCode)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+"/v1/refunds", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(g.secretKey, "")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Idempotency-Key", in.ReferenceCode)

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("stripe create refund: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("stripe refund returned status %d", resp.StatusCode)
	}
	var parsed struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.ID == "" {
		return nil, fmt.Errorf("stripe refund response missing id")
	}
	st := TxStatusProcessing
	switch strings.ToLower(parsed.Status) {
	case "succeeded":
		st = TxStatusVerified
	case "failed", "canceled":
		st = TxStatusFailed
	case "pending":
		st = TxStatusPending
	}
	return &RefundOutput{
		ExternalTxID: parsed.ID,
		Status:       st,
	}, nil
}

func (g *StripeGateway) ParseWebhook(_ context.Context, headers http.Header, body []byte) (*PaymentWebhookEvent, error) {
	if g.webhookSecret == "" {
		return nil, ErrGatewayUnconfigured
	}
	if err := stripeutil.VerifySignature(body, headers.Get(HeaderStripeSig), g.webhookSecret, g.nowFn(), stripeutil.DefaultWebhookTolerance); err != nil {
		return nil, ErrInvalidSignature
	}
	var ev struct {
		Type string `json:"type"`
		Data struct {
			Object struct {
				ID            string            `json:"id"`
				PaymentIntent string            `json:"payment_intent"`
				Amount        int64             `json:"amount"`
				Status        string            `json:"status"`
				Metadata      map[string]string `json:"metadata"`
			} `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &ev); err != nil {
		return nil, fmt.Errorf("%w: invalid stripe webhook payload", ErrValidationFailed)
	}
	obj := ev.Data.Object
	ref := strings.TrimSpace(obj.Metadata["reference_code"])
	if ref == "" {
		ref = strings.TrimSpace(obj.Metadata["refund_ref"])
	}
	piID := strings.TrimSpace(obj.PaymentIntent)
	if piID == "" && ev.Type == StripeEventPaymentIntentSucceeded {
		piID = obj.ID
	}
	return &PaymentWebhookEvent{
		EventType:       ev.Type,
		ReferenceCode:   ref,
		ExternalTxID:    obj.ID,
		PaymentIntentID: piID,
		AmountMinor:     obj.Amount,
		RefundStatus:    strings.ToLower(strings.TrimSpace(obj.Status)),
	}, nil
}

// NewPaymentGateway selects the active gateway from config.PaymentConfig.
func NewPaymentGateway(cfg config.PaymentConfig) PaymentGateway {
	if strings.EqualFold(cfg.Gateway, config.PaymentGatewayStripe) {
		return NewStripeGateway(cfg)
	}
	return NewSandboxGateway()
}
