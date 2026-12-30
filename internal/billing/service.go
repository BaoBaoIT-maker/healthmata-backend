package billing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
	"healthmata/pkg/locale"
)

// Service defines business operations for Flow 13 (Family Plus).
type Service interface {
	EntitlementChecker

	ListOffers(ctx context.Context, loc string) (*OffersResponse, error)
	GetEntitlement(ctx context.Context, actorID string) (*EntitlementResponse, error)
	IssueSandboxCheckoutToken(ctx context.Context, actorID string, req SandboxCheckoutRequest) (*SandboxCheckoutResponse, error)
	VerifyPurchase(ctx context.Context, actorID, idempotencyKey string, req VerifyPurchaseRequest) (*PurchaseActionResponse, error)
	CancelRenewal(ctx context.Context, actorID, idempotencyKey string, req CancelRenewalRequest) (*PurchaseActionResponse, error)
	RestorePurchase(ctx context.Context, actorID string, req RestorePurchaseRequest) (*RestorePurchaseResponse, error)
	HandleWebhook(ctx context.Context, channel string, headers http.Header, body []byte) (*WebhookResponse, error)
	ReconcileSubscription(ctx context.Context, financeActorID string, req ReconcileRequest) (*SubscriptionView, error)
	ListTransactions(ctx context.Context, actorID string, limit int) (*TransactionListResponse, error)
	ListOpsTransactions(ctx context.Context, isSandbox *bool, limit int) (*TransactionListResponse, error)
}

type serviceImpl struct {
	repo     Repository
	author   authz.ProfileAuthorizer
	registry *VerifierRegistry
	sandbox  *SandboxSimulatorVerifier
	nowFn    func() time.Time
}

// NewService constructs a billing Service.
func NewService(repo Repository, author authz.ProfileAuthorizer, registry *VerifierRegistry, sandbox *SandboxSimulatorVerifier) Service {
	return &serviceImpl{
		repo:     repo,
		author:   author,
		registry: registry,
		sandbox:  sandbox,
		nowFn:    func() time.Time { return time.Now().UTC() },
	}
}

func mapAuthzError(err error) error {
	switch {
	case errors.Is(err, authz.ErrAuthRequired):
		return ErrAuthRequired
	case errors.Is(err, authz.ErrInvalidProfileID), errors.Is(err, authz.ErrProfileNotFound):
		return ErrNotFound
	case errors.Is(err, authz.ErrProfileForbidden):
		return ErrAccessDenied
	default:
		return err
	}
}

func validateKey(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > config.MaxIdempotencyKeyLength {
		return "", fmt.Errorf("%w: Idempotency-Key exceeds %d characters", ErrValidationFailed, config.MaxIdempotencyKeyLength)
	}
	return trimmed, nil
}

func hashPayload(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (s *serviceImpl) HasFeature(ctx context.Context, accountID, featureCode string) (bool, error) {
	if strings.TrimSpace(accountID) == "" || strings.TrimSpace(featureCode) == "" {
		return false, nil
	}
	return s.repo.HasActiveFeature(ctx, accountID, featureCode, s.nowFn())
}

func (s *serviceImpl) ListOffers(ctx context.Context, loc string) (*OffersResponse, error) {
	normLoc := locale.Normalize(loc)
	offers, err := s.repo.ListActiveOffers(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]OfferItem, 0, len(offers))
	for _, o := range offers {
		title := o.TitleI18n[normLoc]
		if title == "" {
			title = o.TitleI18n[locale.LocaleVI]
		}
		features := o.FeaturesI18n[normLoc]
		if len(features) == 0 {
			features = o.FeaturesI18n[locale.LocaleVI]
		}
		items = append(items, OfferItem{
			OfferID:       o.ID,
			Code:          o.Code,
			BillingPeriod: o.BillingPeriod,
			PriceMinor:    o.PriceMinor,
			Currency:      o.Currency,
			Title:         title,
			Features:      features,
			FeatureCodes:  o.FeatureCodes,
			Version:       o.Version,
		})
	}
	notice := CoreFeaturesNoticeVI
	if normLoc == locale.LocaleEN {
		notice = CoreFeaturesNoticeEN
	}
	return &OffersResponse{
		CatalogAvailable: len(items) > 0,
		Locale:           normLoc,
		Items:            items,
		CoreNotice:       notice,
	}, nil
}

