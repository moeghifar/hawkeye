package infra

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"
)

// IPostgres is the primary store — the system of record, and what the
// migrations run against.
type IPostgres interface {
	Main() *bun.DB
	Close() error
}

type postgres struct {
	conn *bun.DB
}

type postgresConfig struct {
	DSN         string
	MaxPoolSize int
}

func setupPostgres(ctx context.Context, c postgresConfig) (*postgres, error) {
	sqldb := sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(c.DSN)))
	sqldb.SetMaxOpenConns(c.MaxPoolSize)
	sqldb.SetMaxIdleConns(c.MaxPoolSize)

	conn := &postgres{conn: bun.NewDB(sqldb, pgdialect.New())}
	if err := conn.ping(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}

	slog.InfoContext(ctx, "postgres connected",
		"dsn", redactDSN(c.DSN), "max_pool", c.MaxPoolSize)
	return conn, nil
}

func (p *postgres) Main() *bun.DB { return p.conn }

func (p *postgres) Close() error { return p.conn.Close() }

func (p *postgres) ping(ctx context.Context) error {
	if err := p.conn.PingContext(ctx); err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	return nil
}
