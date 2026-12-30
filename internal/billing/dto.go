package billing

import "time"

// OfferItem is the localized catalog representation rendered on s35.
type OfferItem struct {
	OfferID       string   `json:"offer_id"`
	Code          string   `json:"code"`
	BillingPeriod string   `json:"billing_period"`
	PriceMinor    int64    `json:"price_minor"`
	Currency      string   `json:"currency"`
	Title         string   `json:"title"`
	Features      []string `json:"features"`
	FeatureCodes  []string `json:"feature_codes"`
	Version       int      `json:"version"`
}

// OffersResponse is returned by GET /api/v1/billing/offers (s35).
type OffersResponse struct {
	CatalogAvailable bool        `json:"catalog_available"`
	Locale           string      `json:"locale"`
	Items            []OfferItem `json:"items"`
	CoreNotice       string      `json:"core_notice"`
}

// SubscriptionView exposes subscription lifecycle metadata safely (never raw receipt).
type SubscriptionView struct {
	SubscriptionID         string     `json:"subscription_id"`
	BeneficiaryProfileID   *string    `json:"beneficiary_profile_id,omitempty"`
	OfferCode              string     `json:"offer_code"`
	Channel                string     `json:"channel"`
	ExternalSubscriptionID string     `json:"external_subscription_id"`
	IsSandbox              bool       `json:"is_sandbox"`
	Status                 string     `json:"status"`
	AutoRenew              bool       `json:"auto_renew"`
	CurrentPeriodStart     *time.Time `json:"current_period_start,omitempty"`
	CurrentPeriodEnd       *time.Time `json:"current_period_end,omitempty"`
	Version                int        `json:"version"`
	UpdatedAt              time.Time  `json:"updated_at"`
}

// EntitlementResponse is returned by GET /api/v1/billing/entitlement (s35/s36/Flow 12).
type EntitlementResponse struct {
	HasActivePlus   bool              `json:"has_active_plus"`
	EffectiveStatus string            `json:"effective_status"`
	FeatureCodes    []string          `json:"feature_codes"`
	Subscription    *SubscriptionView `json:"subscription,omitempty"`
	ServerTime      time.Time         `json:"server_time"`
}

// SandboxCheckoutRequest generates an HMAC-signed receipt token when BILLING_ENABLE_SANDBOX_SIMULATOR=true.
type SandboxCheckoutRequest struct {
	OfferCode              string `json:"offer_code"`
	ExternalSubscriptionID string `json:"external_subscription_id,omitempty"`
	ExternalTxID           string `json:"external_tx_id,omitempty"`
	Outcome                string `json:"outcome,omitempty"` // VERIFIED (default), PENDING, REVOKED
}

// SandboxCheckoutResponse simulates native checkout sheet output for FE/Postman integration testing.
type SandboxCheckoutResponse struct {
	Channel                string    `json:"channel"`
	OfferCode              string    `json:"offer_code"`
	OfferVersion           int       `json:"offer_version"`
	ExternalSubscriptionID string    `json:"external_subscription_id"`
	ExternalTxID           string    `json:"external_tx_id"`
	Outcome                string    `json:"outcome"`
	Receipt                string    `json:"receipt"`
	ExpiresHint            time.Time `json:"expires_hint"`
}

// VerifyPurchaseRequest is sent to POST /api/v1/billing/purchases/verify (s35-checkout -> s36).
type VerifyPurchaseRequest struct {
	BeneficiaryProfileID   string `json:"beneficiary_profile_id"`
	OfferCode              string `json:"offer_code"`
	OfferVersion           int    `json:"offer_version"`
	Channel                string `json:"channel"`
	Receipt                string `json:"receipt"`
	ExternalSubscriptionID string `json:"external_subscription_id"`
	ExternalTxID           string `json:"external_tx_id"`
}

// PurchaseActionResponse wraps verified/pending purchase & cancel-renewal results.
type PurchaseActionResponse struct {
	OperationID  string           `json:"operation_id"`
	Entitlement  EntitlementResponse `json:"entitlement"`
	Subscription SubscriptionView `json:"subscription"`
}

// CancelRenewalRequest is sent to POST /api/v1/billing/subscriptions/cancel-renewal (s36 + cancelRenewal).
type CancelRenewalRequest struct {
	ExpectedVersion int `json:"expected_version"`
}

// RestorePurchaseRequest is sent to POST /api/v1/billing/purchases/restore (s36-restore).
type RestorePurchaseRequest struct {
	BeneficiaryProfileID   string `json:"beneficiary_profile_id,omitempty"`
	Channel                string `json:"channel"`
	Receipt                string `json:"receipt"`
	ExternalSubscriptionID string `json:"external_subscription_id"`
}

// RestorePurchaseResponse returns one of the 4 explicit restore outcomes mandated by HM-FLOW-13.
type RestorePurchaseResponse struct {
	Result       string            `json:"result"` // RESTORED, NO_VALID_PURCHASE, BINDING_CONFLICT, PENDING_VERIFICATION
	Entitlement  EntitlementResponse `json:"entitlement"`
	Subscription *SubscriptionView `json:"subscription,omitempty"`
}

// ReconcileRequest is used by FINANCE role on ops06 (POST /api/v1/billing/ops/reconcile).
type ReconcileRequest struct {
	SubscriptionID  string `json:"subscription_id"`
	TargetStatus    string `json:"target_status"` // ACTIVE, REFUNDED, PENDING_VERIFICATION
	Note            string `json:"note"`
	ExpectedVersion int    `json:"expected_version"`
}

// TransactionListResponse is returned by GET /api/v1/billing/transactions.
type TransactionListResponse struct {
	Items []Transaction `json:"items"`
}

// WebhookResponse summarizes webhook event processing for store callbacks.
type WebhookResponse struct {
	EventType string `json:"event_type"`
	Result    string `json:"result"` // PROCESSED, IGNORED_STALE, IGNORED_DUPLICATE
}

func toSubscriptionView(s Subscription, nowUTC time.Time) SubscriptionView {
	eff, _ := EffectiveStatus(&s, nowUTC)
	return SubscriptionView{
		SubscriptionID:         s.ID,
		BeneficiaryProfileID:   s.BeneficiaryProfileID,
		OfferCode:              s.OfferCode,
		Channel:                s.Channel,
		ExternalSubscriptionID: s.ExternalSubscriptionID,
		IsSandbox:              s.IsSandbox,
		Status:                 eff,
		AutoRenew:              s.AutoRenew,
		CurrentPeriodStart:     s.CurrentPeriodStart,
		CurrentPeriodEnd:       s.CurrentPeriodEnd,
		Version:                s.Version,
		UpdatedAt:              s.UpdatedAt,
	}
}
