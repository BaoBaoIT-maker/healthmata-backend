package billing

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
	"healthmata/pkg/stripeutil"
)

type memOp struct {
	hash string
	raw  []byte
}

type memBillingRepo struct {
	mu       sync.Mutex
	offers   map[string]Offer
	subs     map[string]*Subscription
	txs      []Transaction
	txDedup  map[string]bool
	ops      map[string]memOp
	profiles map[string]string
}

func newMemBillingRepo(ownerID, profileID string) *memBillingRepo {
	m := &memBillingRepo{
		offers:   map[string]Offer{},
		subs:     map[string]*Subscription{},
		txs:      []Transaction{},
		txDedup:  map[string]bool{},
		ops:      map[string]memOp{},
		profiles: map[string]string{profileID: ownerID},
	}
	m.offers["family_plus_monthly"] = Offer{
		ID:            "00000000-0000-4000-8000-000000000001",
		Code:          "family_plus_monthly",
		BillingPeriod: PeriodMonthly,
		PriceMinor:    59000,
		Currency:      "VND",
		FeatureCodes:  []string{config.FeatureReportTemplateFamilyPlus},
		TitleI18n:     map[string]string{"vi": "Family Plus · Hàng tháng", "en": "Family Plus · Monthly"},
		FeaturesI18n:  map[string][]string{"vi": {"Báo cáo nâng cao Family Plus"}, "en": {"Family Plus extended report"}},
		IsActive:      true,
		Version:       1,
	}
	return m
}

func (m *memBillingRepo) ListActiveOffers(context.Context) ([]Offer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Offer, 0, len(m.offers))
	for _, o := range m.offers {
		if o.IsActive {
			out = append(out, o)
		}
	}
	return out, nil
}

func (m *memBillingRepo) GetOfferByCode(_ context.Context, code string) (*Offer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.offers[code]
	if !ok {
		return nil, ErrNotFound
	}
	return &o, nil
}

func (m *memBillingRepo) GetLatestSubscriptionByPayer(_ context.Context, payerID string) (*Subscription, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var latest *Subscription
	for _, s := range m.subs {
		if s.PayerAccountID != nil && *s.PayerAccountID == payerID {
			if IsActiveStatus(s.Status) {
				cp := *s
				return &cp, nil
			}
			if latest == nil || s.UpdatedAt.After(latest.UpdatedAt) {
				cp := *s
				latest = &cp
			}
		}
	}
	return latest, nil
}

func (m *memBillingRepo) HasActiveFeature(_ context.Context, accountID, featureCode string, nowUTC time.Time) (bool, error) {
	sub, _ := m.GetLatestSubscriptionByPayer(context.Background(), accountID)
	_, active := EffectiveStatus(sub, nowUTC)
	if !active || sub == nil {
		return false, nil
	}
	for _, f := range sub.FeatureCodes {
		if f == featureCode {
			return true, nil
		}
	}
	return false, nil
}

