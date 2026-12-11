// Package migrations holds the embedded bun SQL migrations for the primary
// Postgres store — every module's schema, one version table.
//
// They run from `db up`, and from `serve` when FF_RUN_MIGRATION is on (it is by
// default). Both paths go through Up, so there is one order of application no
// matter which one a deployment uses.
package migrations

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sync"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/migrate"
)

//go:embed sql/*.sql
var sqlFS embed.FS

var discover = sync.OnceValues(func() (*migrate.Migrations, error) {
	sub, err := fs.Sub(sqlFS, "sql")
	if err != nil {
		return nil, fmt.Errorf("migrations: open embedded fs: %w", err)
	}
	m := migrate.NewMigrations()
	if err := m.Discover(sub); err != nil {
		return nil, fmt.Errorf("migrations: discover: %w", err)
	}
	return m, nil
})

func Up(ctx context.Context, db *bun.DB) error {
	m, err := migrator(ctx, db)
	if err != nil {
		return err
	}
	if _, err := m.Migrate(ctx); err != nil {
		return fmt.Errorf("migrations: migrate: %w", err)
	}
	return nil
}

func Rollback(ctx context.Context, db *bun.DB) error {
	m, err := migrator(ctx, db)
	if err != nil {
		return err
	}
	if _, err := m.Rollback(ctx); err != nil {
		return fmt.Errorf("migrations: rollback: %w", err)
	}
	return nil
}

// Create scaffolds a transactional up/down pair under migrations/sql.
func Create(ctx context.Context, name string) ([]string, error) {
	reg := migrate.NewMigrations(migrate.WithMigrationsDirectory("migrations/sql"))
	files, err := migrate.NewMigrator(nil, reg).CreateTxSQLMigrations(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("migrations: create: %w", err)
	}
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	return paths, nil
}

func migrator(ctx context.Context, db *bun.DB) (*migrate.Migrator, error) {
	reg, err := discover()
	if err != nil {
		return nil, err
	}
	m := migrate.NewMigrator(db, reg)
	if err := m.Init(ctx); err != nil {
		return nil, fmt.Errorf("migrations: init: %w", err)
	}
	return m, nil
}
