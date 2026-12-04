package backend_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/testutil/testpg"
)

type payload = map[string]any
type inventoryAPI struct {
	instance                               testpg.Instance
	t                                      *testing.T
	db                                     *pgx.Conn
	endpoint, password, admin, token, csrf string
	sentinels                              []string
	client                                 *http.Client
}

func inventoryFixture(t *testing.T) *inventoryAPI {
	t.Helper()
	instance := testpg.Start(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "anm-api")
	build := exec.CommandContext(t.Context(), "go", "-C", "../../services/api", "build", "-o", bin, "./cmd/anm-api")
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatalf("building API: %v: %s", e, out)
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	check(t, e)
	addr := l.Addr().String()
	check(t, l.Close())
	key := make([]byte, 32)
	rand.Read(key)
	keyfile := filepath.Join(dir, "master-key")
	check(t, os.WriteFile(keyfile, []byte(base64.StdEncoding.EncodeToString(key)), 0600))
	env := append(os.Environ(), "ANM_CLIENT_API_HOSTS=api.test", "ANM_PROBE_URL=https://probe.test/", "ANM_DATABASE_URL="+instance.URL, "ANM_MASTER_KEY_FILE="+keyfile, "ANM_LISTEN="+addr, "GIN_MODE=debug")
	command := func(args ...string) *exec.Cmd { c := exec.Command(bin, args...); c.Env = env; return c }
	check(t, command("migrate", "up").Run())
	password, e := command("admin", "create-superadmin").Output()
	check(t, e)
	conn, e := pgx.Connect(t.Context(), instance.URL)
	check(t, e)
	t.Cleanup(func() { conn.Close(context.Background()) })
	f := &inventoryAPI{instance: instance, t: t, db: conn, client: &http.Client{Timeout: 5 * time.Second}, endpoint: "http://" + addr + "/admin/v1", password: strings.TrimSpace(string(password)), token: rand.Text()}
	check(t, conn.QueryRow(t.Context(), "SELECT id::text FROM admins WHERE username='admin'").Scan(&f.admin))
	hash := sha256.Sum256([]byte(f.token))
	csrf := sha256.Sum256([]byte("csrf/" + f.token))
	f.csrf = base64.RawURLEncoding.EncodeToString(csrf[:])
	csrfHash := sha256.Sum256([]byte(f.csrf))
	f.exec("INSERT INTO admin_sessions(id,admin_id,session_hash,csrf_hash,stage,expires_at) VALUES($1,$2,$3,$4,'authenticated',now()+interval '1 hour')", uuid.Must(uuid.NewV7()), f.admin, hash[:], csrfHash[:])
	logfile := filepath.Join(dir, "service.log")
	logs, e := os.Create(logfile)
	check(t, e)
	srv := command("serve")
	srv.Stdout = logs
	srv.Stderr = logs
	check(t, srv.Start())
	check(t, logs.Close())
	t.Cleanup(func() {
		if err := srv.Process.Signal(syscall.SIGTERM); err != nil {
			t.Error(err)
		}
		if err := srv.Wait(); err != nil {
			t.Error(err)
		}
		data, e := os.ReadFile(logfile)
		check(t, e)
		if !bytes.Contains(data, []byte("/admin/v1/credentials")) {
			t.Error("service startup log missing")
		}
		f.scan(data)
	})
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		res, e := f.client.Get(f.endpoint + "/healthz")
		if e == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				return f
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatal("API did not become ready")
	return nil
}
func (f *inventoryAPI) exec(query string, args ...any) {
	f.t.Helper()
	_, e := f.db.Exec(f.t.Context(), query, args...)
	check(f.t, e)
}
func (f *inventoryAPI) assertDB(query string, args ...any) {
	f.t.Helper()
	var ok bool
	check(f.t, f.db.QueryRow(f.t.Context(), query, args...).Scan(&ok))
	if !ok {
		f.t.Fatalf("database assertion: %s", query)
	}
}
func (f *inventoryAPI) scan(data []byte) {
	f.t.Helper()
	for _, s := range f.sentinels {
		if bytes.Contains(data, []byte(s)) {
			f.t.Fatal("sentinel exposed")
		}
	}
}
func (f *inventoryAPI) call(method, path string, body payload, status int, code string) payload {
	f.t.Helper()
	return f.callWithKey(method, path, body, status, code, "")
}
func (f *inventoryAPI) callWithKey(method, path string, body payload, status int, code, key string) payload {
	f.t.Helper()
	return f.callResponse(method, path, body, status, code, key, nil)
}

