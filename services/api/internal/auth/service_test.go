package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jumpsre/ainm/services/api/internal/config"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
	"github.com/jumpsre/ainm/services/api/internal/secret"
	"github.com/jumpsre/ainm/services/api/testutil/testpg"
	"github.com/pquerna/otp/totp"
)

func TestProgressiveDelayByAccountAndAddress(t *testing.T) {
	var l limiter
	now := time.Now()
	base := l.failure("admin", "192.0.2.1", now)
	otherIP := l.failure("ADMIN", "192.0.2.2", now)
	sharedIP := l.failure("other", "192.0.2.2", now)
	if base <= 0 || otherIP <= base || sharedIP <= base {
		t.Fatal("failed attempts must increase delay independently on either dimension")
	}
	for i := 0; i < 100; i++ {
		if d := l.failure("admin", "192.0.2.1", now); d > 2*time.Second {
			t.Fatal("delay exceeded bounded backoff")
		}
	}
	if d := l.failure("admin", "192.0.2.1", now.Add(time.Hour)); d != base {
		t.Fatal("stale penalties persisted")
	}
}

func TestCredentialDeadlineSurvivesDisconnectAndBoundsWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		router, err := httpx.Router(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		var service Service
		router.POST("/check", func(c *gin.Context) {
			r := &Request{Context: c.Request.Context(), C: c, loginName: "admin"}
			if err := service.limits.begin(r); err != nil {
				c.Status(408)
				return
			}
			c.Status(200)
		})
		const ip = "192.0.2.1"
		now := time.Now()
		for i := 0; i < 6; i++ {
			service.limits.failure("admin", ip, now)
		}
		admission := func(ctx context.Context) int {
			req := httptest.NewRequestWithContext(ctx, "POST", "/check", nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			return w.Code
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan int, 1)
		go func() { done <- admission(ctx) }()
		synctest.Wait()
		cancel()
		if <-done != 408 {
			t.Fatal("disconnected request reached credential verification")
		}
		if got := service.limits.deadline("admin", ip); !got.Equal(now.Add(maxCredentialDelay)) {
			t.Fatal("disconnect changed the stored deadline")
		}
		go func() { done <- admission(t.Context()) }()
		synctest.Wait()
		for range 15 {
			time.Sleep(100 * time.Millisecond)
			service.limits.failure("admin", ip, time.Now())
		}
		select {
		case <-done:
			t.Fatal("verification ran before the deadline")
		default:
		}
		if <-done != 200 || time.Since(now) != maxCredentialDelay {
			t.Fatal("later failures extended the admitted request's wait")
		}
		service.limits.success("admin")
		if !service.limits.deadline("other", ip).After(time.Now()) {
			t.Fatal("account success cleared shared IP penalty")
		}
	})
}

type browser struct {
	t           *testing.T
	router      http.Handler
	cookies     map[string]*http.Cookie
	csrf, media string
}

func newBrowser(t *testing.T, router http.Handler) *browser {
	return &browser{t: t, router: router, cookies: map[string]*http.Cookie{}, media: "application/json"}
}
func (b *browser) clone() *browser {
	c := newBrowser(b.t, b.router)
	for k, v := range b.cookies {
		c.cookies[k] = v
	}
	c.csrf = b.csrf
	return c
}

type object = map[string]any

