// Package jobs runs the control plane's periodic expiry transitions.
package jobs

import (
	"context"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jumpsre/ainm/services/api/internal/audit"
	"github.com/jumpsre/ainm/services/api/internal/db"
)

func Run(ctx context.Context, pool *pgxpool.Pool) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := Expire(ctx, pool, time.Now); err != nil && ctx.Err() == nil {
			log.Print("expiry job failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func Expire(ctx context.Context, pool *pgxpool.Pool, clock func() time.Time) error {
	now := clock().UTC()
	requestID := uuid.Must(uuid.NewV7()).String()
	return db.Transaction(ctx, pool, func(tx pgx.Tx) error {
		// Multiple API processes may tick at the same time.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(1768043094)"); err != nil {
			return err
		}
		if err := db.SetEventTime(ctx, tx, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM client_events WHERE created_at<$1", now.Add(-24*time.Hour)); err != nil {
			return err
		}
		event := func(kind, action string, id uuid.UUID, status string) error {
			key := id.String()
			return audit.Write(ctx, tx, audit.Event{ActorType: "system", ActorName: "system", Action: action, ResourceType: kind, ResourceID: &key, After: &audit.Changes{Status: status}, RequestID: requestID, Result: "success"})
		}
		rows, err := tx.Query(ctx, `UPDATE ip_resources SET status='expired',version=version+1,updated_at=$1 WHERE expires_at<=$1 AND status<>'expired' RETURNING id`, now)
		if err != nil {
			return err
		}
		ips, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		for _, id := range ips {
			if err = event("ip", "ip.expire", id, "expired"); err != nil {
				return err
			}
		}
		var days int
		if err = tx.QueryRow(ctx, "SELECT user_ip_retention_days FROM settings").Scan(&days); err != nil {
			return err
		}
		cutoff := now.AddDate(0, 0, -days)
		const due = `(a.expires_at<=$1 OR u.expires_at<=$2 OR (u.status='disabled' AND u.disabled_at<=$2))`
		rows, err = tx.Query(ctx, `SELECT u.id FROM users u WHERE
 (u.expires_at<=$1 AND u.processed_expiry IS DISTINCT FROM u.expires_at)
 OR EXISTS(SELECT FROM ip_allocations a WHERE a.user_id=u.id AND a.status='active' AND (`+due+` OR a.ip_id=ANY($3::uuid[])))
 ORDER BY u.id FOR UPDATE OF u`, now, cutoff, ips)
		if err != nil {
			return err
		}
		users, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		var expiredUsers []uuid.UUID
		for _, id := range users {
			tag, err := tx.Exec(ctx, `UPDATE users SET processed_expiry=expires_at WHERE id=$1 AND expires_at<=$2 AND processed_expiry IS DISTINCT FROM expires_at`, id, now)
			if err != nil {
				return err
			}
			if tag.RowsAffected() > 0 {
				expiredUsers = append(expiredUsers, id)
				if err = db.RevokeClientSessions(ctx, tx, "user", id, nil, "account_expired", now); err != nil {
					return err
				}
				if err = event("user", "user.expire", id, "expired"); err != nil {
					return err
				}
			}
			rows, err = tx.Query(ctx, `UPDATE ip_allocations a SET status='revoking',is_default=false,revoked_at=$1,updated_at=$1,
 version=a.version+1,revoke_reason=CASE WHEN a.expires_at<=$1 THEN 'allocation.expire' ELSE 'user.retention' END
 FROM users u WHERE u.id=$3 AND a.user_id=u.id AND a.status='active' AND `+due+` RETURNING a.id`, now, cutoff, id)
			if err != nil {
				return err
			}
			allocs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			if err != nil {
				return err
			}
			for _, a := range allocs {
				if _, err = tx.Exec(ctx, `INSERT INTO client_events(user_id,event,data) SELECT user_id,'allocation.revoked',jsonb_build_object('allocation_id',id,'reason',CASE WHEN revoke_reason='allocation.expire' THEN 'expired' ELSE 'user_retention' END) FROM ip_allocations WHERE id=$1`, a); err != nil {
					return err
				}
				if err = event("allocation", "allocation.revoke", a, "revoking"); err != nil {
					return err
				}
			}
		}
		for _, id := range users {
			if err = db.BumpConfig(ctx, tx, id, "expiry"); err != nil {
				return err
			}
		}
		for _, id := range expiredUsers {
			if _, err = tx.Exec(ctx, `INSERT INTO client_events(user_id,event,data) SELECT id,'account.expired',jsonb_build_object('expired_at',processed_expiry) FROM users WHERE id=$1`, id); err != nil {
				return err
			}
		}
		return nil
	})
}
