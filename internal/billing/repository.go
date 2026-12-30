package billing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"healthmata/internal/config"
	"healthmata/pkg/id"
)

// Repository defines persistence operations for Flow 13 (strict 3NF: 3 tables).
type Repository interface {
	ListActiveOffers(ctx context.Context) ([]Offer, error)
	GetOfferByCode(ctx context.Context, code string) (*Offer, error)
	GetLatestSubscriptionByPayer(ctx context.Context, payerID string) (*Subscription, error)
	HasActiveFeature(ctx context.Context, accountID, featureCode string, nowUTC time.Time) (bool, error)

	UpsertVerifiedPurchaseTx(ctx context.Context, payerID, beneficiaryProfileID string, offer Offer, verified VerifiedPurchase, isRestore bool, idempotencyKey, payloadHash string, nowUTC time.Time) (*PurchaseActionResponse, bool, error)
	CancelRenewalTx(ctx context.Context, payerID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*PurchaseActionResponse, error)
	ApplyWebhookEventTx(ctx context.Context, ev ChannelEvent, nowUTC time.Time) (string, error)
	ReconcileSubscriptionTx(ctx context.Context, financeActorID, subscriptionID, targetStatus, note string, expectedVersion int, nowUTC time.Time) (*Subscription, error)

	ListTransactionsByPayer(ctx context.Context, payerID string, limit int) ([]Transaction, error)
	ListTransactionsForOps(ctx context.Context, isSandbox *bool, limit int) ([]Transaction, error)
}

type pgRepository struct {
	db         *sql.DB
	offerMu    sync.RWMutex
	offerCache []Offer
	offerExp   time.Time
	nowFn      func() time.Time
}

// NewRepository constructs a PostgreSQL-backed billing Repository with a short in-memory catalog TTL cache.
// ponytail: per-instance offer cache (60s TTL); upgrade path: Redis cache if multi-region dynamic pricing is added.
func NewRepository(db *sql.DB) Repository {
	return &pgRepository{
		db:    db,
		nowFn: func() time.Time { return time.Now().UTC() },
	}
}

func checkOpTx(ctx context.Context, tx *sql.Tx, actorID, key, payloadHash string) ([]byte, bool, error) {
	if strings.TrimSpace(key) == "" {
		return nil, false, nil
	}
	var existingHash string
	var raw []byte
	err := tx.QueryRowContext(ctx, `
		SELECT payload_hash, response_payload
		FROM operations
		WHERE actor_account_id = $1::uuid AND id = $2
	`, actorID, key).Scan(&existingHash, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("lookup billing operation: %w", err)
	}
	if existingHash != payloadHash {
		return nil, true, ErrOperationKeyReused
	}
	return raw, true, nil
}

