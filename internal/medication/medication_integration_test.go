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
