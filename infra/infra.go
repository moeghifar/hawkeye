package infra

import (
	"context"
	"fmt"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/moeghifar/hawkeye/config"
	"github.com/moeghifar/hawkeye/infra/storage"

	// Database drivers. sqlite is pure Go, so the binary stays CGO-free.
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

const (
	DriverSQLite   = "sqlite"
	DriverPostgres = "postgres"
)

// Dependencies holds every external resource the modules may reach for.
type Dependencies struct {
	DB      *sqlx.DB
	Driver  string
	Storage storage.Storage
}

func Init(ctx context.Context, conf config.Config) (*Dependencies, error) {
	driver := strings.ToLower(conf.Database.Driver)

	db, err := openDB(ctx, driver, conf)
	if err != nil {
		return nil, err
	}

	store, err := openStorage(conf)
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	return &Dependencies{DB: db, Driver: driver, Storage: store}, nil
}

func openDB(ctx context.Context, driver string, conf config.Config) (*sqlx.DB, error) {
	var driverName string

	switch driver {
	case DriverSQLite:
		driverName = "sqlite"
	case DriverPostgres:
		driverName = "pgx"
	default:
		return nil, fmt.Errorf("unsupported DB_DRIVER %q (want sqlite or postgres)", conf.Database.Driver)
	}

	db, err := sqlx.Open(driverName, conf.Database.DSN)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	if driver == DriverSQLite {
		// SQLite takes a single writer; more connections only produce
		// SQLITE_BUSY under concurrent writes.
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	} else {
		db.SetMaxOpenConns(conf.Database.MaxPoolSize)
		db.SetMaxIdleConns(conf.Database.MaxPoolSize)
	}

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect database: %w", err)
	}

	return db, nil
}

func openStorage(conf config.Config) (storage.Storage, error) {
	switch strings.ToLower(conf.Storage.Type) {
	case "local":
		return storage.NewLocal(conf.Storage.LocalPath)
	case "s3":
		return nil, fmt.Errorf("STORAGE_TYPE=s3 is not implemented yet")
	default:
		return nil, fmt.Errorf("unsupported STORAGE_TYPE %q (want local or s3)", conf.Storage.Type)
	}
}