func saveOpTx(ctx context.Context, tx *sql.Tx, actorID, profileID, opID, cmdType, payloadHash string, resp any) error {
	if strings.TrimSpace(opID) == "" {
		return nil
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("marshal billing operation: %w", err)
	}
	var profileArg any
	if strings.TrimSpace(profileID) != "" {
		profileArg = profileID
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO operations (id, actor_account_id, profile_id, resource_scope, command_type, payload_hash, status, response_payload)
		VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6, $7, $8)
		ON CONFLICT (actor_account_id, id) DO NOTHING
	`, opID, actorID, profileArg, OperationScopeBilling, cmdType, payloadHash, OpStatusSucceeded, b); err != nil {
		return fmt.Errorf("save billing operation: %w", err)
	}
	return nil
}

func nullStrPtr(p *string) any {
	if p == nil || strings.TrimSpace(*p) == "" {
		return nil
	}
	return *p
}

func nullStr(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func scanOffer(row interface{ Scan(...any) error }) (Offer, error) {
	var (
		o                          Offer
		featCodesRaw, titleRaw, fRaw []byte
	)
	if err := row.Scan(
		&o.ID, &o.Code, &o.BillingPeriod, &o.PriceMinor, &o.Currency,
		&featCodesRaw, &titleRaw, &fRaw, &o.IsActive, &o.Version, &o.UpdatedAt,
	); err != nil {
		return o, err
	}
	_ = json.Unmarshal(featCodesRaw, &o.FeatureCodes)
	_ = json.Unmarshal(titleRaw, &o.TitleI18n)
	_ = json.Unmarshal(fRaw, &o.FeaturesI18n)
	return o, nil
}

const offerCols = `id, code, billing_period, price_minor, currency, feature_codes, title_i18n, features_i18n, is_active, version, updated_at`

func (r *pgRepository) ListActiveOffers(ctx context.Context) ([]Offer, error) {
	now := r.nowFn()
	r.offerMu.RLock()
	if r.offerCache != nil && now.Before(r.offerExp) {
		cp := make([]Offer, len(r.offerCache))
		copy(cp, r.offerCache)
		r.offerMu.RUnlock()
		return cp, nil
	}
	r.offerMu.RUnlock()

	rows, err := r.db.QueryContext(ctx, `SELECT `+offerCols+` FROM billing_offers WHERE is_active = TRUE ORDER BY price_minor ASC, code ASC`)
	if err != nil {
		return nil, fmt.Errorf("list active billing offers: %w", err)
	}
	defer rows.Close()

	out := make([]Offer, 0)
	for rows.Next() {
		o, err := scanOffer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	r.offerMu.Lock()
	r.offerCache = make([]Offer, len(out))
	copy(r.offerCache, out)
	r.offerExp = now.Add(config.BillingOfferCacheTTL)
	r.offerMu.Unlock()
	return out, nil
}

func (r *pgRepository) GetOfferByCode(ctx context.Context, code string) (*Offer, error) {
	o, err := scanOffer(r.db.QueryRowContext(ctx, `SELECT `+offerCols+` FROM billing_offers WHERE code = $1`, strings.TrimSpace(code)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get billing offer: %w", err)
	}
	return &o, nil
}

const subSelectCols = `
	s.id, s.payer_account_id::text, s.beneficiary_profile_id::text, s.offer_id, o.code,
	s.channel, s.external_subscription_id, s.is_sandbox, s.status, s.auto_renew,
	s.current_period_start, s.current_period_end, s.last_source_event_at,
	s.version, s.created_at, s.updated_at, o.feature_codes
`

func scanSubscription(row interface{ Scan(...any) error }) (Subscription, error) {
	var (
		s          Subscription
		payer, ben sql.NullString
		pStart     sql.NullTime
		pEnd       sql.NullTime
		featRaw    []byte
	)
	if err := row.Scan(
		&s.ID, &payer, &ben, &s.OfferID, &s.OfferCode,
		&s.Channel, &s.ExternalSubscriptionID, &s.IsSandbox, &s.Status, &s.AutoRenew,
		&pStart, &pEnd, &s.LastSourceEventAt,
		&s.Version, &s.CreatedAt, &s.UpdatedAt, &featRaw,
	); err != nil {
		return s, err
	}
	if payer.Valid {
		v := payer.String
		s.PayerAccountID = &v
	}
	if ben.Valid {
		v := ben.String
		s.BeneficiaryProfileID = &v
	}
	if pStart.Valid {
		v := pStart.Time
		s.CurrentPeriodStart = &v
	}
	if pEnd.Valid {
		v := pEnd.Time
		s.CurrentPeriodEnd = &v
	}
	_ = json.Unmarshal(featRaw, &s.FeatureCodes)
	return s, nil
}

func (r *pgRepository) GetLatestSubscriptionByPayer(ctx context.Context, payerID string) (*Subscription, error) {
	// Fast path: partial covering index uq_billing_subscriptions_active_payer.
	s, err := scanSubscription(r.db.QueryRowContext(ctx, `
		SELECT `+subSelectCols+`
		FROM billing_subscriptions s
		JOIN billing_offers o ON o.id = s.offer_id
		WHERE s.payer_account_id = $1::uuid
			AND s.status IN ($2, $3, $4)
		LIMIT 1
	`, payerID, StatusActive, StatusCancelScheduled, StatusGracePeriod))
	if err == nil {
		return &s, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("get active subscription: %w", err)
	}

	// Fallback: latest non-active subscription for s36 status / history display.
	s, err = scanSubscription(r.db.QueryRowContext(ctx, `
		SELECT `+subSelectCols+`
		FROM billing_subscriptions s
		JOIN billing_offers o ON o.id = s.offer_id
		WHERE s.payer_account_id = $1::uuid
		ORDER BY s.updated_at DESC, s.id DESC
		LIMIT 1
	`, payerID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get latest subscription: %w", err)
	}
	return &s, nil
}

func (r *pgRepository) HasActiveFeature(ctx context.Context, accountID, featureCode string, nowUTC time.Time) (bool, error) {
	var ok bool
	err := r.db.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM billing_subscriptions s
			JOIN billing_offers o ON o.id = s.offer_id
			WHERE s.payer_account_id = $1::uuid
				AND s.status IN ($2, $3, $4)
				AND (s.current_period_end IS NULL OR s.current_period_end > $5)
				AND o.feature_codes ? $6
		)
	`, accountID, StatusActive, StatusCancelScheduled, StatusGracePeriod, nowUTC, featureCode).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check billing feature: %w", err)
	}
	return ok, nil
}

