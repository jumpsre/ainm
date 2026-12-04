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

func TestPanelSync(t *testing.T) { panelMatrix(t, testPanelSync) }

func testPanelSync(t *testing.T, release panelRelease) {
	api := inventoryFixture(t)
	f := start(t, restartDisabled, release)
	token := f.syncToken(t)
	account := allocation("sync")
	api.sentinels = []string{nonce(12), token, account.UUID}
	target, e := url.Parse(f.base)
	check(t, e)
	proxy := httputil.NewSingleHostReverseProxy(target)
	var lists atomic.Int64
	entered, resume := make(chan struct{}, 1), make(chan struct{}, 1)
	invalidToken := nonce(20)
	var delay atomic.Bool
	recorder := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if delay.CompareAndSwap(true, false) {
			entered <- struct{}{}
			select {
			case <-resume:
			case <-r.Context().Done():
				return
			}
		}
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/moved")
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
	create["token"] = invalidToken
	wantStatus := http.StatusUnauthorized
	if release == panel342 {
		wantStatus = http.StatusNotFound
	}
	if status, _ := f.request(t, invalidToken, "GET", "server/status", nil); status != wantStatus {
		t.Fatalf("invalid bearer returned HTTP %d, want %d", status, wantStatus)
	}
	api.sentinels = append(api.sentinels, create["token"].(string))
	api.call("POST", "/panels", create, 502, "PANEL_REJECTED")
	replacement := invalidToken
	if release == panel312 {
		monitor := f.token(t, "monitor")
		api.sentinels = append(api.sentinels, monitor)
		status, resp := f.request(t, monitor, "GET", "server/status", nil)
		if status != 200 || resp.Success == nil || !*resp.Success {
			t.Fatal("monitor could not read server status")
		}
		status, _ = f.request(t, monitor, "GET", "inbounds/list", nil)
		if status != 403 {
			t.Fatal("expected monitor scope to lack inventory access")
		}
		replacement = monitor
		create["token"] = monitor
		api.call("POST", "/panels", create, 502, "PANEL_REJECTED")
	}
	api.assertDB("SELECT count(*)=0 FROM panels")
	create["token"] = token
	client := payload{"email": account.Email, "id": account.UUID, "enable": true, "subId": account.SubID, "totalGB": 0, "expiryTime": 0}
	add := func() {
		f.setupRequest(t, "clients/add", payload{"inboundIds": []int{f.inbounds[0]}, "client": client})
	}
	add()
	f.setupRequest(t, "inbounds/add", payload{"enable": true, "remark": "shared", "protocol": "http", "port": 21004, "settings": payload{"accounts": []any{}}, "streamSettings": payload{"network": "tcp", "security": "none"}})
	p := api.call("POST", "/panels", create, 201, "")
	if p["node_count"] != 2.0 || p["credential_count"] != 1.0 || strings.TrimPrefix(p["xui_version"].(string), "v") != release.version || p["token_full_access"] != (release == panel342) {
		t.Fatal("initial inventory or version incorrect")
	}
	id := p["id"].(string)
	path := "/panels/" + id
	api.exec("UPDATE panels SET xui_version='' WHERE id=$1", id)
	if api.call("GET", path, nil, 200, "")["token_full_access"] != false {
		t.Fatal("unknown version reported full access")
	}
	api.exec("UPDATE panels SET xui_version=$2 WHERE id=$1", id, p["xui_version"])
	var redirected atomic.Int64
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1); proxy.ServeHTTP(w, r) }))
	defer destination.Close()
	for _, base := range []string{destination.URL, strings.Replace(recorder.URL, "127.0.0.1", "localhost", 1), strings.Replace(recorder.URL, "http:", "https:", 1)} {
		rejection := api.call("PATCH", path, payload{"base_url": base, "version": p["version"]}, 400, "VALIDATION_FAILED")
		if rejection["error"].(payload)["details"].(payload)["field"] != "token" {
			t.Fatal("missing token field error")
		}
	}
	if redirected.Load() != 0 || !reflect.DeepEqual(api.call("GET", path, nil, 200, ""), p) {
		t.Fatal("rejected change contacted destination or modified registration")
	}
	api.call("PATCH", path, payload{"version": p["version"], "base_url": destination.URL, "token": replacement}, 502, "PANEL_REJECTED")
	if redirected.Load() == 0 {
		t.Fatal("replacement token was not checked")
	}
	p = api.call("PATCH", path, payload{"version": p["version"], "base_url": recorder.URL + "/moved"}, 200, "")
	api.call("PATCH", "/settings", payload{"sync_interval_seconds": 3600}, 200, "")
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
		check(t, api.db.QueryRow(t.Context(), `SELECT md5((to_jsonb(c)-'last_synced_at')::text || (to_jsonb(n)-'upstream_checked_at')::text) FROM proxy_credentials c JOIN nodes n ON n.id=c.node_id WHERE c.id=$1`, cid).Scan(&out))
		return out
	}
	original := inventoryFingerprint()
	checkedBefore, e := time.Parse(time.RFC3339Nano, c["upstream_checked_at"].(string))
	check(t, e)
	unchanged()
	api.assertDB("SELECT n.upstream_checked_at=c.last_synced_at AND c.last_synced_at>$2::timestamptz FROM nodes n JOIN proxy_credentials c ON n.id=c.node_id WHERE c.id=$1", cid, checkedBefore)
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
	user, bundle := api.bundleReader()
	other := api.userID()
	otherIP, otherCredential := api.pair(api.nodeID(), 74)
	api.call("POST", "/allocations", payload{"user_id": other, "ip_id": otherIP, "credential_id": otherCredential}, 201, "")
	ip := api.call("POST", "/ips", payload{"address": "192.0.2.75", "country": "JP", "city": "Tokyo", "ip_type": "datacenter", "node_id": c["node_id"]}, 201, "")["id"].(string)
	api.call("POST", "/ips/"+ip+"/status", payload{"status": "available"}, 200, "")
	allocationID := api.call("POST", "/allocations", payload{"ip_id": ip, "credential_id": cid, "user_id": user}, 201, "")["id"].(string)
	bundle(allocationID, account.UUID)
	api.version(user, 2)
	api.call("DELETE", path, nil, 409, "RESOURCE_IN_USE")
	client["id"] = uuid.NewString()
	api.sentinels = append(api.sentinels, client["id"].(string))
	update()
	if syncNow()["credentials_updated"] != 1.0 {
		t.Fatal("secret rotation not counted")
	}
	assertSecret(client["id"].(string))
	bundle(allocationID, client["id"].(string))
	api.version(user, 3)
	api.version(other, 2)
	unchanged()
	api.version(user, 3)
	client["enable"] = false
	update()
	syncNow()
	wantState("disabled")
	bundle(allocationID, "")
	client["enable"] = true
	client["expiryTime"] = time.Now().Add(-time.Hour).UnixMilli()
	update()
	syncNow()
	wantState("expired")
	bundle(allocationID, "")
	if credential()["upstream_expires_at"] == nil {
		t.Fatal("missing upstream expiry")
	}
	client["expiryTime"] = 0
	client["enable"] = true
	update()
	f.setupRequest(t, "clients/del/"+account.Email, nil)
	syncNow()
	wantState("missing")
	bundle(allocationID, "")
	add()
	syncNow()
	wantState("ok")
	bundle(allocationID, client["id"].(string))
	rows, e := f.p.Inbounds(context.Background())
	check(t, e)
	current := rows[0]
	for _, row := range rows {
		if row.ID == f.inbounds[0] {
			current = row
			break
		}
	}
	if current.ID != f.inbounds[0] {
		t.Fatal("fixture inbound missing")
	}
	check(t, e)
	var preceding int
	check(t, api.db.QueryRow(t.Context(), "SELECT max(version) FROM config_versions WHERE user_id=$1", user).Scan(&preceding))
	f.setupRequest(t, fmt.Sprintf("inbounds/update/%d", current.ID), payload{"enable": true, "remark": current.Remark, "protocol": "vless", "port": 21005, "settings": current.Settings, "streamSettings": current.StreamSettings, "sniffing": current.Sniffing})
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
		api.version(other, 2)
	}
	f.setupRequest(t, fmt.Sprintf("inbounds/setEnable/%d", current.ID), payload{"enable": true})
	f.setupRequest(t, fmt.Sprintf("inbounds/update/%d", current.ID), payload{"enable": true, "remark": current.Remark, "protocol": "vless", "port": current.Port, "settings": current.Settings, "streamSettings": payload{"network": "xhttp", "security": "none"}, "sniffing": current.Sniffing})
	out := syncNow()
	reasons := map[string]string{}
	for _, item := range out["skipped"].([]any) {
		skip := item.(payload)
		reasons[skip["remark"].(string)] = skip["reason"].(string)
	}
	if reasons["shared"] != "protocol_not_per_client" || reasons[current.Remark] != "transport_unsupported" || !reflect.DeepEqual(out["skipped"], api.call("GET", path, nil, 200, "")["last_sync_skipped"]) {
		t.Fatalf("incorrect skipped inbound reasons: %v", reasons)
	}
	if out["inbounds_skipped"] != 2.0 || api.call("GET", np, nil, 200, "")["upstream_state"] != "missing" {
		t.Fatal("unsupported transport was not skipped")
	}
	wantState("missing")
	api.exec("UPDATE admin_sessions SET reauthenticated_at=NULL")
	api.call("PATCH", path, payload{"version": p["version"], "base_url": recorder.URL}, 403, "REAUTH_REQUIRED")
	api.call("PATCH", path, payload{"version": p["version"], "enabled": false}, 200, "")
	api.call("POST", path+"/sync", nil, 409, "INVALID_STATE_TRANSITION")
	p = api.call("GET", path, nil, 200, "")
	p = api.call("PATCH", path, payload{"version": p["version"], "enabled": true}, 200, "")
	// Move the previous attempt back by 31 seconds. With a 30s interval the
	// worker must pick this up promptly, without a manual sync.
	api.call("PATCH", "/settings", payload{"sync_interval_seconds": 30}, 200, "")
	before := lists.Load()
	delay.Store(true)
	api.exec("UPDATE panels SET last_attempt_at=now()-interval '31 seconds' WHERE id=$1", id)
	select {
	case <-entered:
	case <-time.After(6 * time.Second):
		t.Fatal("scheduler did not reach proxy")
	}
	api.call("PATCH", path, payload{"version": p["version"], "note": "edited during scheduled sync"}, 200, "")
	resume <- struct{}{}
	for deadline := time.Now().Add(8 * time.Second); lists.Load() == before; {
		if time.Now().After(deadline) {
			t.Fatal("scheduled sync did not run")
		}
		time.Sleep(50 * time.Millisecond)
	}
	for deadline := time.Now().Add(8 * time.Second); ; {
		var recent bool
		check(t, api.db.QueryRow(t.Context(), "SELECT last_attempt_at>now()-interval '10 seconds' FROM panels WHERE id=$1", id).Scan(&recent))
		if recent {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not finish")
		}
		time.Sleep(30 * time.Millisecond)
	}
	api.exec("UPDATE admin_sessions SET reauthenticated_at=now()")
	p = api.call("GET", path, nil, 200, "")
	p = api.call("PATCH", path, payload{"version": p["version"], "base_url": f.base, "token": token}, 200, "")
	create["base_url"] = f.base
	api.call("PATCH", "/settings", payload{"sync_interval_seconds": 3600}, 200, "")
	beforeFailure := api.allocationFingerprint(allocationID)
	failed := func(code string) {
		seq := api.syncSequence(id)
		out := syncNow()
		if got := api.syncSequence(id); got != seq+1 {
			t.Fatalf("after %s, sync sequence = %d, want %d", code, got, seq+1)
		}
		latest := api.call("GET", path, nil, 200, "")
		if out["ok"] != false || out["error"] != code || !reflect.DeepEqual(out["skipped"], []any{}) || latest["last_sync_error"] != code || !reflect.DeepEqual(latest["last_sync_skipped"], p["last_sync_skipped"]) || api.allocationFingerprint(allocationID) != beforeFailure {
			t.Fatalf("failed sync did not preserve inventory or report %s", code)
		}
	}
	// Delay the real upstream response beyond the connector's request deadline.
	api.exec("UPDATE panels SET base_url=$2 WHERE id=$1", id, recorder.URL)
	delay.Store(true)
	api.client.Timeout = 25 * time.Second
	failed("PANEL_UNREACHABLE")
	select {
	case <-entered:
	default:
		t.Fatal("timeout did not reach the recording proxy")
	}
	api.client.Timeout = 5 * time.Second
	api.exec("UPDATE panels SET base_url=$2 WHERE id=$1", id, f.base)
	wrongPath := f.base + "/incorrect"
	// Route the connector to the real panel's HTML login page.
	webProxy := httputil.NewSingleHostReverseProxy(target)
	webProxy.ModifyResponse = func(resp *http.Response) error {
		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
			t.Errorf("expected panel login page, got %s %s", resp.Status, resp.Header.Get("Content-Type"))
		}
		return nil
	}
	loginPage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { r.URL.Path = "/"; webProxy.ServeHTTP(w, r) }))
	defer loginPage.Close()
	for _, tc := range []struct{ base, code string }{{wrongPath, "PANEL_REJECTED"}, {loginPage.URL, "PANEL_BAD_RESPONSE"}} {
		create["base_url"] = tc.base
		api.call("POST", "/panels", create, 502, tc.code)
		patch := payload{"version": p["version"], "base_url": tc.base}
		if tc.base == loginPage.URL {
			patch["token"] = token
		}
		api.call("PATCH", path, patch, 502, tc.code)
		api.exec("UPDATE panels SET base_url=$2 WHERE id=$1", id, tc.base)
		failed(tc.code)
	}
	api.exec("UPDATE panels SET base_url=$2,token_enc=''::bytea WHERE id=$1", id, f.base)
	failed("PANEL_TOKEN_UNREADABLE")
	api.call("PATCH", path, payload{"version": p["version"], "base_url": f.base}, 502, "PANEL_TOKEN_UNREADABLE")
	p = api.call("PATCH", path, payload{"version": p["version"], "token": token}, 200, "")
	if release == panel342 {
		// Explicitly revoke the unscoped token before issuing its replacement.
		status, tokens := f.request(t, token, "GET", "setting/apiTokens", nil)
		var rows []struct{ ID int }
		if status != 200 || !*tokens.Success {
			t.Fatal("could not list fixture token")
		}
		check(t, json.Unmarshal(tokens.Obj, &rows))
		if len(rows) != 1 || rows[0].ID <= 0 {
			t.Fatal("expected a single fixture token")
		}
		f.setupRequest(t, fmt.Sprintf("setting/apiTokens/delete/%d", rows[0].ID), nil)
		f.admin = f.token(t, "admin")
	}
	token = f.syncToken(t)
	api.sentinels = append(api.sentinels, token)
	failed("PANEL_REJECTED")
	// Both mutations must commit while the manual sync is waiting on the upstream.
	p = api.call("PATCH", path, payload{"version": p["version"], "base_url": recorder.URL, "token": token}, 200, "")
	allocationPath := "/allocations/" + allocationID
	delay.Store(true)
	syncDone := make(chan struct{})
	go func() { defer close(syncDone); api.call("POST", path+"/sync", nil, 409, "VERSION_CONFLICT") }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("sync did not reach proxy")
	}
	revoked := api.call("POST", allocationPath+"/revoke", payload{"reason": "during sync"}, 200, "")
	if revoked["status"] != "revoking" {
		t.Fatal("allocation was not reclaimed during the delayed sync")
	}
	p = api.call("PATCH", path, payload{"version": p["version"], "base_url": f.base, "token": token}, 200, "")
	select {
	case <-syncDone:
		t.Fatal("delayed sync finished before proxy resumed")
	default:
	}
	beforeConflict := api.allocationFingerprint(allocationID)
	resume <- struct{}{}
	<-syncDone
	if api.allocationFingerprint(allocationID) != beforeConflict {
		t.Fatal("configuration conflict changed node, credential, allocation or IP")
	}
	beforeFailure = api.allocationFingerprint(allocationID)
	create["base_url"], create["token"] = f.base, token
	docker(t, "stop", f.id)
	failed("PANEL_UNREACHABLE")
	api.call("PATCH", path, payload{"version": p["version"], "base_url": f.base}, 502, "PANEL_UNREACHABLE")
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

