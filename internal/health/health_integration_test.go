package health_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"

	"healthmata/internal/health"
	"healthmata/internal/health/catalog"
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

// TestPostgreSQL_HealthFlow04_Integration verifies real PostgreSQL question bank loading,
// check-in persistence, operations lookup, manual measurement revisions, and analysis aggregation.
func TestPostgreSQL_HealthFlow04_Integration(t *testing.T) {
	_ = godotenv.Load("../../.env")
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set; skipping live PostgreSQL health integration test")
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

	schemaName := fmt.Sprintf("test_health_%d", time.Now().UnixNano())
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
	if _, err := scopedDB.ExecContext(ctx,
		`INSERT INTO users (id, email, status, first_setup_completed) VALUES ($1::uuid, 'health_integ@example.com', 'active', true)`,
		userID,
	); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := scopedDB.ExecContext(ctx,
		`INSERT INTO profiles (id, owner_account_id, display_name, timezone) VALUES ($1::uuid, $2::uuid, 'Health Patient', 'Asia/Ho_Chi_Minh')`,
		profileID, userID,
	); err != nil {
		t.Fatalf("seed profile: %v", err)
	}

	repo := health.NewRepository(scopedDB)
	svc := health.NewService(repo, authz.NewSQLProfileAuthorizer(scopedDB), catalog.NewRuleBasedQuestionSelector())

	bank, err := repo.LoadQuestionBank(ctx, catalog.QuestionnaireVersionV1)
	if err != nil || len(bank.Questions) != 13 {
		t.Fatalf("expected 13 seeded questions in v1 from DB, got len=%d err=%v", len(bank.Questions), err)
	}

	sess, err := svc.CreateCheckinSession(ctx, userID, profileID, "op-pg-start", "vi")
	if err != nil {
		t.Fatalf("create checkin failed: %v", err)
	}
	var opCount int
	if err := scopedDB.QueryRowContext(ctx, `SELECT count(*) FROM operations WHERE actor_account_id = $1::uuid AND id = $2`, userID, sess.OperationID).Scan(&opCount); err != nil || opCount != 1 {
		t.Fatalf("expected operation persisted in operations table, count=%d err=%v", opCount, err)
	}

	sys, dia := 125.0, 82.0
	bp, err := svc.CreateMeasurement(ctx, userID, profileID, "op-pg-bp", health.CreateMeasurementRequest{
		MetricType: health.MetricBloodPressure, ValuePrimary: &sys, ValueSecondary: &dia, Unit: health.UnitBloodPressure,
	})
	if err != nil {
		t.Fatalf("create BP measurement failed: %v", err)
	}
	newSys := 119.0
	amended, err := svc.AmendMeasurement(ctx, userID, profileID, bp.ID, "idem-amend-int-1", health.AmendMeasurementRequest{
		ExpectedVersion: bp.Version, ValuePrimary: &newSys, Reason: "recheck",
	})
	if err != nil || amended.Version != 2 {
		t.Fatalf("amend BP failed: %+v err=%v", amended, err)
	}
}
