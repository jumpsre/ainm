package db

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// RevokeClientSessions applies one cause to the matching live sessions in
// the caller's transaction. Exactly one owner selector must be present.
func RevokeClientSessions(ctx context.Context, tx pgx.Tx, scope string, id uuid.UUID, except *uuid.UUID, reason string, now time.Time) error {
	var column string
	switch scope {
	case "user":
		column = "user_id"
	case "device":
		column = "device_id"
	case "family":
		column = "family_id"
	case "session":
		column = "id"
	default:
		panic("invalid session revocation scope")
	}
	_, err := tx.Exec(ctx, "UPDATE user_sessions SET revoked_at=$2,revoke_reason=$3 WHERE "+column+"=$1 AND revoked_at IS NULL AND id IS DISTINCT FROM $4::uuid", id, now, reason, except)
	return err
}