func appendTransactionTx(ctx context.Context, tx *sql.Tx, subID, offerID string, actorID *string, extTxID, txType, status string, amountMinor int64, currency, receiptHash, note string, occurredAt time.Time) (bool, error) {
	res, err := tx.ExecContext(ctx, `
		INSERT INTO billing_transactions (
			id, subscription_id, offer_id, actor_account_id, external_tx_id,
			tx_type, status, amount_minor, currency, receipt_hash, note, occurred_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (subscription_id, external_tx_id, tx_type) DO NOTHING
	`, id.NewUUID(), subID, offerID, nullStrPtr(actorID), extTxID, txType, status, amountMinor, currency, receiptHash, note, occurredAt)
	if err != nil {
		return false, fmt.Errorf("insert billing_transaction: %w", err)
	}
	affected, _ := res.RowsAffected()
	return affected > 0, nil
}

func buildEntitlement(sub *Subscription, nowUTC time.Time) EntitlementResponse {
	eff, active := EffectiveStatus(sub, nowUTC)
	resp := EntitlementResponse{
		HasActivePlus:   active,
		EffectiveStatus: eff,
		FeatureCodes:    make([]string, 0),
		ServerTime:      nowUTC,
	}
	if sub != nil {
		v := toSubscriptionView(*sub, nowUTC)
		resp.Subscription = &v
		if active && len(sub.FeatureCodes) > 0 {
			resp.FeatureCodes = append(resp.FeatureCodes, sub.FeatureCodes...)
		}
	}
	return resp
}

