package medication_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"

	"healthmata/internal/medication/dto"
	mederrors "healthmata/internal/medication/errors"
	"healthmata/internal/medication/model"
	"healthmata/internal/medication/repository"
	"healthmata/internal/medication/service"
	"healthmata/migrations"
)

// TestPostgreSQL_MedicationSchedule_Integration verifies the real database transaction lifecycle against PostgreSQL.
func TestPostgreSQL_MedicationSchedule_Integration(t *testing.T) {
	_ = godotenv.Load("../../.env")
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set; skipping live PostgreSQL integration test")
	}

	db, err := sql.Open("pgx", dbURL)
	if err != nil {
		t.Fatalf("failed to connect to postgres: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		t.Skipf("PostgreSQL not reachable: %v; skipping", err)
	}

	// 1. Create an isolated schema and run all migrations up
	schemaName := fmt.Sprintf("test_med_%d", time.Now().UnixNano())
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatalf("create isolated schema failed: %v", err)
	}
	defer func() {
		_, _ = db.ExecContext(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
	}()

	scopedURL, err := withSearchPath(dbURL, schemaName)
	if err != nil {
		t.Fatalf("build scoped URL failed: %v", err)
	}

	if err := migrations.RunUp(scopedURL); err != nil {
		t.Fatalf("migrations RunUp failed on schema %s: %v", schemaName, err)
	}

	scopedDB, err := sql.Open("pgx", scopedURL)
	if err != nil {
		t.Fatalf("open scoped db failed: %v", err)
	}
	defer scopedDB.Close()

	// 2. Setup test user and test profile in the isolated schema
	userID := "c1111111-1111-1111-1111-111111111111"
	testEmail := "med_integ_test@example.com"
	_, err = scopedDB.ExecContext(ctx, `
		INSERT INTO users (id, email, status, first_setup_completed, created_at, updated_at)
		VALUES ($1::uuid, $2, 'active', true, NOW(), NOW())
	`, userID, testEmail)
	if err != nil {
		t.Fatalf("failed to insert test user: %v", err)
	}

	profileID := "d2222222-2222-2222-2222-222222222222"
	_, err = scopedDB.ExecContext(ctx, `
		INSERT INTO profiles (id, owner_account_id, display_name, timezone, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, 'Integration Test Patient', 'Asia/Ho_Chi_Minh', NOW(), NOW())
	`, profileID, userID)
	if err != nil {
		t.Fatalf("failed to insert test profile: %v", err)
	}

	// 3. Instantiate real PostgreSQL repository and service
	repo := repository.NewMedicationRepository(scopedDB)
	svc := service.NewMedicationService(repo)

	// 4. Call CreateSchedule
	idempKey := "idemp-integ-test-001"
	endDate := "2026-11-08"
	req := dto.CreateScheduleRequest{
		MedicationName: "Amoxicillin 500mg",
		Instructions:   "Take with plenty of water",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00", "20:00"},
			StartDate:  "2026-11-06",
			EndDate:    &endDate,
		},
		Timezone: "Asia/Ho_Chi_Minh",
	}

	resp, err := svc.CreateSchedule(ctx, userID, profileID, idempKey, req)
	if err != nil {
		t.Fatalf("CreateSchedule failed: %v", err)
	}

	if resp.ScheduleID == "" {
		t.Fatal("expected non-empty schedule_id")
	}
	if resp.OperationStatus != model.OperationStatusSucceeded {
		t.Fatalf("expected operation status SUCCEEDED, got %s", resp.OperationStatus)
	}

	// 3 days * 2 times per day = 6 occurrences
	if resp.OccurrencesCount != 6 {
		t.Fatalf("expected 6 occurrences, got %d", resp.OccurrencesCount)
	}

	// 5. Verify in real PostgreSQL tables
	var schedCount int
	err = scopedDB.QueryRowContext(ctx, `SELECT count(*) FROM medication_schedules WHERE id = $1::uuid`, resp.ScheduleID).Scan(&schedCount)
	if err != nil || schedCount != 1 {
		t.Fatalf("expected 1 record in medication_schedules, got %d, err: %v", schedCount, err)
	}

	var revCount int
	err = scopedDB.QueryRowContext(ctx, `SELECT count(*) FROM schedule_revisions WHERE schedule_id = $1::uuid`, resp.ScheduleID).Scan(&revCount)
	if err != nil || revCount != 1 {
		t.Fatalf("expected 1 record in schedule_revisions, got %d, err: %v", revCount, err)
	}

	var occCount int
	err = scopedDB.QueryRowContext(ctx, `SELECT count(*) FROM dose_occurrences WHERE schedule_id = $1::uuid`, resp.ScheduleID).Scan(&occCount)
	if err != nil || occCount != 6 {
		t.Fatalf("expected 6 records in dose_occurrences, got %d, err: %v", occCount, err)
	}

	var opCount int
	err = scopedDB.QueryRowContext(ctx, `SELECT count(*) FROM operations WHERE actor_account_id = $1::uuid AND id = $2`, userID, idempKey).Scan(&opCount)
	if err != nil || opCount != 1 {
		t.Fatalf("expected 1 record in operations, got %d, err: %v", opCount, err)
	}

	// 6. Test Idempotency against real PostgreSQL
	retryResp, err := svc.CreateSchedule(ctx, userID, profileID, idempKey, req)
	if err != nil {
		t.Fatalf("Idempotency retry failed: %v", err)
	}
	if retryResp.ScheduleID != resp.ScheduleID {
		t.Errorf("expected same schedule_id %s on retry, got %s", resp.ScheduleID, retryResp.ScheduleID)
	}

	// Verify occurrence count did NOT increase in DB
	err = scopedDB.QueryRowContext(ctx, `SELECT count(*) FROM dose_occurrences WHERE schedule_id = $1::uuid`, resp.ScheduleID).Scan(&occCount)
	if err != nil || occCount != 6 {
		t.Fatalf("expected occurrences count to remain 6 after retry, got %d", occCount)
	}

	// 7. Test GetScheduleDetail against real PostgreSQL
	detail, err := svc.GetScheduleDetail(ctx, userID, profileID, resp.ScheduleID)
	if err != nil {
		t.Fatalf("GetScheduleDetail failed: %v", err)
	}
	if detail.ScheduleID != resp.ScheduleID {
		t.Errorf("expected schedule_id %s, got %s", resp.ScheduleID, detail.ScheduleID)
	}
	if detail.Status != model.ScheduleStatusActive {
		t.Errorf("expected status ACTIVE, got %s", detail.Status)
	}
	if detail.MedicationName != "Amoxicillin 500mg" {
		t.Errorf("expected medication name Amoxicillin 500mg, got %s", detail.MedicationName)
	}
	if detail.EffectivePeriod.StartDate != "2026-11-06" {
		t.Errorf("expected effective_period.start_date 2026-11-06, got %s", detail.EffectivePeriod.StartDate)
	}
	if detail.EffectivePeriod.EndDate == nil || *detail.EffectivePeriod.EndDate != "2026-11-08" {
		t.Errorf("expected effective_period.end_date 2026-11-08")
	}

	// 8. Test STOPPED schedule status on PostgreSQL
	if err := repo.UpdateScheduleStatus(ctx, resp.ScheduleID, model.ScheduleStatusStopped); err != nil {
		t.Fatalf("UpdateScheduleStatus failed: %v", err)
	}
	stoppedDetail, err := svc.GetScheduleDetail(ctx, userID, profileID, resp.ScheduleID)
	if err != nil {
		t.Fatalf("GetScheduleDetail for stopped schedule failed: %v", err)
	}
	if stoppedDetail.Status != model.ScheduleStatusStopped {
		t.Errorf("expected status STOPPED, got %s", stoppedDetail.Status)
	}

	// 9. Test cross-profile leakage protection on PostgreSQL
	otherProfileID := "d3333333-3333-3333-3333-333333333333"
	_, _ = scopedDB.ExecContext(ctx, `
		INSERT INTO profiles (id, owner_account_id, display_name, timezone, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, 'Second Profile', 'Asia/Ho_Chi_Minh', NOW(), NOW())
	`, otherProfileID, userID)
	_, err = svc.GetScheduleDetail(ctx, userID, otherProfileID, resp.ScheduleID)
	if !errors.Is(err, mederrors.ErrScheduleNotFound) {
		t.Fatalf("expected ErrScheduleNotFound for cross-profile access, got %v", err)
	}

	// 10. Test invalid UUID syntax on PostgreSQL returns ErrScheduleNotFound (not 22P02 database error)
	_, err = svc.GetScheduleDetail(ctx, userID, profileID, "invalid-uuid-string")
	if !errors.Is(err, mederrors.ErrScheduleNotFound) {
		t.Fatalf("expected ErrScheduleNotFound for invalid UUID, got %v", err)
	}

	// 11. Test live PostgreSQL UpdateSchedule with Optimistic Concurrency
	updScheduleResp, err := svc.CreateSchedule(ctx, userID, profileID, "live-create-for-update", dto.CreateScheduleRequest{
		MedicationName: "Losartan 50mg",
		Instructions:   "1 tablet daily",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
		Timezone: "Asia/Ho_Chi_Minh",
	})
	if err != nil {
		t.Fatalf("CreateSchedule for update test failed: %v", err)
	}

	newMedName := "Losartan 100mg"
	newInstructions := "1 tablet daily after breakfast"
	patchIdempKey := "live-patch-idemp-01"
	updResp, err := svc.UpdateSchedule(ctx, userID, profileID, updScheduleResp.ScheduleID, patchIdempKey, dto.UpdateScheduleRequest{
		ExpectedVersion: 1,
		MedicationName:  &newMedName,
		Instructions:    &newInstructions,
	})
	if err != nil {
		t.Fatalf("UpdateSchedule on PostgreSQL failed: %v", err)
	}
	if updResp.Version != 2 {
		t.Fatalf("expected version 2 after update, got %d", updResp.Version)
	}

	// Verify revisions count in PostgreSQL
	var updRevCount int
	err = scopedDB.QueryRowContext(ctx, `SELECT count(*) FROM schedule_revisions WHERE schedule_id = $1::uuid`, updScheduleResp.ScheduleID).Scan(&updRevCount)
	if err != nil || updRevCount != 2 {
		t.Fatalf("expected 2 revisions in PostgreSQL, got %d, err: %v", updRevCount, err)
	}

	// Verify detail reflection
	updatedDetail, err := svc.GetScheduleDetail(ctx, userID, profileID, updScheduleResp.ScheduleID)
	if err != nil {
		t.Fatalf("GetScheduleDetail after update failed: %v", err)
	}
	if updatedDetail.Version != 2 || updatedDetail.MedicationName != "Losartan 100mg" {
		t.Fatalf("expected updated details, got version %d, name %s", updatedDetail.Version, updatedDetail.MedicationName)
	}

	// 12. Test Stale Version Conflict on PostgreSQL
	_, err = svc.UpdateSchedule(ctx, userID, profileID, updScheduleResp.ScheduleID, "another-key", dto.UpdateScheduleRequest{
		ExpectedVersion: 1, // Stale! DB is at version 2
		MedicationName:  &newMedName,
	})
	if !errors.Is(err, mederrors.ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict on PostgreSQL, got %v", err)
	}

	// 13. Test Idempotency Retry of UpdateSchedule on PostgreSQL
	retryUpdResp, err := svc.UpdateSchedule(ctx, userID, profileID, updScheduleResp.ScheduleID, patchIdempKey, dto.UpdateScheduleRequest{
		ExpectedVersion: 1,
		MedicationName:  &newMedName,
		Instructions:    &newInstructions,
	})
	if err != nil {
		t.Fatalf("UpdateSchedule idempotency retry failed: %v", err)
	}
	if retryUpdResp.Version != 2 {
		t.Fatalf("expected version to remain 2 on retry, got %d", retryUpdResp.Version)
	}
}