func (s *serviceImpl) GetEntitlement(ctx context.Context, actorID string) (*EntitlementResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	sub, err := s.repo.GetLatestSubscriptionByPayer(ctx, actorID)
	if err != nil {
		return nil, err
	}
	ent := buildEntitlement(sub, s.nowFn())
	return &ent, nil
}

func (s *serviceImpl) IssueSandboxCheckoutToken(ctx context.Context, actorID string, req SandboxCheckoutRequest) (*SandboxCheckoutResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	if s.sandbox == nil {
		return nil, ErrChannelNotConfigured
	}
	offer, err := s.repo.GetOfferByCode(ctx, req.OfferCode)
	if err != nil || !offer.IsActive {
		return nil, ErrNotFound
	}
	outcome := strings.ToUpper(strings.TrimSpace(req.Outcome))
	if outcome == "" {
		outcome = SandboxOutcomeVerified
	}
	if outcome != SandboxOutcomeVerified && outcome != SandboxOutcomePending && outcome != SandboxOutcomeRevoked {
		return nil, fmt.Errorf("%w: outcome must be VERIFIED, PENDING, or REVOKED", ErrValidationFailed)
	}
	extSubID := strings.TrimSpace(req.ExternalSubscriptionID)
	if extSubID == "" {
		extSubID = "SUB-SBX-" + strings.ToUpper(id.NewUUID()[:8])
	}
	extTxID := strings.TrimSpace(req.ExternalTxID)
	if extTxID == "" {
		extTxID = "TX-SBX-" + strings.ToUpper(id.NewUUID()[:8])
	}
	nowUTC := s.nowFn()
	receipt, err := s.sandbox.SignReceipt(offer.Code, offer.BillingPeriod, extSubID, extTxID, outcome, nowUTC)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInternalError, err)
	}
	return &SandboxCheckoutResponse{
		Channel:                ChannelSandboxSimulator,
		OfferCode:              offer.Code,
		OfferVersion:           offer.Version,
		ExternalSubscriptionID: extSubID,
		ExternalTxID:           extTxID,
		Outcome:                outcome,
		Receipt:                receipt,
		ExpiresHint:            nowUTC.Add(periodDuration(offer.BillingPeriod)),
	}, nil
}

func (s *serviceImpl) VerifyPurchase(ctx context.Context, actorID, idempotencyKey string, req VerifyPurchaseRequest) (*PurchaseActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	key, err := validateKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	channel := strings.ToUpper(strings.TrimSpace(req.Channel))
	if !IsValidChannel(channel) {
		return nil, fmt.Errorf("%w: invalid billing channel", ErrValidationFailed)
	}
	if strings.TrimSpace(req.Receipt) == "" || len(req.Receipt) > config.BillingMaxReceiptLen {
		return nil, fmt.Errorf("%w: receipt is required and bounded", ErrValidationFailed)
	}
	if strings.TrimSpace(req.ExternalSubscriptionID) == "" || len(req.ExternalSubscriptionID) > config.BillingMaxExternalIDLen {
		return nil, fmt.Errorf("%w: external_subscription_id is required", ErrValidationFailed)
	}
	if strings.TrimSpace(req.ExternalTxID) == "" || len(req.ExternalTxID) > config.BillingMaxExternalIDLen {
		return nil, fmt.Errorf("%w: external_tx_id is required", ErrValidationFailed)
	}

	// Owner-only beneficiary gate (TC 13-01): caregivers viewing someone else's profile cannot buy under that profile.
	beneficiaryID := ""
	if strings.TrimSpace(req.BeneficiaryProfileID) != "" {
		access, err := s.author.AuthorizeProfileScope(ctx, actorID, strings.TrimSpace(req.BeneficiaryProfileID), authz.ScopeOwnerOnly)
		if err != nil {
			return nil, mapAuthzError(err)
		}
		beneficiaryID = access.ProfileID
	}

	offer, err := s.repo.GetOfferByCode(ctx, req.OfferCode)
	if err != nil || !offer.IsActive {
		return nil, ErrNotFound
	}
	if req.OfferVersion > 0 && offer.Version != req.OfferVersion {
		return nil, ErrOfferChanged
	}

	verifier, err := s.registry.Get(channel)
	if err != nil {
		return nil, err
	}
	nowUTC := s.nowFn()
	verified, err := verifier.VerifyPurchase(ctx, VerifyInput{
		OfferCode:              offer.Code,
		Receipt:                req.Receipt,
		ExternalSubscriptionID: strings.TrimSpace(req.ExternalSubscriptionID),
		ExternalTxID:           strings.TrimSpace(req.ExternalTxID),
		BillingPeriod:          offer.BillingPeriod,
		NowUTC:                 nowUTC,
	})
	if err != nil {
		return nil, err
	}

	payloadHash := hashPayload(struct {
		Action                 string `json:"action"`
		BeneficiaryProfileID   string `json:"beneficiary_profile_id"`
		OfferCode              string `json:"offer_code"`
		Channel                string `json:"channel"`
		ExternalSubscriptionID string `json:"external_subscription_id"`
		ExternalTxID           string `json:"external_tx_id"`
	}{CommandVerifyPurchase, beneficiaryID, offer.Code, channel, verified.ExternalSubscriptionID, verified.ExternalTxID})

	resp, _, err := s.repo.UpsertVerifiedPurchaseTx(ctx, actorID, beneficiaryID, *offer, *verified, false, key, payloadHash, nowUTC)
	return resp, err
}