func (m *memBillingRepo) UpsertVerifiedPurchaseTx(_ context.Context, payerID, beneficiaryProfileID string, offer Offer, verified VerifiedPurchase, isRestore bool, key, hash string, nowUTC time.Time) (*PurchaseActionResponse, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !isRestore && key != "" {
		if op, ok := m.ops[payerID+"|"+key]; ok {
			if op.hash != hash {
				return nil, false, ErrOperationKeyReused
			}
			var cached PurchaseActionResponse
			_ = json.Unmarshal(op.raw, &cached)
			return &cached, true, nil
		}
	}
	bindKey := verified.Channel + "|" + verified.ExternalSubscriptionID
	sub, exists := m.subs[bindKey]
	if !exists {
		for _, s := range m.subs {
			if s.PayerAccountID != nil && *s.PayerAccountID == payerID && IsActiveStatus(s.Status) {
				if s.CurrentPeriodEnd != nil && !nowUTC.Before(*s.CurrentPeriodEnd) {
					s.Status = StatusExpired
					s.AutoRenew = false
					s.Version++
				} else if IsActiveStatus(verified.Status) {
					return nil, false, ErrResourceState
				}
			}
		}
		p := payerID
		sub = &Subscription{
			ID:                     id.NewUUID(),
			PayerAccountID:         &p,
			OfferID:                offer.ID,
			OfferCode:              offer.Code,
			Channel:                verified.Channel,
			ExternalSubscriptionID: verified.ExternalSubscriptionID,
			IsSandbox:              verified.IsSandbox,
			Status:                 verified.Status,
			AutoRenew:              verified.AutoRenew,
			LastSourceEventAt:      verified.OccurredAt,
			Version:                1,
			CreatedAt:              nowUTC,
			UpdatedAt:              nowUTC,
			FeatureCodes:           offer.FeatureCodes,
		}
		if beneficiaryProfileID != "" {
			b := beneficiaryProfileID
			sub.BeneficiaryProfileID = &b
		}
		if verified.Status != StatusPendingVerification {
			ps, pe := verified.PeriodStart, verified.PeriodEnd
			sub.CurrentPeriodStart, sub.CurrentPeriodEnd = &ps, &pe
		}
		m.subs[bindKey] = sub
	} else {
		if sub.PayerAccountID == nil || *sub.PayerAccountID != payerID {
			return nil, false, ErrBindingConflict
		}
		if !verified.OccurredAt.Before(sub.LastSourceEventAt) && sub.Status != StatusRefunded && sub.Status != StatusRevoked {
			sub.Status = verified.Status
			sub.AutoRenew = verified.AutoRenew
			sub.LastSourceEventAt = verified.OccurredAt
			if verified.Status != StatusPendingVerification {
				ps, pe := verified.PeriodStart, verified.PeriodEnd
				sub.CurrentPeriodStart, sub.CurrentPeriodEnd = &ps, &pe
			}
			sub.Version++
			sub.UpdatedAt = nowUTC
		}
	}

	dedup := sub.ID + "|" + verified.ExternalTxID + "|" + TxPurchase
	if !m.txDedup[dedup] {
		m.txDedup[dedup] = true
		m.txs = append(m.txs, Transaction{
			ID: id.NewUUID(), SubscriptionID: sub.ID, OfferID: offer.ID, OfferCode: offer.Code,
			Channel: sub.Channel, IsSandbox: sub.IsSandbox, ExternalSubscriptionID: sub.ExternalSubscriptionID,
			ActorAccountID: &payerID, ExternalTxID: verified.ExternalTxID, TxType: TxPurchase,
			Status: TxStatusVerified, AmountMinor: offer.PriceMinor, Currency: offer.Currency, OccurredAt: verified.OccurredAt,
		})
	}
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	cp := *sub
	resp := &PurchaseActionResponse{OperationID: opID, Entitlement: buildEntitlement(&cp, nowUTC), Subscription: toSubscriptionView(cp, nowUTC)}
	if !isRestore && key != "" {
		b, _ := json.Marshal(resp)
		m.ops[payerID+"|"+key] = memOp{hash: hash, raw: b}
	}
	return resp, false, nil
}

func (m *memBillingRepo) CancelRenewalTx(_ context.Context, payerID string, expectedVersion int, key, hash string, nowUTC time.Time) (*PurchaseActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.subs {
		if s.PayerAccountID != nil && *s.PayerAccountID == payerID && (s.Status == StatusActive || s.Status == StatusGracePeriod) {
			if s.Version != expectedVersion {
				return nil, ErrVersionConflict
			}
			s.Status = StatusCancelScheduled
			s.AutoRenew = false
			s.Version++
			s.UpdatedAt = nowUTC
			cp := *s
			return &PurchaseActionResponse{OperationID: key, Entitlement: buildEntitlement(&cp, nowUTC), Subscription: toSubscriptionView(cp, nowUTC)}, nil
		}
	}
	return nil, ErrNotFound
}

func (m *memBillingRepo) ApplyWebhookEventTx(_ context.Context, ev ChannelEvent, nowUTC time.Time) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sub, ok := m.subs[ev.Channel+"|"+ev.ExternalSubscriptionID]
	if !ok {
		return "", ErrNotFound
	}
	dedup := sub.ID + "|" + ev.ExternalTxID + "|" + ev.TxType
	if m.txDedup[dedup] {
		return WebhookResultIgnoredDuplicate, nil
	}
	if ev.OccurredAt.Before(sub.LastSourceEventAt) || ((sub.Status == StatusRefunded || sub.Status == StatusRevoked) && ev.TargetSubStatus == StatusActive) {
		return WebhookResultIgnoredStale, nil
	}
	m.txDedup[dedup] = true
	m.txs = append(m.txs, Transaction{
		ID: id.NewUUID(), SubscriptionID: sub.ID, OfferID: sub.OfferID,
		ExternalTxID: ev.ExternalTxID, TxType: ev.TxType, Status: ev.TxStatus, OccurredAt: ev.OccurredAt,
	})
	sub.Status = ev.TargetSubStatus
	if ev.AutoRenew != nil {
		sub.AutoRenew = *ev.AutoRenew
	}
	sub.LastSourceEventAt = ev.OccurredAt
	sub.Version++
	sub.UpdatedAt = nowUTC
	return WebhookResultProcessed, nil
}

