package billing_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"

	"healthmata/internal/billing"
	"healthmata/internal/config"
	"healthmata/internal/privacy"
	"healthmata/pkg/id"
)

func openIntegrationDB(t *testing.T) *sql.DB {
	t.Helper()
	_ = godotenv.Load("../../.env")
	dsn := strings.TrimSpace(os.Getenv(config.EnvDatabaseURL))
	if dsn == "" {
		t.Skip("skipping PostgreSQL integration test: DATABASE_URL is empty")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Skipf("skipping PostgreSQL integration test: open db failed: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		t.Skipf("skipping PostgreSQL integration test: db unreachable: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestPostgreSQL_BillingFlow13_Integration(t *testing.T) {
	db := openIntegrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	ownerID := id.NewUUID()
	otherID := id.NewUUID()
	financeID := id.NewUUID()
	profileID := id.NewUUID()
	delReqID := id.NewUUID()
	extSubID := "SUB-IT-" + strings.ToUpper(strings.ReplaceAll(ownerID, "-", "")[:8])
	extTxID := "TX-IT-" + strings.ToUpper(strings.ReplaceAll(ownerID, "-", "")[:8])
	ownerEmail := "it-bill-owner-" + ownerID[:8] + "@example.com"
	otherEmail := "it-bill-other-" + otherID[:8] + "@example.com"
	financeEmail := "it-bill-fin-" + financeID[:8] + "@example.com"
	nowUTC := time.Now().UTC()

	t.Cleanup(func() {
		cc, cancelClean := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancelClean()
		_, _ = db.ExecContext(cc, `DELETE FROM billing_transactions WHERE subscription_id IN (SELECT id FROM billing_subscriptions WHERE external_subscription_id = $1)`, extSubID)
		_, _ = db.ExecContext(cc, `DELETE FROM billing_subscriptions WHERE external_subscription_id = $1`, extSubID)
		_, _ = db.ExecContext(cc, `DELETE FROM privacy_deletion_requests WHERE id = $1::uuid`, delReqID)
		_, _ = db.ExecContext(cc, `DELETE FROM profiles WHERE id = $1::uuid`, profileID)
		_, _ = db.ExecContext(cc, `DELETE FROM users WHERE id IN ($1::uuid, $2::uuid, $3::uuid)`, ownerID, otherID, financeID)
	})

	mustExec := func(label, q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s failed: %v", label, err)
		}
	}

	mustExec("insert owner", `INSERT INTO users (id, full_name, email, status, system_role, email_verified_at, first_setup_completed) VALUES ($1::uuid, 'IT Bill Owner', $2, 'active', 'USER', $3, TRUE)`, ownerID, ownerEmail, nowUTC)
	mustExec("insert other", `INSERT INTO users (id, full_name, email, status, system_role, email_verified_at, first_setup_completed) VALUES ($1::uuid, 'IT Bill Other', $2, 'active', 'USER', $3, TRUE)`, otherID, otherEmail, nowUTC)
	mustExec("insert finance", `INSERT INTO users (id, full_name, email, status, system_role, email_verified_at, first_setup_completed) VALUES ($1::uuid, 'IT Finance', $2, 'active', 'FINANCE', $3, TRUE)`, financeID, financeEmail, nowUTC)
	mustExec("insert profile", `INSERT INTO profiles (id, owner_account_id, display_name, timezone) VALUES ($1::uuid, $2::uuid, 'IT Bill Profile', 'UTC')`, profileID, ownerID)

	repo := billing.NewRepository(db)
	offer, err := repo.GetOfferByCode(ctx, "family_plus_monthly")
	if err != nil {
		t.Fatalf("GetOfferByCode failed: %v", err)
	}

	// 1. Purchase verified -> ACTIVE + partial covering index hit
	verified := billing.VerifiedPurchase{
		Channel: billing.ChannelSandboxSimulator, OfferCode: offer.Code,
		ExternalSubscriptionID: extSubID, ExternalTxID: extTxID,
		IsSandbox: true, Status: billing.StatusActive, AutoRenew: true,
		PeriodStart: nowUTC, PeriodEnd: nowUTC.Add(config.BillingMonthlyDuration),
		OccurredAt: nowUTC, ReceiptHash: "it-receipt-hash",
	}
	res, _, err := repo.UpsertVerifiedPurchaseTx(ctx, ownerID, profileID, *offer, verified, false, "it-bill-op-"+ownerID[:8], "hash-1", nowUTC)
	if err != nil || !res.Entitlement.HasActivePlus {
		t.Fatalf("UpsertVerifiedPurchaseTx failed: res=%+v err=%v", res, err)
	}
	hasFeat, err := repo.HasActiveFeature(ctx, ownerID, config.FeatureReportTemplateFamilyPlus, nowUTC)
	if err != nil || !hasFeat {
		t.Fatalf("expected HasActiveFeature=true, got %v err=%v", hasFeat, err)
	}

	// 2. Account B binding conflict
	if _, _, err := repo.UpsertVerifiedPurchaseTx(ctx, otherID, "", *offer, verified, true, "", "", nowUTC); !errors.Is(err, billing.ErrBindingConflict) {
		t.Fatalf("expected ErrBindingConflict, got %v", err)
	}

	// 2b. Overlapping second active subscription for same owner returns 409 ErrResourceState (not 500 unique violation)
	overlap := verified
	overlap.ExternalSubscriptionID = "SUB-OV-" + strings.ToUpper(strings.ReplaceAll(ownerID, "-", "")[:8])
	overlap.ExternalTxID = "TX-OV-" + strings.ToUpper(strings.ReplaceAll(ownerID, "-", "")[:8])
	if _, _, err := repo.UpsertVerifiedPurchaseTx(ctx, ownerID, profileID, *offer, overlap, false, "it-bill-ov-"+ownerID[:8], "hash-ov", nowUTC); !errors.Is(err, billing.ErrResourceState) {
		t.Fatalf("expected ErrResourceState on overlapping active sub, got %v", err)
	}

	// 3. Cancel renewal keeps access active until period end
	cancelRes, err := repo.CancelRenewalTx(ctx, ownerID, res.Subscription.Version, "it-bill-cancel-"+ownerID[:8], "hash-cancel", nowUTC)
	if err != nil || cancelRes.Subscription.Status != billing.StatusCancelScheduled || !cancelRes.Entitlement.HasActivePlus {
		t.Fatalf("CancelRenewalTx failed: %+v err=%v", cancelRes, err)
	}

	// 4. Stale renewal webhook ignored AND appends zero fake money rows
	var txBefore int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM billing_transactions WHERE subscription_id = $1::uuid`, res.Subscription.SubscriptionID).Scan(&txBefore)
	autoRenew := true
	staleRes, err := repo.ApplyWebhookEventTx(ctx, billing.ChannelEvent{
		Channel: billing.ChannelSandboxSimulator, ExternalSubscriptionID: extSubID,
		ExternalTxID: "WH-STALE-" + ownerID[:8], TxType: billing.TxRenewal,
		TargetSubStatus: billing.StatusActive, TxStatus: billing.TxStatusVerified,
		AutoRenew: &autoRenew, OccurredAt: nowUTC.Add(-time.Hour),
	}, nowUTC)
	if err != nil || staleRes != billing.WebhookResultIgnoredStale {
		t.Fatalf("expected IGNORED_STALE webhook, got %s err=%v", staleRes, err)
	}
	var txAfter int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM billing_transactions WHERE subscription_id = $1::uuid`, res.Subscription.SubscriptionID).Scan(&txAfter)
	if txAfter != txBefore {
		t.Fatalf("stale webhook polluted billing_transactions ledger: before=%d after=%d", txBefore, txAfter)
	}

	// 4b. Ops query separates sandbox vs production rows
	sbxTrue := true
	sbxFalse := false
	sbxList, err := repo.ListTransactionsForOps(ctx, &sbxTrue, 50)
	if err != nil || len(sbxList) == 0 {
		t.Fatalf("expected sandbox transactions in ListTransactionsForOps(true), got %d err=%v", len(sbxList), err)
	}
	prodList, err := repo.ListTransactionsForOps(ctx, &sbxFalse, 50)
	if err != nil {
		t.Fatalf("ListTransactionsForOps(false) failed: %v", err)
	}
	for _, item := range prodList {
		if item.ExternalSubscriptionID == extSubID {
			t.Fatalf("sandbox transaction leaked into production ops list")
		}
	}

	// 5. Flow 10 account deletion hook revokes subscription & preserves anonymized ledger row
	privacyRepo := privacy.NewRepository(db, billing.OnAccountLockedTx)
	if _, _, err := privacyRepo.CreateDeletionRequestTx(ctx, privacy.DeletionRequest{
		ID: delReqID, AccountID: &ownerID, TrackingCode: "DEL-BL" + strings.ToUpper(strings.ReplaceAll(ownerID, "-", "")[:6]),
		TrackingTokenHash: "it-del-bill", RequestedAt: nowUTC,
	}, "it-del-bill-"+ownerID[:8], "hash-del-bill", nowUTC); err != nil {
		t.Fatalf("CreateDeletionRequestTx failed: %v", err)
	}
	if err := privacyRepo.ExecuteAccountPurge(ctx, delReqID, ownerID, nowUTC); err != nil {
		t.Fatalf("ExecuteAccountPurge failed: %v", err)
	}

	var subStatus string
	var payer sql.NullString
	var txCount int
	if err := db.QueryRowContext(ctx, `SELECT status, payer_account_id::text FROM billing_subscriptions WHERE external_subscription_id = $1`, extSubID).Scan(&subStatus, &payer); err != nil {
		t.Fatalf("query revoked sub: %v", err)
	}
	if subStatus != billing.StatusRevoked || payer.Valid {
		t.Fatalf("expected REVOKED subscription with NULL payer after purge, got status=%s payerValid=%v", subStatus, payer.Valid)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM billing_transactions WHERE subscription_id = $1::uuid`, res.Subscription.SubscriptionID).Scan(&txCount); err != nil {
		t.Fatalf("query preserved transactions: %v", err)
	}
	if txCount < 2 {
		t.Fatalf("expected immutable billing_transactions preserved after purge, got %d", txCount)
	}
}
