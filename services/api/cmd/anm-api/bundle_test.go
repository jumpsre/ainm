package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSignedClientConfiguration(t *testing.T) {
	f := newClientFixture(t)
	f.sql("UPDATE users SET must_change_password=false WHERE id=$1", f.user)
	pair := f.login("alice", f.password, 200, "")
	token := pair["access_token"].(string)
	probe, err := probeHandler(nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(probe)
	defer srv.Close()
	f.cfg.ProbeURL = srv.URL
	f.cfg.ProbeHost = "127.0.0.1"
	f.start()
	where := f.call("GET", client+"/probe/config", token, nil, 200, "")
	if where["probe_host"] != "127.0.0.1" {
		t.Fatal("probe host")
	}
	resp, err := http.Get(where["egress_url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var ip doc
	if json.NewDecoder(resp.Body).Decode(&ip) != nil || ip["ip"] != "127.0.0.1" {
		t.Fatal("probe result")
	}
	public := f.call("GET", client+"/signing-keys", "", nil, 200, "")["keys"].([]any)[0].(doc)
	pub, err := base64.RawURLEncoding.DecodeString(public["public_key"].(string))
	if err != nil {
		t.Fatal(err)
	}
	get := func(tags ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", client+"/config", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		for _, v := range tags {
			req.Header.Add("If-None-Match", v)
		}
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, req)
		return w
	}
	bundle := func(version int) doc {
		t.Helper()
		w := get()
		var envelope map[string]string
		if w.Code != 200 || w.Header().Get("ETag") != fmt.Sprintf(`W/"%d"`, version) || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &envelope) != nil || envelope["kid"] != public["kid"] {
			t.Fatalf("bundle status %d etag %q", w.Code, w.Header().Get("ETag"))
		}
		raw, e := base64.RawURLEncoding.DecodeString(envelope["payload"])
		sig, e2 := base64.RawURLEncoding.DecodeString(envelope["signature"])
		if e != nil || e2 != nil || !ed25519.Verify(pub, raw, sig) {
			t.Fatal("signature")
		}
		var b doc
		if json.Unmarshal(raw, &b) != nil {
			t.Fatal("invalid payload")
		}
		raw[0] ^= 1
		if ed25519.Verify(pub, raw, sig) {
			t.Fatal("altered bundle verified")
		}
		if len(b) != 11 || b["schema"] != 1.0 || b["user_id"] != f.user.String() || b["device_id"] != pair["device_id"] || b["version"] != float64(version) || b["issued_at"] != f.clock.Format(time.RFC3339Nano) {
			t.Fatal("payload identity/version/time")
		}
		if !reflect.DeepEqual(b["control_plane"], doc{"api_hosts": []any{"api.test"}, "probe_host": where["probe_host"]}) || !reflect.DeepEqual(b["sync"], doc{"poll_seconds": 300.0}) {
			t.Fatal("control plane or poll interval")
		}
		var policy doc
		if err := f.pool.QueryRow(t.Context(), "SELECT config-'sync'||jsonb_build_object('version',version) FROM policies WHERE is_default").Scan(&policy); err != nil || !reflect.DeepEqual(b["policy"], policy) {
			t.Fatal("policy fields", err)
		}
		return b
	}
	b := bundle(1)
	if b["lease_expires_at"] != f.clock.Add(24*time.Hour).Format(time.RFC3339Nano) || !reflect.DeepEqual(b["account"], doc{"device_limit": 1.0, "expires_at": nil, "status": "active"}) {
		t.Fatal("initial lease/account")
	}
	f.clock = f.clock.Add(time.Minute)
	if w := get(`"old"`, `"1"`); w.Code != 304 || w.Body.Len() != 0 || w.Header().Get("ETag") != `W/"1"` || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("304 metadata")
	}
	if bundle(1)["lease_expires_at"] == b["lease_expires_at"] {
		t.Fatal("new 200 did not renew lease")
	}
	path := "/admin/v1/users/" + f.user.String()
	edit := func(change doc) {
		u := f.call("GET", path, "cookie", nil, 200, "")
		change["version"] = u["version"]
		f.call("PATCH", path, "cookie", change, 200, "")
	}
	expiry := f.clock.Add(time.Hour).Format(time.RFC3339Nano)
	edit(doc{"expires_at": expiry})
	edit(doc{"device_limit": 2})
	edit(doc{"expires_at": expiry, "device_limit": 2})
	b = bundle(3)
	if got := b["lease_expires_at"]; got != expiry {
		t.Fatalf("capped lease expiry = %v, want %s", got, expiry)
	}
	if account := b["account"].(doc); account["expires_at"] != expiry || account["device_limit"] != 2.0 {
		t.Fatalf("updated account expiry = %v, device limit = %v", account["expires_at"], account["device_limit"])
	}
	ack := doc{"version": 3, "status": "applied", "error_code": nil, "measured_egress_ip": "::ffff:192.0.2.1"}
	f.call("POST", client+"/config/ack", token, ack, 204, "")
	ack["version"] = 4
	f.call("POST", client+"/config/ack", token, ack, 400, "VALIDATION_FAILED")
	f.check("SELECT config_ack_at=$1 AND config_ack->>'version'='3' AND config_ack->>'measured_egress_ip'='192.0.2.1' FROM devices WHERE id=$2", f.clock, pair["device_id"])
	other := uuid.New()
	f.sql("INSERT INTO users(id,username,password_hash) VALUES($1,'other','fixture')", other)
	var firstNode, firstCred, firstIP, firstAlloc uuid.UUID
	expected := map[string]doc{}
	for i, protocol := range strings.Fields("vless vmess trojan shadowsocks socks5 http http") {
		node, cred, ip, alloc := uuid.New(), uuid.New(), uuid.New(), uuid.New()
		owner := f.user
		if i == 6 {
			owner = other
		}
		if i == 0 {
			firstNode, firstCred, firstIP, firstAlloc = node, cred, ip, alloc
		}
		username := "stored"
		if protocol == "http" {
			username = ""
		}
		secret := "test-" + protocol
		fields := doc{"password": secret}
		if protocol == "vless" || protocol == "vmess" {
			fields = doc{"uuid": secret}
		}
		if protocol == "socks5" {
			fields["username"] = username
		}
		address := fmt.Sprintf("192.0.2.%d", i+1)
		if owner == f.user {
			expected[alloc.String()] = doc{
				"allocation_id": alloc.String(), "is_default": false, "expires_at": nil, "label": address,
				"ip":   doc{"address": address, "version": 4.0, "country": nil, "region": nil, "city": nil, "asn": nil, "isp": nil, "type": "other"},
				"node": doc{"id": node.String(), "name": "edge", "protocol": protocol, "server": "edge.test", "port": 443.0, "transport": doc{}, "credential": fields},
			}
		}
		f.sql("INSERT INTO nodes(id,name,protocol,server_address,server_port) VALUES($1,'edge',$2,'edge.test',443)", node, protocol)
		f.sql("INSERT INTO proxy_credentials(id,node_id,label,username,secret_enc) VALUES($1,$2,'sample',$3,$4)", cred, node, username, f.cfg.Secrets.Encrypt(cred, []byte(secret)))
		f.sql("INSERT INTO ip_resources(id,address,node_id,status) VALUES($1,$2,$3,'allocated')", ip, address, node)
		f.sql("INSERT INTO ip_allocations(id,user_id,ip_id,node_id,credential_id,status,allocated_by) SELECT $1,$2,$3,$4,$5,'active',id FROM admins WHERE username='operator'", alloc, owner, ip, node, cred)
	}
	items := bundle(3)["allocations"].([]any)
	if len(items) != len(expected) {
		t.Fatal("allocation scope")
	}
	prev := ""
	for _, item := range items {
		a := item.(doc)
		id := a["allocation_id"].(string)
		if id <= prev || !reflect.DeepEqual(a, expected[id]) {
			t.Fatal("allocation projection")
		}
		prev = id
	}
	for _, tc := range []struct {
		table, col         string
		excluded, included any
		id                 uuid.UUID
	}{
		{"nodes", "status", "disabled", "enabled", firstNode}, {"nodes", "upstream_state", "missing", "ok", firstNode}, {"proxy_credentials", "upstream_state", "disabled", "unknown", firstCred}, {"proxy_credentials", "deleted_at", f.clock, nil, firstCred}, {"ip_allocations", "status", "revoking", "active", firstAlloc},
	} {
		q := "UPDATE " + tc.table + " SET " + tc.col + "=$2 WHERE id=$1"
		f.sql(q, tc.id, tc.excluded)
		if len(bundle(3)["allocations"].([]any)) != 5 {
			t.Fatal("predicate", tc.table, tc.col)
		}
		f.sql(q, tc.id, tc.included)
		if len(bundle(3)["allocations"].([]any)) != 6 {
			t.Fatal("restore", tc.table)
		}
	}
	f.adminAction("/ips/"+firstIP.String()+"/status", doc{"status": "abnormal"}, 200)
	if len(bundle(4)["allocations"].([]any)) != 5 {
		t.Fatal("overridden IP remained visible")
	}
	f.sql("UPDATE ip_resources SET status='allocated' WHERE id=$1", firstIP)
	if len(bundle(5)["allocations"].([]any)) != 6 {
		t.Fatal("restored IP missing")
	}
	f.check("SELECT count(*)=5 AND bool_and(event='config.changed') FROM client_events WHERE user_id=$1", f.user)
	for _, tc := range []struct{ sql, code string }{{"UPDATE users SET status='disabled' WHERE id=$1", "ACCOUNT_DISABLED"}, {"UPDATE users SET status='active',expires_at=$2 WHERE id=$1", "SERVICE_EXPIRED"}} {
		if strings.Contains(tc.sql, "$2") {
			f.sql(tc.sql, f.user, f.clock)
		} else {
			f.sql(tc.sql, f.user)
		}
		w := get("*")
		if w.Code != 403 || !bytes.Contains(w.Body.Bytes(), []byte(tc.code)) {
			t.Fatal("conditional request bypassed account check")
		}
	}
}
