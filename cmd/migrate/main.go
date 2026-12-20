// Command migrate applies the repository's SQL migrations to the database in
// DATABASE_URL. It is the step the dev stack runs before the API starts, and
// can be run by hand too. For manual up/down/status, the goose CLI also works
// against the same files (see infra/migrations/README.md).
package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/business-lens/business-lens/internal/config"
	"github.com/business-lens/business-lens/internal/migrate"
)

func main() {
	config.LoadDotenv()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("migrate: DATABASE_URL is required")
	}
	dir := os.Getenv("MIGRATIONS_DIR")
	if dir == "" {
		dir = "infra/migrations"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	conn, err := migrate.SimpleConn(ctx, dsn)
	if err != nil {
		log.Fatalf("migrate: %v", err)
	}
	defer conn.Close(ctx)

	if err := migrate.ApplyAll(ctx, conn, dir); err != nil {
		log.Fatalf("migrate: %v", err)
	}
	log.Printf("migrate: migrations in %s applied", dir)
}