func (m *memBillingRepo) ReconcileSubscriptionTx(_ context.Context, financeActorID, subID, targetStatus, note string, expectedVersion int, nowUTC time.Time) (*Subscription, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.subs {
		if s.ID == subID {
			if s.Version != expectedVersion {
				return nil, ErrVersionConflict
			}
			s.Status = targetStatus
			if targetStatus == StatusRefunded || targetStatus == StatusPendingVerification {
				s.AutoRenew = false
			}
			s.Version++
			s.UpdatedAt = nowUTC
			m.txs = append(m.txs, Transaction{
				ID: id.NewUUID(), SubscriptionID: s.ID, OfferID: s.OfferID, ActorAccountID: &financeActorID,
				ExternalTxID: "ops06-" + s.ID, TxType: TxReconcile, Status: TxStatusVerified, AmountMinor: 0, Note: note, OccurredAt: nowUTC,
			})
			cp := *s
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (m *memBillingRepo) ListTransactionsByPayer(_ context.Context, payerID string, _ int) ([]Transaction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Transaction, 0)
	for _, t := range m.txs {
		for _, s := range m.subs {
			if s.ID == t.SubscriptionID && s.PayerAccountID != nil && *s.PayerAccountID == payerID {
				out = append(out, t)
			}
		}
	}
	return out, nil
}

func (m *memBillingRepo) ListTransactionsForOps(_ context.Context, _ *bool, _ int) ([]Transaction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Transaction(nil), m.txs...), nil
}

type stubBillingAuthz struct {
	profiles map[string]string
}

func (a *stubBillingAuthz) AuthorizeProfile(ctx context.Context, actorID, profileID string) (*authz.ProfileAccess, error) {
	return a.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeOwnerOnly)
}

func (a *stubBillingAuthz) AuthorizeProfileScope(_ context.Context, actorID, profileID string, _ authz.Scope) (*authz.ProfileAccess, error) {
	owner, ok := a.profiles[profileID]
	if !ok {
		return nil, authz.ErrProfileNotFound
	}
	if owner != actorID {
		return nil, authz.ErrProfileForbidden
	}
	return &authz.ProfileAccess{ProfileID: profileID, OwnerAccountID: owner, IsOwner: true}, nil
}

func setupBillingTest() (*serviceImpl, *memBillingRepo, *SandboxSimulatorVerifier, string, string, string) {
	ownerID := "11111111-1111-4111-8111-111111111111"
	otherID := "22222222-2222-4222-8222-222222222222"
	profileID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	repo := newMemBillingRepo(ownerID, profileID)
	sandbox := NewSandboxSimulatorVerifier(DeriveSandboxSecret("", "test-jwt-secret-32-chars-minimum!"))
	reg := NewVerifierRegistry(
		NewAppleAppStoreVerifier(config.BillingConfig{}),
		NewGooglePlayVerifier(config.BillingConfig{}),
		sandbox,
	)
	svc := NewService(repo, &stubBillingAuthz{profiles: repo.profiles}, reg, sandbox).(*serviceImpl)
	return svc, repo, sandbox, ownerID, otherID, profileID
}

