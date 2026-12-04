package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/config"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
	"github.com/jumpsre/ainm/services/api/internal/inventory"
	"github.com/jumpsre/ainm/services/api/internal/secret"
	"github.com/jumpsre/ainm/services/api/internal/users"
	"github.com/jumpsre/ainm/services/api/testutil/testpg"
)

func TestClientIdentityRouteContract(t *testing.T) {
	raw, err := os.ReadFile("../../../../packages/contracts/openapi/client-v1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]struct {
			ID string `yaml:"operationId"`
		} `yaml:"paths"`
	}
	if err = yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	router, err := apiRouter(nil, config.Service{})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range router.Routes() {
		if path, ok := strings.CutPrefix(r.Path, "/client/v1"); ok {
			id := spec.Paths[path][strings.ToLower(r.Method)].ID
			if id == "" {
				t.Fatalf("undocumented %s %s", r.Method, path)
			}
			ids = append(ids, id)
		}
	}
	for _, methods := range spec.Paths {
		for _, op := range methods {
			id := op.ID
			if !slices.Contains(ids, id) {
				t.Errorf("missing %s", id)
			}
		}
	}
}

type doc = map[string]any
type clientFixture struct {
	*testing.T
	pool                  *pgxpool.Pool
	router                *gin.Engine
	clock                 time.Time
	cfg                   config.Service
	user                  uuid.UUID
	password, admin, csrf string
	device                doc
	private               ed25519.PrivateKey
	logs                  bytes.Buffer
	responses             bytes.Buffer
	secrets               []string
}

func (f *clientFixture) start() { f.startWithClock(func() time.Time { return f.clock }) }
func (f *clientFixture) startWithClock(clock func() time.Time) {
	router, err := httpx.Router(f.pool, nil)
	if err != nil {
		f.Fatal(err)
	}
	sessions := auth.Register(router, f.pool, f.cfg)
	sessions.SetClock(clock)
	users.Register(router, sessions)
	inventory.Register(router, sessions, f.cfg.Secrets)
	if _, err = auth.RegisterClient(router, f.pool, f.cfg, clock); err != nil {
		f.Fatal(err)
	}
	f.router = router
}
func (f *clientFixture) sql(q string, args ...any) { f.Helper(); execSQL(f.T, f.pool, q, args...) }
func (f *clientFixture) check(q string, args ...any) {
	f.Helper()
	var ok bool
	if err := f.pool.QueryRow(f.Context(), q, args...).Scan(&ok); err != nil || !ok {
		f.Fatalf("database assertion failed: %v (%s)", err, q)
	}
}
func (f *clientFixture) request(method, path, token string, body doc) *httptest.ResponseRecorder {
	f.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			f.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(data))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token == "cookie" {
		req.AddCookie(&http.Cookie{Name: "anm_admin_session", Value: f.admin})
		req.Header.Set("X-CSRF-Token", f.csrf)
	} else if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}
func (f *clientFixture) call(method, path, token string, body doc, status int, code string) doc {
	f.Helper()
	w := f.request(method, path, token, body)
	if w.Code != status || w.Header().Get("X-Request-Id") == "" {
		f.Fatalf("%s %s: got %d, want %d", method, path, w.Code, status)
	}
	if status == 204 {
		if w.Body.Len() != 0 {
			f.Fatal("204 with body")
		}
		return nil
	}
	var result doc
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		f.Fatal(err)
	}
	// Only these successful response fields deliberately deliver secrets.
	safe := make(doc, len(result))
	for k, v := range result {
		if (path == client+"/auth/login" || path == client+"/auth/refresh") && status == 200 && (k == "access_token" || k == "refresh_token") {
			f.secrets = append(f.secrets, v.(string))
			continue
		}
		if strings.HasSuffix(path, "/reset-password") && status == 200 && k == "initial_password" {
			f.secrets = append(f.secrets, v.(string))
			continue
		}
		safe[k] = v
	}
	if err := json.NewEncoder(&f.responses).Encode(safe); err != nil {
		f.Fatal(err)
	}
	if code != "" {
		e := result["error"].(doc)
		if e["code"] != code || e["request_id"] != w.Header().Get("X-Request-Id") {
			f.Fatalf("%s: got %s, want %s", path, e["code"], code)
		}
	}
	if status == 429 && w.Header().Get("Retry-After") == "" {
		f.Fatal("missing Retry-After")
	}
	return result
}

