package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Open uses the migration identity. OpenApp selects the restricted DML role.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error)    { return open(ctx, url, false) }
func OpenApp(ctx context.Context, url string) (*pgxpool.Pool, error) { return open(ctx, url, true) }

func open(ctx context.Context, url string, app bool) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("invalid database connection configuration")
	}
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	if app {
		cfg.ConnConfig.RuntimeParams["role"] = "anm_app"
	}
	return pgxpool.NewWithConfig(ctx, cfg)
}

func Transaction(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, pool, fn)
}
