package users

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/config"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
	"github.com/jumpsre/ainm/services/api/internal/secret"
	"github.com/jumpsre/ainm/services/api/testutil/testpg"
	"golang.org/x/crypto/argon2"
)

type object = map[string]any
type fixture struct {
	*testing.T
	owner           *pgxpool.Pool
	router          http.Handler
	contract        *userContract
	token, csrf, id string
}

func (f fixture) exec(sql string, args ...any) {
	f.Helper()
	if _, err := f.owner.Exec(f.Context(), sql, args...); err != nil {
		f.Fatal(err)
	}
}
func (f fixture) check(sql string, args ...any) {
	f.Helper()
	var ok bool
	if err := f.owner.QueryRow(f.Context(), sql, args...).Scan(&ok); err != nil || !ok {
		f.Fatalf("database assertion failed: %s (%v)", sql, err)
	}
}
func newID() string { return uuid.Must(uuid.NewV7()).String() }
func (f fixture) admin(role string) fixture {
	f.token = rand.Text()
	f.id = newID()
	tokenHash := sha256.Sum256([]byte(f.token))
	csrf := sha256.Sum256([]byte("csrf/" + f.token))
	f.csrf = base64.RawURLEncoding.EncodeToString(csrf[:])
	csrfHash := sha256.Sum256([]byte(f.csrf))
	f.exec("INSERT INTO admins(id,username,password_hash) VALUES($1,$2,'unused')", f.id, f.id)
	f.exec("INSERT INTO admin_roles SELECT $1,id FROM roles WHERE name=$2", f.id, role)
	f.exec(`INSERT INTO admin_sessions(id,admin_id,session_hash,csrf_hash,stage,expires_at) VALUES($1,$2,$3,$4,'authenticated',now()+interval '1 hour')`, newID(), f.id, tokenHash[:], csrfHash[:])
	return f
}
func (f fixture) call(method, path string, body object, key string, status int, code string) object {
	f.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			f.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "/admin/v1"+path, bytes.NewReader(data))
	req.AddCookie(&http.Cookie{Name: "anm_admin_session", Value: f.token})
	req.Header.Set("X-CSRF-Token", f.csrf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	if w.Code != status {
		f.Fatalf("%s %s: expected %d, got %d", method, path, status, w.Code)
	}
	var out object
	if status != 204 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			f.Fatal(err)
		}
	}
	if code != "" && out["error"].(object)["code"] != code {
		f.Fatalf("unexpected error code for %s", path)
	}
	if status < 300 {
		route := strings.Split(path, "?")[0]
		parts := strings.Split(route, "/")
		if len(parts) > 2 {
			parts[2] = "{id}"
		}
		op := f.contract.Paths[strings.Join(parts, "/")][strings.ToLower(method)]
		resp, ok := op.Responses[strconv.Itoa(status)]
		if !ok {
			f.Fatalf("status %d absent from contract for %s %s", status, method, route)
		}
		if status == 204 {
			if w.Body.Len() != 0 {
				f.Fatal("204 response has a body")
			}
		} else {
			f.contract.checkShape(f.T, resp.Content["application/json"].Schema, out)
		}
	}
	return out
}
func (f fixture) device(user string) string {
	id := newID()
	f.exec(`INSERT INTO devices(id,user_id,install_id,public_key,name,os,arch,client_version,last_seen_at)
 VALUES($1,$2,$3,'abcd','Test phone','android','arm64','1.0',now())`, id, user, id)
	return id
}
func (f fixture) session(user, device string) string {
	id := newID()
	f.exec(`INSERT INTO user_sessions(id,user_id,device_id,refresh_token_hash,family_id,generation,expires_at)
 VALUES($1,$2,$3,$4,$5,1,now()+interval '1 hour')`, id, user, device, []byte(id), newID())
	return id
}

