package support_test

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

	"healthmata/internal/config"
	"healthmata/internal/support"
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

func TestPostgreSQL_SupportFlow17_Integration(t *testing.T) {
	db := openIntegrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	repID := id.NewUUID()
	staff1 := id.NewUUID()
	staff2 := id.NewUUID()
	caseID := id.NewUUID()
	nowUTC := time.Now().UTC()

	t.Cleanup(func() {
		cc, cancelClean := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancelClean()
		_, _ = db.ExecContext(cc, `DELETE FROM support_case_events WHERE case_id = $1::uuid`, caseID)
		_, _ = db.ExecContext(cc, `DELETE FROM support_cases WHERE id = $1::uuid`, caseID)
		_, _ = db.ExecContext(cc, `DELETE FROM users WHERE id IN ($1::uuid, $2::uuid, $3::uuid)`, repID, staff1, staff2)
	})

	for _, u := range []struct{ id, email, role string }{
		{repID, "it-sup-rep-" + repID[:8] + "@example.com", "USER"},
		{staff1, "it-sup-s1-" + staff1[:8] + "@example.com", "PRIVACY"},
		{staff2, "it-sup-s2-" + staff2[:8] + "@example.com", "CLINICAL"},
	} {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO users (id, full_name, email, status, system_role, email_verified_at, first_setup_completed)
			VALUES ($1::uuid, 'IT Support', $2, 'active', $3, $4, TRUE)
		`, u.id, u.email, u.role, nowUTC); err != nil {
			t.Fatalf("insert user %s: %v", u.role, err)
		}
	}

	repo := support.NewRepository(db)
	created, err := repo.CreateCaseTx(ctx, support.SupportCase{
		ID: caseID, CaseCode: "CASE-IT-" + caseID[:6], ReporterAccountID: &repID,
		ReporterRole: support.ReporterOwner, Category: support.CategoryPrivacy,
		Description: "IT privacy case",
	}, "it-sup-"+caseID[:8], "hash-1", nowUTC)
	if err != nil || created.Case.Status != support.StatusReceived {
		t.Fatalf("CreateCaseTx failed: %+v err=%v", created, err)
	}

	routed, err := repo.RouteCaseTx(ctx, caseID, staff1, support.CategoryPrivacy, "internal note", 1, nowUTC)
	if err != nil || routed.Case.Status != support.StatusInReview {
		t.Fatalf("RouteCaseTx failed: %+v err=%v", routed, err)
	}
	pubView, err := repo.GetCaseDetail(ctx, caseID, false)
	if err != nil || len(pubView.Events) != 1 {
		t.Fatalf("expected only 1 PUBLIC event in reporter view, got %d err=%v", len(pubView.Events), err)
	}

	dec, err := repo.DecideCaseTx(ctx, caseID, staff1, "Checked logs", support.ActionExplain, routed.Case.Version, nowUTC)
	if err != nil || dec.Case.Status != support.StatusDecided {
		t.Fatalf("DecideCaseTx failed: %+v err=%v", dec, err)
	}
	app, err := repo.AppealCaseTx(ctx, caseID, repID, "Need second review", dec.Case.Version, "it-app-"+caseID[:8], "hash-app", nowUTC)
	if err != nil || app.Case.Status != support.StatusAppealed {
		t.Fatalf("AppealCaseTx failed: %+v err=%v", app, err)
	}
	if _, err := repo.DecideCaseTx(ctx, caseID, staff1, "Self re-review", support.ActionExplain, app.Case.Version, nowUTC); !errors.Is(err, support.ErrConflictOfInterest) {
		t.Fatalf("expected ErrConflictOfInterest on appeal self re-review, got %v", err)
	}
	if _, err := repo.DecideCaseTx(ctx, caseID, staff2, "Resolved on appeal", support.ActionAmend, app.Case.Version, nowUTC); err != nil {
		t.Fatalf("DecideCaseTx second reviewer failed: %v", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	if err := support.OnAccountLockedTx(ctx, tx, repID, nowUTC); err != nil {
		_ = tx.Rollback()
		t.Fatalf("OnAccountLockedTx failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit OnAccountLockedTx: %v", err)
	}
	var nullRep sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT reporter_account_id::text FROM support_cases WHERE id = $1::uuid`, caseID).Scan(&nullRep); err != nil {
		t.Fatalf("verify anonymized reporter: %v", err)
	}
	if nullRep.Valid {
		t.Fatalf("expected reporter_account_id NULL after OnAccountLockedTx, got %q", nullRep.String)
	}
}
