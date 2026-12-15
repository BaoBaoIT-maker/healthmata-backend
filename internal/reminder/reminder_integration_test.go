package reminder_test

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

	"healthmata/internal/reminder"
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

// TestPostgreSQL_ReminderFlow08_Integration verifies real PostgreSQL persistence for reminder preferences and devices.
func TestPostgreSQL_ReminderFlow08_Integration(t *testing.T) {
	_ = godotenv.Load("../../.env")
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set; skipping live PostgreSQL reminder integration test")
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

	schemaName := fmt.Sprintf("test_rem_%d", time.Now().UnixNano())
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
	_, _ = scopedDB.ExecContext(ctx, `INSERT INTO users (id, email, status, first_setup_completed) VALUES ($1::uuid, 'rem_integ@example.com', 'active', true)`, userID)
	_, _ = scopedDB.ExecContext(ctx, `INSERT INTO profiles (id, owner_account_id, display_name, timezone) VALUES ($1::uuid, $2::uuid, 'Rem Patient', 'Asia/Ho_Chi_Minh')`, profileID, userID)

	svc := reminder.NewService(reminder.NewRepository(scopedDB), authz.NewSQLProfileAuthorizer(scopedDB))

	enabled := true
	lead, snooze := 15, 10
	pref, err := svc.UpdatePreference(ctx, userID, profileID, reminder.UpdatePreferenceRequest{
		Enabled: &enabled, LeadTimeMinutes: &lead, SnoozeMinutes: &snooze, ExpectedVersion: 0,
	})
	if err != nil || pref.Version != 1 {
		t.Fatalf("update preference failed: %+v err=%v", pref, err)
	}

	token := "fcm-live-test"
	dev, err := svc.UpsertDevice(ctx, userID, "pg-dev-1", reminder.UpsertDeviceRequest{
		Platform: "IOS", PushToken: &token, Locale: "en", Timezone: "Asia/Ho_Chi_Minh",
	})
	if err != nil || !dev.HasPushToken {
		t.Fatalf("upsert device failed: %+v err=%v", dev, err)
	}
	if err := svc.RevokeDevice(ctx, userID, "pg-dev-1"); err != nil {
		t.Fatalf("revoke device failed: %v", err)
	}
}
