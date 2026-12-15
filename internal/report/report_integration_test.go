package report_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"

	"healthmata/internal/health"
	"healthmata/internal/health/catalog"
	"healthmata/internal/report"
	"healthmata/migrations"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
)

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

// TestPostgreSQL_ReportFlow12_Integration verifies real PostgreSQL persistence for report_jobs,
// ai_report_generations, atomic claim, fallback validation, and HTML export.
func TestPostgreSQL_ReportFlow12_Integration(t *testing.T) {
	_ = godotenv.Load("../../.env")
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set; skipping live PostgreSQL report integration test")
	}

	db, err := sql.Open("pgx", dbURL)
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("PostgreSQL not reachable: %v; skipping", err)
	}

	schemaName := fmt.Sprintf("test_report_%d", time.Now().UnixNano())
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatalf("create isolated schema: %v", err)
	}
	defer func() {
		_, _ = db.ExecContext(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
	}()

	scopedURL, err := withSearchPath(dbURL, schemaName)
	if err != nil {
		t.Fatalf("build scoped URL: %v", err)
	}
	if err := migrations.RunUp(scopedURL); err != nil {
		t.Fatalf("migrations RunUp failed: %v", err)
	}

	scopedDB, err := sql.Open("pgx", scopedURL)
	if err != nil {
		t.Fatalf("open scopedDB: %v", err)
	}
	defer scopedDB.Close()

	userID := id.NewUUID()
	profileID := id.NewUUID()
	_, _ = scopedDB.ExecContext(ctx, `INSERT INTO users (id, email, status, first_setup_completed) VALUES ($1::uuid, 'rep_integ@example.com', 'active', true)`, userID)
	_, _ = scopedDB.ExecContext(ctx, `INSERT INTO profiles (id, owner_account_id, display_name, timezone) VALUES ($1::uuid, $2::uuid, 'Report Patient', 'Asia/Ho_Chi_Minh')`, profileID, userID)

	author := authz.NewSQLProfileAuthorizer(scopedDB)
	hRepo := health.NewRepository(scopedDB)
	hSvc := health.NewService(hRepo, author, catalog.NewRuleBasedQuestionSelector())

	sys, dia := 120.0, 80.0
	if _, err := hSvc.CreateMeasurement(ctx, userID, profileID, "bp-rep-1", health.CreateMeasurementRequest{
		MetricType: health.MetricBloodPressure, ValuePrimary: &sys, ValueSecondary: &dia, Unit: health.UnitBloodPressure,
	}); err != nil {
		t.Fatalf("seed BP failed: %v", err)
	}

	rRepo := report.NewRepository(scopedDB)
	worker := report.NewBoundedWorker(rRepo, nil, report.NewTemplateFallbackGenerator(), report.NewOutputValidator(), "RULE", 2)
	rSvc := report.NewService(
		rRepo, author,
		report.NewSQLHealthSnapshotReader(hSvc, hRepo),
		report.NewSQLMedicationSnapshotReader(scopedDB),
		nil, worker,
	)

	// 1. Create report with idempotency key & verify replay + key-reuse conflict + operations row
	accepted, err := rSvc.CreateReport(ctx, userID, profileID, "op-rep-pg", report.CreateReportRequest{
		PeriodDays: 30, Locale: "vi", Scope: &report.ReportScope{Health: true, Medication: true},
	})
	if err != nil || accepted.Status != report.StatusQueued {
		t.Fatalf("create report failed: %+v err=%v", accepted, err)
	}
	replayed, err := rSvc.CreateReport(ctx, userID, profileID, "op-rep-pg", report.CreateReportRequest{
		PeriodDays: 30, Locale: "vi", Scope: &report.ReportScope{Health: true, Medication: true},
	})
	if err != nil || replayed.ReportID != accepted.ReportID {
		t.Fatalf("expected idempotent replay of %s, got %+v err=%v", accepted.ReportID, replayed, err)
	}
	if _, err := rSvc.CreateReport(ctx, userID, profileID, "op-rep-pg", report.CreateReportRequest{
		PeriodDays: 7, Locale: "vi", Scope: &report.ReportScope{Health: true, Medication: true},
	}); !errors.Is(err, report.ErrOperationKeyReused) {
		t.Fatalf("expected ErrOperationKeyReused, got %v", err)
	}

	var opPayloadRaw string
	if err := scopedDB.QueryRowContext(ctx, `SELECT response_payload::text FROM operations WHERE actor_account_id = $1::uuid AND id = $2`, userID, "op-rep-pg").Scan(&opPayloadRaw); err != nil {
		t.Fatalf("query operations row failed: %v", err)
	}
	var opStored report.CreateReportAcceptedResponse
	if err := json.Unmarshal([]byte(opPayloadRaw), &opStored); err != nil || opStored.Status != report.StatusQueued || opStored.PeriodDays != 30 {
		t.Fatalf("expected full CreateReportAcceptedResponse in operations, got %s (err=%v)", opPayloadRaw, err)
	}

	// 2. Process job, verify READY + HTML export + RETRY_NOT_ALLOWED when already READY
	worker.ProcessJob(ctx, accepted.ReportID, "vi")

	detail, err := rSvc.GetReportDetail(ctx, userID, profileID, accepted.ReportID, "vi")
	if err != nil || detail.Status != report.StatusReady || detail.Sections == nil {
		t.Fatalf("expected READY report with sections, got status=%s err=%v", detail.Status, err)
	}
	if _, err := rSvc.RetryReport(ctx, userID, profileID, accepted.ReportID, "op-retry-blocked"); !errors.Is(err, report.ErrRetryNotAllowed) {
		t.Fatalf("expected ErrRetryNotAllowed for READY report, got %v", err)
	}
	htmlContent, _, err := rSvc.RenderReportFile(ctx, userID, profileID, accepted.ReportID, "vi")
	if err != nil || len(htmlContent) < 200 {
		t.Fatalf("render report file failed: %v", err)
	}

	// 3. Simulate FAILED job -> RetryReport -> operation persisted -> ProcessJob -> READY
	if err := rRepo.MarkJobFailed(ctx, accepted.ReportID, "GEMINI_TIMEOUT", "simulated failure", time.Now().UTC()); err != nil {
		t.Fatalf("MarkJobFailed failed: %v", err)
	}
	retried, err := rSvc.RetryReport(ctx, userID, profileID, accepted.ReportID, "op-rep-retry-1")
	if err != nil || retried.Status != report.StatusQueued || retried.OperationID != "op-rep-retry-1" {
		t.Fatalf("RetryReport failed: %+v err=%v", retried, err)
	}
	worker.ProcessJob(ctx, accepted.ReportID, "vi")
	afterRetry, err := rSvc.GetReportDetail(ctx, userID, profileID, accepted.ReportID, "vi")
	if err != nil || afterRetry.Status != report.StatusReady {
		t.Fatalf("expected READY after retry, got status=%s err=%v", afterRetry.Status, err)
	}
}
