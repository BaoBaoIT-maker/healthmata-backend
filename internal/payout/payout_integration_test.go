package payout

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"

	authmodel "healthmata/internal/auth/model"
	"healthmata/internal/config"
	"healthmata/migrations"
)

func TestPayoutIntegrationPostgreSQL(t *testing.T) {
	_ = godotenv.Load("../../.env")
	dbURL := os.Getenv(config.EnvDatabaseURL)
	if dbURL == "" {
		t.Skip("DATABASE_URL is not set; skipping payout integration test")
	}

	adminDB, err := sql.Open("pgx", dbURL)
	if err != nil {
		t.Skipf("open DB failed: %v", err)
	}
	defer adminDB.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	if err := adminDB.PingContext(ctx); err != nil {
		t.Skipf("DB unreachable: %v", err)
	}

	schema := fmt.Sprintf("test_payout_%d", time.Now().UnixNano())
	if _, err := adminDB.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	defer func() {
		_, _ = adminDB.ExecContext(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	}()

	u, err := url.Parse(dbURL)
	if err != nil {
		t.Fatalf("parse dbURL: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	scopedURL := u.String()

	if err := migrations.RunUp(scopedURL); err != nil {
		t.Fatalf("migrations.RunUp failed: %v", err)
	}

	db, err := sql.Open("pgx", scopedURL)
	if err != nil {
		t.Fatalf("open scoped DB: %v", err)
	}
	defer db.Close()

	repo := NewRepository(db)
	svc := NewService(repo)

	// Seed users: finance preparer, finance reviewer, finance executor, doctor, patient.
	var finID, revID, execID, docUserID, patientID, profileID, doctorID, bookingID string
	mustScan := func(query string, dest *string, args ...any) {
		t.Helper()
		if err := db.QueryRowContext(ctx, query, args...).Scan(dest); err != nil {
			t.Fatalf("seed query failed: %v", err)
		}
	}
	mustScan(`INSERT INTO users (email, system_role) VALUES ('fin@test.dev', 'FINANCE') RETURNING id`, &finID)
	mustScan(`INSERT INTO users (email, system_role) VALUES ('rev@test.dev', 'FINANCE_REVIEWER') RETURNING id`, &revID)
	mustScan(`INSERT INTO users (email, system_role) VALUES ('exec@test.dev', 'FINANCE_EXECUTOR') RETURNING id`, &execID)
	mustScan(`INSERT INTO users (email, system_role) VALUES ('doc@test.dev', 'DOCTOR') RETURNING id`, &docUserID)
	mustScan(`INSERT INTO users (email, system_role) VALUES ('pat@test.dev', 'USER') RETURNING id`, &patientID)
	mustScan(`INSERT INTO profiles (owner_account_id, display_name) VALUES ($1::uuid, 'Patient') RETURNING id`, &profileID, patientID)
	mustScan(`INSERT INTO doctors (account_id, full_name, specialty_i18n, bio_i18n, experience_years, consultation_fee_minor, platform_fee_minor, currency, status) VALUES ($1::uuid, 'Dr. Test', '{"vi":"Đa khoa","en":"General"}'::jsonb, '{"vi":"BS","en":"MD"}'::jsonb, 5, 500000, 50000, 'VND', 'ACTIVE') RETURNING id`, &doctorID, docUserID)
	mustScan(`
		INSERT INTO consultation_bookings (
			booking_code, booker_account_id, patient_profile_id, doctor_id,
			slot_start_at, slot_end_at, hold_expires_at, quote_amount_minor, platform_fee_minor, currency, status
		) VALUES (
			'HM-PAY-001', $1::uuid, $2::uuid, $3::uuid,
			NOW() - INTERVAL '1 hour', NOW() - INTERVAL '30 minutes', NOW() - INTERVAL '55 minutes', 500000, 50000, 'VND', 'COMPLETED'
		) RETURNING id
	`, &bookingID, patientID, profileID, doctorID)

	if _, err := db.ExecContext(ctx, `
		INSERT INTO booking_transactions (booking_id, reference_code, kind, amount_minor, status)
		VALUES ($1::uuid, 'PAY-TEST-001', 'CHARGE', 500000, 'VERIFIED')
	`, bookingID); err != nil {
		t.Fatalf("seed booking_transactions failed: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO consultation_sessions (booking_id, room_name, channel, service_confirmed_at)
		VALUES ($1::uuid, 'hm-room-test', 'SANDBOX', NOW())
	`, bookingID); err != nil {
		t.Fatalf("seed consultation_sessions failed: %v", err)
	}

	// 1. Ensure -> Match -> Adjust -> VerifyPayee -> Propose
	p, err := svc.EnsurePayable(ctx, authmodel.RoleFinance, EnsurePayableRequest{BookingID: bookingID})
	if err != nil {
		t.Fatalf("EnsurePayable failed: %v", err)
	}
	if p.NetPayableMinor != 450000 {
		t.Fatalf("expected derived net 450000, got %d", p.NetPayableMinor)
	}
	if _, err := svc.MatchLedger(ctx, finID, authmodel.RoleFinance, p.ID); err != nil {
		t.Fatalf("MatchLedger failed: %v", err)
	}
	detail, err := svc.AddAdjustment(ctx, finID, authmodel.RoleFinance, p.ID, AddAdjustmentRequest{
		AmountMinor: -20000, Reason: "minor adjustment", EvidenceRef: "ev-1",
	})
	if err != nil || detail.Payable.NetPayableMinor != 430000 {
		t.Fatalf("AddAdjustment failed: %+v, err=%v", detail, err)
	}
	if _, err := svc.VerifyPayeeAccount(ctx, finID, authmodel.RoleFinance, doctorID, VerifyPayeeRequest{
		AccountHolderName: "DR TEST", BankName: "VCB", AccountLast4: "4321", EvidenceRef: "kyc-1",
	}); err != nil {
		t.Fatalf("VerifyPayeeAccount failed: %v", err)
	}
	p, err = svc.ProposePayout(ctx, finID, authmodel.RoleFinance, p.ID)
	if err != nil || p.ProposalStatus != ProposalPending || p.PayoutSnapshot == nil {
		t.Fatalf("ProposePayout failed: %+v, err=%v", p, err)
	}

	// 2. Updating payee account invalidates pending proposal.
	if _, err := svc.VerifyPayeeAccount(ctx, finID, authmodel.RoleFinance, doctorID, VerifyPayeeRequest{
		AccountHolderName: "DR TEST", BankName: "TCB", AccountLast4: "9876", EvidenceRef: "kyc-2",
	}); err != nil {
		t.Fatalf("re-verify payee failed: %v", err)
	}
	detail, err = svc.GetPayableDetail(ctx, authmodel.RoleFinance, p.ID)
	if err != nil || detail.Payable.ProposalStatus != ProposalNone {
		t.Fatalf("expected payee change to invalidate proposal, got %+v, err=%v", detail, err)
	}

	// 3. Re-propose -> SoD violation when preparer tries to review -> Reviewer approves -> Executor pays (idempotent).
	if _, err := svc.ProposePayout(ctx, finID, authmodel.RoleFinance, p.ID); err != nil {
		t.Fatalf("re-propose failed: %v", err)
	}
	_, err = svc.ReviewProposal(ctx, finID, authmodel.RoleFinanceReviewer, p.ID, ReviewProposalRequest{Decision: DecisionApproved})
	code, status := FromError(err)
	if code != SEPARATION_OF_DUTIES_VIOLATION || status != http.StatusForbidden {
		t.Fatalf("expected 403 SEPARATION_OF_DUTIES_VIOLATION, got %d %s", status, code)
	}
	p, err = svc.ReviewProposal(ctx, revID, authmodel.RoleFinanceReviewer, p.ID, ReviewProposalRequest{Decision: DecisionApproved})
	if err != nil || p.ProposalStatus != ProposalApproved {
		t.Fatalf("ReviewProposal APPROVED failed: %+v, err=%v", p, err)
	}
	paid1, err := svc.ExecutePayout(ctx, execID, authmodel.RoleFinanceExecutor, p.ID)
	if err != nil || paid1.PayoutStatus != PayoutPaid || paid1.PayoutReference == nil {
		t.Fatalf("ExecutePayout failed: %+v, err=%v", paid1, err)
	}
	paid2, err := svc.ExecutePayout(ctx, execID, authmodel.RoleFinanceExecutor, p.ID)
	if err != nil || *paid2.PayoutReference != *paid1.PayoutReference {
		t.Fatalf("expected ExecutePayout idempotency, got ref1=%v ref2=%v err=%v", paid1.PayoutReference, paid2.PayoutReference, err)
	}

	// 4. DOC08 doctor statements.
	stmts, err := svc.ListDoctorStatements(ctx, docUserID, authmodel.RoleDoctor, 20)
	if err != nil || len(stmts.Items) != 1 || stmts.Items[0].NetPayableMinor != 430000 {
		t.Fatalf("ListDoctorStatements unexpected: %+v, err=%v", stmts, err)
	}

	// 5. Flow 17 DIP hook PlaceHoldForBooking on a second unpaid booking.
	var booking2ID string
	mustScan(`
		INSERT INTO consultation_bookings (
			booking_code, booker_account_id, patient_profile_id, doctor_id,
			slot_start_at, slot_end_at, hold_expires_at, quote_amount_minor, platform_fee_minor, currency, status
		) VALUES (
			'HM-PAY-002', $1::uuid, $2::uuid, $3::uuid,
			NOW() + INTERVAL '1 day', NOW() + INTERVAL '1 day 30 minutes', NOW() + INTERVAL '5 minutes', 500000, 50000, 'VND', 'CONFIRMED'
		) RETURNING id
	`, &booking2ID, patientID, profileID, doctorID)
	if err := svc.PlaceHoldForBooking(ctx, booking2ID, "Dispute HOLD from Flow 17", revID); err != nil {
		t.Fatalf("PlaceHoldForBooking failed: %v", err)
	}
	p2, err := svc.EnsurePayable(ctx, authmodel.RoleFinance, EnsurePayableRequest{BookingID: booking2ID})
	if err != nil || !p2.IsOnHold {
		t.Fatalf("expected booking2 payable to be on hold, got %+v, err=%v", p2, err)
	}

	// 6. Flow 09 GetOperationReceipt scoped strictly to actor_account_id.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO operations (id, actor_account_id, resource_scope, command_type, payload_hash, status, response_payload)
		VALUES ('op-sync-1', $1::uuid, 'SUPPORT', 'SUBMIT_SUPPORT_CASE', 'hash1', 'SUCCEEDED', '{"case_code":"CASE-001"}'::jsonb)
	`, patientID); err != nil {
		t.Fatalf("seed operation failed: %v", err)
	}
	rec, err := svc.GetOperationReceipt(ctx, patientID, "op-sync-1")
	if err != nil || rec.Status != "SUCCEEDED" {
		t.Fatalf("GetOperationReceipt for owner failed: %+v, err=%v", rec, err)
	}
	if _, err := svc.GetOperationReceipt(ctx, docUserID, "op-sync-1"); err == nil {
		t.Fatal("expected different actor to get NOT_FOUND on another user's operation")
	}
}
