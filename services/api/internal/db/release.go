package db

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ReleaseIP preserves an operator override and honors the resource expiry.
func ReleaseIP(ctx context.Context, tx pgx.Tx, ip uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE ip_resources SET status=CASE WHEN expires_at<=now() THEN 'expired' ELSE 'available' END,version=version+1,updated_at=now() WHERE id=$1 AND status='allocated'`, ip)
	return err
}