func (s *serviceImpl) CancelRenewal(ctx context.Context, actorID, idempotencyKey string, req CancelRenewalRequest) (*PurchaseActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	key, err := validateKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	if req.ExpectedVersion < 1 {
		return nil, fmt.Errorf("%w: expected_version must be >= 1", ErrValidationFailed)
	}
	payloadHash := hashPayload(struct {
		Action          string `json:"action"`
		ExpectedVersion int    `json:"expected_version"`
	}{CommandCancelRenewal, req.ExpectedVersion})
	return s.repo.CancelRenewalTx(ctx, actorID, req.ExpectedVersion, key, payloadHash, s.nowFn())
}

func (s *serviceImpl) RestorePurchase(ctx context.Context, actorID string, req RestorePurchaseRequest) (*RestorePurchaseResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	channel := strings.ToUpper(strings.TrimSpace(req.Channel))
	if !IsValidChannel(channel) {
		return nil, fmt.Errorf("%w: invalid billing channel", ErrValidationFailed)
	}
	beneficiaryID := ""
	if strings.TrimSpace(req.BeneficiaryProfileID) != "" {
		access, err := s.author.AuthorizeProfileScope(ctx, actorID, strings.TrimSpace(req.BeneficiaryProfileID), authz.ScopeOwnerOnly)
		if err != nil {
			return nil, mapAuthzError(err)
		}
		beneficiaryID = access.ProfileID
	}

	verifier, err := s.registry.Get(channel)
	if err != nil {
		return nil, err
	}
	nowUTC := s.nowFn()
	if strings.TrimSpace(req.Receipt) == "" || strings.TrimSpace(req.ExternalSubscriptionID) == "" {
		ent, err := s.GetEntitlement(ctx, actorID)
		if err != nil {
			return nil, err
		}
		return &RestorePurchaseResponse{Result: RestoreResultNoValidPurchase, Entitlement: *ent}, nil
	}

	verified, err := verifier.VerifyRestore(ctx, VerifyInput{
		Receipt:                req.Receipt,
		ExternalSubscriptionID: strings.TrimSpace(req.ExternalSubscriptionID),
		NowUTC:                 nowUTC,
	})
	if err != nil {
		if errors.Is(err, ErrInvalidReceipt) {
			ent, _ := s.GetEntitlement(ctx, actorID)
			out := EntitlementResponse{EffectiveStatus: StatusFree, FeatureCodes: []string{}, ServerTime: nowUTC}
			if ent != nil {
				out = *ent
			}
			return &RestorePurchaseResponse{Result: RestoreResultNoValidPurchase, Entitlement: out}, nil
		}
		return nil, err
	}
	if verified.Status == StatusRevoked || verified.Status == StatusRefunded {
		ent, _ := s.GetEntitlement(ctx, actorID)
		out := EntitlementResponse{EffectiveStatus: StatusFree, FeatureCodes: []string{}, ServerTime: nowUTC}
		if ent != nil {
			out = *ent
		}
		return &RestorePurchaseResponse{Result: RestoreResultNoValidPurchase, Entitlement: out}, nil
	}

	offer, err := s.repo.GetOfferByCode(ctx, verified.OfferCode)
	if err != nil {
		ent, _ := s.GetEntitlement(ctx, actorID)
		return &RestorePurchaseResponse{Result: RestoreResultNoValidPurchase, Entitlement: *ent}, nil
	}

	resp, _, err := s.repo.UpsertVerifiedPurchaseTx(ctx, actorID, beneficiaryID, *offer, *verified, true, "", "", nowUTC)
	if err != nil {
		if errors.Is(err, ErrBindingConflict) {
			ent, _ := s.GetEntitlement(ctx, actorID)
			out := EntitlementResponse{EffectiveStatus: StatusFree, FeatureCodes: []string{}, ServerTime: nowUTC}
			if ent != nil {
				out = *ent
			}
			return &RestorePurchaseResponse{Result: RestoreResultBindingConflict, Entitlement: out}, nil
		}
		return nil, err
	}
	outcome := RestoreResultRestored
	if resp.Subscription.Status == StatusPendingVerification {
		outcome = RestoreResultPendingVerification
	}
	return &RestorePurchaseResponse{
		Result:       outcome,
		Entitlement:  resp.Entitlement,
		Subscription: &resp.Subscription,
	}, nil
}

