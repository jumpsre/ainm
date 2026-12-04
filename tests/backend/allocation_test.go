package backend_test

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func allocationFixture(t *testing.T) *inventoryAPI {
	f := inventoryFixture(t)
	f.sentinels = []string{rand.Text()}
	return f
}
func (f *inventoryAPI) userID() string {
	id := uuid.Must(uuid.NewV7()).String()
	f.exec("INSERT INTO users(id,username,password_hash) VALUES($1,$2,'unused')", id, id)
	return id
}
func (f *inventoryAPI) nodeID() string {
	return f.call("POST", "/nodes", payload{"name": "edge", "protocol": "socks5", "server_address": "edge.test", "server_port": 443}, 201, "")["id"].(string)
}
func (f *inventoryAPI) availableIP(node string, octet int) string {
	ip := f.call("POST", "/ips", payload{"node_id": node, "address": fmt.Sprintf("192.0.2.%d", octet), "country": "JP", "city": "Tokyo", "ip_type": "residential"}, 201, "")["id"].(string)
	f.call("POST", "/ips/"+ip+"/status", payload{"status": "available"}, 200, "")
	return ip
}
func (f *inventoryAPI) pair(node string, octet int) (string, string) {
	ip := f.availableIP(node, octet)
	cred := f.call("POST", "/credentials", payload{"node_id": node, "secret": rand.Text()}, 201, "")["id"].(string)
	return ip, cred
}
func (f *inventoryAPI) version(user string, want int) {
	f.t.Helper()
	f.assertDB("SELECT coalesce(max(version),0)=$2 FROM config_versions WHERE user_id=$1", user, want)
}
func TestAllocationLifecycle(t *testing.T) {
	f := allocationFixture(t)
	user, other, node := f.userID(), f.userID(), f.nodeID()
	ip, cred := f.pair(node, 1)
	ip2, cred2 := f.pair(node, 2)
	_, wrong := f.pair(f.nodeID(), 3)
	input := payload{"ip_id": ip, "credential_id": cred, "user_id": user, "is_default": true}
	f.exec("UPDATE users SET status='disabled' WHERE id=$1", user)
	f.call("POST", "/allocations", input, 409, "INVALID_STATE_TRANSITION")
	// Hold the expiry worker's advisory lock on the fixture connection while
	// the account is temporarily expired. Exact version counts then depend
	// only on the API calls under test.
	f.exec("SELECT pg_advisory_lock(1768043094)")
	f.exec("UPDATE users SET status='active',expires_at=now() WHERE id=$1", user)
	f.call("POST", "/allocations", input, 409, "INVALID_STATE_TRANSITION")
	f.exec("UPDATE users SET expires_at=NULL WHERE id=$1", user)
	f.assertDB("SELECT pg_advisory_unlock(1768043094)")
	f.exec("UPDATE ip_resources SET status='maintenance' WHERE id=$1", ip)
	f.call("POST", "/allocations", input, 409, "IP_NOT_AVAILABLE")
	f.call("POST", "/allocations/"+uuid.NewString()+"/replace", payload{"ip_id": ip, "credential_id": cred}, 404, "NOT_FOUND")
	f.exec("UPDATE ip_resources SET status='available' WHERE id=$1", ip)
	input["credential_id"] = wrong
	f.call("POST", "/allocations", input, 409, "CREDENTIAL_NOT_AVAILABLE")
	input["credential_id"] = cred
	f.exec("UPDATE proxy_credentials SET deleted_at=now() WHERE id=$1", cred)
	f.call("POST", "/allocations", input, 409, "CREDENTIAL_NOT_AVAILABLE")
	f.exec("UPDATE proxy_credentials SET deleted_at=NULL WHERE id=$1", cred)
	old := f.callWithKey("POST", "/allocations", input, 201, "", "initial-allocation")["id"].(string)
	path := "/allocations/" + old
	f.version(user, 2)
	f.call("POST", "/allocations", payload{"ip_id": ip2, "credential_id": cred, "user_id": other}, 409, "CREDENTIAL_NOT_AVAILABLE")
	f.call("PATCH", path, payload{"expires_at": "2099-01-01T00:00:00Z"}, 200, "")
	f.call("PATCH", path, payload{"expires_at": nil}, 200, "")
	f.version(user, 4)
	f.assertDB(`SELECT count(*)=2 AND count(*) FILTER(WHERE before->'expires_at'='null'::jsonb AND (after->>'expires_at')::timestamptz='2099-01-01T00:00:00Z')=1
        AND count(*) FILTER(WHERE (before->>'expires_at')::timestamptz='2099-01-01T00:00:00Z' AND after->'expires_at'='null'::jsonb)=1
        FROM audit_logs WHERE action='allocation.update' AND resource_id=$1`, old)
	replacement := payload{"ip_id": ip2, "credential_id": cred2}
	f.exec("ALTER TABLE audit_logs ADD CONSTRAINT reject_replace CHECK(action<>'allocation.replace')")
	f.call("POST", path+"/replace", replacement, 500, "INTERNAL")
	f.assertDB("SELECT is_default AND status='active' FROM ip_allocations WHERE id=$1", old)
	f.assertDB("SELECT status='available' AND NOT EXISTS(SELECT FROM ip_allocations WHERE ip_id=$1) FROM ip_resources WHERE id=$1", ip2)
	f.version(user, 4)
	f.exec("ALTER TABLE audit_logs DROP CONSTRAINT reject_replace")
	newID := f.call("POST", path+"/replace", replacement, 201, "")["id"].(string)
	f.version(user, 5)
	f.assertDB(`SELECT count(*)=1 FROM audit_logs WHERE resource_id=$1 AND action='allocation.clear-default' AND before->'is_default'='true'::jsonb AND after->'is_default'='false'::jsonb`, old)
	f.assertDB("SELECT status='active' AND NOT is_default FROM ip_allocations WHERE id=$1", old)
	f.assertDB("SELECT is_default AND replaces_allocation_id=$2 FROM ip_allocations WHERE id=$1", newID, old)
	_, err := f.db.Exec(t.Context(), "UPDATE ip_allocations SET is_default=true WHERE id=$1", old)
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.ConstraintName != "uq_alloc_default" {
		t.Fatalf("expected default constraint, got %v", err)
	}
	f.call("POST", path+"/set-default", nil, 200, "")
	f.version(user, 6)
	f.call("POST", path+"/revoke", payload{"reason": "closed"}, 200, "")
	for _, action := range []string{"allocation.create", "allocation.revoke"} {
		f.assertDB("SELECT count(*)=1 FROM audit_logs WHERE action=$1 AND resource_id=$2 AND result='success'", action, old)
	}
	f.version(user, 7)
	f.assertDB(`SELECT array_agg(event ORDER BY id)=ARRAY['allocation.revoked','config.changed'] FROM client_events WHERE user_id=$1 AND id>=(SELECT id FROM client_events WHERE event='allocation.revoked' AND data=jsonb_build_object('allocation_id',$2::uuid,'reason','admin'))`, user, old)
	f.assertDB("SELECT a.status='revoking' AND i.status='allocated' FROM ip_allocations a JOIN ip_resources i ON i.id=a.ip_id WHERE a.id=$1", old)
	f.call("POST", "/allocations", input, 409, "IP_ALREADY_ALLOCATED")
	replay := f.callWithKey("POST", "/allocations", input, 201, "", "initial-allocation")
	if replay["id"] != old || replay["status"] != "active" || replay["is_default"] != true {
		t.Fatal("idempotent replay did not return original response")
	}
	f.callWithKey("POST", "/allocations", payload{"user_id": other, "ip_id": ip, "credential_id": cred}, 409, "ALREADY_EXISTS", "initial-allocation")
	confirmed := f.call("POST", path+"/confirm-upstream-disabled", nil, 200, "")
	f.version(user, 8)
	if confirmed["status"] != "revoked" || confirmed["upstream_disabled_confirmed_by"] != "admin" || confirmed["upstream_disabled_confirmed_at"] == nil {
		t.Fatal("missing confirmation identity or time")
	}
	f.assertDB("SELECT status='available' FROM ip_resources WHERE id=$1", ip)
	f.assertDB("SELECT count(*)=1 FROM audit_logs WHERE resource_id=$1 AND action='allocation.confirm-upstream-disabled' AND actor_name='admin' AND occurred_at IS NOT NULL", old)
	f.call("POST", path+"/confirm-upstream-disabled", nil, 409, "INVALID_STATE_TRANSITION")
	if f.call("GET", path, nil, 200, "")["id"] != old {
		t.Fatal("incorrect detail")
	}
	page := f.call("GET", "/allocations?user_id="+user+"&ip_id="+ip+"&status=revoked&q=edge", nil, 200, "")
	if len(page["items"].([]any)) != 1 {
		t.Fatal("allocation filter mismatch")
	}
	p := f.call("GET", "/policies/default", nil, 200, "")
	delete(p, "updated_at")
	delete(p, "updated_by")
	for _, key := range []string{"command", "path", "url", "timezone", "ua", "fingerprint"} {
		p[key] = "invalid"
		f.call("PUT", "/policies/default", p, 400, "VALIDATION_FAILED")
		delete(p, key)
	}
	p["sync"].(payload)["url"] = "invalid"
	f.call("PUT", "/policies/default", p, 400, "VALIDATION_FAILED")
	delete(p["sync"].(payload), "url")
	p["mode"] = "global"
	saved := f.call("PUT", "/policies/default", p, 200, "")
	if len(saved) != 10 || saved["mode"] != "global" || saved["updated_by"] != "admin" || saved["updated_at"] == nil || saved["version"] != float64(3) {
		t.Fatal("invalid policy response")
	}
	f.version(user, 9)
	f.version(other, 2)
	f.call("PUT", "/policies/default", p, 409, "VERSION_CONFLICT")
	f.version(user, 9)
	f.call("PATCH", "/nodes/"+node, payload{"version": 1, "server_port": 1443}, 200, "")
	f.version(user, 10)
	f.call("PATCH", "/credentials/"+cred2, payload{"version": 1, "username": "rotated"}, 200, "")
	f.version(user, 11)
	f.call("POST", "/allocations", input, 409, "CREDENTIAL_NOT_AVAILABLE")
	recovered := f.call("PATCH", "/credentials/"+cred, payload{"version": 2, "secret": rand.Text()}, 200, "")
	if recovered["upstream_state"] != "unknown" {
		t.Fatal("rotated credential remains disabled")
	}
	f.assertDB("SELECT upstream_enabled IS NULL FROM proxy_credentials WHERE id=$1", cred)
	f.call("POST", "/allocations", input, 201, "")
}