func (f *inventoryAPI) callResponse(method, path string, body payload, status int, code, key string, requestID *string) payload {
	f.t.Helper()
	var input []byte
	var e error
	if body != nil {
		input, e = json.Marshal(body)
		check(f.t, e)
	}
	req, e := http.NewRequest(method, f.endpoint+path, bytes.NewReader(input))
	check(f.t, e)
	req.Header.Set("Content-Type", "application/json")
	// Carry a sentinel on every route, including GET and bodyless deletes.
	req.Header.Set("X-Request-ID", f.sentinels[0])
	req.Header.Set("X-CSRF-Token", f.csrf)
	req.AddCookie(&http.Cookie{Name: "anm_admin_session", Value: f.token})
	if method == "POST" && path == "/ips" && body["label"] == "replay" {
		req.Header.Set("Idempotency-Key", "inventory-replay")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	res, e := f.client.Do(req)
	check(f.t, e)
	defer res.Body.Close()
	if requestID != nil {
		*requestID = res.Header.Get("X-Request-ID")
	}
	headers, e := json.Marshal(res.Header)
	check(f.t, e)
	f.scan(headers)
	data, e := io.ReadAll(res.Body)
	check(f.t, e)
	if res.StatusCode != 200 || !strings.HasSuffix(path, "/reveal-secret") {
		f.scan(data)
	}
	if res.StatusCode != status {
		f.t.Fatalf("%s %s: expected %d, got %d", method, strings.Split(path, "?")[0], status, res.StatusCode)
	}
	var out payload
	if status == 204 {
		if len(data) > 0 {
			f.t.Fatal("unexpected response body")
		}
		return nil
	}
	check(f.t, json.Unmarshal(data, &out))
	if code != "" && out["error"].(payload)["code"] != code {
		f.t.Fatalf("unexpected error, wanted %s", code)
	}
	return out
}
func expectReport(t *testing.T, p payload, dry bool, ok ...bool) {
	t.Helper()
	rows := p["rows"].([]any)
	if len(rows) != len(ok) || p["dry_run"] != dry || p["total"] != float64(len(ok)) {
		t.Fatal("invalid report totals")
	}
	accepted := 0
	for i, want := range ok {
		r := rows[i].(payload)
		if r["index"] != float64(i) || r["ok"] != want {
			t.Fatalf("unexpected import result for row %d", i)
		}
		if want {
			accepted++
			if !dry {
				if _, e := uuid.Parse(r["id"].(string)); e != nil {
					t.Fatal("missing created id")
				}
			}
		} else if msg, _ := r["error"].(string); msg == "" {
			t.Fatal("missing rejection reason")
		}
		if (dry || !want) && r["id"] != nil {
			t.Fatal("id returned for unwritten row")
		}
	}
	if p["accepted"] != float64(accepted) || p["rejected"] != float64(len(ok)-accepted) {
		t.Fatal("incorrect accepted/rejected count")
	}
}
func TestInventoryAPI(t *testing.T) {
	f := inventoryFixture(t)
	secretA, secretB := rand.Text(), rand.Text()+rand.Text()
	f.sentinels = []string{secretA, secretB}
	f.imports()
	node := f.call("POST", "/nodes", payload{"name": "edge", "protocol": "trojan", "server_address": "edge.test", "server_port": 443}, 201, "")
	np := "/nodes/" + node["id"].(string)
	f.call("PATCH", np, payload{"version": 1, "transport": payload{"network": "invalid", "secret": secretA}}, 400, "VALIDATION_FAILED")
	f.call("PATCH", np, payload{"version": 1, "group_name": "test"}, 200, "")
	f.assertDB("SELECT count(*)=1 FROM audit_logs WHERE action='node.update' AND resource_id=$1 AND result='success'", node["id"])
	f.call("PATCH", np, payload{"version": 1}, 409, "VERSION_CONFLICT")
	f.call("GET", np, nil, 200, "")
	f.call("GET", "/nodes?q="+secretA, nil, 200, "")
	ipInput := payload{"address": "2001:0db8:0000:0:0:0:0:0010", "label": "replay", "node_id": node["id"]}
	ip := f.call("POST", "/ips", ipInput, 201, "")
	if ip["address"] != "2001:db8::10" || ip["status"] != "pending_check" || ip["ip_version"] != float64(6) {
		t.Fatal("unexpected created IP")
	}
	ipPath := "/ips/" + ip["id"].(string)
	f.call("PATCH", ipPath, payload{"version": 1, "asn": 10, "city": "Osaka"}, 200, "")
	f.call("PATCH", ipPath, payload{"version": 2, "asn": nil}, 200, "")
	if got := f.call("POST", "/ips", ipInput, 201, ""); !reflect.DeepEqual(got, ip) {
		t.Fatal("idempotent replay changed representation")
	}
	f.call("POST", "/ips", payload{"address": "2001:db8::10"}, 409, "ALREADY_EXISTS")
	f.call("POST", "/ips", payload{"address": "192.0.2.230", "label": "replay"}, 409, "ALREADY_EXISTS")
	f.call("POST", ipPath+"/status", payload{"status": "allocated"}, 409, "INVALID_STATE_TRANSITION")
	f.call("POST", ipPath+"/status", payload{"status": "available"}, 200, "")
	f.call("GET", "/ips?q="+secretB, nil, 200, "")
	f.call("DELETE", np, nil, 409, "RESOURCE_IN_USE") // Only the IP references it here.
	cred := f.call("POST", "/credentials", payload{"node_id": node["id"], "secret": secretA, "label": "first"}, 201, "")
	cp := "/credentials/" + cred["id"].(string)
	f.assertDB("SELECT octet_length(secret_enc)>0 AND position($2::bytea in secret_enc)=0 FROM proxy_credentials WHERE id=$1", cred["id"], []byte(secretA))
	mask := cred["secret_masked"]
	if mask == nil || mask == "" {
		t.Fatal("missing credential mask")
	}
	f.call("POST", cp+"/reveal-secret", nil, 403, "REAUTH_REQUIRED")
	f.call("POST", "/auth/reauth", payload{"password": f.password}, 204, "")
	reveal := func(want string) {
		t.Helper()
		p := f.call("POST", cp+"/reveal-secret", nil, 200, "")
		if len(p) != 1 || p["secret"] != want {
			t.Fatal("unexpected reveal result")
		}
	}
	reveal(secretA)
	f.assertDB("SELECT count(*)=1 FROM audit_logs WHERE action='credential.reveal-secret' AND resource_id=$1 AND actor_id=$2 AND result='success'", cred["id"], f.admin)
	user, alloc := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	f.exec("INSERT INTO users(id,username,password_hash) VALUES($1,'inventory-user','unused')", user)
	f.exec("INSERT INTO config_versions(user_id,version,reason) VALUES($1,4,'initial')", user)
	f.exec("INSERT INTO ip_allocations(id,user_id,ip_id,node_id,credential_id,allocated_by,status) VALUES($1,$2,$3,$4,$5,$6,'active')", alloc, user, ip["id"], node["id"], cred["id"], f.admin)
	// Inconsistent legacy display state must not override actual ownership.
	for _, s := range []string{"available", "pending_check"} {
		f.call("POST", ipPath+"/status", payload{"status": s}, 409, "INVALID_STATE_TRANSITION")
	}
	f.call("DELETE", cp, nil, 409, "RESOURCE_IN_USE")
	updated := f.call("PATCH", cp, payload{"version": 1, "secret": secretB}, 200, "")
	if updated["secret_masked"] != mask {
		t.Fatal("mask varies with secret")
	}
	reveal(secretB)
	f.assertDB("SELECT max(version)=5 FROM config_versions WHERE user_id=$1", user)
	f.call("PATCH", cp, payload{"version": 2, "secret": secretB}, 200, "")
	f.assertDB("SELECT max(version)=5 FROM config_versions WHERE user_id=$1", user)
	list := f.call("GET", "/credentials?allocated=true&node_id="+node["id"].(string), nil, 200, "")["items"].([]any)
	if len(list) != 1 || list[0].(payload)["secret_masked"] != mask {
		t.Fatal("masked credential list mismatch")
	}
	got := f.call("GET", ipPath, nil, 200, "")
	if got["allocated_to"].(payload)["user_id"] != user.String() {
		t.Fatal("missing owner")
	}
	f.exec("UPDATE ip_allocations SET status='revoked',revoked_at=now() WHERE id=$1", alloc)
	f.call("DELETE", ipPath, nil, 409, "RESOURCE_IN_USE")
	f.call("DELETE", cp, nil, 204, "")
	f.call("POST", cp+"/reveal-secret", nil, 404, "NOT_FOUND")
	hist := f.call("GET", ipPath+"/history", nil, 200, "")["items"].([]any)
	if len(hist) != 1 || hist[0].(payload)["id"] != alloc.String() || hist[0].(payload)["credential_label"] != "first" {
		t.Fatal("allocation history lost")
	}
	f.assertDB("SELECT octet_length(secret_enc)=0 FROM proxy_credentials WHERE id=$1", cred["id"])
	fresh := f.call("POST", "/ips", payload{"address": "192.0.2.190"}, 201, "")
	f.call("DELETE", "/ips/"+fresh["id"].(string), nil, 204, "")
	// Exercise deletion with just a credential reference and no IP.
	lone := f.call("POST", "/nodes", payload{"name": "spare", "protocol": "http", "server_address": "spare.test", "server_port": 80}, 201, "")
	temp := f.call("POST", "/credentials", payload{"node_id": lone["id"], "secret": secretB}, 201, "")
	f.call("DELETE", "/nodes/"+lone["id"].(string), nil, 409, "RESOURCE_IN_USE")
	f.call("DELETE", "/credentials/"+temp["id"].(string), nil, 204, "")
	f.call("DELETE", "/nodes/"+lone["id"].(string), nil, 204, "")
	var audit string
	check(t, f.db.QueryRow(t.Context(), "SELECT json_agg(row_to_json(a))::text FROM audit_logs a").Scan(&audit))
	f.scan([]byte(audit))
}
func (f *inventoryAPI) imports() {
	ipBody := payload{"items": []any{payload{"address": "192.0.2.31"}, payload{"address": f.sentinels[0]}, payload{"address": "192.000.002.031"}, payload{"address": "2001:db8::31"}, payload{"address": "192.0.2.32", "unknown": f.sentinels[0]}}}
	for _, dry := range []bool{true, false} {
		rep := f.call("POST", fmt.Sprintf("/ips/import?dry_run=%t", dry), ipBody, 200, "")
		expectReport(f.t, rep, dry, true, false, false, true, false)
		count := 2
		if dry {
			count = 0
		}
		f.assertDB("SELECT count(*)=$1 FROM ip_resources", count)
	}
	id := uuid.NewString()
	f.sentinels = append(f.sentinels, id)
	links := payload{"links": []string{"vless://" + id + "@edge.test:443?security=reality&pbk=public&sni=edge.test", "garbage" + f.sentinels[0], "vmess://" + base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf(`{"id":%q,"port":443,"add":"edge.test"}`, id))), "trojan://" + f.sentinels[0] + "@edge.test:443", "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:"+f.sentinels[1])) + "@edge.test:8388", "ss://" + base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:"+f.sentinels[1]+"@edge.test:8389"))}}
	for _, dry := range []bool{true, false} {
		rep := f.call("POST", fmt.Sprintf("/nodes/import/links?dry_run=%t", dry), links, 200, "")
		expectReport(f.t, rep, dry, true, false, true, true, true, true)
		count := 5
		if dry {
			count = 0
		}
		f.assertDB("SELECT (SELECT count(*) FROM nodes)=$1 AND (SELECT count(*) FROM proxy_credentials WHERE source='manual')=$1", count)
	}
}