func (s *serviceImpl) HandleWebhook(ctx context.Context, channel string, headers http.Header, body []byte) (*WebhookResponse, error) {
	ch := strings.ToUpper(strings.TrimSpace(channel))
	if !IsValidChannel(ch) {
		return nil, fmt.Errorf("%w: unsupported webhook channel", ErrValidationFailed)
	}
	verifier, err := s.registry.Get(ch)
	if err != nil {
		return nil, err
	}
	ev, err := verifier.ParseWebhook(ctx, headers, body)
	if err != nil {
		return nil, err
	}
	result, err := s.repo.ApplyWebhookEventTx(ctx, *ev, s.nowFn())
	if err != nil {
		return nil, err
	}
	return &WebhookResponse{EventType: ev.TxType, Result: result}, nil
}

func (s *serviceImpl) ReconcileSubscription(ctx context.Context, financeActorID string, req ReconcileRequest) (*SubscriptionView, error) {
	if strings.TrimSpace(financeActorID) == "" {
		return nil, ErrAuthRequired
	}
	if !id.IsValidUUID(strings.TrimSpace(req.SubscriptionID)) {
		return nil, fmt.Errorf("%w: subscription_id must be a valid UUID", ErrValidationFailed)
	}
	target := strings.ToUpper(strings.TrimSpace(req.TargetStatus))
	if target != StatusActive && target != StatusRefunded && target != StatusPendingVerification {
		return nil, fmt.Errorf("%w: target_status must be ACTIVE, REFUNDED, or PENDING_VERIFICATION", ErrValidationFailed)
	}
	if req.ExpectedVersion < 1 {
		return nil, fmt.Errorf("%w: expected_version must be >= 1", ErrValidationFailed)
	}
	note := strings.TrimSpace(req.Note)
	if utf8.RuneCountInString(note) > config.BillingMaxNoteRunes {
		return nil, fmt.Errorf("%w: note exceeds %d characters", ErrValidationFailed, config.BillingMaxNoteRunes)
	}
	nowUTC := s.nowFn()
	sub, err := s.repo.ReconcileSubscriptionTx(ctx, financeActorID, strings.TrimSpace(req.SubscriptionID), target, note, req.ExpectedVersion, nowUTC)
	if err != nil {
		return nil, err
	}
	view := toSubscriptionView(*sub, nowUTC)
	return &view, nil
}

func (s *serviceImpl) ListTransactions(ctx context.Context, actorID string, limit int) (*TransactionListResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	items, err := s.repo.ListTransactionsByPayer(ctx, actorID, limit)
	if err != nil {
		return nil, err
	}
	return &TransactionListResponse{Items: items}, nil
}

func (s *serviceImpl) ListOpsTransactions(ctx context.Context, isSandbox *bool, limit int) (*TransactionListResponse, error) {
	items, err := s.repo.ListTransactionsForOps(ctx, isSandbox, limit)
	if err != nil {
		return nil, err
	}
	return &TransactionListResponse{Items: items}, nil
}