func TestDisabledIPStaysDisabledAfterReplacement(t *testing.T) {
	f := allocationFixture(t)
	user, node := f.userID(), f.nodeID()
	ip, cred := f.pair(node, 1)
	replacement, nextCred := f.pair(node, 2)
	old := f.call("POST", "/allocations", payload{"user_id": user, "ip_id": ip, "credential_id": cred, "is_default": true}, 201, "")
	path := "/allocations/" + old["id"].(string)
	f.call("POST", "/ips/"+ip+"/status", payload{"status": "disabled"}, 200, "")
	f.call("POST", path+"/replace", payload{"ip_id": replacement, "credential_id": nextCred}, 201, "")
	f.call("POST", path+"/revoke", payload{"reason": "bad exit"}, 200, "")
	f.call("POST", path+"/confirm-upstream-disabled", nil, 200, "")
	f.assertDB("SELECT status='disabled' AND NOT EXISTS(SELECT FROM ip_allocations WHERE ip_id=$1 AND status IN ('pending','active','revoking')) FROM ip_resources WHERE id=$1", ip)
	// Supply a usable spare credential so IP status is the only obstacle.
	spare := f.call("POST", "/credentials", payload{"node_id": node, "secret": rand.Text()}, 201, "")
	f.call("POST", "/allocations", payload{"user_id": user, "ip_id": ip, "credential_id": spare["id"]}, 409, "IP_NOT_AVAILABLE")
	f.call("POST", "/allocations/auto", payload{"user_id": user, "city": "Tokyo"}, 409, "IP_NOT_AVAILABLE")
}

