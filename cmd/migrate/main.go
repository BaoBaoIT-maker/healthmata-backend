package main

import (
	"log"
	"os"

	"healthmata/internal/config"
	"healthmata/migrations"
)

const (
	ActionUp   = "up"
	ActionDown = "down"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatalf("usage: go run ./cmd/migrate [%s|%s]", ActionUp, ActionDown)
	}

	cfg := config.Load()
	action := os.Args[1]

	switch action {
	case ActionUp:
		if err := migrations.RunUp(cfg.DatabaseURL); err != nil {
			log.Fatalf("migration up failed: %v", err)
		}
		log.Println("Migrations applied successfully (up).")
	case ActionDown:
		if err := migrations.RunDown(cfg.DatabaseURL); err != nil {
			log.Fatalf("migration down failed: %v", err)
		}
		log.Println("Migrations rolled back successfully (down).")
	default:
		log.Fatalf("unknown action %q: expected %q or %q", action, ActionUp, ActionDown)
	}
}