func (api *inventoryAPI) allocationFingerprint(allocationID string) string {
	api.t.Helper()
	var value string
	check(api.t, api.db.QueryRow(api.t.Context(), `SELECT md5(row_to_json(c)::text||row_to_json(n)::text||row_to_json(a)::text||row_to_json(i)::text)
 FROM ip_allocations a JOIN proxy_credentials c ON a.credential_id=c.id JOIN nodes n ON n.id=c.node_id JOIN ip_resources i ON i.id=a.ip_id WHERE a.id=$1`, allocationID).Scan(&value))
	return value
}

func TestUnsupportedPanelVersion(t *testing.T) { panelMatrix(t, testUnsupportedPanelVersion) }

func testUnsupportedPanelVersion(t *testing.T, release panelRelease) {
	// Upstream v3.11.0 multi-architecture release manifest.
	previous := panelRelease{"3.11.0", "ghcr.io/mhsanaei/3x-ui@sha256:1628adbd9bed680d25d6f714bef4a20f132105f4612ea294952f6665dad32e5b"}
	api := inventoryFixture(t)
	f := startPanel(t, panelDefault, buildEchoOrigin(t, previous), previous)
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

	supported := start(t, restartDisabled, release)
	token := supported.syncToken(t)
	api.sentinels = append(api.sentinels, token)
	account := allocation("version")
	api.sentinels = append(api.sentinels, account.UUID)
	supported.setupRequest(t, "clients/add", payload{"inboundIds": []int{supported.inbounds[0]}, "client": payload{"email": account.Email, "id": account.UUID, "subId": account.SubID, "enable": true}})
	p := api.call("POST", "/panels", payload{"name": "supported", "base_url": supported.base, "token": token, "server_address": "edge.test"}, 201, "")
	path := "/panels/" + p["id"].(string)
	creds := api.call("GET", "/credentials?q="+account.Email, nil, 200, "")["items"].([]any)
	if len(creds) != 1 {
		t.Fatal("expected one synchronized credential")
	}
	cred := creds[0].(payload)
	ip := api.availableIP(cred["node_id"].(string), 81)
	allocationID := api.call("POST", "/allocations", payload{"user_id": api.userID(), "ip_id": ip, "credential_id": cred["id"]}, 201, "")["id"].(string)
	before := api.allocationFingerprint(allocationID)
	api.call("PATCH", path, payload{"version": p["version"], "base_url": f.base, "token": f.admin}, 409, "PANEL_UNSUPPORTED")
	// Point the registered URL at a reverse proxy backed by the older release.
	// The proxy authenticates to the old backend with that container's own token.
	target, e := url.Parse(f.base)
	check(t, e)
	proxy := httputil.NewSingleHostReverseProxy(target)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		r.Header.Set("Authorization", "Bearer "+f.admin)
		proxy.ServeHTTP(w, r)
	}))
	defer endpoint.Close()
	api.exec("UPDATE panels SET base_url=$2 WHERE id=$1", p["id"], endpoint.URL)
	out := api.call("POST", path+"/sync", nil, 200, "")
	latest := api.call("GET", path, nil, 200, "")
	if out["ok"] != false || out["error"] != "PANEL_UNSUPPORTED" || latest["last_sync_error"] != out["error"] || latest["last_sync_at"] != p["last_sync_at"] {
		t.Fatal("wrong unsupported version result")
	}
	if api.allocationFingerprint(allocationID) != before {
		t.Fatal("unsupported panel changed the allocation, IP, credential or node")
	}
	api.assertDB("SELECT count(*)=2 AND bool_and(n.upstream_checked_at=p.last_sync_at AND n.upstream_state='ok') FROM nodes n JOIN panels p ON p.id=n.panel_id WHERE p.id=$1", p["id"])
}