const client = "/client/v1"

func (f *clientFixture) login(name, password string, status int, code string) doc {
	f.Helper()
	return f.call("POST", client+"/auth/login", "", doc{"login": name, "password": password, "device": f.device, "remember": false}, status, code)
}
func (f *clientFixture) newKey() {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		f.Fatal(err)
	}
	f.private = priv
	f.device["public_key"] = base64.RawURLEncoding.EncodeToString(pub)
}
func (f *clientFixture) proof(device, token string) doc {
	f.Helper()
	out := f.call("POST", client+"/auth/refresh/challenge", "", doc{"device_id": device}, 200, "")
	deadline, err := time.Parse(time.RFC3339Nano, out["expires_at"].(string))
	if err != nil || !deadline.Equal(f.clock.Add(time.Minute)) {
		f.Fatal("incorrect challenge deadline")
	}
	value := out["challenge"].(string)
	sig := ed25519.Sign(f.private, []byte("ainm-refresh-v1\n"+value+"\n"+strings.ToLower(device)))
	return doc{"device_id": device, "challenge": value, "refresh_token": token, "signature": base64.RawURLEncoding.EncodeToString(sig)}
}
func (f *clientFixture) refresh(proof doc, status int, code string) doc {
	f.Helper()
	return f.call("POST", client+"/auth/refresh", "", proof, status, code)
}
func (f *clientFixture) me(token string, status int, code string) doc {
	f.Helper()
	return f.call("GET", client+"/me", token, nil, status, code)
}
func (f *clientFixture) adminAction(path string, b doc, status int) doc {
	f.Helper()
	return f.call("POST", "/admin/v1"+path, "cookie", b, status, "")
}

