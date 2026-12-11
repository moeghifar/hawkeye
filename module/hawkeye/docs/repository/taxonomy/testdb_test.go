package taxonomy

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/moeghifar/hawkeye/migrations"
)

// newTestDB gives a migrated Postgres, emptied of the tables these tests touch.
//
// A real migrated database is the point: `columns`, the placeholder count, the
// Model tags and the migration DDL are four lists edited at different times, and
// only a database notices when one of them drifts. Postgres specifically,
// because it is now the only dialect the schema is written for.
//
// Skipped rather than failed without TEST_DB_DSN, so `go test ./...` stays
// runnable on a laptop with no server.
func newTestDB(t *testing.T) *bun.DB {
	t.Helper()

	dsn := os.Getenv("TEST_DB_DSN")
	if dsn == "" {
		t.Skip("TEST_DB_DSN is not set; skipping the database-backed tests")
	}

	sqldb := sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(dsn)))
	db := bun.NewDB(sqldb, pgdialect.New())
	t.Cleanup(func() { db.Close() })

	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("connect TEST_DB_DSN: %v", err)
	}
	if err := migrations.Up(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// The tests use fixed ids, so a second run has to start from empty. The
	// seeded default tag goes too — a test that wants it creates it.
	if _, err := db.NewRaw(
		`TRUNCATE hawkeye_document_taxonomies, hawkeye_pages, hawkeye_taxonomies, hawkeye_documents CASCADE`).Exec(ctx); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return db
}