// Separate administrator identities let transactions overlap inside the allocator.
type allocationSession struct{ token, csrf string }

func (f *inventoryAPI) allocationSession() allocationSession {
	id := uuid.Must(uuid.NewV7()).String()
	token := rand.Text()
	hash := sha256.Sum256([]byte(token))
	csrf := sha256.Sum256([]byte("csrf/" + token))
	encoded := base64.RawURLEncoding.EncodeToString(csrf[:])
	csrfHash := sha256.Sum256([]byte(encoded))
	f.exec("INSERT INTO admins(id,username,password_hash) VALUES($1,$2,'unused')", id, id)
	f.exec("INSERT INTO admin_roles SELECT $1,role_id FROM admin_roles WHERE admin_id=$2", id, f.admin)
	f.exec("INSERT INTO admin_sessions(id,admin_id,session_hash,csrf_hash,stage,expires_at) VALUES($1,$2,$3,$4,'authenticated',now()+interval '1 hour')", uuid.Must(uuid.NewV7()), id, hash[:], csrfHash[:])
	return allocationSession{token, encoded}
}
func TestAllocationContention(t *testing.T) {
	f := allocationFixture(t)
	node := f.nodeID()
	ip, cred := f.pair(node, 1)
	sessions := make([]allocationSession, 100)
	for i := range sessions {
		sessions[i] = f.allocationSession()
	}
	race := func(path, code string, n, want int, base payload) {
		t.Helper()
		type result struct {
			Status int
			Body   struct {
				IP    string `json:"ip_id"`
				Error struct{ Code string }
			}
			Err error
		}
		results := make(chan result, n)
		start := make(chan struct{})
		client := &http.Client{Timeout: 25 * time.Second}
		for i := range n {
			base["user_id"] = f.userID()
			raw, e := json.Marshal(base)
			check(t, e)
			req, e := http.NewRequest("POST", f.endpoint+path, bytes.NewReader(raw))
			check(t, e)
			s := sessions[i%len(sessions)]
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-CSRF-Token", s.csrf)
			req.AddCookie(&http.Cookie{Name: "anm_admin_session", Value: s.token})
			go func() {
				<-start
				var out result
				res, e := client.Do(req)
				if e != nil {
					out.Err = e
				} else {
					defer res.Body.Close()
					out.Status = res.StatusCode
					out.Err = json.NewDecoder(res.Body).Decode(&out.Body)
				}
				results <- out
			}()
		}
		close(start)
		seen := map[string]bool{}
		for range n {
			out := <-results
			if out.Err != nil {
				t.Error(out.Err)
				continue
			}
			if out.Status == 409 && out.Body.Error.Code == code {
				continue
			}
			if out.Status != 201 || out.Body.IP == "" || seen[out.Body.IP] {
				t.Errorf("unexpected allocation response %d %+v", out.Status, out.Body)
				continue
			}
			seen[out.Body.IP] = true
		}
		if len(seen) != want {
			t.Fatalf("%d distinct successes, want %d", len(seen), want)
		}
	}
	race("/allocations", "IP_ALREADY_ALLOCATED", 100, 1, payload{"ip_id": ip, "credential_id": cred})
	f.assertDB("SELECT count(*)=1 FROM ip_allocations WHERE ip_id=$1 AND status IN ('active','revoking','pending')", ip)
	for i := 2; i <= 8; i++ {
		f.pair(node, i)
	}
	race("/allocations/auto", "IP_NOT_AVAILABLE", 21, 7, payload{"city": "Tokyo", "country": "JP", "ip_type": "residential"})
	f.assertDB("SELECT count(*)=8 AND count(DISTINCT ip_id)=8 AND count(DISTINCT credential_id)=8 FROM ip_allocations")
}

