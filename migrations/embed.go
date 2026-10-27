package migrations

import (
	"embed"
	"errors"
	"fmt"
	"net/url"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// FS embeds all SQL migration files in this directory.
//
//go:embed *.sql
var FS embed.FS

const schemePgx5 = "pgx5"

// New creates a golang-migrate instance backed by the embedded SQL files.
func New(databaseURL string) (*migrate.Migrate, error) {
	if databaseURL == "" {
		return nil, errors.New("DATABASE_URL is required")
	}

	u, err := url.Parse(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	u.Scheme = schemePgx5

	sourceDriver, err := iofs.New(FS, ".")
	if err != nil {
		return nil, fmt.Errorf("create migration iofs source: %w", err)
	}

	m, err := migrate.NewWithSourceInstance("iofs", sourceDriver, u.String())
	if err != nil {
		return nil, fmt.Errorf("create migrator: %w", err)
	}
	return m, nil
}

// RunUp applies all pending up migrations (idempotent if already up to date).
func RunUp(databaseURL string) error {
	return run(databaseURL, (*migrate.Migrate).Up)
}

// RunDown rolls back all applied migrations.
func RunDown(databaseURL string) error {
	return run(databaseURL, (*migrate.Migrate).Down)
}

func run(databaseURL string, step func(*migrate.Migrate) error) error {
	m, err := New(databaseURL)
	if err != nil {
		return err
	}
	stepErr := step(m)
	if errors.Is(stepErr, migrate.ErrNoChange) {
		stepErr = nil
	}
	srcErr, dbErr := m.Close()
	return errors.Join(stepErr, srcErr, dbErr)
}
