package migrations_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"

	"healthmata/internal/config"
	"healthmata/migrations"
)

const (
	testEmail          = "test@gmail.com"
	testPhone          = "0901234567"
	nonExistentUserID  = "00000000-0000-0000-0000-000000000000"
	testSocialProvider = "google"
	testProviderUserID = "google-uid-123"
)

var expectedFiles = []string{
	"000001_create_users_table.up.sql",
	"000001_create_users_table.down.sql",
	"000002_create_social_accounts_table.up.sql",
	"000002_create_social_accounts_table.down.sql",
	"000003_create_refresh_tokens_table.up.sql",
	"000003_create_refresh_tokens_table.down.sql",
	"000004_create_otp_requests_table.up.sql",
	"000004_create_otp_requests_table.down.sql",
	"000005_create_user_sessions_table.up.sql",
	"000005_create_user_sessions_table.down.sql",
	"000006_create_profiles_table.up.sql",
	"000006_create_profiles_table.down.sql",
	"000007_create_medication_schedules_table.up.sql",
	"000007_create_medication_schedules_table.down.sql",
	"000008_create_operations_table.up.sql",
	"000008_create_operations_table.down.sql",
	"000009_add_email_verified_at_to_users.up.sql",
	"000009_add_email_verified_at_to_users.down.sql",
	"000010_create_dose_events_table.up.sql",
	"000010_create_dose_events_table.down.sql",
	"000011_create_health_tables.up.sql",
	"000011_create_health_tables.down.sql",
	"000012_create_reminder_tables.up.sql",
	"000012_create_reminder_tables.down.sql",
	"000013_create_report_tables.up.sql",
	"000013_create_report_tables.down.sql",
	"000014_hardening_constraints_and_indexes.up.sql",
	"000014_hardening_constraints_and_indexes.down.sql",
	"000015_create_family_and_access_grants.up.sql",
	"000015_create_family_and_access_grants.down.sql",
	"000016_create_care_tasks_and_handoffs.up.sql",
	"000016_create_care_tasks_and_handoffs.down.sql",
	"000017_create_privacy_exports_and_deletions.up.sql",
	"000017_create_privacy_exports_and_deletions.down.sql",
	"000018_create_billing_and_rbac.up.sql",
	"000018_create_billing_and_rbac.down.sql",
	"000019_create_consultation_and_stripe.up.sql",
	"000019_create_consultation_and_stripe.down.sql",
	"000020_add_consultation_patient_profile_index.up.sql",
	"000020_add_consultation_patient_profile_index.down.sql",
	"000021_create_consultation_session_packet_doc.up.sql",
	"000021_create_consultation_session_packet_doc.down.sql",
	"000022_create_support_cases_and_rbac.up.sql",
	"000022_create_support_cases_and_rbac.down.sql",
	"000023_create_payout_and_ledger.up.sql",
	"000023_create_payout_and_ledger.down.sql",
}

var expectedTables = []string{
	"users",
	"social_accounts",
	"refresh_tokens",
	"otp_requests",
	"user_sessions",
	"profiles",
	"medication_schedules",
	"schedule_revisions",
	"dose_occurrences",
	"operations",
	"dose_events",
	"question_bank_versions",
	"question_bank_questions",
	"health_checkin_sessions",
	"health_checkin_answers",
	"health_records",
	"health_record_revisions",
	"reminder_preferences",
	"device_registrations",
	"report_jobs",
	"ai_report_generations",
	"family_invitations",
	"access_grants",
	"access_grant_revisions",
	"care_tasks",
	"care_task_handoffs",
	"care_task_events",
	"care_task_reminder_preferences",
	"privacy_export_jobs",
	"privacy_deletion_requests",
	"billing_offers",
	"billing_subscriptions",
	"billing_transactions",
	"doctors",
	"consultation_bookings",
	"booking_transactions",
	"consultation_packets",
	"consultation_sessions",
	"consultation_documents",
	"support_cases",
	"support_case_events",
	"doctor_payout_accounts",
	"consultation_payables",
	"ledger_adjustments",
}