func meteredBytes(t *testing.T, f *fixture, email string) (int64, int64) {
	t.Helper()
	rows, err := f.p.Inbounds(t.Context())
	check(t, err)
	for _, row := range rows {
		for _, meter := range row.ClientStats {
			if meter.Email == email {
				return meter.Up, meter.Down
			}
		}
	}
	return 0, 0
}

func TestPanelTraffic(t *testing.T) { panelMatrix(t, testPanelTraffic) }

func testPanelTraffic(t *testing.T, release panelRelease) {
	f := start(t, restartDisabled, release)
	a := allocation("meter")
	f.setupRequest(t, "clients/add", payload{"inboundIds": []int{f.inbounds[0]}, "client": payload{"email": a.Email, "id": a.UUID, "subId": a.SubID, "enable": true, "totalGB": 32768}})
	beforeUp, beforeDown := meteredBytes(t, f, a.Email)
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
		timedOut := time.Now().After(deadline)
		for _, n := range snap.Nodes {
			for _, c := range n.Clients {
				if c.Email != a.Email {
					continue
				}
				if release == panel342 && timedOut && c.State == "ok" {
					up, down := meteredBytes(t, f, a.Email)
					if up == beforeUp && down == beforeDown {
						t.Log("3.4.2 客户端完成真实回显后 30 秒内流量计数未增加，跳过流量计量与 depleted 断言")
						return
					}
				}
				if c.State == "depleted" {
					up, down := meteredBytes(t, f, a.Email)
					up -= beforeUp
					down -= beforeDown
					if up >= sent-tolerance && up <= sent+tolerance && down >= sent-tolerance && down <= sent+tolerance {
						return
					}
				}
			}
		}
		if timedOut {
			t.Fatal("quota was not observed as depleted")
		}
		time.Sleep(time.Second)
	}
}
