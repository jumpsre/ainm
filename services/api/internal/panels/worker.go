package panels

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jumpsre/ainm/services/api/internal/secret"
)

const due = `enabled AND (last_attempt_at IS NULL OR last_attempt_at<=clock_timestamp()-make_interval(secs=>(SELECT sync_interval_seconds FROM settings WHERE id)))`

func Run(ctx context.Context, pool *pgxpool.Pool, env *secret.Envelope) {
	s := service{env}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		rows, e := pool.Query(ctx, "SELECT id FROM panels WHERE "+due+" ORDER BY last_attempt_at NULLS FIRST,id")
		if e != nil {
			log.Print("panel scheduler query failed")
			continue
		}
		ids, e := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if e != nil {
			continue
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			e = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
				p, e := scan(tx.QueryRow(ctx, "SELECT "+panelColumns+" FROM panels WHERE id=$1 AND "+due+" FOR UPDATE SKIP LOCKED", id))
				if errors.Is(e, pgx.ErrNoRows) {
					return nil
				}
				if e != nil {
					return e
				}
				_, e = s.sync(ctx, tx, p)
				return e
			})
			if e != nil && ctx.Err() == nil {
				log.Printf("panel scheduler transaction failed for %s", id)
			}
		}
	}
}
