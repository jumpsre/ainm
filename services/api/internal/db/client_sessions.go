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
	query := "UPDATE user_sessions SET revoked_at=$2,revoke_reason=$3 WHERE " + column + "=$1 AND revoked_at IS NULL AND id IS DISTINCT FROM $4::uuid"
	if reason != "account_disabled" && reason != "account_expired" {
		query = "WITH ended AS (" + query + " RETURNING id,user_id) INSERT INTO client_events(user_id,session_id,event,data,created_at) SELECT user_id,id,'session.revoked',jsonb_build_object('reason',$3::text),$2 FROM ended"
	}
	_, err := tx.Exec(ctx, query, id, now, reason, except)
	return err
}