func (b *browser) call(method, path string, data any, status int, code string) object {
	b.t.Helper()
	var payload []byte
	if data != nil {
		var err error
		payload, err = json.Marshal(data)
		if err != nil {
			b.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "/admin/v1"+path, bytes.NewReader(payload))
	if b.media != "" && data != nil {
		req.Header.Set("Content-Type", b.media)
	}
	req.Header.Set("X-CSRF-Token", b.csrf)
	for _, v := range b.cookies {
		req.AddCookie(v)
	}
	w := httptest.NewRecorder()
	b.router.ServeHTTP(w, req)
	if w.Code != status {
		b.t.Fatalf("%s %s returned %d, expected %d (request %s)", method, path, w.Code, status, w.Header().Get(httpx.RequestIDHeader))
	}
	for _, v := range w.Result().Cookies() {
		if !v.HttpOnly || !v.Secure || v.SameSite != http.SameSiteStrictMode {
			b.t.Fatalf("%s cookie lacks security attributes", v.Name)
		}
		if v.MaxAge < 0 {
			delete(b.cookies, v.Name)
		} else {
			b.cookies[v.Name] = v
		}
	}
	var response object
	if status != 204 {
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			b.t.Fatal(err)
		}
	}
	if code != "" {
		e := response["error"].(map[string]any)
		if e["code"] != code || e["request_id"] != w.Header().Get(httpx.RequestIDHeader) {
			b.t.Fatalf("%s returned an unexpected error code or request id", path)
		}
	}
	return response
}
func (b *browser) login(name, password, next string) {
	b.t.Helper()
	reply := b.call("POST", "/auth/login", object{"username": name, "password": password}, 200, "")
	if reply["next"] != next || b.cookies[preCookie] == nil || b.cookies[sessionCookie] != nil || len(reply) != 1 {
		b.t.Fatal("password step issued an unexpected credential or stage")
	}
}

type identity struct {
	id, secret, code string
	recovery         []string
}

func (b *browser) enroll(name, initial, password string, now time.Time) identity {
	b.t.Helper()
	b.login(name, initial, "password_change")
	b.call("GET", "/auth/me", nil, 401, "UNAUTHENTICATED")
	b.call("POST", "/auth/totp/setup", nil, 401, "UNAUTHENTICATED")
	stale := b.clone()
	next := b.call("POST", "/auth/password/initial", object{"new_password": password}, 200, "")
	if next["next"] != "totp_setup" {
		b.t.Fatal("missing enrollment step")
	}
	stale.call("POST", "/auth/password/initial", object{"new_password": password}, 401, "UNAUTHENTICATED")
	b.call("GET", "/admins", nil, 401, "UNAUTHENTICATED")
	b.call("POST", "/auth/recovery", object{"code": "not-a-code"}, 401, "UNAUTHENTICATED")
	b.media = "text/plain"
	b.call("POST", "/auth/totp/setup", object{}, 400, "VALIDATION_FAILED")
	b.media = "application/json"
	setup := b.call("POST", "/auth/totp/setup", nil, 200, "")
	key := setup["secret"].(string)
	code, err := totp.GenerateCode(key, now)
	if err != nil {
		b.t.Fatal(err)
	}
	reply := b.call("POST", "/auth/totp/confirm", object{"code": code}, 200, "")
	session := reply["session"].(object)
	b.csrf = session["csrf_token"].(string)
	if b.cookies[preCookie] != nil || b.cookies[sessionCookie] == nil || len(b.csrf) < 20 {
		b.t.Fatal("incorrect cookie transition")
	}
	info := b.call("GET", "/auth/me", nil, 200, "")
	if !reflect.DeepEqual(info, session) {
		b.t.Fatal("confirmed session differs from /me")
	}
	result := identity{id: session["admin"].(object)["id"].(string), secret: key, code: code}
	for _, v := range reply["recovery_codes"].([]any) {
		result.recovery = append(result.recovery, v.(string))
	}
	if len(result.recovery) != 8 {
		b.t.Fatal("incorrect number of recovery codes")
	}
	return result
}