func newClientFixture(t *testing.T) *clientFixture {
	instance := testpg.Start(t)
	owner, err := db.Open(t.Context(), instance.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	if err = db.Migrate(t.Context(), owner, "up"); err != nil {
		t.Fatal(err)
	}
	app, err := db.OpenApp(t.Context(), instance.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	env, err := secret.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	f := &clientFixture{T: t, pool: app, cfg: config.Service{Secrets: env, AccessTokenSeconds: 600, StreamContext: t.Context(), APIHosts: []string{"api.test"}, ProbeHost: "localhost", ProbeURL: "http://localhost/", PingInterval: 20 * time.Millisecond}, clock: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC), user: uuid.New(), password: rand.Text(), admin: rand.Text(), device: doc{"install_id": uuid.NewString(), "name": "Laptop", "os": "linux", "arch": "amd64", "client_version": "1"}}
	writer, ginOut, ginErr := log.Writer(), gin.DefaultWriter, gin.DefaultErrorWriter
	log.SetOutput(&f.logs)
	gin.DefaultWriter = &f.logs
	gin.DefaultErrorWriter = &f.logs
	t.Cleanup(func() { log.SetOutput(writer); gin.DefaultWriter = ginOut; gin.DefaultErrorWriter = ginErr })
	f.secrets = append(f.secrets, f.password)
	f.start()
	f.newKey()
	f.sql("INSERT INTO users(id,username,email,display_name,password_hash,device_limit) VALUES($1,'alice','alice@example.test','Alice',$2,1)", f.user, auth.HashPassword(f.password))
	id := uuid.New()
	f.sql("INSERT INTO admins(id,username,password_hash) VALUES($1,'operator','unused')", id)
	f.sql("INSERT INTO admin_roles SELECT $1,id FROM roles WHERE name='super_admin'", id)
	hash := sha256.Sum256([]byte(f.admin))
	csrf := sha256.Sum256([]byte("csrf/" + f.admin))
	f.csrf = base64.RawURLEncoding.EncodeToString(csrf[:])
	ch := sha256.Sum256([]byte(f.csrf))
	f.sql("INSERT INTO admin_sessions(id,admin_id,stage,session_hash,csrf_hash,expires_at) VALUES($1,$2,'authenticated',$3,$4,now()+interval '1 hour')", uuid.New(), id, hash[:], ch[:])
	return f
}
func TestClientIdentityPostgres(t *testing.T) {
	f := newClientFixture(t)
	for _, phase := range []struct {
		name string
		run  func()
	}{
		{"KeysLoginPasswordHeartbeat", f.keysAndLogin}, {"RotationReplayExpiry", f.rotationAndExpiry}, {"AdminRevocationAndRefusalOrder", f.adminStates}, {"SecretSentinels", f.scanSecrets},
	} {
		if !t.Run(phase.name, func(t *testing.T) { f.T = t; phase.run() }) {
			t.FailNow()
		}
	}
}

func (f *clientFixture) keysAndLogin() {
	f.Helper()
	keys := f.call("GET", client+"/signing-keys", "", nil, 200, "")["keys"].([]any)
	if len(keys) != 1 {
		f.Fatal("expected one configuration key")
	}
	public := keys[0].(doc)

	rows, err := f.pool.Query(f.Context(), "SELECT purpose,kid,seed_enc FROM client_signing_keys")
	if err != nil {
		f.Fatal(err)
	}
	count := 0
	seen := map[string]bool{}
	for rows.Next() {
		var purpose string
		var kid uuid.UUID
		var enc []byte
		if err = rows.Scan(&purpose, &kid, &enc); err != nil {
			f.Fatal(err)
		}
		seed, err := f.cfg.Secrets.Decrypt(kid, enc)
		if err != nil || len(seed) != 32 || bytes.Contains(enc, seed) {
			f.Fatal("invalid encrypted key")
		}
		priv := ed25519.NewKeyFromSeed(seed)
		pub := priv.Public().(ed25519.PublicKey)
		if seen[string(pub)] {
			f.Fatal("duplicate key")
		}
		seen[string(pub)] = true
		for _, raw := range [][]byte{seed, priv} {
			f.secrets = append(f.secrets, hex.EncodeToString(raw), base64.StdEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(raw))
		}
		if purpose == "config" {
			fp := sha256.Sum256(pub)
			if public["kid"] != kid.String() || public["alg"] != "Ed25519" || public["fingerprint"] != hex.EncodeToString(fp[:]) || public["public_key"] != base64.RawURLEncoding.EncodeToString(pub) {
				f.Fatal("wrong configuration verification key")
			}
		}
		count++
	}
	rows.Close()
	if rows.Err() != nil || count != 2 {
		f.Fatal("expected two encrypted keys")
	}
	key := f.device["public_key"]
	f.device["public_key"] = "invalid"
	f.login("unknown", "wrong", 400, "VALIDATION_FAILED")
	f.device["public_key"] = key
	f.login("unknown", f.password, 401, "INVALID_CREDENTIALS")
	f.login("alice", f.password, 429, "RATE_LIMITED")
	f.clock = f.clock.Add(2 * time.Second)
	f.login("alice", "wrong", 401, "INVALID_CREDENTIALS")
	f.check("SELECT count(*)=2 FROM login_logs WHERE result='failure' AND reason='INVALID_CREDENTIALS' AND subject_type='user'")
	f.clock = f.clock.Add(2 * time.Second)
	first := f.login("ALICE@EXAMPLE.TEST", f.password, 200, "")
	a := first["access_token"].(string)
	f.device["name"] = "Renamed"
	again := f.login("alice", f.password, 200, "")
	b := again["access_token"].(string)
	device := again["device_id"].(string)
	if first["device_id"] != device || first["user"].(doc)["must_change_password"] != true {
		f.Fatal("device reuse or initial password state")
	}
	if me := f.me(a, 200, ""); me["device_count"] != float64(1) || me["device"].(doc)["name"] != "Renamed" {
		f.Fatal("incorrect account/device view")
	}
	f.me("cookie", 401, "UNAUTHENTICATED")
	f.call("GET", "/admin/v1/auth/me", a, nil, 401, "UNAUTHENTICATED")
	beat := doc{"state": "disconnected", "allocation_id": nil, "client_version": "2"}
	f.call("POST", client+"/heartbeat", a, beat, 403, "PASSWORD_CHANGE_REQUIRED")
	rotated := f.refresh(f.proof(device, first["refresh_token"].(string)), 200, "")
	f.call("POST", client+"/auth/password", b, doc{"current_password": f.password, "new_password": f.password}, 400, "VALIDATION_FAILED")
	f.call("POST", client+"/auth/password", b, doc{"current_password": "incorrect", "new_password": rand.Text()}, 401, "INVALID_CREDENTIALS")
	newPassword := rand.Text()
	f.call("POST", client+"/auth/password", b, doc{"current_password": f.password, "new_password": newPassword}, 204, "")
	f.password = newPassword
	f.me(rotated["access_token"].(string), 401, "SESSION_REVOKED")
	if f.me(b, 200, "")["must_change_password"] != false {
		f.Fatal("password change flag retained")
	}
	install := f.device["install_id"]
	f.device["install_id"] = uuid.NewString()
	errBody := f.login("alice", f.password, 403, "DEVICE_LIMIT_REACHED")["error"].(doc)["details"].(doc)
	if errBody["device_count"] != float64(1) || errBody["device_limit"] != float64(1) {
		f.Fatal("incorrect device limit details")
	}
	f.device["install_id"] = install
	f.call("POST", client+"/heartbeat", b, beat, 204, "")
	last := f.call("GET", "/admin/v1/devices", "cookie", nil, 200, "")["items"].([]any)[0].(doc)
	observed, err := time.Parse(time.RFC3339Nano, last["last_seen_at"].(string))
	if err != nil || !observed.Equal(f.clock) || last["online"] != true || last["client_version"] != "2" {
		f.Fatal("admin did not observe heartbeat")
	}
	f.clock = f.clock.Add(5*time.Minute + time.Second)
	if f.call("GET", "/admin/v1/devices", "cookie", nil, 200, "")["items"].([]any)[0].(doc)["online"] != false {
		f.Fatal("heartbeat never went offline")
	}
	beat["allocation_id"] = uuid.NewString()
	f.call("POST", client+"/heartbeat", b, beat, 400, "VALIDATION_FAILED")
	f.check("SELECT last_seen_at=$1 AND host(last_ip)='192.0.2.1' FROM devices WHERE id=$2", observed, device)
	f.newKey()
	f.login("alice", f.password, 200, "")
	f.me(b, 401, "SESSION_REVOKED")
	f.check("SELECT count(*)=1 FROM user_sessions WHERE revoke_reason='device_rebound' AND device_id=$1", device)
	f.secrets = append(f.secrets, a, b, first["refresh_token"].(string), f.password)
}

func (f *clientFixture) scanSecrets() {
	f.Helper()
	var logs string
	if err := f.pool.QueryRow(f.Context(), `SELECT (SELECT jsonb_agg(l)::text FROM login_logs l)||coalesce((SELECT jsonb_agg(a)::text FROM audit_logs a),'[]')`).Scan(&logs); err != nil {
		f.Fatal(err)
	}
	for _, value := range f.secrets {
		if strings.Contains(logs, value) || bytes.Contains(f.responses.Bytes(), []byte(value)) || bytes.Contains(f.logs.Bytes(), []byte(value)) {
			f.Fatal("secret found in public key response or logs")
		}
	}
}

func (f *clientFixture) rotationAndExpiry() {
	f.Helper()
	pair := f.login("alice", f.password, 200, "")
	a := pair["access_token"].(string)
	raw := pair["refresh_token"].(string)
	device := pair["device_id"].(string)
	parts := strings.Split(a, ".")
	if len(parts) != 3 {
		f.Fatal("expected JWT")
	}
	var header doc
	segment, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(segment, &header) != nil || header["alg"] != "EdDSA" {
		f.Fatal("invalid JWT header")
	}
	var kid uuid.UUID
	var enc []byte
	if err = f.pool.QueryRow(f.Context(), "SELECT kid,seed_enc FROM client_signing_keys WHERE purpose='access'").Scan(&kid, &enc); err != nil {
		f.Fatal(err)
	}
	seed, err := f.cfg.Secrets.Decrypt(kid, enc)
	sig, decodeErr := base64.RawURLEncoding.DecodeString(parts[2])
	msg := parts[0] + "." + parts[1]
	if err != nil || decodeErr != nil || header["kid"] != kid.String() || !ed25519.Verify(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey), []byte(msg), sig) {
		f.Fatal("invalid JWT signature")
	}
	f.me(msg+"."+base64.RawURLEncoding.EncodeToString(ed25519.Sign(f.private, []byte(msg))), 401, "UNAUTHENTICATED")
	f.me(parts[0]+".e30."+parts[2], 401, "UNAUTHENTICATED")
	f.start()
	f.me(a, 200, "")
	expired := f.proof(device, raw)
	f.clock = f.clock.Add(time.Minute)
	f.refresh(expired, 401, "PROOF_INVALID")
	bad := f.proof(device, raw)
	original := bad["signature"]
	bad["signature"] = base64.RawURLEncoding.EncodeToString(make([]byte, 64))
	f.refresh(bad, 401, "PROOF_INVALID")
	bad["signature"] = original
	f.refresh(bad, 401, "PROOF_INVALID")
	mismatch := f.proof(device, raw)
	mismatch["device_id"] = uuid.NewString()
	f.refresh(mismatch, 401, "PROOF_INVALID")
	mismatch["device_id"] = device
	f.refresh(mismatch, 401, "PROOF_INVALID")
	malformed := f.proof(device, raw)
	malformed["extra"] = true
	f.refresh(malformed, 400, "VALIDATION_FAILED")
	delete(malformed, "extra")
	f.refresh(malformed, 401, "PROOF_INVALID")
	f.refresh(f.proof(uuid.NewString(), raw), 401, "PROOF_INVALID")
	f.refresh(f.proof(device, "unknown"), 401, "UNAUTHENTICATED")
	// The same installation may belong to different users. Even a valid proof
	// for the other registered device cannot rotate Alice's refresh token.
	other := uuid.New()
	f.sql("INSERT INTO users(id,username,password_hash) VALUES($1,'bob',$2)", other, auth.HashPassword(f.password))
	otherPair := f.login("bob", f.password, 200, "")
	otherDevice := otherPair["device_id"].(string)
	if otherDevice == device {
		f.Fatal("registration crossed users")
	}
	f.refresh(f.proof(otherDevice, raw), 401, "UNAUTHENTICATED")
	f.refresh(f.proof(device, otherPair["refresh_token"].(string)), 401, "UNAUTHENTICATED")

	deadline, err := time.Parse(time.RFC3339Nano, pair["access_expires_at"].(string))
	if err != nil || !deadline.Equal(f.clock.Add(9*time.Minute)) {
		f.Fatal("incorrect default access lifetime")
	}
	f.clock = deadline.Add(-time.Nanosecond)
	f.me(a, 200, "")
	f.clock = deadline
	f.me(a, 401, "TOKEN_EXPIRED")
	f.call("POST", client+"/auth/logout", a, nil, 401, "TOKEN_EXPIRED")
	proofs := []doc{f.proof(device, raw), f.proof(device, raw)}
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, p := range proofs {
		go func() { responses <- f.request("POST", client+"/auth/refresh", "", p) }()
	}
	var next doc
	reuse := 0
	for range proofs {
		w := <-responses
		var result doc
		if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			f.Fatal(err)
		}
		switch w.Code {
		case 200:
			next = result
		case 401:
			if result["error"].(doc)["code"] != "SESSION_REVOKED" {
				f.Fatal("concurrent reuse received wrong error")
			}
			reuse++
		default:
			f.Fatalf("concurrent refresh returned %d", w.Code)
		}
	}
	if next == nil || next["refresh_token"] == raw || reuse != 1 {
		f.Fatal("expected one rotation and one reuse")
	}
	current := next["access_token"].(string)
	f.me(current, 401, "SESSION_REVOKED")
	f.call("POST", client+"/auth/logout", current, nil, 204, "")
	h := sha256.Sum256([]byte(raw))
	f.check("SELECT count(*)=1 FROM rotated_refresh_tokens r JOIN user_sessions s ON s.id=r.session_id WHERE r.token_hash=$1 AND s.revoke_reason='reuse_detected'", h[:])
	f.cfg.AccessTokenSeconds = 2
	f.start()
	pair = f.login("alice", f.password, 200, "")
	f.clock = f.clock.Add(2 * time.Second)
	f.me(pair["access_token"].(string), 401, "TOKEN_EXPIRED")
	f.clock = f.clock.Add(29 * 24 * time.Hour)
	fresh := f.refresh(f.proof(device, pair["refresh_token"].(string)), 200, "")
	f.clock = f.clock.Add(29 * 24 * time.Hour)
	fresh = f.refresh(f.proof(device, fresh["refresh_token"].(string)), 200, "")
	f.clock = f.clock.Add(30 * 24 * time.Hour)
	f.refresh(f.proof(device, fresh["refresh_token"].(string)), 401, "UNAUTHENTICATED")
	f.cfg.AccessTokenSeconds = 600
	f.start()
}