var expectedIndexes = []string{
	"uq_users_email",
	"uq_users_email_lower",
	"uq_users_phone",
	"uq_social_accounts_provider_user",
	"idx_refresh_tokens_user_id",
	"idx_refresh_tokens_token_hash",
	"idx_otp_requests_identifier",
	"idx_otp_requests_identifier_purpose_created",
	"idx_user_sessions_user_id",
	"idx_user_sessions_refresh_token_id",
	"idx_profiles_owner_account_id",
	"idx_medication_schedules_profile_id",
	"uq_schedule_revisions_version",
	"idx_dose_occurrences_profile_time",
	"idx_dose_occurrences_schedule_id",
	"idx_operations_profile_id",
	"idx_dose_events_occurrence_recorded_id",
	"idx_dose_events_profile_recorded",
	"idx_question_bank_questions_version_order",
	"idx_health_checkin_sessions_profile_created",
	"idx_health_checkin_answers_session",
	"idx_health_records_profile_recorded",
	"idx_health_records_profile_type_recorded",
	"idx_health_records_checkin_session_id",
	"idx_health_records_profile_active_recorded",
	"idx_health_record_revisions_record",
	"idx_device_registrations_account_active",
	"idx_report_jobs_profile_created",
	"idx_report_jobs_status_updated",
	"idx_ai_report_generations_report",
	"uq_family_invitations_code",
	"idx_family_invitations_profile_open",
	"idx_family_invitations_email_open",
	"uq_access_grants_active",
	"idx_access_grants_grantee_active",
	"idx_access_grants_owner_active",
	"uq_access_grant_revisions_version",
	"idx_access_grant_revisions_grant",
	"idx_care_tasks_profile_status_due",
	"idx_care_tasks_current_assignee",
	"idx_care_tasks_invited_assignee",
	"uq_care_task_handoffs_pending",
	"idx_care_task_events_task_created",
	"idx_privacy_export_jobs_profile_created",
	"idx_privacy_export_jobs_profile_open",
	"uq_privacy_deletion_tracking_code",
	"uq_privacy_deletion_active",
	"uq_billing_offers_code",
	"uq_billing_subscriptions_channel_ext",
	"uq_billing_subscriptions_active_payer",
	"idx_billing_subscriptions_payer_updated",
	"uq_billing_transactions_sub_ext_type",
	"idx_billing_transactions_sub_occurred",
	"uq_consultation_bookings_code",
	"uq_consultation_bookings_doctor_slot_active",
	"idx_consultation_bookings_booker_created",
	"idx_consultation_bookings_doctor_start",
	"idx_consultation_bookings_patient_profile",
	"uq_booking_transactions_reference",
	"uq_booking_transactions_verified_charge",
	"uq_booking_transactions_active_refund",
	"idx_booking_transactions_booking_kind",
	"uq_consultation_packets_booking_active",
	"uq_consultation_packets_booking_version",
	"uq_consultation_documents_booking_draft",
	"uq_consultation_documents_booking_version",
	"idx_support_cases_reporter_created",
	"idx_support_cases_queue",
	"idx_support_case_events_case_created",
	"idx_consultation_payables_status_updated",
	"idx_ledger_adjustments_payable_created",
}

// TestEmbeddedMigrationFiles verifies that all 5 up/down SQL pairs are present and non-empty.
func TestEmbeddedMigrationFiles(t *testing.T) {
	for _, name := range expectedFiles {
		content, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatalf("missing migration file %s: %v", name, err)
		}
		if len(strings.TrimSpace(string(content))) == 0 {
			t.Fatalf("migration file %s is empty", name)
		}
	}
}