func (r *pgRepository) UpsertVerifiedPurchaseTx(ctx context.Context, payerID, beneficiaryProfileID string, offer Offer, verified VerifiedPurchase, isRestore bool, idempotencyKey, payloadHash string, nowUTC time.Time) (*PurchaseActionResponse, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()

	if !isRestore {
		if raw, hit, err := checkOpTx(ctx, tx, payerID, idempotencyKey, payloadHash); err != nil {
			return nil, false, err
		} else if hit {
			var cached PurchaseActionResponse
			if err := json.Unmarshal(raw, &cached); err == nil && cached.Subscription.SubscriptionID != "" {
				return &cached, true, nil
			}
		}
	}

	var existing Subscription
	err = func() error {
		s, e := scanSubscription(tx.QueryRowContext(ctx, `
			SELECT `+subSelectCols+`
			FROM billing_subscriptions s
			JOIN billing_offers o ON o.id = s.offer_id
			WHERE s.channel = $1 AND s.external_subscription_id = $2
			FOR UPDATE OF s
		`, verified.Channel, verified.ExternalSubscriptionID))
		if e == nil {
			existing = s
		}
		return e
	}()

	var sub Subscription
	if errors.Is(err, sql.ErrNoRows) {
		// Lazily expire any past-due subscription for this payer so re-purchasing after expiry never collides with uq_billing_subscriptions_active_payer.
		if _, err := tx.ExecContext(ctx, `
			UPDATE billing_subscriptions
			SET status = $2, auto_renew = FALSE, version = version + 1, updated_at = $3
			WHERE payer_account_id = $1::uuid
				AND status IN ($4, $5, $6)
				AND current_period_end IS NOT NULL
				AND current_period_end <= $3
		`, payerID, StatusExpired, nowUTC, StatusActive, StatusCancelScheduled, StatusGracePeriod); err != nil {
			return nil, false, fmt.Errorf("lazy expire past-due subscriptions: %w", err)
		}
		var hasActive bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM billing_subscriptions
				WHERE payer_account_id = $1::uuid AND status IN ($2, $3, $4)
			)
		`, payerID, StatusActive, StatusCancelScheduled, StatusGracePeriod).Scan(&hasActive); err != nil {
			return nil, false, fmt.Errorf("check active subscription overlap: %w", err)
		}
		if hasActive && IsActiveStatus(verified.Status) {
			return nil, false, fmt.Errorf("%w: account already has an active Family Plus subscription", ErrResourceState)
		}

		sub = Subscription{
			ID:                     id.NewUUID(),
			PayerAccountID:         &payerID,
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
			cp := beneficiaryProfileID
			sub.BeneficiaryProfileID = &cp
		}
		if verified.Status != StatusPendingVerification {
			ps := verified.PeriodStart
			pe := verified.PeriodEnd
			sub.CurrentPeriodStart = &ps
			sub.CurrentPeriodEnd = &pe
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO billing_subscriptions (
				id, payer_account_id, beneficiary_profile_id, offer_id,
				channel, external_subscription_id, is_sandbox, status, auto_renew,
				current_period_start, current_period_end, last_source_event_at,
				version, created_at, updated_at
			) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6, $7, $8, $9, $10, $11, $12, 1, $13, $13)
		`, sub.ID, payerID, nullStr(beneficiaryProfileID), offer.ID,
			sub.Channel, sub.ExternalSubscriptionID, sub.IsSandbox, sub.Status, sub.AutoRenew,
			sub.CurrentPeriodStart, sub.CurrentPeriodEnd, sub.LastSourceEventAt, nowUTC); err != nil {
			return nil, false, fmt.Errorf("insert billing_subscription: %w", err)
		}
	} else if err != nil {
		return nil, false, fmt.Errorf("lock billing_subscription: %w", err)
	} else {
		// Enforce strict account binding (TC 13-20).
		if existing.PayerAccountID == nil || *existing.PayerAccountID != payerID {
			return nil, false, ErrBindingConflict
		}
		sub = existing
		// Never let an older receipt resurrect a terminal REFUNDED/REVOKED subscription.
		if !verified.OccurredAt.Before(existing.LastSourceEventAt) &&
			!(existing.Status == StatusRefunded || existing.Status == StatusRevoked) {
			sub.OfferID = offer.ID
			sub.OfferCode = offer.Code
			sub.FeatureCodes = offer.FeatureCodes
			sub.Status = verified.Status
			sub.AutoRenew = verified.AutoRenew
			sub.LastSourceEventAt = verified.OccurredAt
			if verified.Status != StatusPendingVerification {
				ps := verified.PeriodStart
				pe := verified.PeriodEnd
				sub.CurrentPeriodStart = &ps
				sub.CurrentPeriodEnd = &pe
			}
			if beneficiaryProfileID != "" {
				cp := beneficiaryProfileID
				sub.BeneficiaryProfileID = &cp
			}
			sub.Version++
			sub.UpdatedAt = nowUTC
			if _, err := tx.ExecContext(ctx, `
				UPDATE billing_subscriptions
				SET offer_id = $2::uuid, beneficiary_profile_id = $3::uuid,
					status = $4, auto_renew = $5,
					current_period_start = $6, current_period_end = $7,
					last_source_event_at = $8, version = $9, updated_at = $10
				WHERE id = $1::uuid
			`, sub.ID, sub.OfferID, nullStrPtr(sub.BeneficiaryProfileID),
				sub.Status, sub.AutoRenew, sub.CurrentPeriodStart, sub.CurrentPeriodEnd,
				sub.LastSourceEventAt, sub.Version, nowUTC); err != nil {
				return nil, false, fmt.Errorf("update billing_subscription: %w", err)
			}
		}
	}

	txStatus := TxStatusVerified
	if verified.Status == StatusPendingVerification {
		txStatus = TxStatusPendingVerification
	} else if verified.Status == StatusRevoked {
		txStatus = TxStatusRevoked
	} else if verified.Status == StatusRefunded {
		txStatus = TxStatusRefunded
	}
	if _, err := appendTransactionTx(ctx, tx, sub.ID, offer.ID, &payerID, verified.ExternalTxID, TxPurchase, txStatus, offer.PriceMinor, offer.Currency, verified.ReceiptHash, "", verified.OccurredAt); err != nil {
		return nil, false, err
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &PurchaseActionResponse{
		OperationID:  opID,
		Entitlement:  buildEntitlement(&sub, nowUTC),
		Subscription: toSubscriptionView(sub, nowUTC),
	}
	if !isRestore {
		if err := saveOpTx(ctx, tx, payerID, beneficiaryProfileID, opID, CommandVerifyPurchase, payloadHash, resp); err != nil {
			return nil, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return resp, false, nil
}

func (r *pgRepository) CancelRenewalTx(ctx context.Context, payerID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*PurchaseActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if raw, hit, err := checkOpTx(ctx, tx, payerID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		var cached PurchaseActionResponse
		if err := json.Unmarshal(raw, &cached); err == nil && cached.Subscription.SubscriptionID != "" {
			return &cached, nil
		}
	}

	sub, err := scanSubscription(tx.QueryRowContext(ctx, `
		SELECT `+subSelectCols+`
		FROM billing_subscriptions s
		JOIN billing_offers o ON o.id = s.offer_id
		WHERE s.payer_account_id = $1::uuid AND s.status IN ($2, $3)
		FOR UPDATE OF s
	`, payerID, StatusActive, StatusGracePeriod))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock active subscription: %w", err)
	}
	if sub.Version != expectedVersion {
		return nil, ErrVersionConflict
	}

	sub.AutoRenew = false
	sub.Status = StatusCancelScheduled
	sub.Version++
	sub.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE billing_subscriptions
		SET status = $2, auto_renew = FALSE, version = $3, updated_at = $4
		WHERE id = $1::uuid
	`, sub.ID, sub.Status, sub.Version, nowUTC); err != nil {
		return nil, fmt.Errorf("cancel renewal: %w", err)
	}

	var cur string
	_ = tx.QueryRowContext(ctx, `SELECT currency FROM billing_offers WHERE id = $1::uuid`, sub.OfferID).Scan(&cur)
	extTxID := fmt.Sprintf("cancel-%s-v%d", sub.ID, sub.Version)
	if _, err := appendTransactionTx(ctx, tx, sub.ID, sub.OfferID, &payerID, extTxID, TxCancelRenewal, TxStatusVerified, 0, cur, "", "user disabled auto-renewal", nowUTC); err != nil {
		return nil, err
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &PurchaseActionResponse{
		OperationID:  opID,
		Entitlement:  buildEntitlement(&sub, nowUTC),
		Subscription: toSubscriptionView(sub, nowUTC),
	}
	if err := saveOpTx(ctx, tx, payerID, "", opID, CommandCancelRenewal, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) ApplyWebhookEventTx(ctx context.Context, ev ChannelEvent, nowUTC time.Time) (string, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	sub, err := scanSubscription(tx.QueryRowContext(ctx, `
		SELECT `+subSelectCols+`
		FROM billing_subscriptions s
		JOIN billing_offers o ON o.id = s.offer_id
		WHERE s.channel = $1 AND s.external_subscription_id = $2
		FOR UPDATE OF s
	`, ev.Channel, ev.ExternalSubscriptionID))
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("lock webhook subscription: %w", err)
	}

	// Check duplicate first so repeated webhooks return IGNORED_DUPLICATE idempotently.
	var exists bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM billing_transactions
			WHERE subscription_id = $1::uuid AND external_tx_id = $2 AND tx_type = $3
		)
	`, sub.ID, ev.ExternalTxID, ev.TxType).Scan(&exists); err != nil {
		return "", fmt.Errorf("check webhook duplicate: %w", err)
	}
	if exists {
		return WebhookResultIgnoredDuplicate, tx.Commit()
	}

	// Reject out-of-order stale events BEFORE inserting into the ledger so fake money rows are never recorded (TC 13-16).
	if ev.OccurredAt.Before(sub.LastSourceEventAt) ||
		((sub.Status == StatusRefunded || sub.Status == StatusRevoked) && ev.TargetSubStatus == StatusActive) {
		return WebhookResultIgnoredStale, tx.Commit()
	}

	var offerPrice int64
	var offerCurrency string
	if err := tx.QueryRowContext(ctx, `SELECT price_minor, currency FROM billing_offers WHERE id = $1::uuid`, sub.OfferID).Scan(&offerPrice, &offerCurrency); err != nil {
		return "", err
	}

	amount := offerPrice
	if ev.TxType == TxCancelRenewal || ev.TxType == TxRevoke {
		amount = 0
	}
	if _, err := appendTransactionTx(ctx, tx, sub.ID, sub.OfferID, nil, ev.ExternalTxID, ev.TxType, ev.TxStatus, amount, offerCurrency, "", "webhook event", ev.OccurredAt); err != nil {
		return "", err
	}

	sub.Status = ev.TargetSubStatus
	if ev.AutoRenew != nil {
		sub.AutoRenew = *ev.AutoRenew
	}
	if ev.PeriodStart != nil {
		sub.CurrentPeriodStart = ev.PeriodStart
	}
	if ev.PeriodEnd != nil {
		sub.CurrentPeriodEnd = ev.PeriodEnd
	}
	sub.LastSourceEventAt = ev.OccurredAt
	sub.Version++
	sub.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE billing_subscriptions
		SET status = $2, auto_renew = $3,
			current_period_start = $4, current_period_end = $5,
			last_source_event_at = $6, version = $7, updated_at = $8
		WHERE id = $1::uuid
	`, sub.ID, sub.Status, sub.AutoRenew, sub.CurrentPeriodStart, sub.CurrentPeriodEnd, sub.LastSourceEventAt, sub.Version, nowUTC); err != nil {
		return "", fmt.Errorf("apply webhook subscription update: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return WebhookResultProcessed, nil
}

func (r *pgRepository) ReconcileSubscriptionTx(ctx context.Context, financeActorID, subscriptionID, targetStatus, note string, expectedVersion int, nowUTC time.Time) (*Subscription, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	sub, err := scanSubscription(tx.QueryRowContext(ctx, `
		SELECT `+subSelectCols+`
		FROM billing_subscriptions s
		JOIN billing_offers o ON o.id = s.offer_id
		WHERE s.id = $1::uuid
		FOR UPDATE OF s
	`, subscriptionID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock subscription for reconcile: %w", err)
	}
	if sub.Version != expectedVersion {
		return nil, ErrVersionConflict
	}

	sub.Status = targetStatus
	if targetStatus == StatusRefunded || targetStatus == StatusPendingVerification {
		sub.AutoRenew = false
	}
	sub.Version++
	sub.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE billing_subscriptions
		SET status = $2, auto_renew = $3, version = $4, updated_at = $5
		WHERE id = $1::uuid
	`, sub.ID, sub.Status, sub.AutoRenew, sub.Version, nowUTC); err != nil {
		return nil, fmt.Errorf("reconcile subscription: %w", err)
	}

	var cur string
	_ = tx.QueryRowContext(ctx, `SELECT currency FROM billing_offers WHERE id = $1::uuid`, sub.OfferID).Scan(&cur)
	txStatus := TxStatusVerified
	if targetStatus == StatusRefunded {
		txStatus = TxStatusRefunded
	} else if targetStatus == StatusPendingVerification {
		txStatus = TxStatusPendingVerification
	}
	extTxID := fmt.Sprintf("ops06-%s-v%d", sub.ID, sub.Version)
	if _, err := appendTransactionTx(ctx, tx, sub.ID, sub.OfferID, &financeActorID, extTxID, TxReconcile, txStatus, 0, cur, "", note, nowUTC); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &sub, nil
}