func TestAutoAllocationContendedResource(t *testing.T) {
	f := allocationFixture(t)
	ip, credential := f.pair(f.nodeID(), 1)
	auto := payload{"user_id": f.userID()}
	for _, tc := range []struct{ query, id, code string }{
		{"SELECT id FROM proxy_credentials WHERE id=$1 FOR UPDATE", credential, "CREDENTIAL_NOT_AVAILABLE"},
		{"SELECT id FROM ip_resources WHERE id=$1 FOR UPDATE", ip, "IP_NOT_AVAILABLE"},
	} {
		tx, err := f.db.Begin(t.Context())
		check(t, err)
		_, err = tx.Exec(t.Context(), tc.query, tc.id)
		check(t, err)
		f.call("POST", "/allocations/auto", auto, 409, tc.code)
		check(t, tx.Rollback(t.Context()))
	}
	f.call("POST", "/allocations/auto", auto, 201, "")
}

func TestAllocationUpstreamEligibility(t *testing.T) {
	f := allocationFixture(t)
	user, node := f.userID(), f.nodeID()
	ip, cid := f.pair(node, 1)
	manual := payload{"user_id": user, "ip_id": ip, "credential_id": cid}
	auto := payload{"user_id": user}
	for _, state := range []string{"disabled", "expired", "depleted", "missing"} {
		f.exec("UPDATE proxy_credentials SET upstream_state=$2 WHERE id=$1", cid, state)
		f.call("POST", "/allocations", manual, 409, "CREDENTIAL_NOT_AVAILABLE")
		f.call("POST", "/allocations/auto", auto, 409, "CREDENTIAL_NOT_AVAILABLE")
	}
	for i, state := range []string{"ok", "unknown"} {
		ip, cid = f.pair(node, i+2)
		f.exec("UPDATE proxy_credentials SET upstream_state=$2 WHERE id=$1", cid, state)
		f.call("POST", "/allocations", payload{"user_id": user, "ip_id": ip, "credential_id": cid}, 201, "")
		_, cid = f.pair(node, i+4)
		f.exec("UPDATE proxy_credentials SET upstream_state=$2 WHERE id=$1", cid, state)
		if got := f.call("POST", "/allocations/auto", auto, 201, ""); got["credential_id"] != cid {
			t.Fatal("auto picked an ineligible credential")
		}
	}
}

func TestAutoAllocationWithPreviouslyAllocatedCredential(t *testing.T) {
	f := allocationFixture(t)
	node := f.nodeID()
	ip, cred := f.pair(node, 1)
	spareIP := f.availableIP(node, 2)
	f.call("POST", "/allocations", payload{"user_id": f.userID(), "ip_id": ip, "credential_id": cred}, 201, "")
	f.call("POST", "/allocations/auto", payload{"user_id": f.userID()}, 409, "IP_NOT_AVAILABLE")
	f.assertDB("SELECT status='available' FROM ip_resources WHERE id=$1", spareIP)
}