func TestBilling_LifecycleBindingCancelExpiryRestoreAndWebhooks(t *testing.T) {
	svc, repo, sandbox, ownerID, otherID, profileID := setupBillingTest()
	ctx := context.Background()

	// 1. Offers catalog returns localized VI/EN offers
	offers, err := svc.ListOffers(ctx, "vi")
	if err != nil || !offers.CatalogAvailable || len(offers.Items) != 1 || offers.Items[0].PriceMinor != 59000 {
		t.Fatalf("unexpected offers: %+v err=%v", offers, err)
	}

	// 2. Unconfigured Apple/Google return 503 CHANNEL_NOT_CONFIGURED
	if _, err := svc.VerifyPurchase(ctx, ownerID, "k-apple", VerifyPurchaseRequest{
		BeneficiaryProfileID: profileID, OfferCode: "family_plus_monthly", Channel: ChannelAppleAppStore,
		Receipt: "fake", ExternalSubscriptionID: "ap-1", ExternalTxID: "ap-tx-1",
	}); !errors.Is(err, ErrChannelNotConfigured) {
		t.Fatalf("expected ErrChannelNotConfigured for Apple without keys, got %v", err)
	}

	// 3. Stale offer_version -> 409 OFFER_CHANGED
	if _, err := svc.VerifyPurchase(ctx, ownerID, "k-stale", VerifyPurchaseRequest{
		BeneficiaryProfileID: profileID, OfferCode: "family_plus_monthly", OfferVersion: 99, Channel: ChannelSandboxSimulator,
		Receipt: "x", ExternalSubscriptionID: "s1", ExternalTxID: "t1",
	}); !errors.Is(err, ErrOfferChanged) {
		t.Fatalf("expected ErrOfferChanged, got %v", err)
	}

	// 4. Caregiver cannot buy under owner's profile (TC 13-01)
	if _, err := svc.VerifyPurchase(ctx, otherID, "k-cg", VerifyPurchaseRequest{
		BeneficiaryProfileID: profileID, OfferCode: "family_plus_monthly", Channel: ChannelSandboxSimulator,
		Receipt: "x", ExternalSubscriptionID: "s1", ExternalTxID: "t1",
	}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for non-owner beneficiary, got %v", err)
	}

	// 5. Two-step pending -> active flow (s35-checkout -> s36)
	pendingTok, err := svc.IssueSandboxCheckoutToken(ctx, ownerID, SandboxCheckoutRequest{
		OfferCode: "family_plus_monthly", ExternalSubscriptionID: "SUB-001", ExternalTxID: "TX-P1", Outcome: SandboxOutcomePending,
	})
	if err != nil {
		t.Fatalf("issue pending token: %v", err)
	}
	pendResp, err := svc.VerifyPurchase(ctx, ownerID, "k-pend-1", VerifyPurchaseRequest{
		BeneficiaryProfileID: profileID, OfferCode: pendingTok.OfferCode, OfferVersion: pendingTok.OfferVersion,
		Channel: ChannelSandboxSimulator, Receipt: pendingTok.Receipt,
		ExternalSubscriptionID: pendingTok.ExternalSubscriptionID, ExternalTxID: pendingTok.ExternalTxID,
	})
	if err != nil || pendResp.Subscription.Status != StatusPendingVerification || pendResp.Entitlement.HasActivePlus {
		t.Fatalf("expected PENDING_VERIFICATION without active plus, got %+v err=%v", pendResp, err)
	}

	activeTok, _ := svc.IssueSandboxCheckoutToken(ctx, ownerID, SandboxCheckoutRequest{
		OfferCode: "family_plus_monthly", ExternalSubscriptionID: "SUB-001", ExternalTxID: "TX-A1", Outcome: SandboxOutcomeVerified,
	})
	actResp, err := svc.VerifyPurchase(ctx, ownerID, "k-act-1", VerifyPurchaseRequest{
		BeneficiaryProfileID: profileID, OfferCode: activeTok.OfferCode, OfferVersion: activeTok.OfferVersion,
		Channel: ChannelSandboxSimulator, Receipt: activeTok.Receipt,
		ExternalSubscriptionID: activeTok.ExternalSubscriptionID, ExternalTxID: activeTok.ExternalTxID,
	})
	if err != nil || !actResp.Entitlement.HasActivePlus || actResp.Subscription.Status != StatusActive {
		t.Fatalf("expected ACTIVE plus, got %+v err=%v", actResp, err)
	}

	// 6. Account B restoring Account A's subscription -> BINDING_CONFLICT (TC 13-20)
	restB, err := svc.RestorePurchase(ctx, otherID, RestorePurchaseRequest{
		Channel: ChannelSandboxSimulator, Receipt: activeTok.Receipt, ExternalSubscriptionID: activeTok.ExternalSubscriptionID,
	})
	if err != nil || restB.Result != RestoreResultBindingConflict || restB.Entitlement.HasActivePlus {
		t.Fatalf("expected BINDING_CONFLICT for user B restore, got %+v err=%v", restB, err)
	}

	// 7. Restore revoked receipt -> NO_VALID_PURCHASE
	revTok, _ := svc.IssueSandboxCheckoutToken(ctx, ownerID, SandboxCheckoutRequest{
		OfferCode: "family_plus_monthly", ExternalSubscriptionID: "SUB-REV", ExternalTxID: "TX-REV", Outcome: SandboxOutcomeRevoked,
	})
	restRev, err := svc.RestorePurchase(ctx, ownerID, RestorePurchaseRequest{
		Channel: ChannelSandboxSimulator, Receipt: revTok.Receipt, ExternalSubscriptionID: revTok.ExternalSubscriptionID,
	})
	if err != nil || restRev.Result != RestoreResultNoValidPurchase {
		t.Fatalf("expected NO_VALID_PURCHASE for revoked receipt, got %+v err=%v", restRev, err)
	}

	// 8. Cancel renewal keeps access until current_period_end (TC 13-08)
	cancelResp, err := svc.CancelRenewal(ctx, ownerID, "k-cancel-1", CancelRenewalRequest{ExpectedVersion: actResp.Subscription.Version})
	if err != nil || cancelResp.Subscription.Status != StatusCancelScheduled || !cancelResp.Entitlement.HasActivePlus || cancelResp.Subscription.AutoRenew {
		t.Fatalf("expected CANCEL_SCHEDULED keeping plus active, got %+v err=%v", cancelResp, err)
	}

	// 9. Time-based expiry check without cron
	svc.nowFn = func() time.Time { return time.Now().UTC().Add(31 * 24 * time.Hour) }
	expEnt, err := svc.GetEntitlement(ctx, ownerID)
	if err != nil || expEnt.HasActivePlus || expEnt.EffectiveStatus != StatusExpired {
		t.Fatalf("expected EXPIRED after period end, got %+v err=%v", expEnt, err)
	}
	svc.nowFn = func() time.Time { return time.Now().UTC() }

	// 10. Webhook refund + duplicate dedup + stale renewal cannot resurrect or pollute ledger (TC 13-15, 13-16)
	now := time.Now().UTC()
	sendWH := func(txID, txType string, at time.Time) (*WebhookResponse, error) {
		body, _ := json.Marshal(map[string]any{
			"external_subscription_id": "SUB-001",
			"external_tx_id":           txID,
			"tx_type":                  txType,
			"occurred_at":              at,
		})
		hdr := make(http.Header)
		hdr.Set(HeaderWebhookSignature, sandbox.SignWebhook(body))
		return svc.HandleWebhook(ctx, ChannelSandboxSimulator, hdr, body)
	}
	wh1, err := sendWH("WH-REF-1", TxRefund, now.Add(time.Minute))
	if err != nil || wh1.Result != WebhookResultProcessed {
		t.Fatalf("expected PROCESSED refund webhook, got %+v err=%v", wh1, err)
	}
	txCountAfterRefund := len(repo.txs)
	whDup, err := sendWH("WH-REF-1", TxRefund, now.Add(time.Minute))
	if err != nil || whDup.Result != WebhookResultIgnoredDuplicate {
		t.Fatalf("expected IGNORED_DUPLICATE webhook, got %+v err=%v", whDup, err)
	}
	whStale, err := sendWH("WH-REN-OLD", TxRenewal, now.Add(-time.Minute))
	if err != nil || whStale.Result != WebhookResultIgnoredStale {
		t.Fatalf("expected IGNORED_STALE renewal after refund, got %+v err=%v", whStale, err)
	}
	if len(repo.txs) != txCountAfterRefund {
		t.Fatalf("stale webhook must NOT append fake transaction row (before=%d after=%d)", txCountAfterRefund, len(repo.txs))
	}
	if repo.subs[ChannelSandboxSimulator+"|SUB-001"].Status != StatusRefunded {
		t.Fatalf("stale webhook must never resurrect REFUNDED subscription")
	}

	// 11. Overlapping active subscription returns ErrResourceState (409); YEARLY restore preserves 365d duration and original PeriodStart
	repo.offers["family_plus_yearly"] = Offer{
		ID: "00000000-0000-4000-8000-000000000002", Code: "family_plus_yearly",
		BillingPeriod: PeriodYearly, PriceMinor: 590000, Currency: "VND",
		FeatureCodes: []string{config.FeatureReportTemplateFamilyPlus},
		TitleI18n: map[string]string{"vi": "Năm"}, FeaturesI18n: map[string][]string{"vi": {"Plus"}},
		IsActive: true, Version: 1,
	}
	issuedAt := now.Truncate(time.Second)
	yrReceipt, _ := sandbox.SignReceipt("family_plus_yearly", PeriodYearly, "SUB-YR-1", "TX-YR-1", SandboxOutcomeVerified, issuedAt)
	svc.nowFn = func() time.Time { return issuedAt.Add(10 * 24 * time.Hour) }
	yrRest, err := svc.RestorePurchase(ctx, otherID, RestorePurchaseRequest{
		Channel: ChannelSandboxSimulator, Receipt: yrReceipt, ExternalSubscriptionID: "SUB-YR-1",
	})
	if err != nil || yrRest.Result != RestoreResultRestored || yrRest.Subscription == nil {
		t.Fatalf("expected YEARLY restore RESTORED, got %+v err=%v", yrRest, err)
	}
	if !yrRest.Subscription.CurrentPeriodStart.Equal(issuedAt) || !yrRest.Subscription.CurrentPeriodEnd.Equal(issuedAt.Add(config.BillingYearlyDuration)) {
		t.Fatalf("expected YEARLY restore period anchored to issuedAt (%s..%s), got %s..%s",
			issuedAt, issuedAt.Add(config.BillingYearlyDuration), yrRest.Subscription.CurrentPeriodStart, yrRest.Subscription.CurrentPeriodEnd)
	}
	overlapTok, _ := sandbox.SignReceipt("family_plus_monthly", PeriodMonthly, "SUB-OVERLAP-2", "TX-OV-2", SandboxOutcomeVerified, issuedAt.Add(10*24*time.Hour))
	if _, err := svc.VerifyPurchase(ctx, otherID, "k-overlap", VerifyPurchaseRequest{
		OfferCode: "family_plus_monthly", OfferVersion: 1, Channel: ChannelSandboxSimulator,
		Receipt: overlapTok, ExternalSubscriptionID: "SUB-OVERLAP-2", ExternalTxID: "TX-OV-2",
	}); !errors.Is(err, ErrResourceState) {
		t.Fatalf("expected ErrResourceState on overlapping active subscription, got %v", err)
	}
}

