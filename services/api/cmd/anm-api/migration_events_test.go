package main

import (
	"github.com/google/uuid"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/testutil/testpg"
	"testing"
)

func TestDiagnosticPolicyMigration(t *testing.T) {
	instance := testpg.Start(t)
	ctx := t.Context()
	pool, err := db.Open(ctx, instance.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	migrate := func(direction string) {
		t.Helper()
		if err := db.Migrate(ctx, pool, direction); err != nil {
			t.Fatal(err)
		}
	}
	migrate("up")
	for _, tc := range []struct{ before, after, version int }{{300, 600, 19}, {730, 730, 18}} {
		migrate("down") // 0011 audit ID indexes
		migrate("down") // 0010 client events
		first, existing := uuid.New(), uuid.New()
		execSQL(t, pool, `INSERT INTO users(id,username,password_hash) VALUES($1,$2,'test'),($3,$4,'test')`, first, first.String(), existing, existing.String())
		execSQL(t, pool, "INSERT INTO config_versions(user_id,version,reason) VALUES($1,9,'old')", existing)
		execSQL(t, pool, `UPDATE policies SET version=18,config=jsonb_set(config,'{diagnostics,ttl_seconds}',to_jsonb($1::integer)) WHERE is_default`, tc.before)
		migrate("up")
		migrate("up")
		var ttl, version int
		if err := pool.QueryRow(ctx, `SELECT (config#>>'{diagnostics,ttl_seconds}')::integer,version FROM policies WHERE is_default`).Scan(&ttl, &version); err != nil || ttl != tc.after || version != tc.version {
			t.Fatal(ttl, version, err)
		}
		for user, initial := range map[uuid.UUID]int{first: 1, existing: 9} {
			var latest, changes, migrations int
			if err := pool.QueryRow(ctx, `SELECT (SELECT max(version) FROM config_versions WHERE user_id=$1),count(*),count(*) FILTER(WHERE data->>'reason'='policy.migrate') FROM client_events WHERE user_id=$1 AND event='config.changed'`, user).Scan(&latest, &changes, &migrations); err != nil {
				t.Fatal(err)
			}
			bump := tc.version - 18
			backfill := 0
			if initial == 1 {
				backfill = 1
			}
			if latest != initial+bump || changes != backfill+bump || migrations != bump {
				t.Fatalf("old version %d: latest %d, events %d, migration %d", initial, latest, changes, migrations)
			}
		}
	}
}
