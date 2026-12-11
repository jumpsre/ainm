package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/config"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
	"github.com/jumpsre/ainm/services/api/testutil/testpg"
	"golang.org/x/crypto/argon2"
)

func TestServeRequiresValidMasterKey(t *testing.T) {
	t.Setenv("ANM_DATABASE_URL", "postgres://localhost/test")
	path := filepath.Join(t.TempDir(), "key")
	t.Setenv("ANM_MASTER_KEY_FILE", path)
	for _, tc := range []struct{ name, contents, message string }{
		{"missing", "", "cannot read ANM_MASTER_KEY_FILE"},
		{"length", "YWJj", "master key must contain 32 bytes"},
		{"encoding", "%@", "invalid base64 master key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.contents != "" {
				if err := os.WriteFile(path, []byte(tc.contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := run(t.Context(), []string{"serve"}, io.Discard); err == nil || err.Error() != tc.message {
				t.Fatalf("unexpected startup result: %v", err)
			}
		})
	}
}

func execSQL(t *testing.T, p *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := p.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresLifecycle(t *testing.T) {
	instance := testpg.Start(t)
	ctx := t.Context()
	owner, err := db.Open(ctx, instance.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	t.Setenv("ANM_DATABASE_URL", instance.URL)
	migrate := func(dir string) {
		t.Helper()
		if err := run(ctx, []string{"migrate", dir}, io.Discard); err != nil {
			t.Fatalf("migrate %s: %v", dir, err)
		}
	}
	tables := func() []string {
		rows, err := owner.Query(ctx, "SELECT tablename FROM pg_tables WHERE schemaname='public' ORDER BY tablename")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var list []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			list = append(list, name)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return list
	}
	expected := strings.Fields("admin_recovery_codes admin_roles admin_sessions admins audit_logs config_versions devices idempotency_keys ip_allocations ip_resources login_logs nodes panels policies proxy_credentials roles schema_migrations settings user_sessions users")
	allTables := append(slices.Clone(expected), "client_signing_keys", "rotated_refresh_tokens", "refresh_challenges")
	slices.Sort(allTables)
	checkAuditIndexes := func(want []string) {
		t.Helper()
		var names []string
		err := owner.QueryRow(ctx, `SELECT ARRAY(
			SELECT indexname::text FROM pg_indexes WHERE schemaname='public' AND tablename='audit_logs'
			AND indexname IN ('audit_logs_request_id','audit_logs_resource_id') ORDER BY indexname
		)`).Scan(&names)
		if err != nil || !slices.Equal(names, want) {
			t.Fatalf("audit ID indexes: got %v, want %v, err=%v", names, want, err)
		}
	}
	checkClientStep := func() {
		t.Helper()
		checkAuditIndexes([]string{"audit_logs_request_id", "audit_logs_resource_id"})
		migrate("down")
		checkAuditIndexes(nil)
		withEvents := append(slices.Clone(allTables), "client_events")
		slices.Sort(withEvents)
		if got := tables(); !slices.Equal(got, withEvents) {
			t.Fatalf("client events migration: %v", got)
		}
		migrate("down")
		if got := tables(); !slices.Equal(got, allTables) {
			t.Fatalf("client identity migration: %v", got)
		}
		migrate("down")
	}
	migrate("up")
	migrate("down")
	checkAuditIndexes(nil)
	migrate("up")
	migrate("up")
	checkClientStep()
	if got := tables(); !slices.Equal(got, expected) {
		t.Fatalf("tables after up: %v", got)
	}
	migrate("down")
	var hasSyncSeq bool
	err = owner.QueryRow(ctx, `SELECT EXISTS (SELECT FROM information_schema.columns
 WHERE table_schema='public' AND table_name='panels' AND column_name='sync_seq')`).Scan(&hasSyncSeq)
	if err != nil || hasSyncSeq {
		t.Fatalf("sync_seq after rollback: exists=%t, err=%v", hasSyncSeq, err)
	}
	for _, count := range []int{len(expected), len(expected) - 1, len(expected) - 1, len(expected) - 1, 14, 10, 0} {
		migrate("down")
		if got := tables(); len(got) != count {
			t.Fatalf("down: expected %d tables, got %v", count, got)
		}
	}
	migrate("up")
	checkClientStep()
	if got := tables(); !slices.Equal(got, expected) {
		t.Fatalf("tables after re-up: %v", got)
	}
	migrate("up")
	// Use a real non-owner login with only membership in the app role.
	password := rand.Text()
	execSQL(t, owner, "CREATE ROLE test_service LOGIN PASSWORD '"+password+"' IN ROLE anm_app")
	appURL, err := url.Parse(instance.URL)
	if err != nil {
		t.Fatal(err)
	}
	appURL.User = url.UserPassword("test_service", password)
	t.Setenv("ANM_DATABASE_URL", appURL.String())
	app, err := db.OpenApp(ctx, appURL.String())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	t.Run("CreateSuperadmin", func(t *testing.T) { testBootstrap(t, app) })
	t.Run("AuditIsAppendOnly", func(t *testing.T) {
		for _, query := range []string{"UPDATE audit_logs SET result='failure'", "DELETE FROM audit_logs", "TRUNCATE audit_logs"} {
			_, err := app.Exec(ctx, query)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
				t.Fatalf("expected permission denied for %s: %v", query, err)
			}
		}
	})
	t.Run("ExclusiveIndex", func(t *testing.T) { testExclusiveIndex(t, app) })
	t.Run("Health", func(t *testing.T) {
		router, err := httpx.Router(app, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/healthz", "/admin/v1/healthz"} {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			var health struct{ Status, Version string }
			if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil || health.Status != "ok" || health.Version == "" || w.Code != 200 {
				t.Fatalf("health: %d %s", w.Code, w.Body)
			}
		}
		instance.Stop(t)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
		var result struct {
			Error struct {
				Code, Message string
				RequestID     string `json:"request_id"`
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if w.Code != 503 || result.Error.Code != "SERVICE_UNAVAILABLE" || result.Error.Message == "" || uuid.Validate(result.Error.RequestID) != nil || result.Error.RequestID != w.Header().Get(httpx.RequestIDHeader) {
			t.Fatalf("unhealthy: %d %s", w.Code, w.Body)
		}
	})
}

func testBootstrap(t *testing.T, app *pgxpool.Pool) {
	ctx := t.Context()
	var out bytes.Buffer
	args := []string{"admin", "create-superadmin", "--username", "first.admin"}
	if err := run(ctx, args, &out); err != nil {
		t.Fatal(err)
	}
	password := strings.TrimSpace(out.String())
	if len(password) < 10 {
		t.Fatal("missing generated password")
	}
	var hash string
	var mustChange bool
	err := app.QueryRow(ctx, `SELECT a.password_hash,a.must_change_password FROM admins a
 JOIN admin_roles ar ON ar.admin_id=a.id JOIN roles r ON r.id=ar.role_id WHERE a.username='first.admin' AND r.name='super_admin'`).Scan(&hash, &mustChange)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(hash, "$")
	if !mustChange || len(parts) != 6 || strings.Join(parts[:4], "$") != "$argon2id$v=19$m=65536,t=3,p=1" {
		t.Fatal("incorrect bootstrap password policy")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		t.Fatal(err)
	}
	derived := argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
	if parts[5] != base64.RawStdEncoding.EncodeToString(derived) {
		t.Fatal("printed password does not match stored hash")
	}
	out.Reset()
	if err := run(ctx, []string{"admin", "create-superadmin", "--username", "another"}, &out); !errors.Is(err, auth.ErrSuperadminExists) || out.Len() != 0 {
		t.Fatalf("duplicate bootstrap: %v", err)
	}
	var row string
	if err := app.QueryRow(ctx, "SELECT to_jsonb(a)::text FROM audit_logs a WHERE action='admin.create_superadmin'").Scan(&row); err != nil || strings.Contains(row, password) || strings.Contains(row, hash) {
		t.Fatal("bootstrap audit missing or contains password material")
	}
}

func testExclusiveIndex(t *testing.T, app *pgxpool.Pool) {
	id := func() uuid.UUID { return uuid.Must(uuid.NewV7()) }
	node, ip, alice, bob, first, second := id(), id(), id(), id(), id(), id()
	execSQL(t, app, "INSERT INTO users(id,username,password_hash) VALUES ($1,'alice','unused'),($2,'bob','unused')", alice, bob)
	execSQL(t, app, "INSERT INTO nodes(id,name,protocol,server_address,server_port) VALUES ($1,'node','trojan','example.test',443)", node)
	execSQL(t, app, "INSERT INTO ip_resources(id,node_id,address) VALUES ($1,$2,'192.0.2.1')", ip, node)
	execSQL(t, app, "INSERT INTO proxy_credentials(id,node_id,label,secret_enc) VALUES ($1,$3,'first','test'),($2,$3,'second','test')", first, second, node)
	insert := `INSERT INTO ip_allocations(id,user_id,ip_id,node_id,credential_id,status,allocated_by)
 VALUES ($1,$2,$3,$4,$5,$6,(SELECT id FROM admins WHERE username='first.admin'))`
	alloc := id()
	execSQL(t, app, insert, alloc, alice, ip, node, first, "pending")
	for _, status := range []string{"pending", "active", "revoking"} {
		execSQL(t, app, "UPDATE ip_allocations SET status=$1 WHERE id=$2", status, alloc)
		_, err := app.Exec(t.Context(), insert, id(), bob, ip, node, second, "active")
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != "uq_alloc_exclusive" {
			t.Fatalf("conflict while %s: %v", status, err)
		}
	}
	execSQL(t, app, "UPDATE ip_allocations SET status='revoked' WHERE id=$1", alloc)
	execSQL(t, app, insert, id(), bob, ip, node, second, "active")
}

func TestAdminRouteContract(t *testing.T) {
	raw, err := os.ReadFile("../../../../packages/contracts/openapi/admin-v1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Info  struct{ Version string }              `yaml:"info"`
		Paths map[string]map[string]yaml.RawMessage `yaml:"paths"`
	}
	if err = yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Info.Version != "1.3.0-m2c" {
		t.Fatalf("unexpected contract version %q", spec.Info.Version)
	}
	router, err := apiRouter(nil, config.Service{})
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]bool{}
	for _, r := range router.Routes() {
		path, admin := strings.CutPrefix(r.Path, "/admin/v1")
		if admin {
			parts := strings.Split(path, "/")
			for i, part := range parts {
				if name, ok := strings.CutPrefix(part, ":"); ok {
					parts[i] = "{" + name + "}"
				}
			}
			routes[r.Method+" "+strings.Join(parts, "/")] = true
		}
	}
	for path, methods := range spec.Paths {
		for method := range methods {
			if method == "parameters" {
				continue
			}
			key := strings.ToUpper(method) + " " + path
			if !routes[key] {
				t.Errorf("missing route %s", key)
			}
			delete(routes, key)
		}
	}
	for route := range routes {
		t.Errorf("undocumented admin route %s", route)
	}
}
