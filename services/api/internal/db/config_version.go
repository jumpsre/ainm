package db

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// BumpConfig appends a version while the caller holds the user's row lock.
func BumpConfig(ctx context.Context, tx pgx.Tx, user uuid.UUID, reason string) error {
	_, err := tx.Exec(ctx, `INSERT INTO config_versions(user_id,version,reason)
 SELECT $1::uuid,coalesce(max(version),0)+1,$2 FROM config_versions WHERE user_id=$1`, user, reason)
	return err
}
