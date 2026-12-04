package jobs

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/testutil/testpg"
)

func TestExpiryAndRetention(t *testing.T) {
	instance := testpg.Start(t)
	ctx := t.Context()
	owner, err := db.Open(ctx, instance.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if err = db.Migrate(ctx, owner, "up"); err != nil {
		t.Fatal(err)
	}
	pool, err := db.OpenApp(ctx, instance.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, e := pool.Exec(ctx, query, args...); e != nil {
			t.Fatal(e)
		}
	}
	assert := func(query string, args ...any) {
		t.Helper()
		var ok bool
		if e := pool.QueryRow(ctx, query, args...).Scan(&ok); e != nil || !ok {
			t.Fatalf("%s: %v", query, e)
		}
	}
	newID := func() uuid.UUID { return uuid.Must(uuid.NewV7()) }
	admin, node := newID(), newID()
	exec("INSERT INTO admins(id,username,password_hash) VALUES($1,'ops','unused')", admin)
	exec("INSERT INTO nodes(id,name,protocol,server_address,server_port) VALUES($1,'edge','http','edge.test',443)", node)
	exec("UPDATE settings SET user_ip_retention_days=7")
	now := time.Date(2030, 2, 3, 4, 5, 6, 0, time.UTC)
	users, allocs, ips := [3]uuid.UUID{}, [3]uuid.UUID{}, [3]uuid.UUID{}
	for i := range users {
		users[i], allocs[i], ips[i] = newID(), newID(), newID()
		cred := newID()
		exec("INSERT INTO users(id,username,password_hash) VALUES($1,$2,'unused')", users[i], users[i].String())
		exec("INSERT INTO ip_resources(id,address,node_id,status) VALUES($1,$2,$3,'allocated')", ips[i], fmt.Sprintf("192.0.2.%d", i+1), node)
		exec("INSERT INTO proxy_credentials(id,node_id,label,secret_enc) VALUES($1,$2,'key','fixture')", cred, node)
		exec("INSERT INTO ip_allocations(id,user_id,ip_id,credential_id,node_id,allocated_by,status,is_default) VALUES($1,$2,$3,$4,$5,$6,'active',true)", allocs[i], users[i], ips[i], cred, node, admin)
	}
	device := newID()
	exec("INSERT INTO devices(id,user_id,install_id,public_key,name,os,arch,client_version) VALUES($1,$2,'one','public','test','linux','amd64','test')", device, users[1])
	exec("INSERT INTO user_sessions(id,user_id,device_id,refresh_token_hash,family_id,generation,expires_at) VALUES($1,$2,$3,'fixture',$4,1,$5)", newID(), users[1], device, newID(), now.AddDate(0, 1, 0))
	exec("UPDATE ip_allocations SET expires_at=$1 WHERE id=$2", now, allocs[0])
	exec("UPDATE ip_resources SET expires_at=$1 WHERE id=$2", now, ips[0])
	exec("UPDATE users SET expires_at=$1 WHERE id=$2", now, users[1])
	exec("UPDATE users SET status='disabled',disabled_at=$1 WHERE id=$2", now, users[2])
	run := func() {
		t.Helper()
		if e := Expire(ctx, pool, func() time.Time { return now }); e != nil {
			t.Fatal(e)
		}
	}
	// Both timestamps use the task clock, including the exact retention boundary.
	exec("INSERT INTO client_events(user_id,event,data,created_at) VALUES($1,'config.changed','{}',$2),($1,'config.changed','{}',$3)", users[0], now.Add(-24*time.Hour), now.Add(-24*time.Hour-time.Microsecond))
	run()
	run()
	assert("SELECT count(*)=1 FROM client_events WHERE data='{}' AND created_at=$1", now.Add(-24*time.Hour))
	assert("SELECT count(*)=0 FROM client_events WHERE created_at<$1", now.Add(-24*time.Hour))
	assert("SELECT array_agg(event ORDER BY id)=ARRAY['allocation.revoked','config.changed'] FROM client_events WHERE user_id=$1 AND created_at=$2", users[0], now)
	assert("SELECT data=jsonb_build_object('allocation_id',$2::uuid,'reason','expired') FROM client_events WHERE event='allocation.revoked' AND user_id=$1", users[0], allocs[0])
	assert("SELECT array_agg(event ORDER BY id)=ARRAY['config.changed','account.expired'] FROM client_events WHERE user_id=$1 AND created_at=$2", users[1], now)
	assert("SELECT status='expired' AND version=2 FROM ip_resources WHERE id=$1", ips[0])
	assert("SELECT status='revoking' AND NOT is_default AND revoked_at=$2 AND version=2 FROM ip_allocations WHERE id=$1", allocs[0], now)
	assert("SELECT revoked_at=$1 FROM user_sessions WHERE device_id=$2", now, device)
	now = now.AddDate(0, 0, 7).Add(-time.Second)
	run()
	assert("SELECT count(*)=2 FROM ip_allocations WHERE status='active'")
	assert("SELECT count(*)=5 FROM config_versions")
	now = now.Add(time.Second)
	run()
	run()
	assert("SELECT count(*)=3 FROM ip_allocations WHERE status='revoking' AND NOT is_default AND version=2")
	assert("SELECT count(*)=2 FROM ip_resources WHERE status='allocated'")
	assert("SELECT count(*)=7 FROM config_versions")
	assert("SELECT count(*)=2 FROM client_events WHERE event='allocation.revoked' AND data->>'reason'='user_retention' AND created_at=$1", now)
	assert("SELECT count(*)=5 FROM audit_logs WHERE actor_type='system'")
}
