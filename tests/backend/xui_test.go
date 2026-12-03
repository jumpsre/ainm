package backend_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPanelSync(t *testing.T) {
	api := inventoryFixture(t)
	f := start(t, restartDisabled)
	token := f.token(t, "node-sync")
	account := allocation("sync")
	api.sentinels = []string{nonce(12), token, account.UUID}
	target, e := url.Parse(f.base)
	check(t, e)
	proxy := httputil.NewSingleHostReverseProxy(target)
	var lists atomic.Int64
	recorder := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || (r.URL.Path != "/panel/api/server/status" && r.URL.Path != "/panel/api/inbounds/list") || r.URL.RawQuery != "" {
			t.Errorf("unexpected panel request %s %s", r.Method, r.URL.EscapedPath())
			w.WriteHeader(405)
			return
		}
		if r.URL.Path == "/panel/api/inbounds/list" {
			lists.Add(1)
		}
		proxy.ServeHTTP(w, r)
	}))
	defer recorder.Close()
	create := payload{"name": "panel", "base_url": recorder.URL, "token": token, "server_address": "edge.test"}
	api.call("POST", "/panels", create, 403, "REAUTH_REQUIRED")
	api.exec("UPDATE admin_sessions SET reauthenticated_at=now()")
	for _, role := range []string{"auditor", "ops_admin", "user_admin", "network_admin", "super_admin"} {
		api.exec("UPDATE admin_roles SET role_id=(SELECT id FROM roles WHERE name=$1) WHERE admin_id=$2", role, api.admin)
		api.call("GET", "/panels", nil, 200, "")
		status, code := 403, "PERMISSION_DENIED"
		if role == "network_admin" || role == "super_admin" {
			status, code = 404, "NOT_FOUND"
		}
		api.call("POST", "/panels/"+uuid.NewString()+"/sync", nil, status, code)
	}
	create["base_url"] = "http://example.com"
	api.call("POST", "/panels", create, 400, "VALIDATION_FAILED")
	create["base_url"] = recorder.URL
	create["token"] = nonce(20)
	api.call("POST", "/panels", create, 502, "PANEL_REJECTED")
	monitor := f.token(t, "monitor")
	status, resp := f.request(t, monitor, "GET", "server/status", nil)
	if status != 200 || resp.Success == nil || !*resp.Success {
		t.Fatal("monitor could not read server status")
	}
	status, _ = f.request(t, monitor, "GET", "inbounds/list", nil)
	if status != 403 {
		t.Fatal("expected monitor scope to lack inventory access")
	}
	create["token"] = monitor
	api.call("POST", "/panels", create, 502, "PANEL_REJECTED")
	api.assertDB("SELECT count(*)=0 FROM panels")
	create["token"] = token
	client := payload{"email": account.Email, "id": account.UUID, "enable": true, "subId": account.SubID, "totalGB": 0, "expiryTime": 0}
	add := func() {
		f.setupRequest(t, "clients/add", payload{"inboundIds": []int{f.inbounds[0]}, "client": client})
	}
	add()
	f.setupRequest(t, "inbounds/add", payload{"enable": true, "remark": "shared", "protocol": "http", "port": 21004, "settings": payload{"accounts": []any{}}, "streamSettings": payload{"network": "tcp", "security": "none"}})
	p := api.call("POST", "/panels", create, 201, "")
	if p["node_count"] != 2.0 || p["credential_count"] != 1.0 || !strings.HasPrefix(strings.TrimPrefix(p["xui_version"].(string), "v"), "3.12.") {
		t.Fatal("initial inventory or version incorrect")
	}
	id := p["id"].(string)
	path := "/panels/" + id
	got := api.call("GET", path, nil, 200, "")
	if !reflect.DeepEqual(got, p) || len(api.call("GET", "/panels", nil, 200, "")["items"].([]any)) != 1 {
		t.Fatal("registered panel missing")
	}
	api.assertDB("SELECT octet_length(token_enc)>length($2) AND position(convert_to($2,'UTF8') in token_enc)=0 FROM panels WHERE id=$1", id, token)
	credential := func() payload {
		items := api.call("GET", "/credentials?q="+account.Email, nil, 200, "")["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("got %d credentials", len(items))
		}
		return items[0].(payload)
	}
	c := credential()
	cid := c["id"].(string)
	cp := "/credentials/" + cid
	np := "/nodes/" + c["node_id"].(string)
	node := api.call("GET", np, nil, 200, "")
	if node["panel_id"] != id || node["panel_name"] != "panel" || node["source"] != "xui" || node["upstream_state"] != "ok" || c["upstream_state"] != "ok" || c["upstream_checked_at"] == nil {
		t.Fatal("incorrect upstream identity/state")
	}
	assertSecret := func(want string) {
		if api.call("POST", cp+"/reveal-secret", nil, 200, "")["secret"] != want {
			t.Fatal("incorrect synchronized secret")
		}
		api.assertDB("SELECT octet_length(secret_enc)>length($2) AND position(convert_to($2,'UTF8') in secret_enc)=0 FROM proxy_credentials WHERE id=$1", cid, want)
	}
	assertSecret(account.UUID)
	for _, route := range []string{cp, np} {
		api.call("PATCH", route, payload{"version": 1, "note": "edit"}, 409, "SYNCED_READ_ONLY")
		api.call("DELETE", route, nil, 409, "SYNCED_READ_ONLY")
	}
	syncNow := func() payload { return api.call("POST", path+"/sync", nil, 200, "") }
	unchanged := func() {
		out := syncNow()
		if out["ok"] != true || out["inbounds_skipped"] != 1.0 || out["credentials_added"] != 0.0 || out["credentials_updated"] != 0.0 || out["credentials_missing"] != 0.0 {
			t.Fatal("repeated sync changed inventory")
		}
	}
	inventoryFingerprint := func() string {
		var out string
		check(t, api.db.QueryRow(t.Context(), `SELECT md5(row_to_json(c)::text || row_to_json(n)::text) FROM proxy_credentials c JOIN nodes n ON n.id=c.node_id WHERE c.id=$1`, cid).Scan(&out))
		return out
	}
	original := inventoryFingerprint()
	unchanged()
	if original != inventoryFingerprint() {
		t.Fatal("no-op sync rewrote inventory data")
	}
	if credential()["version"] != c["version"] || api.call("GET", np, nil, 200, "")["version"] != node["version"] {
		t.Fatal("no-op sync incremented resource version")
	}
	extra := allocation("second")
	f.setupRequest(t, "clients/add", payload{"inboundIds": []int{f.inbounds[1]}, "client": payload{"email": extra.Email, "id": extra.UUID, "subId": extra.SubID, "enable": true}})
	if syncNow()["credentials_added"] != 1.0 {
		t.Fatal("new client was not synchronized")
	}
	f.setupRequest(t, "clients/del/"+extra.Email, nil)
	if syncNow()["credentials_missing"] != 1.0 {
		t.Fatal("new client removal was not observed")
	}
	update := func() { f.setupRequest(t, "clients/update/"+account.Email, client) }
	wantState := func(state string) {
		current := credential()
		if current["upstream_state"] != state || current["id"] != cid {
			t.Fatalf("expected %s on original credential, got %v", state, current["upstream_state"])
		}
	}
	// The allocation holds the synchronized credential while its UUID rotates.
	user, other := api.userID(), api.userID()
	otherIP, otherCredential := api.pair(api.nodeID(), 74)
	api.call("POST", "/allocations", payload{"user_id": other, "ip_id": otherIP, "credential_id": otherCredential}, 201, "")
	ip := api.call("POST", "/ips", payload{"address": "192.0.2.75", "country": "JP", "city": "Tokyo", "ip_type": "datacenter", "node_id": c["node_id"]}, 201, "")["id"].(string)
	api.call("POST", "/ips/"+ip+"/status", payload{"status": "available"}, 200, "")
	allocationID := api.call("POST", "/allocations", payload{"ip_id": ip, "credential_id": cid, "user_id": user}, 201, "")["id"].(string)
	api.version(user, 1)
	api.call("DELETE", path, nil, 409, "RESOURCE_IN_USE")
	client["id"] = uuid.NewString()
	api.sentinels = append(api.sentinels, client["id"].(string))
	update()
	if syncNow()["credentials_updated"] != 1.0 {
		t.Fatal("secret rotation not counted")
	}
	assertSecret(client["id"].(string))
	api.version(user, 2)
	api.version(other, 1)
	unchanged()
	api.version(user, 2)
	client["enable"] = false
	update()
	syncNow()
	wantState("disabled")
	client["enable"] = true
	client["expiryTime"] = time.Now().Add(-time.Hour).UnixMilli()
	update()
	syncNow()
	wantState("expired")
	if credential()["upstream_expires_at"] == nil {
		t.Fatal("missing upstream expiry")
	}
	client["expiryTime"] = 0
	client["enable"] = true
	update()
	f.setupRequest(t, "clients/del/"+account.Email, nil)
	syncNow()
	wantState("missing")
	add()
	syncNow()
	wantState("ok")
	current, e := f.p.Inbound(context.Background(), f.inbounds[0])
	check(t, e)
	var preceding int
	check(t, api.db.QueryRow(t.Context(), "SELECT max(version) FROM config_versions WHERE user_id=$1", user).Scan(&preceding))
	f.setupRequest(t, fmt.Sprintf("inbounds/update/%d", current.ID), payload{"remark": current.Remark, "protocol": "vless", "port": 21005, "settings": current.Settings, "streamSettings": current.StreamSettings, "sniffing": current.Sniffing})
	for step, enabled := range []bool{true, false} {
		if !enabled {
			f.setupRequest(t, fmt.Sprintf("inbounds/setEnable/%d", current.ID), payload{"enable": false})
		}
		status, list := f.request(t, token, "GET", "inbounds/list", nil)
		if status != http.StatusOK || list.Success == nil || !*list.Success {
			t.Fatalf("inbounds/list failed: step=%d enabled=%t HTTP %d", step, enabled, status)
		}
		var rows []struct {
			ID     int
			Enable *bool
		}
		check(t, json.Unmarshal(list.Obj, &rows))
		var panelEnabled *bool
		for _, row := range rows {
			if row.ID == current.ID {
				panelEnabled = row.Enable
				break
			}
		}
		if panelEnabled == nil {
			t.Fatalf("inbounds/list missing enable for inbound %d: step=%d enabled=%t", current.ID, step, enabled)
		}
		if *panelEnabled != enabled {
			t.Fatalf("inbounds/list state mismatch: step=%d enabled=%t observed=%t", step, enabled, *panelEnabled)
		}
		if syncNow()["ok"] != true {
			t.Fatal("node sync failed")
		}
		observed := api.call("GET", np, nil, 200, "")
		state := "ok"
		if !enabled {
			state = "disabled"
		}
		if observed["server_port"] != 21005.0 || observed["upstream_state"] != state {
			t.Fatalf("updated node not observed: step=%d enabled=%t observed=%v", step, enabled, observed)
		}
		api.version(user, preceding+step+1)
		api.version(other, 1)
	}
	f.setupRequest(t, fmt.Sprintf("inbounds/setEnable/%d", current.ID), payload{"enable": true})
	f.setupRequest(t, fmt.Sprintf("inbounds/update/%d", current.ID), payload{"remark": current.Remark, "protocol": "vless", "port": current.Port, "settings": current.Settings, "streamSettings": payload{"network": "xhttp", "security": "none"}, "sniffing": current.Sniffing})
	out := syncNow()
	if out["inbounds_skipped"] != 2.0 || api.call("GET", np, nil, 200, "")["upstream_state"] != "missing" {
		t.Fatal("unsupported transport was not skipped")
	}
	wantState("missing")
	api.exec("UPDATE admin_sessions SET reauthenticated_at=NULL")
	api.call("PATCH", path, payload{"version": p["version"], "base_url": recorder.URL}, 403, "REAUTH_REQUIRED")
	api.call("PATCH", path, payload{"version": p["version"], "enabled": false}, 200, "")
	api.call("POST", path+"/sync", nil, 409, "INVALID_STATE_TRANSITION")
	p = api.call("GET", path, nil, 200, "")
	api.call("PATCH", path, payload{"version": p["version"], "enabled": true}, 200, "")
	// Move the previous attempt back by 31 seconds. With a 30s interval the
	// worker must pick this up promptly, without a manual sync.
	api.call("PATCH", "/settings", payload{"sync_interval_seconds": 30}, 200, "")
	before := lists.Load()
	api.exec("UPDATE panels SET last_attempt_at=now()-interval '31 seconds' WHERE id=$1", id)
	for deadline := time.Now().Add(8 * time.Second); lists.Load() == before; {
		if time.Now().After(deadline) {
			t.Fatal("scheduled sync did not run")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Wait for the worker transaction to finish before comparing inventory.
	api.exec("SELECT id FROM panels WHERE id=$1 FOR UPDATE", id)
	c = credential()
	node = api.call("GET", np, nil, 200, "")
	docker(t, "stop", f.id)
	out = syncNow()
	if out["ok"] != false || out["error"] != "PANEL_UNREACHABLE" || !reflect.DeepEqual(c, credential()) || !reflect.DeepEqual(node, api.call("GET", np, nil, 200, "")) {
		t.Fatal("unreachable panel changed inventory or reported success")
	}
	api.exec("UPDATE admin_sessions SET reauthenticated_at=now()")
	api.call("POST", "/panels", create, 502, "PANEL_UNREACHABLE")
	api.assertDB("SELECT count(*)=1 FROM panels")
	var audit []byte
	check(t, api.db.QueryRow(t.Context(), "SELECT json_agg(row_to_json(a)) FROM audit_logs a").Scan(&audit))
	api.scan(audit)
	summary := api.call("GET", "/dashboard/summary", nil, 200, "")
	if !reflect.DeepEqual(summary["panels"], payload{"total": 1.0, "failing": 1.0}) {
		t.Fatal("enabled failing panel missing from summary")
	}
	allocationPath := "/allocations/" + allocationID
	api.call("POST", allocationPath+"/revoke", payload{"reason": "panel offline"}, 200, "")
	api.call("POST", allocationPath+"/confirm-upstream-disabled", nil, 409, "SYNCED_READ_ONLY")
	p = api.call("GET", path, nil, 200, "")
	api.call("PATCH", path, payload{"version": p["version"], "enabled": false}, 200, "")
	if api.call("GET", "/dashboard/summary", nil, 200, "")["panels"].(payload)["failing"] != 0.0 {
		t.Fatal("disabled panel counted as failing")
	}
	confirmed := api.call("POST", allocationPath+"/confirm-upstream-disabled", nil, 200, "")
	if confirmed["upstream_disabled_confirmed_by"] != "admin" || confirmed["status"] != "revoked" {
		t.Fatal("disabled panel attestation failed")
	}
	api.assertDB("SELECT status='available' FROM ip_resources WHERE id=$1", ip)
	api.call("DELETE", path, nil, 409, "RESOURCE_IN_USE")
	api.exec("UPDATE ip_resources SET node_id=NULL WHERE id=$1", ip)
	api.call("DELETE", path, nil, 204, "")
	api.call("GET", np, nil, 404, "NOT_FOUND")
	api.assertDB("SELECT NOT EXISTS(SELECT FROM panels) AND EXISTS(SELECT FROM proxy_credentials WHERE id=$1 AND deleted_at IS NOT NULL AND octet_length(secret_enc)=0)", cid)
}

func TestUnsupportedPanelVersion(t *testing.T) {
	// Upstream v3.11.0 multi-architecture release manifest.
	const previous = "ghcr.io/mhsanaei/3x-ui@sha256:1628adbd9bed680d25d6f714bef4a20f132105f4612ea294952f6665dad32e5b"
	api := inventoryFixture(t)
	f := startPanelImage(t, panelDefault, buildEchoOrigin(t), previous)
	raw, e := f.p.Status(t.Context())
	check(t, e)
	var status struct{ PanelVersion string }
	check(t, json.Unmarshal(raw, &status))
	if !strings.HasPrefix(strings.TrimPrefix(status.PanelVersion, "v"), "3.11.") {
		t.Fatal("older panel version not confirmed")
	}
	api.sentinels = []string{nonce(12), f.admin}
	api.exec("UPDATE admin_sessions SET reauthenticated_at=now()")
	api.call("POST", "/panels", payload{"name": "unsupported", "base_url": f.base, "token": f.admin, "server_address": "edge.test"}, 409, "PANEL_UNSUPPORTED")
	api.assertDB("SELECT count(*)=0 FROM panels")
}

func TestPanelTraffic(t *testing.T) {
	f := start(t, restartDisabled)
	a := allocation("meter")
	f.setupRequest(t, "clients/add", payload{"inboundIds": []int{f.inbounds[0]}, "client": payload{"email": a.Email, "id": a.UUID, "subId": a.SubID, "enable": true, "totalGB": 32768}})
	before, e := f.p.Traffic(t.Context(), a.Email)
	check(t, e)
	conn := live(t, f.ports[0], a)
	data := bytes.Repeat([]byte("0123456789abcdef"), 4096)
	for range 16 {
		check(t, exchange(conn, data))
	}
	check(t, conn.Close())
	const sent = 16*65536 + 16 // Include the echo challenge in live().
	const tolerance = 1024

	deadline := time.Now().Add(30 * time.Second)
	for {
		snap, e := f.p.Snapshot(t.Context())
		check(t, e)
		for _, n := range snap.Nodes {
			for _, c := range n.Clients {
				if c.Email == a.Email && c.State == "depleted" {
					meter, e := f.p.Traffic(t.Context(), a.Email)
					check(t, e)
					up, down := meter.Up-before.Up, meter.Down-before.Down
					if up >= sent-tolerance && up <= sent+tolerance && down >= sent-tolerance && down <= sent+tolerance {
						return
					}
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("quota was not observed as depleted")
		}
		time.Sleep(time.Second)
	}
}
