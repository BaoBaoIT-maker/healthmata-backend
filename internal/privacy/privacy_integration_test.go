package privacy_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"

	"healthmata/internal/caretask"
	"healthmata/internal/config"
	"healthmata/internal/privacy"
	"healthmata/pkg/id"
)

func openIntegrationDB(t *testing.T) *sql.DB {
	t.Helper()
	// Load .env only for unset vars so explicit offline DATABASE_URL skips cleanly.
	_ = godotenv.Load("../../.env")
	dsn := strings.TrimSpace(os.Getenv(config.EnvDatabaseURL))
	if dsn == "" {
		t.Skip("skipping PostgreSQL integration test: DATABASE_URL is empty")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Skipf("skipping PostgreSQL integration test: open db failed: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		t.Skipf("skipping PostgreSQL integration test: db unreachable: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestPostgreSQL_PrivacyFlow10_Integration(t *testing.T) {
	db := openIntegrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	ownerID := id.NewUUID()
	caregiverID := id.NewUUID()
	ownerProfileID := id.NewUUID()
	cgProfileID := id.NewUUID()
	ownerEmail := "it-owner-" + strings.ReplaceAll(ownerID, "-", "")[:12] + "@example.com"
	cgEmail := "it-cg-" + strings.ReplaceAll(caregiverID, "-", "")[:12] + "@example.com"
	ownerPhone := "+849" + strings.ReplaceAll(ownerID, "-", "")[:8]

	scheduleID := id.NewUUID()
	occInID := "occ-in-" + ownerID[:8]
	occNextMidnightID := "occ-mid-" + ownerID[:8]
	sessionID := id.NewUUID()
	healthRecID := id.NewUUID()
	taskID := id.NewUUID()
	pendingInviteID := id.NewUUID()
	grantID := id.NewUUID()
	opID := "it-op-" + ownerID[:8]
	delReqID := id.NewUUID()
	failDelReqID := id.NewUUID()
	trackingCode := "DEL-IT" + strings.ToUpper(strings.ReplaceAll(ownerID, "-", "")[:6])
	failTrackingCode := "DEL-FL" + strings.ToUpper(strings.ReplaceAll(ownerID, "-", "")[:6])

	// Cleanup runs even if assertions fail so live DB stays clean.
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanCancel()
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM privacy_deletion_requests WHERE id IN ($1::uuid, $2::uuid)`, delReqID, failDelReqID)
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM otp_requests WHERE LOWER(identifier) IN (LOWER($1), LOWER($2))`, ownerEmail, ownerPhone)
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM care_tasks WHERE id = $1::uuid`, taskID)
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM family_invitations WHERE id = $1::uuid`, pendingInviteID)
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM dose_occurrences WHERE id IN ($1, $2)`, occInID, occNextMidnightID)
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM profiles WHERE id IN ($1::uuid, $2::uuid)`, ownerProfileID, cgProfileID)
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM users WHERE id IN ($1::uuid, $2::uuid)`, ownerID, caregiverID)
	})

	// Choose a completed calendar day (2 days ago UTC) so to_date+1 00:00:00 UTC is BEFORE cutoff_at.
	// This directly tests Defect 1: <= rangeEnd would mistakenly include the next-day midnight record.
	targetDay := time.Now().UTC().Truncate(24 * time.Hour).AddDate(0, 0, -2)
	targetDateStr := targetDay.Format("2006-01-02")
	inRangeTime := targetDay.Add(12 * time.Hour)
	nextDayMidnight := targetDay.AddDate(0, 0, 1) // exact 00:00:00.000000 of to_date+1
	nowUTC := time.Now().UTC()

	mustExec := func(label, q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s failed: %v", label, err)
		}
	}

	// 1. Seed users & profiles (UTC timezone so midnight boundary is unambiguous).
	mustExec("insert owner user", `INSERT INTO users (id, full_name, email, phone, status, email_verified_at, first_setup_completed) VALUES ($1::uuid, 'IT Owner', $2, $3, 'active', $4, TRUE)`, ownerID, ownerEmail, ownerPhone, nowUTC)
	mustExec("insert caregiver user", `INSERT INTO users (id, full_name, email, status, email_verified_at, first_setup_completed) VALUES ($1::uuid, 'IT Caregiver', $2, 'active', $3, TRUE)`, caregiverID, cgEmail, nowUTC)
	mustExec("insert owner profile", `INSERT INTO profiles (id, owner_account_id, display_name, timezone) VALUES ($1::uuid, $2::uuid, 'Owner Profile', 'UTC')`, ownerProfileID, ownerID)
	mustExec("insert caregiver profile", `INSERT INTO profiles (id, owner_account_id, display_name, timezone) VALUES ($1::uuid, $2::uuid, 'Caregiver Profile', 'UTC')`, cgProfileID, caregiverID)

	// 2. Seed medication schedule, revision, occurrences, and dose events (1 in-range + 1 at exact next-day midnight).
	mustExec("insert schedule", `INSERT INTO medication_schedules (id, profile_id, current_version, status) VALUES ($1::uuid, $2::uuid, 1, 'ACTIVE')`, scheduleID, ownerProfileID)
	mustExec("insert schedule revision", `INSERT INTO schedule_revisions (schedule_id, version, effective_at, medication_name, instructions, recurrence_type, recurrence_rule, timezone, actor_account_id, created_at) VALUES ($1::uuid, 1, $2, 'Metformin', 'After meal', 'DAILY', '{"times":["08:00"]}'::jsonb, 'UTC', $3::uuid, $2)`, scheduleID, inRangeTime, ownerID)
	mustExec("insert occ in range", `INSERT INTO dose_occurrences (id, schedule_id, schedule_version, profile_id, scheduled_at, timezone, status, version, created_at) VALUES ($1, $2::uuid, 1, $3::uuid, $4, 'UTC', 'TAKEN', 1, $4)`, occInID, scheduleID, ownerProfileID, inRangeTime)
	mustExec("insert occ next midnight", `INSERT INTO dose_occurrences (id, schedule_id, schedule_version, profile_id, scheduled_at, timezone, status, version, created_at) VALUES ($1, $2::uuid, 1, $3::uuid, $4, 'UTC', 'TAKEN', 1, $4)`, occNextMidnightID, scheduleID, ownerProfileID, nextDayMidnight)
	mustExec("insert dose event in range", `INSERT INTO dose_events (occurrence_id, profile_id, operation_id, actor_account_id, event_type, reported_taken_at, recorded_at, note) VALUES ($1, $2::uuid, 'op-in', $3::uuid, 'CONFIRM_TAKEN', $4, $4, 'in-range')`, occInID, ownerProfileID, ownerID, inRangeTime)
	mustExec("insert dose event next midnight", `INSERT INTO dose_events (occurrence_id, profile_id, operation_id, actor_account_id, event_type, reported_taken_at, recorded_at, note) VALUES ($1, $2::uuid, 'op-mid', $3::uuid, 'CONFIRM_TAKEN', $4, $4, 'next-midnight')`, occNextMidnightID, ownerProfileID, ownerID, nextDayMidnight)

	// 3. Seed health checkin session, answer, health record, and revision (plus next-day midnight boundary record).
	mustExec("insert checkin session", `INSERT INTO health_checkin_sessions (id, profile_id, actor_account_id, questionnaire_version, status, reported_at, created_at, updated_at) VALUES ($1::uuid, $2::uuid, $3::uuid, 'v1', 'SUBMITTED', $4, $4, $4)`, sessionID, ownerProfileID, ownerID, inRangeTime)
	mustExec("insert checkin answer in range", `INSERT INTO health_checkin_answers (session_id, question_id, answer_code, numeric_value, provenance, answered_at) VALUES ($1::uuid, 'feeling', '4', 4, 'SELF_REPORTED', $2)`, sessionID, inRangeTime)
	mustExec("insert health record in range", `INSERT INTO health_records (id, profile_id, actor_account_id, record_type, checkin_session_id, metric_type, value_primary, unit, note, recorded_for_at, created_at, updated_at) VALUES ($1::uuid, $2::uuid, $3::uuid, 'MEASUREMENT', $4::uuid, 'HEART_RATE', 72, 'bpm', 'in-range', $5, $5, $5)`, healthRecID, ownerProfileID, ownerID, sessionID, inRangeTime)
	mustExec("insert health record next midnight", `INSERT INTO health_records (profile_id, actor_account_id, record_type, metric_type, value_primary, unit, note, recorded_for_at, created_at, updated_at) VALUES ($1::uuid, $2::uuid, 'MEASUREMENT', 'HEART_RATE', 99, 'bpm', 'next-midnight', $3, $3, $3)`, ownerProfileID, ownerID, nextDayMidnight)
	mustExec("insert health revision", `INSERT INTO health_record_revisions (health_record_id, version, actor_account_id, previous_payload, new_payload, reason, created_at) VALUES ($1::uuid, 2, $2::uuid, '{"value_primary":70}'::jsonb, '{"value_primary":72}'::jsonb, 'typo', $3)`, healthRecID, ownerID, inRangeTime)

	// 4. Seed grant, care task (assigned to owner on caregiver's profile), unclaimed PENDING invite to owner's email, OTP, and operation.
	mustExec("insert grant", `INSERT INTO access_grants (id, profile_id, owner_account_id, grantee_account_id, can_view_schedule, status) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, TRUE, 'ACTIVE')`, grantID, cgProfileID, caregiverID, ownerID)
	mustExec("insert care task", `INSERT INTO care_tasks (id, profile_id, current_assignee_account_id, title, note, due_at, status, version) VALUES ($1::uuid, $2::uuid, $3::uuid, 'IT Task', '', $4, 'ASSIGNED', 1)`, taskID, cgProfileID, ownerID, nowUTC.Add(24*time.Hour))
	mustExec("insert pending invite", `INSERT INTO family_invitations (id, invite_code, profile_id, inviter_account_id, recipient_name, recipient_email, can_view_schedule, status, expires_at) VALUES ($1::uuid, $2, $3::uuid, $4::uuid, 'IT Owner', $5, TRUE, 'PENDING', $6)`, pendingInviteID, "HM-IT"+strings.ToUpper(strings.ReplaceAll(ownerID, "-", "")[:6]), cgProfileID, caregiverID, strings.ToLower(ownerEmail), nowUTC.Add(72*time.Hour))
	mustExec("insert otp request", `INSERT INTO otp_requests (identifier, otp_hash, purpose, expires_at) VALUES ($1, 'hash', 'VERIFY_EMAIL', $2)`, ownerEmail, nowUTC.Add(15*time.Minute))
	mustExec("insert seed operation", `INSERT INTO operations (id, actor_account_id, profile_id, resource_scope, command_type, payload_hash, status, response_payload) VALUES ($1, $2::uuid, $3::uuid, 'MEDICATION', 'RECORD_DOSE', 'seedhash', 'SUCCEEDED', '{"secret":"health"}'::jsonb)`, opID, ownerID, ownerProfileID)

	repo := privacy.NewRepository(db, caretask.OnAccountLockedTx)
	worker := privacy.NewBoundedWorker(repo, 1)

	// --- Part A: Export Job + Half-Open Midnight Boundary (Defect 1) ---
	exportID := id.NewUUID()
	expItem, err := repo.CreateExportJobTx(ctx, privacy.ExportJob{
		ID: exportID, AccountID: ownerID, ProfileID: ownerProfileID,
		Scope: privacy.ExportScopeAll, Format: privacy.ExportFormatJSON, Locale: "vi",
		FromDate: targetDateStr, ToDate: targetDateStr, Timezone: "UTC",
		CutoffAt: nowUTC, CreatedAt: nowUTC, UpdatedAt: nowUTC,
	}, "it-exp-"+ownerID[:8], "hash-exp")
	if err != nil {
		t.Fatalf("CreateExportJobTx failed: %v", err)
	}
	worker.ProcessExportJob(ctx, expItem.ExportID)

	expJob, rawJSON, err := repo.GetExportArtifact(ctx, expItem.ExportID)
	if err != nil || expJob.Status != privacy.ExportStatusReady {
		t.Fatalf("expected READY export, got status=%v err=%v", expJob, err)
	}
	var bundle privacy.ExportBundle
	if err := json.Unmarshal(rawJSON, &bundle); err != nil {
		t.Fatalf("unmarshal export bundle: %v", err)
	}
	if len(bundle.Medications) != 1 || len(bundle.CheckinAnswers) != 1 || len(bundle.HealthRevisions) != 1 {
		t.Fatalf("unexpected bundle counts: meds=%d answers=%d revs=%d", len(bundle.Medications), len(bundle.CheckinAnswers), len(bundle.HealthRevisions))
	}
	if len(bundle.DoseEvents) != 1 || bundle.DoseEvents[0].Note != "in-range" {
		t.Fatalf("Defect 1 regression: expected only 1 in-range dose event (excluding next-day midnight), got %+v", bundle.DoseEvents)
	}
	if len(bundle.HealthRecords) != 1 || bundle.HealthRecords[0].Note != "in-range" {
		t.Fatalf("Defect 1 regression: expected only 1 in-range health record (excluding next-day midnight), got %+v", bundle.HealthRecords)
	}

	// --- Part B: Deletion Impact ---
	impact, err := repo.GetDeletionImpact(ctx, ownerID)
	if err != nil {
		t.Fatalf("GetDeletionImpact failed: %v", err)
	}
	if impact.OwnedProfilesCount != 1 || impact.ActiveExportsCount != 1 || impact.ActiveGrantsCount != 1 || impact.AssignedTasksCount != 1 {
		t.Fatalf("unexpected deletion impact: %+v", impact)
	}

	// --- Part C: CreateDeletionRequestTx (Defect 3 + caretask hook + pending email invite cancel) ---
	receipt, replayed, err := repo.CreateDeletionRequestTx(ctx, privacy.DeletionRequest{
		ID: delReqID, AccountID: &ownerID, TrackingCode: trackingCode,
		TrackingTokenHash: "it-token-hash", RequestedAt: nowUTC,
	}, "it-del-"+ownerID[:8], "hash-del", nowUTC)
	if err != nil || replayed || receipt.Status != privacy.DeletionStatusReceived {
		t.Fatalf("CreateDeletionRequestTx failed: receipt=%+v replayed=%v err=%v", receipt, replayed, err)
	}

	var userStatus, invStatus, taskStatus, exportStatus string
	if err := db.QueryRowContext(ctx, `SELECT status FROM users WHERE id = $1::uuid`, ownerID).Scan(&userStatus); err != nil {
		t.Fatalf("query user status: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT status FROM family_invitations WHERE id = $1::uuid`, pendingInviteID).Scan(&invStatus); err != nil {
		t.Fatalf("query invite status: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT status FROM care_tasks WHERE id = $1::uuid`, taskID).Scan(&taskStatus); err != nil {
		t.Fatalf("query task status: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT status FROM privacy_export_jobs WHERE id = $1::uuid`, exportID).Scan(&exportStatus); err != nil {
		t.Fatalf("query export status: %v", err)
	}
	if userStatus != privacy.UserStatusDisabled {
		t.Fatalf("expected user disabled immediately, got %s", userStatus)
	}
	if invStatus != "CANCELED" {
		t.Fatalf("expected unclaimed pending invite by email canceled, got %s", invStatus)
	}
	if taskStatus != caretask.StatusNeedsReassignment {
		t.Fatalf("expected care task moved to NEEDS_REASSIGNMENT, got %s", taskStatus)
	}
	if exportStatus != privacy.ExportStatusRevoked {
		t.Fatalf("expected export revoked immediately, got %s", exportStatus)
	}

	// --- Part D: ExecuteAccountPurge (Defect 4: otp_requests + operations + FK order + tombstone) ---
	if err := repo.ExecuteAccountPurge(ctx, delReqID, ownerID, time.Now().UTC()); err != nil {
		t.Fatalf("ExecuteAccountPurge failed: %v", err)
	}
	delLookup, err := repo.LookupDeletionByTrackingCode(ctx, trackingCode)
	if err != nil || delLookup.Status != privacy.DeletionStatusCompleted || delLookup.StoreHealthStatus != privacy.StoreStatusProcessed {
		t.Fatalf("expected COMPLETED deletion request, got %+v err=%v", delLookup, err)
	}

	var profCount, otpCount, opCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM profiles WHERE owner_account_id = $1::uuid`, ownerID).Scan(&profCount); err != nil {
		t.Fatalf("query profiles count: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM otp_requests WHERE LOWER(identifier) = LOWER($1)`, ownerEmail).Scan(&otpCount); err != nil {
		t.Fatalf("query otp_requests count: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM operations WHERE actor_account_id = $1::uuid`, ownerID).Scan(&opCount); err != nil {
		t.Fatalf("query operations count: %v", err)
	}
	if profCount != 0 || otpCount != 0 || opCount != 0 {
		t.Fatalf("expected zero remaining rows after purge, got profiles=%d otp_requests=%d operations=%d", profCount, otpCount, opCount)
	}

	var email, fullName, phone, pwHash sql.NullString
	var setupDone bool
	if err := db.QueryRowContext(ctx, `SELECT status, email, full_name, phone, password_hash, first_setup_completed FROM users WHERE id = $1::uuid`, ownerID).Scan(&userStatus, &email, &fullName, &phone, &pwHash, &setupDone); err != nil {
		t.Fatalf("query tombstone user failed: %v", err)
	}
	if userStatus != privacy.UserStatusDeleted || email.Valid || fullName.Valid || phone.Valid || pwHash.Valid || setupDone {
		t.Fatalf("expected zero-PII deleted tombstone, got status=%s emailValid=%v nameValid=%v phoneValid=%v pwValid=%v setup=%v",
			userStatus, email.Valid, fullName.Valid, phone.Valid, pwHash.Valid, setupDone)
	}

	// --- Part E: Failure Path Non-Deadlock Proof (Defect 2) ---
	mustExec("insert synthetic fail deletion request", `
		INSERT INTO privacy_deletion_requests (id, account_id, tracking_code, tracking_token_hash, status, store_account_status, store_health_status, store_files_status, requested_at, updated_at)
		VALUES ($1::uuid, NULL, $2, 'fail-hash', 'RECEIVED', 'PROCESSED', 'PENDING', 'PROCESSED', $3, $3)
	`, failDelReqID, failTrackingCode, nowUTC)

	failCtx, failCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer failCancel()
	start := time.Now()
	err = repo.ExecuteAccountPurge(failCtx, failDelReqID, "not-a-uuid", time.Now().UTC())
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected ExecuteAccountPurge error for invalid account UUID")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("Defect 2 regression: ExecuteAccountPurge took %v (possible deadlock)", elapsed)
	}
	failRow, err := repo.LookupDeletionByTrackingCode(ctx, failTrackingCode)
	if err != nil || failRow.Status != privacy.DeletionStatusFailed || failRow.StoreHealthStatus != privacy.StoreStatusFailed {
		t.Fatalf("expected FAILED status after purge error, got %+v err=%v", failRow, err)
	}
}