func (r *pgRepository) queryTransactions(ctx context.Context, where string, args ...any) ([]Transaction, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT t.id, t.subscription_id, t.offer_id, o.code, s.channel, s.is_sandbox,
			s.external_subscription_id, t.actor_account_id::text, t.external_tx_id,
			t.tx_type, t.status, t.amount_minor, t.currency, t.note, t.occurred_at, t.created_at
		FROM billing_transactions t
		JOIN billing_subscriptions s ON s.id = t.subscription_id
		JOIN billing_offers o ON o.id = t.offer_id
		`+where+`
		ORDER BY t.occurred_at DESC, t.id DESC
		LIMIT $1
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list billing transactions: %w", err)
	}
	defer rows.Close()

	out := make([]Transaction, 0)
	for rows.Next() {
		var tx Transaction
		var actor sql.NullString
		if err := rows.Scan(
			&tx.ID, &tx.SubscriptionID, &tx.OfferID, &tx.OfferCode, &tx.Channel, &tx.IsSandbox,
			&tx.ExternalSubscriptionID, &actor, &tx.ExternalTxID,
			&tx.TxType, &tx.Status, &tx.AmountMinor, &tx.Currency, &tx.Note, &tx.OccurredAt, &tx.CreatedAt,
		); err != nil {
			return nil, err
		}
		if actor.Valid {
			v := actor.String
			tx.ActorAccountID = &v
		}
		out = append(out, tx)
	}
	return out, rows.Err()
}