func TestStripeBillingVerifier_VerifyAndWebhook(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/payment_intents/pi_test_ok" && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "pi_test_ok",
				"status":  "succeeded",
				"created": now.Unix(),
				"metadata": map[string]string{
					"offer_code":      "family_plus_monthly",
					"subscription_id": "sub_ext_1",
				},
			})
			return
		}
		if r.URL.Path == "/v1/payment_intents/pi_test_pending" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     "pi_test_pending",
				"status": "requires_payment_method",
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	v := NewStripeBillingVerifier(config.PaymentConfig{
		Gateway:             config.PaymentGatewayStripe,
		StripeSecretKey:     "sk_test_123",
		StripeWebhookSecret: "whsec_test_123",
		StripeAPIBaseURL:    srv.URL,
	})
	v.nowFn = func() time.Time { return now }

	ctx := context.Background()
	vp, err := v.VerifyPurchase(ctx, VerifyInput{
		OfferCode:     "family_plus_monthly",
		Receipt:       "pi_test_ok",
		BillingPeriod: PeriodMonthly,
		NowUTC:        now,
	})
	if err != nil || vp.Status != StatusActive || vp.ExternalTxID != "pi_test_ok" || vp.ExternalSubscriptionID != "sub_ext_1" {
		t.Fatalf("expected active Stripe verified purchase, got %+v err=%v", vp, err)
	}
	if _, err := v.VerifyPurchase(ctx, VerifyInput{Receipt: "pi_test_pending"}); !errors.Is(err, ErrInvalidReceipt) {
		t.Fatalf("expected ErrInvalidReceipt for non-succeeded payment_intent, got %v", err)
	}

	whBody, _ := json.Marshal(map[string]any{
		"id":      "evt_1",
		"type":    "charge.refunded",
		"created": now.Unix(),
		"data": map[string]any{
			"object": map[string]any{
				"id":             "ch_1",
				"payment_intent": "pi_test_ok",
				"metadata":       map[string]string{"offer_code": "family_plus_monthly"},
			},
		},
	})
	hdr := make(http.Header)
	hdr.Set("Stripe-Signature", stripeutil.SignPayload(whBody, "whsec_test_123", now))
	ev, err := v.ParseWebhook(ctx, hdr, whBody)
	if err != nil || ev.TxType != TxRefund || ev.TargetSubStatus != StatusRefunded {
		t.Fatalf("expected parsed charge.refunded event, got %+v err=%v", ev, err)
	}

	oldHdr := make(http.Header)
	oldHdr.Set("Stripe-Signature", stripeutil.SignPayload(whBody, "whsec_test_123", now.Add(-10*time.Minute)))
	if _, err := v.ParseWebhook(ctx, oldHdr, whBody); !errors.Is(err, ErrInvalidReceipt) {
		t.Fatalf("expected replay-expired Stripe webhook rejected, got %v", err)
	}
}
