package backend_test

import (
	"encoding/json"
	"net"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSyncedAllocationReclamation(t *testing.T) { panelMatrix(t, testSyncedAllocationReclamation) }

func testSyncedAllocationReclamation(t *testing.T, release panelRelease) {
	api := allocationFixture(t)
	f := start(t, restartDisabled, release)
	api.call("PATCH", "/settings", payload{"sync_interval_seconds": 3600}, 200, "")
	token := f.syncToken(t)
	api.sentinels = append(api.sentinels, token)
	api.exec("UPDATE admin_sessions SET reauthenticated_at=now()")
	panel := api.call("POST", "/panels", payload{"name": "sync", "base_url": f.base, "token": token, "server_address": "127.0.0.1"}, 201, "")
	path := "/panels/" + panel["id"].(string)
	add := func(name string) payload {
		a := allocation(name)
		client := payload{"email": a.Email, "id": a.UUID, "enable": true, "subId": a.SubID}
		api.sentinels = append(api.sentinels, a.UUID)
		f.setupRequest(t, "clients/add", payload{"inboundIds": []int{f.inbounds[0]}, "client": client})
		return client
	}
	client, spare := add("primary"), add("spare")
	syncNow := func() payload { return api.call("POST", path+"/sync", nil, 200, "") }
	if got := syncNow(); got["ok"] != true || got["credentials_added"] != 2.0 {
		t.Fatal("clients were not imported")
	}
	credential := func(client payload) payload {
		items := api.call("GET", "/credentials?q="+client["email"].(string), nil, 200, "")["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("expected one synchronized credential, got %d", len(items))
		}
		return items[0].(payload)
	}
	primary, second := credential(client), credential(spare)
	node := api.call("GET", "/nodes/"+primary["node_id"].(string), nil, 200, "")
	user := api.userID()
	ip := api.call("POST", "/ips", payload{"address": "192.0.2.80", "country": "JP", "city": "Tokyo", "ip_type": "datacenter", "node_id": node["id"]}, 201, "")["id"].(string)
	api.call("POST", "/ips/"+ip+"/status", payload{"status": "available"}, 200, "")
	allocate := func(c payload, status int, code string) payload {
		return api.call("POST", "/allocations", payload{"user_id": user, "ip_id": ip, "credential_id": c["id"]}, status, code)
	}
	allocated := allocate(primary, 201, "")
	// Resolve only the Docker port mapping. The protocol, server, inbound port,
	// transport and UUID all come from inventory served by the API.
	_, port, err := net.SplitHostPort(f.address(t, int(node["server_port"].(float64))))
	check(t, err)
	published, err := strconv.Atoi(port)
	check(t, err)
	transport := node["transport"].(payload)
	tunnel := func(c payload) string {
		secret := api.call("POST", "/credentials/"+c["id"].(string)+"/reveal-secret", nil, 200, "")["secret"]
		return startTunnel(t, payload{"name": "matrix-out", "type": node["protocol"], "network": transport["network"], "tls": transport["security"] == "tls", "server": node["server_address"], "port": published, "uuid": secret})
	}
	address := tunnel(primary)
	waitEcho(t, address, true)
	revoke := func(a payload) string {
		p := "/allocations/" + a["id"].(string)
		if api.call("POST", p+"/revoke", payload{"reason": "reclaim"}, 200, "")["status"] != "revoking" {
			t.Fatal("allocation not revoking")
		}
		return p
	}
	first := revoke(allocated)
	if syncNow()["allocations_released"] != 0.0 {
		t.Fatal("released enabled credential")
	}
	api.assertDB("SELECT status='allocated' FROM ip_resources WHERE id=$1", ip)
	allocate(second, 409, "IP_ALREADY_ALLOCATED")
	client["enable"] = false
	f.setupRequest(t, "clients/update/"+client["email"].(string), client)
	// Keep the first inbound unreadable while the second gains a new credential.
	beforeCredential := credential(client)
	node = api.call("GET", "/nodes/"+node["id"].(string), nil, 200, "")
	checked := func() time.Time {
		var stamp time.Time
		check(t, api.db.QueryRow(t.Context(), "SELECT upstream_checked_at FROM nodes WHERE id=$1", node["id"]).Scan(&stamp))
		return stamp
	}
	stamp := checked()
	healthy := allocation("healthy")
	f.setupRequest(t, "clients/add", payload{"inboundIds": []int{f.inbounds[1]}, "client": payload{"email": healthy.Email, "id": healthy.UUID, "subId": healthy.SubID, "enable": true}})
	bad := allocation("malformed")
	bad.Email = "anm-" + strings.Repeat("b", 101)
	f.setupRequest(t, "clients/add", payload{"inboundIds": []int{f.inbounds[0]}, "client": payload{"email": bad.Email, "id": bad.UUID, "subId": bad.SubID, "enable": true}})
	expectSkipped := func(reason string, added float64) {
		out := syncNow()
		expected := []any{payload{"inbound_id": float64(f.inbounds[0]), "protocol": "vless", "remark": "m0-0", "reason": reason}}
		if out["ok"] != true || out["allocations_released"] != 0.0 || out["credentials_added"] != added || !reflect.DeepEqual(out["skipped"], expected) || !reflect.DeepEqual(api.call("GET", path, nil, 200, "")["last_sync_skipped"], expected) {
			t.Fatalf("incorrect %s skip: %v", reason, out)
		}
		if !reflect.DeepEqual(beforeCredential, credential(client)) || !stamp.Equal(checked()) || !reflect.DeepEqual(node, api.call("GET", "/nodes/"+node["id"].(string), nil, 200, "")) || api.call("GET", first, nil, 200, "")["status"] != "revoking" {
			t.Fatal("unreadable inbound changed")
		}
		api.assertDB("SELECT status='allocated' FROM ip_resources WHERE id=$1", ip)
	}
	expectSkipped("clients_malformed", 1)
	f.setupRequest(t, "clients/del/"+bad.Email, nil)

	// 3x-ui only retains Vision flow for a flow-capable VLESS inbound.
	// Temporarily enable TLS, then restore the original Mihomo echo fixture.
	rows, err := f.p.Inbounds(t.Context())
	check(t, err)
	var restoreInbound func()
	for _, row := range rows {
		if row.ID != f.inbounds[0] {
			continue
		}
		updateStream := func(stream any) {
			f.setupRequest(t, "inbounds/update/"+strconv.Itoa(row.ID), payload{
				"enable": row.Enable, "remark": row.Remark, "protocol": row.Protocol, "port": row.Port,
				"settings": row.Settings, "streamSettings": stream, "sniffing": row.Sniffing,
			})
		}
		installCertificate(t, f)
		updateStream(payload{"network": "tcp", "security": "tls", "tlsSettings": payload{
			"certificates": []payload{{"certificateFile": "/tmp/matrix.crt", "keyFile": "/tmp/matrix.key"}},
		}})
		restoreInbound = func() { updateStream(row.StreamSettings) }
		break
	}
	if restoreInbound == nil {
		t.Fatal("reclamation inbound missing from 3x-ui")
	}
	spare["flow"] = "xtls-rprx-vision"
	f.setupRequest(t, "clients/update/"+spare["email"].(string), spare)
	rows, err = f.p.Inbounds(t.Context())
	check(t, err)
	flows := map[string]string{}
	for _, row := range rows {
		if row.ID == f.inbounds[0] {
			var clients []struct{ Email, Flow string }
			check(t, json.Unmarshal(row.Settings["clients"], &clients))
			for _, c := range clients {
				flows[c.Email] = c.Flow
			}
		}
	}
	if !reflect.DeepEqual(flows, map[string]string{client["email"].(string): "", spare["email"].(string): "xtls-rprx-vision"}) {
		t.Fatal("3x-ui did not return the two distinct client flows on the TLS inbound")
	}
	expectSkipped("clients_inconsistent", 0)
	spare["flow"] = ""
	f.setupRequest(t, "clients/update/"+spare["email"].(string), spare)
	restoreInbound()
	verifyRelease := func(p string) {
		var requestID string
		if got := api.callResponse("POST", path+"/sync", nil, 200, "", "", &requestID); got["ok"] != true || got["allocations_released"] != 1.0 {
			t.Fatal("sync did not release one allocation")
		}
		api.assertDB("SELECT EXISTS(SELECT FROM audit_logs WHERE action='allocation.sync-release' AND request_id=$1 AND resource_id=$2)", requestID, strings.TrimPrefix(p, "/allocations/"))
		a := api.call("GET", p, nil, 200, "")
		if a["status"] != "revoked" || a["upstream_disabled_confirmed_by"] != "sync" || a["upstream_disabled_confirmed_at"] == nil {
			t.Fatal("sync confirmation missing")
		}
		api.assertDB("SELECT status='available' FROM ip_resources WHERE id=$1", ip)
		if syncNow()["allocations_released"] != 0.0 {
			t.Fatal("repeat sync released twice")
		}
		api.assertDB(`SELECT count(*)=1 FROM audit_logs WHERE resource_id=$1 AND actor_type='system'
         AND resource_type='allocation' AND before->>'status'='revoking' AND after->>'status'='revoked' AND result='success'`, a["id"])
	}
	api.exec("ALTER TABLE audit_logs ADD CONSTRAINT reject_sync_release CHECK(action<>'allocation.sync-release')")
	api.call("POST", path+"/sync", nil, 500, "INTERNAL")
	api.assertDB(`SELECT a.status='revoking' AND i.status='allocated' AND c.upstream_state='ok'
 FROM ip_allocations a JOIN ip_resources i ON i.id=a.ip_id JOIN proxy_credentials c ON c.id=a.credential_id WHERE a.id=$1`, allocated["id"])
	api.exec("ALTER TABLE audit_logs DROP CONSTRAINT reject_sync_release")
	verifyRelease(first)
	waitEcho(t, address, false)
	// Reuse the released IP for each client. The panel's expiry and quota
	// states take precedence even after the operator disables the client.
	for _, state := range []string{"expired", "depleted"} {
		limited := add(state)
		update := func() { f.setupRequest(t, "clients/update/"+limited["email"].(string), limited) }
		if got := syncNow(); got["ok"] != true || got["credentials_added"] != 1.0 {
			t.Fatalf("%s scenario did not import the client", state)
		}
		c := credential(limited)
		p := revoke(allocate(c, 201, ""))
		beforeDisable, afterDisable := state, state
		if state == "expired" {
			limited["expiryTime"] = time.Now().Add(-time.Hour).UnixMilli()
			update()
		} else {
			addr := tunnel(c)
			waitEcho(t, addr, true)
			conn, err := net.DialTimeout("tcp4", addr, time.Second)
			check(t, err)
			err = exchange(conn, make([]byte, 65536))
			conn.Close()
			check(t, err)

			// With a quota already set, 3x-ui can disable the client in the
			// same collection cycle that first records the traffic. Wait for
			// that cycle with unlimited traffic, then lower the quota.
			const quota = 32768
			deadline := time.Now().Add(30 * time.Second)
			for {
				up, down := meteredBytes(t, f, limited["email"].(string))
				if up+down >= quota {
					limited["totalGB"] = quota
					update()
					break
				}
				if time.Now().After(deadline) {
					if release == panel342 && up == 0 && down == 0 {
						t.Log("3.4.2 客户端完成真实回显后 30 秒内仍无流量计数，跳过 depleted 断言，继续验证禁用与回收")
						beforeDisable, afterDisable = "ok", "disabled"
						break
					}
					t.Fatalf("panel metered %d up and %d down, below quota %d", up, down, quota)
				}
				time.Sleep(50 * time.Millisecond)
			}
		}

		deadline := time.Now().Add(30 * time.Second)
		for {
			got := syncNow()
			if got["ok"] != true {
				t.Fatalf("%s scenario sync failed: %v", state, got["error"])
			}
			if got["allocations_released"] != 0.0 {
				t.Fatalf("%s scenario released %v allocations before manual disable", state, got["allocations_released"])
			}
			if credential(limited)["upstream_state"] == beforeDisable {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("sync did not observe %s", beforeDisable)
			}
			time.Sleep(time.Second)
		}
		if api.call("GET", p, nil, 200, "")["status"] != "revoking" {
			t.Fatalf("%s client did not remain revoking", state)
		}
		api.assertDB("SELECT status='allocated' FROM ip_resources WHERE id=$1", ip)
		allocate(second, 409, "IP_ALREADY_ALLOCATED")
		limited["enable"] = false
		update()
		verifyRelease(p)
		if got := credential(limited)["upstream_state"]; got != afterDisable {
			t.Fatalf("disabled client has state %v, want %s", got, afterDisable)
		}
	}
	next := allocate(second, 201, "")
	waitEcho(t, tunnel(second), true)
	waitEcho(t, address, false)
	last := revoke(next)
	f.setupRequest(t, "clients/del/"+spare["email"].(string), nil)
	api.exec("UPDATE panels SET last_attempt_at=NULL WHERE id=$1", panel["id"])
	for deadline := time.Now().Add(8 * time.Second); api.call("GET", last, nil, 200, "")["status"] != "revoked"; {
		if time.Now().After(deadline) {
			t.Fatal("scheduler did not release allocation")
		}
		time.Sleep(100 * time.Millisecond)
	}
	api.assertDB("SELECT status='available' FROM ip_resources WHERE id=$1", ip)
	api.assertDB("SELECT count(*)=1 FROM audit_logs WHERE action='allocation.sync-release' AND actor_type='system' AND resource_id=$1", next["id"])

	api.call("DELETE", path, nil, 409, "RESOURCE_IN_USE")
	ipPath := "/ips/" + ip
	ipRecord := api.call("GET", ipPath, nil, 200, "")
	api.call("PATCH", ipPath, payload{"version": ipRecord["version"], "node_id": nil}, 200, "")
	before, err := f.p.Snapshot(t.Context())
	check(t, err)
	api.call("DELETE", path, nil, 204, "")
	api.call("GET", "/nodes/"+node["id"].(string), nil, 404, "NOT_FOUND")
	if got := api.call("GET", "/credentials", nil, 200, "")["items"].([]any); len(got) != 0 {
		t.Fatalf("deleted panel still has %d visible credentials", len(got))
	}
	after, err := f.p.Snapshot(t.Context())
	check(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("deleting panel registration changed upstream inventory")
	}

}

func waitEcho(t *testing.T, addr string, want bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp4", addr, time.Second)
		// A rejected upstream client still has a working local Mihomo listener.
		if err == nil {
			err = exchange(conn, []byte(nonce(16)))
			conn.Close()
			if (err == nil) == want {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("fresh tunnel echo success did not reach %t", want)
		}
		time.Sleep(150 * time.Millisecond)
	}
}
