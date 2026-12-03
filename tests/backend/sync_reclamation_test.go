package backend_test

import (
	"net"
	"reflect"
	"strconv"
	"testing"
	"time"
)

func TestSyncedAllocationReclamation(t *testing.T) {
	api := allocationFixture(t)
	f := start(t, restartDisabled)
	api.call("PATCH", "/settings", payload{"sync_interval_seconds": 3600}, 200, "")
	token := f.token(t, "node-sync")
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
	verifyRelease := func(p string) {
		if got := syncNow(); got["ok"] != true || got["allocations_released"] != 1.0 {
			t.Fatal("sync did not release one allocation")
		}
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
	next := allocate(second, 201, "")
	waitEcho(t, tunnel(second), true)
	waitEcho(t, address, false)
	last := revoke(next)
	f.setupRequest(t, "clients/del/"+spare["email"].(string), nil)
	verifyRelease(last)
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
