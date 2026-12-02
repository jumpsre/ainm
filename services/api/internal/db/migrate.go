package db

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var scripts embed.FS

// Migrate applies all pending upgrades or rolls back the most recent step.
// The lock covers both the version check and transactional DDL.
func Migrate(ctx context.Context, pool *pgxpool.Pool, direction string) error {
	if direction != "up" && direction != "down" {
		return fmt.Errorf("unknown migration direction")
	}
	return Transaction(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(1768043091)"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY)"); err != nil {
			return err
		}
		if direction == "down" {
			return rollbackLatest(ctx, tx)
		}
		return applyPending(ctx, tx)
	})
}

func rollbackLatest(ctx context.Context, tx pgx.Tx) error {
	var name string
	err := tx.QueryRow(ctx, "SELECT name FROM schema_migrations ORDER BY name DESC LIMIT 1").Scan(&name)
	if err == pgx.ErrNoRows {
		_, err = tx.Exec(ctx, "DROP TABLE schema_migrations")
		return err
	}
	if err != nil {
		return err
	}
	if err = runScript(ctx, tx, name, "down"); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "DELETE FROM schema_migrations WHERE name=$1", name); err != nil {
		return err
	}
	var empty bool
	if err = tx.QueryRow(ctx, "SELECT NOT EXISTS (SELECT FROM schema_migrations)").Scan(&empty); err != nil {
		return err
	}
	if empty {
		_, err = tx.Exec(ctx, "DROP TABLE schema_migrations")
	}
	return err
}

func applyPending(ctx context.Context, tx pgx.Tx) error {
	paths, err := fs.Glob(scripts, "migrations/*.up.sql")
	if err != nil {
		return err
	}
	for _, path := range paths {
		name := strings.TrimSuffix(strings.TrimPrefix(path, "migrations/"), ".up.sql")
		tag, err := tx.Exec(ctx, "INSERT INTO schema_migrations VALUES ($1) ON CONFLICT DO NOTHING", name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			if err := runScript(ctx, tx, name, "up"); err != nil {
				return err
			}
		}
	}
	return nil
}

func runScript(ctx context.Context, tx pgx.Tx, name, direction string) error {
	data, err := scripts.ReadFile("migrations/" + name + "." + direction + ".sql")
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, string(data))
	if err != nil {
		return fmt.Errorf("migration %s %s: %w", name, direction, err)
	}
	return nil
}