// TestAuthMigrationsEndToEnd executes TC-BE-GO-002-001 through TC-BE-GO-002-005 against PostgreSQL
// inside an isolated temporary schema so existing database tables are never affected.
func TestAuthMigrationsEndToEnd(t *testing.T) {
	_ = godotenv.Load("../.env")
	dbURL := os.Getenv(config.EnvDatabaseURL)
	if dbURL == "" {
		t.Skip("skipping live PostgreSQL migration test: DATABASE_URL is not set")
	}

	db, err := sql.Open("pgx", dbURL)
	if err != nil {
		t.Skipf("skipping live PostgreSQL migration test: open failed: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("skipping live PostgreSQL migration test: database unreachable: %v", err)
	}

	schemaName := fmt.Sprintf("test_auth_%d", time.Now().UnixNano())
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatalf("create isolated test schema: %v", err)
	}
	defer func() {
		_, _ = db.ExecContext(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
	}()

	scopedURL, err := withSearchPath(dbURL, schemaName)
	if err != nil {
		t.Fatalf("build scoped database URL: %v", err)
	}

	// TC-BE-GO-002-001 — Run Migration Up
	if err := migrations.RunUp(scopedURL); err != nil {
		t.Fatalf("TC-BE-GO-002-001 failed (RunUp): %v", err)
	}

	for _, table := range expectedTables {
		if !tableExists(t, db, schemaName, table) {
			t.Fatalf("TC-BE-GO-002-001 failed: table %q was not created", table)
		}
	}

	for _, idx := range expectedIndexes {
		if !indexExists(t, db, schemaName, idx) {
			t.Fatalf("TC-BE-GO-002-001 failed: index/constraint %q was not created", idx)
		}
	}

	// TC-BE-GO-002-003 — Duplicate Email
	insertEmailSQL := fmt.Sprintf(`INSERT INTO %s.users (email) VALUES ($1)`, schemaName)
	if _, err := db.ExecContext(ctx, insertEmailSQL, testEmail); err != nil {
		t.Fatalf("TC-BE-GO-002-003 setup failed (insert user A email): %v", err)
	}
	if _, err := db.ExecContext(ctx, insertEmailSQL, testEmail); err == nil {
		t.Fatalf("TC-BE-GO-002-003 failed: expected duplicate email %q to be rejected", testEmail)
	}
	if _, err := db.ExecContext(ctx, insertEmailSQL, strings.ToUpper(testEmail)); err == nil {
		t.Fatalf("TC-BE-GO-002-003 failed: expected case-insensitive duplicate email %q to be rejected", strings.ToUpper(testEmail))
	}

	// Verify caregiver deletion preserves owner health_records row and sets actor_account_id = NULL.
	var ownerID, caregiverID, ownerProfileID, recordID string
	if err := db.QueryRowContext(ctx, fmt.Sprintf(`INSERT INTO %s.users (email) VALUES ($1) RETURNING id`, schemaName), "owner-setnull@example.com").Scan(&ownerID); err != nil {
		t.Fatalf("insert owner user failed: %v", err)
	}
	if err := db.QueryRowContext(ctx, fmt.Sprintf(`INSERT INTO %s.users (email) VALUES ($1) RETURNING id`, schemaName), "caregiver-setnull@example.com").Scan(&caregiverID); err != nil {
		t.Fatalf("insert caregiver user failed: %v", err)
	}
	if err := db.QueryRowContext(ctx, fmt.Sprintf(`INSERT INTO %s.profiles (owner_account_id, display_name) VALUES ($1, $2) RETURNING id`, schemaName), ownerID, "Owner").Scan(&ownerProfileID); err != nil {
		t.Fatalf("insert owner profile failed: %v", err)
	}
	if err := db.QueryRowContext(ctx, fmt.Sprintf(`INSERT INTO %s.health_records (profile_id, actor_account_id, record_type, metric_type, recorded_for_at) VALUES ($1, $2, 'MEASUREMENT', 'HEART_RATE', NOW()) RETURNING id`, schemaName), ownerProfileID, caregiverID).Scan(&recordID); err != nil {
		t.Fatalf("insert caregiver-authored health record failed: %v", err)
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s.users WHERE id = $1`, schemaName), caregiverID); err != nil {
		t.Fatalf("delete caregiver user failed: %v", err)
	}
	var nullActor sql.NullString
	if err := db.QueryRowContext(ctx, fmt.Sprintf(`SELECT actor_account_id::text FROM %s.health_records WHERE id = $1`, schemaName), recordID).Scan(&nullActor); err != nil {
		t.Fatalf("owner health_records row should survive caregiver deletion: %v", err)
	}
	if nullActor.Valid {
		t.Fatalf("expected actor_account_id to be NULL after caregiver deletion, got %q", nullActor.String)
	}

	// TC-BE-GO-002-004 — Duplicate Phone
	insertPhoneSQL := fmt.Sprintf(`INSERT INTO %s.users (phone) VALUES ($1)`, schemaName)
	if _, err := db.ExecContext(ctx, insertPhoneSQL, testPhone); err != nil {
		t.Fatalf("TC-BE-GO-002-004 setup failed (insert user A phone): %v", err)
	}
	if _, err := db.ExecContext(ctx, insertPhoneSQL, testPhone); err == nil {
		t.Fatalf("TC-BE-GO-002-004 failed: expected duplicate phone %q to be rejected", testPhone)
	}

	// TC-BE-GO-002-005 — Foreign Key Social Account
	insertSocialSQL := fmt.Sprintf(
		`INSERT INTO %s.social_accounts (user_id, provider, provider_user_id) VALUES ($1, $2, $3)`,
		schemaName,
	)
	if _, err := db.ExecContext(ctx, insertSocialSQL, nonExistentUserID, testSocialProvider, testProviderUserID); err == nil {
		t.Fatalf("TC-BE-GO-002-005 failed: expected foreign key violation for non-existent user_id")
	}

	// TC-BE-GO-002-002 — Rollback Migration Down
	if err := migrations.RunDown(scopedURL); err != nil {
		t.Fatalf("TC-BE-GO-002-002 failed (RunDown): %v", err)
	}

	for _, table := range expectedTables {
		if tableExists(t, db, schemaName, table) {
			t.Fatalf("TC-BE-GO-002-002 failed: table %q still exists after rollback", table)
		}
	}
}

func withSearchPath(rawURL, schema string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func tableExists(t *testing.T, db *sql.DB, schema, table string) bool {
	t.Helper()
	var exists bool
	err := db.QueryRow(
		`SELECT EXISTS (
			SELECT 1 FROM information_schema.tables
			WHERE table_schema = $1 AND table_name = $2
		)`,
		schema, table,
	).Scan(&exists)
	if err != nil {
		t.Fatalf("check table %s.%s existence: %v", schema, table, err)
	}
	return exists
}

func indexExists(t *testing.T, db *sql.DB, schema, index string) bool {
	t.Helper()
	var exists bool
	err := db.QueryRow(
		`SELECT EXISTS (
			SELECT 1 FROM pg_indexes
			WHERE schemaname = $1 AND indexname = $2
		)`,
		schema, index,
	).Scan(&exists)
	if err != nil {
		t.Fatalf("check index %s.%s existence: %v", schema, index, err)
	}
	return exists
}