func TestAdminAuthenticationAndManagement(t *testing.T) {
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
	envelope, err := secret.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	router, err := httpx.Router(pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	service := Register(router, pool, config.Service{Secrets: envelope, CookieSecure: true})
	now := time.Now().UTC()
	service.now = func() time.Time { return now }
	initial, err := CreateSuperadmin(ctx, pool, "admin")
	if err != nil {
		t.Fatal(err)
	}
	password := rand.Text()
	b := newBrowser(t, router)
	b.media = "application/x-www-form-urlencoded"
	b.call("POST", "/auth/login", object{"username": "admin", "password": initial}, 400, "VALIDATION_FAILED")
	b.media = "application/json"
	b.call("POST", "/auth/login", object{"username": "admin", "password": initial, "unknown": true}, 400, "VALIDATION_FAILED")
	var failures []object
	for i, name := range []string{"unknown", "admin", "admin"} {
		started := time.Now()
		reply := b.call("POST", "/auth/login", object{"username": name, "password": "wrong"}, 401, "INVALID_CREDENTIALS")
		e := reply["error"].(object)
		if time.Since(started) < 50*time.Millisecond<<i {
			t.Fatal("failed login returned before progressive delay elapsed")
		}
		delete(e, "request_id")
		failures = append(failures, e)
	}
	if !reflect.DeepEqual(failures[0], failures[1]) {
		t.Fatal("password errors disclose account existence")
	}
	checkConcurrentLogin(t, router, service, initial)
	root := b.enroll("admin", initial, password, now)
	other := newBrowser(t, router)
	other.login("admin", password, "totp")
	other.call("POST", "/auth/totp", object{"code": root.code}, 401, "TOTP_INVALID")
	pre := other.clone()
	reply := other.call("POST", "/auth/recovery", object{"code": root.recovery[0]}, 200, "")
	other.csrf = reply["csrf_token"].(string)
	pre.call("POST", "/auth/recovery", object{"code": root.recovery[1]}, 401, "UNAUTHENTICATED")
	again := newBrowser(t, router)
	again.login("admin", password, "totp")
	again.call("POST", "/auth/recovery", object{"code": root.recovery[0]}, 401, "INVALID_CREDENTIALS")
	now = now.Add(30 * time.Second)
	code, err := totp.GenerateCode(root.secret, now)
	if err != nil {
		t.Fatal(err)
	}
	reply = again.call("POST", "/auth/totp", object{"code": code}, 200, "")
	again.csrf = reply["csrf_token"].(string)
	again.call("POST", "/auth/reauth", object{"totp_code": code}, 401, "TOTP_INVALID")
	// The server rechecks both the session and the CSRF binding on every write.
	for _, token := range []string{"", "wrong", other.csrf} {
		bad := b.clone()
		bad.csrf = token
		bad.call("POST", "/auth/logout", nil, 403, "CSRF_FAILED")
	}
	items := other.call("GET", "/auth/sessions", nil, 200, "")["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("expected three authenticated sessions, got %d", len(items))
	}
	var current string
	for _, item := range items {
		row := item.(object)
		if row["current"] == true {
			current = row["id"].(string)
		}
	}
	if current == "" {
		t.Fatal("current session absent")
	}
	b.call("DELETE", "/auth/sessions/"+current, nil, 204, "")
	other.call("GET", "/auth/me", nil, 401, "UNAUTHENTICATED")
	checkRouteGuards(t, b, nil, root.id)
	create := object{"username": "operator", "roles": []string{"ops_admin"}}
	b.call("POST", "/admins", create, 403, "REAUTH_REQUIRED")
	now = now.Add(30 * time.Second)
	freshCode, err := totp.GenerateCode(root.secret, now)
	if err != nil {
		t.Fatal(err)
	}
	assertCredentialWait(t, service, func() { b.call("POST", "/auth/reauth", object{"totp_code": freshCode}, 204, "") })
	if _, err := pool.Exec(ctx, "UPDATE admin_sessions SET reauthenticated_at=now()-interval '6 minutes' WHERE id=$1", b.sessionID()); err != nil {
		t.Fatal(err)
	}
	b.call("POST", "/admins", create, 403, "REAUTH_REQUIRED")
	b.call("POST", "/auth/reauth", object{"password": password}, 204, "")
	b.call("POST", "/admins/"+root.id+"/disable", nil, 409, "LAST_SUPER_ADMIN")
	b.call("PUT", "/admins/"+root.id+"/roles", object{"roles": []string{"auditor"}}, 409, "LAST_SUPER_ADMIN")
	checkGrants(t, b.call("GET", "/roles", nil, 200, ""))
	created := b.call("POST", "/admins", create, 201, "")
	b.call("POST", "/admins", create, 409, "ALREADY_EXISTS")
	op := newBrowser(t, router)
	opPass := rand.Text()
	operator := op.enroll("operator", created["initial_password"].(string), opPass, now)
	t.Run("DeniedAdminWriteIsAudited", func(t *testing.T) {
		client := op.clone()
		client.t = t
		denied := client.call("POST", "/admins/"+root.id+"/disable", nil, 403, "PERMISSION_DENIED")
		var recorded bool
		err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM audit_logs
            WHERE request_id=$1 AND actor_id=$2 AND resource_type='admin' AND resource_id=$3
            AND action='POST /admin/v1/admins/:id/disable' AND result='failure')`,
			denied["error"].(object)["request_id"], operator.id, root.id).Scan(&recorded)
		if err != nil || !recorded {
			t.Fatalf("missing denied-write audit event: %v", err)
		}
	})
	checkRouteGuards(t, b, op, operator.id)
	op.call("GET", "/admins", nil, 403, "PERMISSION_DENIED")
	op.call("DELETE", "/auth/sessions/"+b.sessionID(), nil, 404, "NOT_FOUND")
	target := "/admins/" + operator.id
	b.call("PUT", target+"/roles", object{"roles": []string{"auditor"}}, 200, "")
	for _, event := range []struct{ action, actor string }{{"auth.totp_confirm", operator.id}, {"auth.totp", root.id}, {"auth.recovery", root.id}, {"admin.set_roles", root.id}} {
		var found bool
		if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM audit_logs WHERE action=$1 AND actor_id=$2 AND result='success')", event.action, event.actor).Scan(&found); err != nil || !found {
			t.Fatalf("missing %s: %v", event.action, err)
		}
	}
	updated := op.call("GET", "/auth/me", nil, 200, "")
	if !slices.Contains(updated["permissions"].([]any), any("audit:export")) {
		t.Fatal("role change not effective on existing session")
	}
	scanStorage(t, pool, envelope, root, password, append([]string{initial, password, opPass, operator.secret, created["initial_password"].(string), b.csrf, b.cookies[sessionCookie].Value}, operator.recovery...))
	b.call("POST", target+"/disable", nil, 200, "")
	op.call("GET", "/auth/me", nil, 401, "UNAUTHENTICATED")
	b.call("POST", target+"/enable", nil, 200, "")
	op.call("GET", "/auth/me", nil, 401, "UNAUTHENTICATED")
	op = newBrowser(t, router)
	op.login("operator", opPass, "totp")
	reply = op.call("POST", "/auth/recovery", object{"code": operator.recovery[0]}, 200, "")
	op.csrf = reply["csrf_token"].(string)
	reset := b.call("POST", target+"/reset-credentials", nil, 200, "")
	op.call("GET", "/auth/me", nil, 401, "UNAUTHENTICATED")
	clean := newBrowser(t, router)
	clean.login("operator", reset["initial_password"].(string), "password_change")
	for _, expiration := range []string{"last_seen_at=now()-interval '31 minutes'", "expires_at=now()-interval '1 second'"} {
		expired := newBrowser(t, router)
		expired.login("admin", password, "totp")
		code := root.recovery[2]
		if strings.HasPrefix(expiration, "expires_at") {
			code = root.recovery[3]
		}
		reply := expired.call("POST", "/auth/recovery", object{"code": code}, 200, "")
		expired.csrf = reply["csrf_token"].(string)
		if _, err := pool.Exec(ctx, "UPDATE admin_sessions SET "+expiration+" WHERE id=$1", expired.sessionID()); err != nil {
			t.Fatal(err)
		}
		expired.call("GET", "/auth/me", nil, 401, "UNAUTHENTICATED")
	}
	old := b.clone()
	assertCredentialWait(t, service, func() {
		b.call("POST", "/auth/password", object{"current_password": password, "new_password": rand.Text()}, 204, "")
	})
	if old.cookies[sessionCookie].Value != b.cookies[sessionCookie].Value || old.call("GET", "/auth/me", nil, 200, "")["csrf_token"] != old.csrf {
		t.Fatal("password change replaced the current session or CSRF token")
	}
	again.call("GET", "/auth/me", nil, 401, "UNAUTHENTICATED")
	// Logout must accept the original CSRF token without refreshing /me.
	b.call("POST", "/auth/logout", nil, 204, "")
	b.call("GET", "/auth/me", nil, 401, "UNAUTHENTICATED")
}
func assertCredentialWait(t *testing.T, s *Service, call func()) {
	t.Helper()
	const ip = "192.0.2.1"
	for range 6 {
		s.limits.failure("admin", ip, time.Now())
	}
	deadline := s.limits.deadline("admin", ip)
	call()
	if time.Now().Before(deadline) {
		t.Fatal("credential accepted before its retry deadline")
	}
}

// Exercise a real rejected password request and its retry with the same
// account and address. Cancel after the failure has installed its deadline.
func checkConcurrentLogin(t *testing.T, router http.Handler, service *Service, password string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, "POST", "/admin/v1/auth/login", strings.NewReader(`{"username":"admin","password":"incorrect"}`))
	req.Header.Set("Content-Type", "application/json")
	stopped := make(chan struct{})
	previous := service.limits.deadline("admin", "192.0.2.1")
	go func() { defer close(stopped); router.ServeHTTP(httptest.NewRecorder(), req) }()
	timeout := time.Now().Add(5 * time.Second)
	for !service.limits.deadline("admin", "192.0.2.1").After(previous) {
		if time.Now().After(timeout) {
			t.Fatal("failure did not install a new admission deadline")
		}
		time.Sleep(time.Millisecond)
	}
	deadline := service.limits.deadline("admin", "192.0.2.1")
	// Start a correct request while the failed one is still serving its delay.
	// Disconnect the failed request while the correct caller is waiting.
	timer := time.AfterFunc(50*time.Millisecond, cancel)
	defer timer.Stop()
	started := time.Now()
	newBrowser(t, router).login("admin", password, "password_change")
	<-stopped
	if time.Now().Before(deadline) || time.Since(started) > maxCredentialDelay+2*time.Second {
		t.Fatal("overlapping correct login did not observe bounded admission delay")
	}
}

func (b *browser) sessionID() string {
	b.t.Helper()
	for _, item := range b.call("GET", "/auth/sessions", nil, 200, "")["items"].([]any) {
		row := item.(object)
		if row["current"] == true {
			return row["id"].(string)
		}
	}
	b.t.Fatal("current session absent")
	return ""
}

// Exercise guards before the handler can inspect a mutation body or act.
func checkRouteGuards(t *testing.T, admin, restricted *browser, id string) {
	t.Helper()
	raw, err := os.ReadFile("../../../../packages/contracts/openapi/admin-v1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]yaml.RawMessage `yaml:"paths"`
	}
	if err = yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	for path, methods := range spec.Paths {
		for method, data := range methods {
			if method == "parameters" {
				continue
			}
			var op struct {
				Tags       []string `yaml:"tags"`
				Permission string   `yaml:"x-permission"`
				Fresh      bool     `yaml:"x-requires-reauth"`
			}
			if err = yaml.Unmarshal(data, &op); err != nil {
				t.Fatal(err)
			}
			if (!slices.Contains(op.Tags, "auth") && !slices.Contains(op.Tags, "admins")) || op.Permission == "none" {
				continue
			}
			target := strings.ReplaceAll(path, "{id}", id)
			method = strings.ToUpper(method)
			if restricted != nil {
				if op.Permission == "admin:manage" {
					restricted.call(method, target, nil, 403, "PERMISSION_DENIED")
				}
				continue
			}
			if method != "GET" {
				noCSRF := admin.clone()
				noCSRF.csrf = ""
				noCSRF.call(method, target, nil, 403, "CSRF_FAILED")
			}
			if op.Fresh {
				admin.call(method, target, nil, 403, "REAUTH_REQUIRED")
			}
		}
	}
}

func checkGrants(t *testing.T, reply object) {
	t.Helper()
	raw, err := os.ReadFile("../../../../packages/contracts/openapi/admin-v1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		RBAC struct {
			Roles  []string            `yaml:"roles"`
			Grants map[string][]string `yaml:"grants"`
		} `yaml:"x-permissions"`
	}
	if err = yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{}
	for _, role := range spec.RBAC.Roles {
		want[role] = []string{}
	}
	for perm, roles := range spec.RBAC.Grants {
		for _, role := range roles {
			want[role] = append(want[role], perm)
		}
	}
	got := map[string][]string{}
	for _, row := range reply["items"].([]any) {
		role := row.(object)
		name := role["name"].(string)
		for _, v := range role["permissions"].([]any) {
			got[name] = append(got[name], v.(string))
		}
		slices.Sort(got[name])
	}
	for role := range want {
		slices.Sort(want[role])
	}
	if len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("role permissions differ from contract: got %v want %v", got, want)
	}
}
func scanStorage(t *testing.T, pool *pgxpool.Pool, envelope *secret.Envelope, root identity, password string, secrets []string) {
	t.Helper()
	ctx := t.Context()
	var hash string
	var cipher []byte
	if err := pool.QueryRow(ctx, "SELECT password_hash,totp_secret_enc FROM admins WHERE id=$1", root.id).Scan(&hash, &cipher); err != nil {
		t.Fatal(err)
	}
	if ok, _ := verifyPassword(hash, password); !ok || !strings.HasPrefix(hash, "$argon2id$") {
		t.Fatal("password storage is not Argon2id")
	}
	plain, err := envelope.Decrypt(uuid.MustParse(root.id), cipher)
	if err != nil || string(plain) != root.secret || bytes.Contains(cipher, plain) {
		t.Fatal("invalid TOTP envelope")
	}
	if _, err := envelope.Decrypt(uuid.New(), cipher); err == nil {
		t.Fatal("TOTP envelope can be moved to another row")
	}
	var codes []string
	if err = pool.QueryRow(ctx, "SELECT array_agg(code_hash) FROM admin_recovery_codes WHERE admin_id=$1", root.id).Scan(&codes); err != nil {
		t.Fatal(err)
	}
	for _, v := range root.recovery {
		if !slices.Contains(codes, recoveryHash(v)) || slices.Contains(codes, v) {
			t.Fatal("recovery code storage is not hashed")
		}
	}
	var success, failed int
	if err = pool.QueryRow(ctx, "SELECT count(*) FILTER(WHERE result='success'),count(*) FILTER(WHERE result='failure') FROM login_logs").Scan(&success, &failed); err != nil || success < 4 || failed < 6 {
		t.Fatalf("missing login records (success %d, failure %d, err %v)", success, failed, err)
	}
	secrets = append(secrets, root.secret, `"`+root.code+`"`)
	secrets = append(secrets, root.recovery...)
	for _, table := range []string{"audit_logs", "login_logs"} {
		var data string
		if err = pool.QueryRow(ctx, "SELECT json_agg(t)::text FROM "+table+" t").Scan(&data); err != nil {
			t.Fatal(err)
		}
		for _, v := range secrets {
			if strings.Contains(data, v) {
				t.Fatalf("credential material in %s", table)
			}
		}
	}
}

func TestAuthAndAdminRoutesMatchContract(t *testing.T) {
	raw, err := os.ReadFile("../../../../packages/contracts/openapi/admin-v1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]yaml.RawMessage `yaml:"paths"`
	}
	if err = yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for path, methods := range spec.Paths {
		for method, data := range methods {
			if method == "parameters" {
				continue
			}
			var op struct {
				Tags []string `yaml:"tags"`
			}
			if err = yaml.Unmarshal(data, &op); err != nil {
				t.Fatal(err)
			}
			if slices.Contains(op.Tags, "auth") || slices.Contains(op.Tags, "admins") {
				want[strings.ToUpper(method)+" /admin/v1"+strings.ReplaceAll(path, "{id}", ":id")] = true
			}
		}
	}
	router, err := httpx.Router(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	Register(router, nil, config.Service{})
	got := map[string]bool{}
	for _, r := range router.Routes() {
		if !strings.HasSuffix(r.Path, "/healthz") {
			got[r.Method+" "+r.Path] = true
		}
	}
	if len(want) == 0 || !reflect.DeepEqual(want, got) {
		t.Fatalf("contract routes %v, registered routes %v", want, got)
	}
}
func TestPasswordVerification(t *testing.T) {
	password := rand.Text()
	hash := HashPassword(password)
	if ok, upgrade := verifyPassword(hash, password); !ok || upgrade {
		t.Fatal("current Argon2id hash failed verification")
	}
	if ok, _ := verifyPassword(hash, password+"1"); ok {
		t.Fatal("incorrect password accepted")
	}
	if strong("Password123") || strong("short") || !strong(password) {
		t.Fatal("password policy mismatch")
	}
}
