package infra

import (
	"context"
	"errors"

	"github.com/moeghifar/hawkeye/config"
)

// Dependencies is the bag of infrastructure handles passed into every module.
// Each field is an interface backed by one file in this package, so a module
// takes the connection it needs and a test can substitute it.
type Dependencies struct {
	// Postgres is the system of record — what the migrations run against, and
	// the only database this service writes to. hawkeye's repositories take it.
	Postgres IPostgres
	// Liteparse is the document parser. HTTP, so it holds no connection.
	Liteparse *LiteparseClient
	// Storage is the object store. It holds no connection, so Close does not
	// touch it.
	Storage Storage
}

// Init opens every handle. A store we cannot reach is a boot failure, not a
// surprise on the first request — so the first error unwinds what is already
// open and returns.
func Init(ctx context.Context, conf config.Config) (*Dependencies, error) {
	deps := &Dependencies{}

	pg, err := setupPostgres(ctx, postgresConfig{
		DSN:         conf.Database.DSN,
		MaxPoolSize: conf.Database.MaxPoolSize,
	})
	if err != nil {
		return nil, err
	}
	deps.Postgres = pg

	deps.Liteparse = setupLiteparse(ctx, conf.Liteparse)

	store, err := setupStorage(ctx, conf.Storage)
	if err != nil {
		_ = deps.Close()
		return nil, err
	}
	deps.Storage = store

	if err := deps.Validate(); err != nil {
		_ = deps.Close()
		return nil, err
	}

	return deps, nil
}

// Validate catches a handle that Init forgot to set — the failure mode of a
// struct of interfaces is a nil that only panics once a request arrives.
func (d *Dependencies) Validate() error {
	switch {
	case d.Postgres == nil:
		return errors.New("infra: postgres not injected")
	case d.Liteparse == nil:
		return errors.New("infra: liteparse not injected")
	case d.Storage == nil:
		return errors.New("infra: storage not injected")
	}
	return nil
}

// Close releases every handle Init opened, skipping the ones it never reached.
func (d *Dependencies) Close() error {
	var errs []error
	if d.Postgres != nil {
		errs = append(errs, d.Postgres.Close())
	}
	return errors.Join(errs...)
}