func (r *pgRepository) ListTransactionsByPayer(ctx context.Context, payerID string, limit int) ([]Transaction, error) {
	if limit <= 0 || limit > config.BillingTxListMaxLimit {
		limit = config.BillingTxListDefaultLimit
	}
	return r.queryTransactions(ctx, `WHERE s.payer_account_id = $2::uuid`, limit, payerID)
}

func (r *pgRepository) ListTransactionsForOps(ctx context.Context, isSandbox *bool, limit int) ([]Transaction, error) {
	if limit <= 0 || limit > config.BillingTxListMaxLimit {
		limit = config.BillingTxListDefaultLimit
	}
	if isSandbox == nil {
		return r.queryTransactions(ctx, ``, limit)
	}
	return r.queryTransactions(ctx, `WHERE s.is_sandbox = $2`, limit, *isSandbox)
}

// OnAccountLockedTx is registered as a privacy.AccountLockedTxHook (SOLID DIP).
// When an account is deleted in Flow 10, active subscriptions are immediately revoked and recorded
// in the append-only ledger while keeping anonymized financial records intact for OPS06 reconciliation.
func OnAccountLockedTx(ctx context.Context, tx *sql.Tx, accountID string, nowUTC time.Time) error {
	rows, err := tx.QueryContext(ctx, `
		UPDATE billing_subscriptions s
		SET status = $2,
			auto_renew = FALSE,
			payer_account_id = NULL,
			beneficiary_profile_id = NULL,
			version = s.version + 1,
			updated_at = $3
		WHERE s.payer_account_id = $1::uuid
			AND s.status IN ($4, $5, $6, $7)
		RETURNING s.id::text, s.offer_id::text, s.version
	`, accountID, StatusRevoked, nowUTC, StatusPendingVerification, StatusActive, StatusCancelScheduled, StatusGracePeriod)
	if err != nil {
		return fmt.Errorf("revoke subscriptions on account lock: %w", err)
	}
	type revokedRow struct {
		subID   string
		offerID string
		ver     int
	}
	var updated []revokedRow
	for rows.Next() {
		var item revokedRow
		if err := rows.Scan(&item.subID, &item.offerID, &item.ver); err != nil {
			_ = rows.Close()
			return err
		}
		updated = append(updated, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	for _, item := range updated {
		var cur string
		if err := tx.QueryRowContext(ctx, `SELECT currency FROM billing_offers WHERE id = $1::uuid`, item.offerID).Scan(&cur); err != nil {
			return err
		}
		extTxID := fmt.Sprintf("acct-del-%s-v%d", item.subID, item.ver)
		if _, err := appendTransactionTx(ctx, tx, item.subID, item.offerID, nil, extTxID, TxRevoke, TxStatusRevoked, 0, cur, "", "account deletion requested", nowUTC); err != nil {
			return err
		}
	}

	// Detach any remaining historical subscriptions (EXPIRED/REFUNDED/REVOKED) so zero link to the deleted user remains.
	if _, err := tx.ExecContext(ctx, `
		UPDATE billing_subscriptions
		SET payer_account_id = NULL, beneficiary_profile_id = NULL, updated_at = $2
		WHERE payer_account_id = $1::uuid
	`, accountID, nowUTC); err != nil {
		return fmt.Errorf("detach historical subscriptions on account lock: %w", err)
	}
	return nil
}