// TestPostgreSQL_ListMedicationSchedules_Integration verifies listing medication schedules against live PostgreSQL.
func TestPostgreSQL_ListMedicationSchedules_Integration(t *testing.T) {
	_ = godotenv.Load("../../.env")
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set; skipping live PostgreSQL integration test")
	}

	db, err := sql.Open("pgx", dbURL)
	if err != nil {
		t.Fatalf("failed to connect to postgres: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		t.Skipf("PostgreSQL not reachable: %v; skipping", err)
	}

	// 1. Create an isolated schema and run all migrations up
	schemaName := fmt.Sprintf("test_med_list_%d", time.Now().UnixNano())
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatalf("create isolated schema failed: %v", err)
	}
	defer func() {
		_, _ = db.ExecContext(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
	}()

	scopedURL, err := withSearchPath(dbURL, schemaName)
	if err != nil {
		t.Fatalf("build scoped URL failed: %v", err)
	}

	if err := migrations.RunUp(scopedURL); err != nil {
		t.Fatalf("migrations RunUp failed on schema %s: %v", schemaName, err)
	}

	scopedDB, err := sql.Open("pgx", scopedURL)
	if err != nil {
		t.Fatalf("open scoped db failed: %v", err)
	}
	defer scopedDB.Close()

	// 2. Setup test user and test profile
	userID := "c1111111-1111-1111-1111-111111111111"
	_, err = scopedDB.ExecContext(ctx, `
		INSERT INTO users (id, email, status, first_setup_completed, created_at, updated_at)
		VALUES ($1::uuid, 'list_integ@example.com', 'active', true, NOW(), NOW())
	`, userID)
	if err != nil {
		t.Fatalf("failed to insert test user: %v", err)
	}

	profileID := "d2222222-2222-2222-2222-222222222222"
	_, err = scopedDB.ExecContext(ctx, `
		INSERT INTO profiles (id, owner_account_id, display_name, timezone, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, 'Integration List Patient', 'Asia/Ho_Chi_Minh', NOW(), NOW())
	`, profileID, userID)
	if err != nil {
		t.Fatalf("failed to insert test profile: %v", err)
	}

	repo := repository.NewMedicationRepository(scopedDB)
	svc := service.NewMedicationService(repo)

	// 3. Create 3 schedules
	for i := 1; i <= 3; i++ {
		_, err := svc.CreateSchedule(ctx, userID, profileID, fmt.Sprintf("idemp-integ-list-%d", i), dto.CreateScheduleRequest{
			MedicationName: fmt.Sprintf("Integ Med %d", i),
			Instructions:   fmt.Sprintf("Instruction %d", i),
			Recurrence: dto.RecurrenceRule{
				Type:       "DAILY",
				LocalTimes: []string{"08:00"},
				StartDate:  "2026-11-10",
			},
		})
		if err != nil {
			t.Fatalf("failed to create schedule %d: %v", i, err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 4. Test default listing (page=1, limit=20)
	listResp, err := svc.ListSchedules(ctx, userID, profileID, 1, 20, "")
	if err != nil {
		t.Fatalf("svc.ListSchedules default failed: %v", err)
	}
	if len(listResp.Items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(listResp.Items))
	}
	if listResp.Pagination.TotalItems != 3 || listResp.Pagination.TotalPages != 1 || listResp.Pagination.HasMore {
		t.Fatalf("unexpected pagination meta: %+v", listResp.Pagination)
	}
	// Verify descending order
	if listResp.Items[0].MedicationName != "Integ Med 3" {
		t.Errorf("expected newest item first ('Integ Med 3'), got '%s'", listResp.Items[0].MedicationName)
	}

	// 5. Test pagination (page=1, limit=2)
	p1Resp, err := svc.ListSchedules(ctx, userID, profileID, 1, 2, "")
	if err != nil {
		t.Fatalf("svc.ListSchedules page 1 failed: %v", err)
	}
	if len(p1Resp.Items) != 2 || !p1Resp.Pagination.HasMore || p1Resp.Pagination.TotalPages != 2 {
		t.Fatalf("unexpected page 1 response: %+v", p1Resp.Pagination)
	}

	// Page 2, limit 2
	p2Resp, err := svc.ListSchedules(ctx, userID, profileID, 2, 2, "")
	if err != nil {
		t.Fatalf("svc.ListSchedules page 2 failed: %v", err)
	}
	if len(p2Resp.Items) != 1 || p2Resp.Pagination.HasMore {
		t.Fatalf("unexpected page 2 response: %+v", p2Resp.Pagination)
	}

	// 6. Test status filter
	// Mark schedule 1 STOPPED
	err = repo.UpdateScheduleStatus(ctx, listResp.Items[2].ScheduleID, model.ScheduleStatusStopped)
	if err != nil {
		t.Fatalf("update status failed: %v", err)
	}

	activeResp, err := svc.ListSchedules(ctx, userID, profileID, 1, 10, "ACTIVE")
	if err != nil {
		t.Fatalf("list ACTIVE failed: %v", err)
	}
	if len(activeResp.Items) != 2 || activeResp.Pagination.TotalItems != 2 {
		t.Fatalf("expected 2 ACTIVE items, got %d", len(activeResp.Items))
	}

	stoppedResp, err := svc.ListSchedules(ctx, userID, profileID, 1, 10, "STOPPED")
	if err != nil {
		t.Fatalf("list STOPPED failed: %v", err)
	}
	if len(stoppedResp.Items) != 1 || stoppedResp.Pagination.TotalItems != 1 {
		t.Fatalf("expected 1 STOPPED item, got %d", len(stoppedResp.Items))
	}

	// 7. Test Empty Profile
	emptyProfileID := "e3333333-3333-3333-3333-333333333333"
	_, err = scopedDB.ExecContext(ctx, `
		INSERT INTO profiles (id, owner_account_id, display_name, timezone, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, 'Empty Profile', 'Asia/Ho_Chi_Minh', NOW(), NOW())
	`, emptyProfileID, userID)
	if err != nil {
		t.Fatalf("failed to insert empty profile: %v", err)
	}

	emptyResp, err := svc.ListSchedules(ctx, userID, emptyProfileID, 1, 10, "")
	if err != nil {
		t.Fatalf("list empty profile failed: %v", err)
	}
	if len(emptyResp.Items) != 0 || emptyResp.Pagination.TotalItems != 0 || emptyResp.Pagination.TotalPages != 0 || emptyResp.Pagination.HasMore {
		t.Fatalf("expected empty result meta, got %+v", emptyResp)
	}

	// 8. Test Access Denied
	otherUserID := "f4444444-4444-4444-4444-444444444444"
	_, err = svc.ListSchedules(ctx, otherUserID, profileID, 1, 10, "")
	if !errors.Is(err, mederrors.ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied, got %v", err)
	}
}

// TestPostgreSQL_StopMedicationSchedule_Integration verifies stopping a medication schedule on PostgreSQL.
func TestPostgreSQL_StopMedicationSchedule_Integration(t *testing.T) {
	_ = godotenv.Load("../../.env")
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set; skipping live PostgreSQL integration test")
	}

	db, err := sql.Open("pgx", dbURL)
	if err != nil {
		t.Fatalf("failed to connect to postgres: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		t.Skipf("PostgreSQL not reachable: %v; skipping", err)
	}

	// 1. Create an isolated schema and run all migrations up
	schemaName := fmt.Sprintf("test_med_stop_%d", time.Now().UnixNano())
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatalf("create isolated schema failed: %v", err)
	}
	defer func() {
		_, _ = db.ExecContext(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
	}()

	scopedURL, err := withSearchPath(dbURL, schemaName)
	if err != nil {
		t.Fatalf("build scoped URL failed: %v", err)
	}

	if err := migrations.RunUp(scopedURL); err != nil {
		t.Fatalf("migrations RunUp failed on schema %s: %v", schemaName, err)
	}

	scopedDB, err := sql.Open("pgx", scopedURL)
	if err != nil {
		t.Fatalf("open scoped db failed: %v", err)
	}
	defer scopedDB.Close()

	// 2. Setup test user and test profile
	userID := "c1111111-1111-1111-1111-111111111111"
	_, err = scopedDB.ExecContext(ctx, `
		INSERT INTO users (id, email, status, first_setup_completed, created_at, updated_at)
		VALUES ($1::uuid, 'stop_integ@example.com', 'active', true, NOW(), NOW())
	`, userID)
	if err != nil {
		t.Fatalf("failed to insert test user: %v", err)
	}

	profileID := "d2222222-2222-2222-2222-222222222222"
	_, err = scopedDB.ExecContext(ctx, `
		INSERT INTO profiles (id, owner_account_id, display_name, timezone, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, 'Integration Stop Patient', 'Asia/Ho_Chi_Minh', NOW(), NOW())
	`, profileID, userID)
	if err != nil {
		t.Fatalf("failed to insert test profile: %v", err)
	}

	repo := repository.NewMedicationRepository(scopedDB)
	svc := service.NewMedicationService(repo)

	// 3. Create active schedule
	createResp, err := svc.CreateSchedule(ctx, userID, profileID, "idemp-stop-integ-create", dto.CreateScheduleRequest{
		MedicationName: "Metoprolol 50mg",
		Instructions:   "Take with breakfast",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})
	if err != nil {
		t.Fatalf("CreateSchedule failed: %v", err)
	}

	// 4. Manually mark one occurrence TAKEN in past to test history preservation
	_, err = scopedDB.ExecContext(ctx, `
		UPDATE dose_occurrences 
		SET status = 'TAKEN', scheduled_at = NOW() - INTERVAL '1 day'
		WHERE id = (SELECT id FROM dose_occurrences WHERE schedule_id = $1 LIMIT 1)
	`, createResp.ScheduleID)
	if err != nil {
		t.Fatalf("failed to mock TAKEN occurrence: %v", err)
	}

	// 5. Call StopSchedule on PostgreSQL
	stopKey := "idemp-stop-integ-key-1"
	stopResp, err := svc.StopSchedule(ctx, userID, profileID, createResp.ScheduleID, stopKey, dto.StopScheduleRequest{
		ExpectedVersion: 1,
	})
	if err != nil {
		t.Fatalf("StopSchedule failed: %v", err)
	}

	if stopResp.Status != "STOPPED" || stopResp.Version != 2 {
		t.Fatalf("expected status STOPPED and version 2, got status %s, version %d", stopResp.Status, stopResp.Version)
	}
	if stopResp.ReminderStatus == nil || stopResp.ReminderStatus.Enabled {
		t.Fatalf("expected reminder_status to be disabled, got %+v", stopResp.ReminderStatus)
	}

	// 6. Verify detail reflection via GetScheduleDetail
	detail, err := svc.GetScheduleDetail(ctx, userID, profileID, createResp.ScheduleID)
	if err != nil {
		t.Fatalf("GetScheduleDetail after stop failed: %v", err)
	}
	if detail.Status != "STOPPED" || detail.Version != 2 {
		t.Fatalf("expected detail STOPPED version 2, got %s v%d", detail.Status, detail.Version)
	}

	// 7. Verify Historical TAKEN occurrence is preserved and future PENDING occurrences are cleared
	var takenCount, futurePendingCount int
	err = scopedDB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM dose_occurrences WHERE schedule_id = $1 AND status = 'TAKEN'
	`, createResp.ScheduleID).Scan(&takenCount)
	if err != nil || takenCount != 1 {
		t.Fatalf("expected 1 preserved TAKEN occurrence, got %d, err: %v", takenCount, err)
	}

	err = scopedDB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM dose_occurrences WHERE schedule_id = $1 AND status = 'PENDING' AND scheduled_at > NOW()
	`, createResp.ScheduleID).Scan(&futurePendingCount)
	if err != nil || futurePendingCount != 0 {
		t.Fatalf("expected 0 future PENDING occurrences after stop, got %d, err: %v", futurePendingCount, err)
	}

	// 8. Test Idempotency Retry on live PostgreSQL
	retryStopResp, err := svc.StopSchedule(ctx, userID, profileID, createResp.ScheduleID, stopKey, dto.StopScheduleRequest{
		ExpectedVersion: 1,
	})
	if err != nil {
		t.Fatalf("StopSchedule retry failed: %v", err)
	}
	if retryStopResp.Version != 2 || retryStopResp.Status != "STOPPED" {
		t.Fatalf("expected idempotent response to remain version 2, got %+v", retryStopResp)
	}

	// 9. Test conflict when stopping an already stopped schedule with new key
	_, err = svc.StopSchedule(ctx, userID, profileID, createResp.ScheduleID, "new-stop-key-conflict", dto.StopScheduleRequest{
		ExpectedVersion: 2,
	})
	if !errors.Is(err, mederrors.ErrResourceStateConflict) {
		t.Fatalf("expected ErrResourceStateConflict when stopping stopped schedule, got %v", err)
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