func (f *clientFixture) adminStates() {
	f.Helper()
	for _, tc := range []struct {
		action, code string
		status       int
	}{
		{"force-logout", "SESSION_REVOKED", 401}, {"reset-password", "SESSION_REVOKED", 401}, {"disable", "ACCOUNT_DISABLED", 403}, {"expire", "SERVICE_EXPIRED", 403}, {"disable-device", "DEVICE_DISABLED", 403}, {"unbind", "DEVICE_DISABLED", 403},
	} {
		pair := f.login("alice", f.password, 200, "")
		token := pair["access_token"].(string)
		device := pair["device_id"].(string)
		who := "/users/" + f.user.String() + "/"
		switch tc.action {
		case "force-logout":
			f.adminAction(who+tc.action, nil, 204)
		case "reset-password":
			f.password = f.adminAction(who+tc.action, nil, 200)["initial_password"].(string)
		case "disable":
			f.adminAction(who+tc.action, doc{"reason": "disabled by operator"}, 200)
		case "expire":
			f.sql("UPDATE users SET expires_at=$2 WHERE id=$1", f.user, f.clock)
		case "disable-device":
			f.adminAction("/devices/"+device+"/disable", nil, 200)
		case "unbind":
			f.adminAction("/devices/"+device+"/unbind", nil, 200)
		}
		f.me(token, tc.status, tc.code)
		f.call("POST", client+"/auth/password", token, nil, tc.status, tc.code)
		f.call("POST", client+"/heartbeat", token, nil, tc.status, tc.code)
		f.refresh(f.proof(device, pair["refresh_token"].(string)), tc.status, tc.code)
		if tc.status == 403 {
			f.refresh(f.proof(device, "unknown"), 401, "UNAUTHENTICATED")
			f.login("alice", "wrong", 401, "INVALID_CREDENTIALS")
			f.clock = f.clock.Add(2 * time.Second)
			f.login("alice", f.password, 403, tc.code)
			f.clock = f.clock.Add(2 * time.Second)
		}
		if tc.action == "disable-device" {
			install := f.device["install_id"]
			f.device["install_id"] = uuid.NewString()
			f.login("alice", f.password, 403, "DEVICE_LIMIT_REACHED")
			f.clock = f.clock.Add(2 * time.Second)
			f.device["install_id"] = install
		}
		if tc.action != "expire" {
			f.check("SELECT NOT EXISTS(SELECT FROM user_sessions WHERE device_id=$1 AND revoked_at IS NULL)", device)
		}
		for range 2 {
			f.call("POST", client+"/auth/logout", token, nil, 204, "")
		}
		switch tc.action {
		case "disable":
			f.adminAction(who+"enable", nil, 200)
			f.me(token, 401, "SESSION_REVOKED")
		case "expire":
			f.sql("UPDATE users SET expires_at=NULL WHERE id=$1", f.user)
		case "disable-device":
			f.adminAction("/devices/"+device+"/enable", nil, 200)
			f.me(token, 401, "SESSION_REVOKED")
		}
	}
}
