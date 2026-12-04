package db

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// SetEventTime supplies the transaction clock to the config_versions trigger.
func SetEventTime(ctx context.Context, tx pgx.Tx, now time.Time) error {
	_, err := tx.Exec(ctx, "SELECT set_config('anm.event_time',$1,true)", now.UTC().Format(time.RFC3339Nano))
	return err
}

func AllocationRevoked(ctx context.Context, tx pgx.Tx, user, allocation uuid.UUID, reason string) error {
	_, err := tx.Exec(ctx, `INSERT INTO client_events(user_id,event,data) VALUES($1,'allocation.revoked',jsonb_build_object('allocation_id',$2::uuid,'reason',$3::text))`, user, allocation, reason)
	return err
}