func TestUserDeviceAdministration(t *testing.T) {
	instance := testpg.Start(t)
	owner, err := db.Open(t.Context(), instance.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if err = db.Migrate(t.Context(), owner, "up"); err != nil {
		t.Fatal(err)
	}
	app, err := db.OpenApp(t.Context(), instance.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	env, err := secret.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	router, err := httpx.Router(app, nil)
	if err != nil {
		t.Fatal(err)
	}
	sessions := auth.Register(router, app, config.Service{Secrets: env})
	Register(router, sessions)
	f := fixture{T: t, owner: owner, contract: readUserContract(t), router: router}.admin("user_admin")
	for _, test := range []struct {
		name string
		run  func(fixture)
	}{
		{"CreateReceiptAndOneTimePasswords", passwords}, {"VersionAndUniqueness", versions},
		{"TransactionalDisableAndDeviceLifecycle", lifecycle}, {"CursorAfterInsertAndDelete", pagination}, {"ReadOnlyMutationsAudited", readOnly},
	} {
		t.Run(test.name, func(t *testing.T) { sub := f; sub.T = t; test.run(sub) })
	}
}

func (f fixture) password(id, password string) {
	f.Helper()
	var hash string
	if err := f.owner.QueryRow(f.Context(), "SELECT password_hash FROM users WHERE id=$1 AND must_change_password", id).Scan(&hash); err != nil {
		f.Fatal(err)
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" || parts[3] != "m=65536,t=3,p=1" {
		f.Fatal("unexpected password hash")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		f.Fatal(err)
	}
	if len(salt) != 16 {
		f.Fatal("unexpected Argon2 salt length")
	}
	digest := argon2.IDKey([]byte(password), salt, 3, 65536, 1, 32)
	if base64.RawStdEncoding.EncodeToString(digest) != parts[5] {
		f.Fatal("password does not verify")
	}
	for _, table := range []string{"users", "audit_logs", "idempotency_keys", "login_logs"} {
		f.check("SELECT NOT EXISTS(SELECT FROM "+table+" t WHERE strpos(to_jsonb(t)::text,$1)>0)", password)
	}
	// Reject additional storage columns as well as a reversible payload hidden
	// in any of the existing unstructured fields of this fixture user.
	f.check(`SELECT (to_jsonb(u) - ARRAY['id','password_hash','created_at','updated_at','version']) =
     '{"username":"replay","email":null,"display_name":"","must_change_password":true,
       "status":"active","disabled_reason":null,"disabled_at":null,
       "expires_at":null,"processed_expiry":null,"device_limit":3,
       "traffic_quota_bytes":null,"note":"","last_login_at":null}'::jsonb
      FROM users u WHERE id=$1`, id)
	f.check("SELECT to_regclass('public.create_user_replays') IS NULL")
}
func passwords(f fixture) {
	key := "create-key-one"
	input := object{"username": "replay"}
	a := f.call("POST", "/users", input, key, 201, "")
	id := a["user"].(object)["id"].(string)
	pw := a["initial_password"].(string)
	f.password(id, pw)
	retry := func(client fixture, body object, details object) {
		f.Helper()
		out := client.call("POST", "/users", body, key, 409, "ALREADY_EXISTS")
		serialized, err := json.Marshal(out)
		if err != nil || bytes.Contains(serialized, []byte(pw)) || bytes.Contains(serialized, []byte("password")) {
			f.Fatal("password disclosed in conflict response")
		}
		got, _ := out["error"].(object)["details"].(object)
		if !reflect.DeepEqual(got, details) {
			f.Fatal("unexpected user information in conflict details")
		}
	}
	retry(f, input, object{"user_id": id})
	retry(f, object{"username": "different_user"}, nil)
	other := f.admin("user_admin")
	retry(other, input, nil)
	second := other.call("POST", "/users", object{"username": "second_admin_user"}, key, 201, "")
	if second["user"].(object)["id"] == id {
		f.Fatal("administrators shared an idempotency record")
	}
	f.check("SELECT count(*)=1 FROM users WHERE username='replay'")
	canonical, err := json.Marshal(input)
	if err != nil {
		f.Fatal(err)
	}
	hash := sha256.Sum256(canonical)
	// Verify every non-timestamp field, including JSON and binary fields:
	// a reversible response envelope would fail this equality even without plaintext.
	checkReceipt := func() {
		f.Helper()
		f.check(`SELECT to_jsonb(k)-'created_at'=jsonb_build_object(
           'admin_id',$1::uuid,'key',$2::text,'operation','createUser','request_hash',$3::bytea,
           'response_status',NULL,'response_body',jsonb_build_object('user_id',$4::uuid))
           FROM idempotency_keys k WHERE admin_id=$1 AND key=$2`, f.id, key, hash[:], id)
	}
	checkReceipt()
	sid := f.session(id, f.device(id))
	reset := f.call("POST", "/users/"+id+"/reset-password", nil, "", 200, "")["initial_password"].(string)
	if pw == reset {
		f.Fatal("reset reused password")
	}
	f.password(id, reset)
	checkReceipt()
	retry(f, input, object{"user_id": id})
	f.check("SELECT revoked_at IS NOT NULL FROM user_sessions WHERE id=$1", sid)
	for _, path := range []string{"/users/" + id, "/users?q=replay"} {
		data, _ := json.Marshal(f.call("GET", path, nil, "", 200, ""))
		if bytes.Contains(data, []byte("password")) || bytes.Contains(data, []byte(reset)) {
			f.Fatal("read exposed a password field")
		}
	}
}

func versions(f fixture) {
	in := object{"username": "editme", "email": "edit@example.org", "device_limit": 5, "traffic_quota_bytes": 0}
	user := f.call("POST", "/users", in, "", 201, "")["user"].(object)
	path := "/users/" + user["id"].(string)
	f.call("POST", "/users", in, "", 409, "ALREADY_EXISTS")
	f.call("POST", "/users", object{"username": "other", "email": "EDIT@example.org"}, "", 409, "ALREADY_EXISTS")
	f.call("POST", "/users", object{"username": "occupied", "email": "occupied@example.org"}, "", 201, "")
	f.call("PATCH", path, object{"version": 1, "email": "OCCUPIED@example.org"}, "", 409, "ALREADY_EXISTS")
	updated := f.call("PATCH", path, object{"version": 1, "email": nil, "note": "edited"}, "", 200, "")
	for _, action := range []string{"user.create", "user.update"} {
		f.check("SELECT count(*)=1 FROM audit_logs WHERE action=$1 AND resource_id=$2 AND result='success'", action, user["id"])
	}
	if updated["email"] != nil || updated["note"] != "edited" || updated["device_limit"] != 5.0 || updated["traffic_quota_bytes"] != 0.0 || updated["version"] != 2.0 {
		f.Fatal("invalid patch semantics")
	}
	f.call("PATCH", path, object{"version": 1, "email": "stale@example.org"}, "", 409, "VERSION_CONFLICT")
	for _, bad := range []object{{"version": 2, "username": "renamed"}, {"version": 2, "device_limit": nil}, {"Version": 2}, {"version": 2, "expires_at": "yesterday"}} {
		f.call("PATCH", path, bad, "", 400, "VALIDATION_FAILED")
	}
}

func lifecycle(f fixture) {
	user := f.call("POST", "/users", object{"username": "lifecycle"}, "", 201, "")["user"].(object)["id"].(string)
	path := "/users/" + user
	one, two := f.device(user), f.device(user)
	s1, s2 := f.session(user, one), f.session(user, two)
	if items := f.call("GET", path+"/devices", nil, "", 200, "")["items"].([]any); len(items) != 2 {
		f.Fatal("device list")
	}
	f.call("POST", "/devices/"+one+"/disable", nil, "", 200, "")
	f.check("SELECT revoked_at IS NOT NULL FROM user_sessions WHERE id=$1", s1)
	f.check("SELECT revoked_at IS NULL FROM user_sessions WHERE id=$1", s2)
	dp := f.call("GET", "/devices?q=life&status=disabled", nil, "", 200, "")["items"].([]any)
	if len(dp) != 1 || dp[0].(object)["id"] != one {
		f.Fatal("device filter")
	}
	if f.call("GET", path, nil, "", 200, "")["device_count"] != 2.0 {
		f.Fatal("disabled device lost its slot")
	}
	f.call("POST", "/devices/"+one+"/enable", nil, "", 200, "")
	s1 = f.session(user, one)
	f.call("POST", "/devices/"+one+"/unbind", nil, "", 200, "")
	for _, action := range []string{"device.disable", "device.unbind"} {
		f.check("SELECT count(*)=1 FROM audit_logs WHERE action=$1 AND resource_id=$2 AND result='success'", action, one)
	}
	f.check("SELECT revoked_at IS NOT NULL FROM user_sessions WHERE id=$1", s1)
	if f.call("GET", path, nil, "", 200, "")["device_count"] != 1.0 {
		f.Fatal("unbound device retained slot")
	}
	for _, action := range []string{"enable", "disable"} {
		f.call("POST", "/devices/"+one+"/"+action, nil, "", 409, "INVALID_STATE_TRANSITION")
		f.check("SELECT status='unbound' FROM devices WHERE id=$1", one)
	}
	node := newID()
	f.exec("INSERT INTO nodes(id,name,protocol,server_address,server_port) VALUES($1,'Node','http','localhost',80)", node)
	for i := range 2 {
		ip, cred := newID(), newID()
		f.exec("INSERT INTO ip_resources(id,address,status) VALUES($1,$2,'allocated')", ip, fmt.Sprintf("192.0.2.%d", i+1))
		f.exec("INSERT INTO proxy_credentials(id,node_id,label,secret_enc) VALUES($1,$2,'key','abcd')", cred, node)
		f.exec("INSERT INTO ip_allocations(id,user_id,ip_id,node_id,credential_id,status,allocated_by) VALUES($1,$2,$3,$4,$5,'active',$6)", newID(), user, ip, node, cred, f.id)
	}
	f.exec("ALTER TABLE audit_logs ADD CONSTRAINT reject_disable CHECK(action<>'user.disable')")
	reason := object{"reason": "expired subscription"}
	f.call("POST", path+"/disable", reason, "", 500, "INTERNAL")
	f.check("SELECT status='active' FROM users WHERE id=$1", user)
	f.check("SELECT revoked_at IS NULL FROM user_sessions WHERE id=$1", s2)
	f.check("SELECT count(*)=2 FROM ip_allocations WHERE user_id=$1 AND status='active'", user)
	f.exec("ALTER TABLE audit_logs DROP CONSTRAINT reject_disable")
	f.call("POST", path+"/disable", reason, "", 200, "")
	f.check("SELECT status='disabled' AND disabled_reason=$2 FROM users WHERE id=$1", user, reason["reason"])
	f.check("SELECT NOT EXISTS(SELECT FROM user_sessions WHERE user_id=$1 AND revoked_at IS NULL)", user)
	items := f.call("GET", path+"/allocations", nil, "", 200, "")["items"].([]any)
	if len(items) != 2 {
		f.Fatal("missing allocations")
	}
	for _, row := range items {
		a := row.(object)
		if a["status"] != "revoking" || a["revoked_at"] == nil || a["allocated_by"] != f.id || a["revoke_reason"] != reason["reason"] {
			f.Fatal("incorrect reclaim")
		}
	}
	f.check("SELECT count(*)=1 FROM audit_logs WHERE action='user.disable' AND resource_id=$1 AND result='success'", user)
	disabled := f.call("POST", path+"/disable", object{"reason": "different"}, "", 200, "")
	if disabled["disabled_reason"] != reason["reason"] {
		f.Fatal("repeat disable changed reason")
	}
	enabled := f.call("POST", path+"/enable", nil, "", 200, "")
	repeated := f.call("POST", path+"/enable", nil, "", 200, "")
	if enabled["version"] != repeated["version"] {
		f.Fatal("repeat enable changed version")
	}
	for _, action := range []string{"user.disable", "user.enable"} {
		f.check(`SELECT count(*)=1 FROM audit_logs WHERE action=$2 AND resource_id=$1 AND result='success'
        AND after->'unchanged'='true'::jsonb AND before=after-'unchanged'`, user, action)
	}
	s2 = f.session(user, two)
	f.call("POST", path+"/force-logout", nil, "", 204, "")
	f.check("SELECT revoked_at IS NOT NULL FROM user_sessions WHERE id=$1", s2)
}

func pagination(f fixture) {
	var ids []string
	for i := range 5 {
		id := newID()
		ids = append(ids, id)
		f.exec("INSERT INTO users(id,username,password_hash) VALUES($1,$2,'fixture')", id, fmt.Sprintf("page%d", i))
	}
	base := "/users?q=page&status=active&page_size=2"
	first := f.call("GET", base, nil, "", 200, "")
	items := first["items"].([]any)
	if len(items) != 2 || items[0].(object)["id"] != ids[4] || items[1].(object)["id"] != ids[3] {
		f.Fatal("unexpected first page")
	}
	f.exec("DELETE FROM users WHERE id=$1", ids[3])
	f.exec("INSERT INTO users(id,username,password_hash) VALUES($1,'page_new','fixture')", newID())
	second := f.call("GET", base+"&cursor="+first["next_cursor"].(string), nil, "", 200, "")
	third := f.call("GET", base+"&cursor="+second["next_cursor"].(string), nil, "", 200, "")
	var got []string
	for _, p := range []object{second, third} {
		for _, u := range p["items"].([]any) {
			got = append(got, u.(object)["id"].(string))
		}
	}
	if !reflect.DeepEqual(got, []string{ids[2], ids[1], ids[0]}) || third["next_cursor"] != nil {
		f.Fatal("cursor omitted or repeated an existing row")
	}
	f.call("GET", base+"&cursor=junk", nil, "", 400, "VALIDATION_FAILED")
}

func readOnly(f fixture) {
	f = f.admin("auditor")
	id := newID()
	routes := [][2]string{{"POST", "/users"}, {"PATCH", "/users/" + id}}
	for _, action := range []string{"disable", "enable", "reset-password", "force-logout"} {
		routes = append(routes, [2]string{"POST", "/users/" + id + "/" + action})
	}
	for _, action := range []string{"disable", "enable", "unbind"} {
		routes = append(routes, [2]string{"POST", "/devices/" + id + "/" + action})
	}
	for i, route := range routes {
		f.call(route[0], route[1], nil, "", 403, "PERMISSION_DENIED")
		f.check("SELECT count(*)=$2 FROM audit_logs WHERE actor_id=$1 AND result='failure'", f.id, i+1)
	}
}

// Only the schema features used by these response objects and lists are needed
// to check their required fields and nesting against the tracked OpenAPI file.
type responseShape struct {
	Ref        string                   `yaml:"$ref"`
	Required   []string                 `yaml:"required"`
	Properties map[string]responseShape `yaml:"properties"`
	Items      *responseShape           `yaml:"items"`
}
type operation struct {
	Permission string `yaml:"x-permission"`
	Responses  map[string]struct {
		Content map[string]struct {
			Schema responseShape `yaml:"schema"`
		} `yaml:"content"`
	} `yaml:"responses"`
}
type userContract struct {
	Paths   map[string]map[string]operation
	Schemas map[string]responseShape
}

func readUserContract(t *testing.T) *userContract {
	t.Helper()
	raw, err := os.ReadFile("../../../../packages/contracts/openapi/admin-v1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths      map[string]map[string]yaml.RawMessage `yaml:"paths"`
		Components struct {
			Schemas map[string]responseShape `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err = yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	result := &userContract{Paths: map[string]map[string]operation{}, Schemas: spec.Components.Schemas}
	for path, ops := range spec.Paths {
		if !(path == "/users" || path == "/devices" || strings.HasPrefix(path, "/users/") || strings.HasPrefix(path, "/devices/")) {
			continue
		}
		result.Paths[path] = map[string]operation{}
		for method, data := range ops {
			if method == "parameters" {
				continue
			}
			var op operation
			if err = yaml.Unmarshal(data, &op); err != nil {
				t.Fatal(err)
			}
			result.Paths[path][method] = op
		}
	}
	return result
}

func (c *userContract) checkShape(t *testing.T, s responseShape, value any) {
	t.Helper()
	if s.Ref != "" {
		shape, ok := c.Schemas[strings.TrimPrefix(s.Ref, "#/components/schemas/")]
		if !ok {
			t.Fatalf("unknown schema %s", s.Ref)
		}
		s = shape
	}
	if s.Properties != nil {
		o, ok := value.(object)
		if !ok {
			t.Fatal("expected an object")
		}
		for _, field := range s.Required {
			if _, ok := o[field]; !ok {
				t.Fatalf("missing response field %s", field)
			}
		}
		for field, v := range o {
			child, ok := s.Properties[field]
			if !ok {
				t.Fatalf("unexpected response field %s", field)
			}
			c.checkShape(t, child, v)
		}
	}
	if s.Items != nil {
		items, ok := value.([]any)
		if !ok {
			t.Fatal("expected an array")
		}
		for _, v := range items {
			c.checkShape(t, *s.Items, v)
		}
	}
}

func TestRegisteredRoutesMatchUsersAndDevicesContract(t *testing.T) {
	spec := readUserContract(t)
	count := 0
	for _, ops := range spec.Paths {
		count += len(ops)
	}
	seen := map[string]bool{}
	registerRoutes(func(method, path, permission string, status int, _ auth.Handler) {
		path = strings.ReplaceAll(path, ":id", "{id}")
		op := spec.Paths[path][strings.ToLower(method)]
		if _, ok := op.Responses[strconv.Itoa(status)]; !ok || op.Permission != permission {
			t.Errorf("contract mismatch for %s %s (%s, %d)", method, path, permission, status)
		}
		seen[method+" "+path] = true
	})
	router := gin.New()
	Register(router, &auth.Service{})
	mounted := map[string]bool{}
	for _, r := range router.Routes() {
		mounted[r.Method+" "+strings.ReplaceAll(strings.TrimPrefix(r.Path, "/admin/v1"), ":id", "{id}")] = true
	}
	if !reflect.DeepEqual(seen, mounted) {
		t.Fatal("mounted routes differ from registered operations")
	}
	if len(seen) != count || count == 0 {
		t.Fatalf("registered %d operations, expected %d", len(seen), count)
	}
}
