package backend_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Exercise the deployment entry points, including the first initialization of
// an empty volume. Each run has a project-specific subnet and an ephemeral loopback port.
func TestComposeStartup(t *testing.T) {
	dir := t.TempDir()
	stack, err := filepath.Abs("../../deploy/compose")
	check(t, err)
	name := "anm-test-" + uuid.NewString()

	secrets := filepath.Join(dir, "secrets")
	t.Setenv("SECRETS_DIR", secrets)
	t.Setenv("CLIENT_API_DOMAIN", "api.localhost")
	t.Setenv("PROBE_DOMAIN", "probe.localhost")
	t.Setenv("ADMIN_DOMAIN", ":80")
	t.Setenv("ADMIN_DIST", dir+"/web")
	t.Setenv("ANM_DB_NAME", "anm")
	t.Setenv("PRE_MIGRATION_KEEP", "2")
	check(t, os.Mkdir(dir+"/web", 0700))
	initCmd := func() *exec.Cmd { return exec.CommandContext(t.Context(), "sh", filepath.Join(stack, "init.sh")) }
	check(t, initCmd().Run())
	if initCmd().Run() == nil {
		t.Fatal("init overwrote existing directory")
	}
	docker := func(args ...string) string {
		t.Helper()
		return dockerOutput(t, t.Context(), args...)
	}
	cleanup := func(args ...string) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput(); err != nil {
			t.Errorf("docker cleanup: %v\n%s", err, out)
		}
	}
	// Keep the production IPAM configuration. Vary only its addresses so
	// concurrent projects can use the same compose.yaml on a shared daemon.
	seed := uuid.New()
	network := fmt.Sprintf("10.%d.%d.", seed[0], seed[1])
	block := int(seed[2] & 0xf0)
	t.Setenv("EDGE_SUBNET", fmt.Sprintf("%s%d/28", network, block))
	t.Setenv("CADDY_IP", fmt.Sprintf("%s%d", network, block+2))
	t.Setenv("API_IP", fmt.Sprintf("%s%d", network, block+3))
	t.Setenv("PROBE_IP", fmt.Sprintf("%s%d", network, block+4))
	overlay := filepath.Join(dir, "compose.test.yaml")
	check(t, os.WriteFile(overlay, []byte(`services:
  caddy:
    environment:
      CLIENT_API_DOMAIN: http://api.localhost
      PROBE_DOMAIN: http://probe.localhost
    ports: !override ["127.0.0.1::80"]
`), 0600))
	prefix := []string{"compose", "-p", name, "-f", filepath.Join(stack, "compose.yaml"), "-f", overlay}
	compose := func(args ...string) string { t.Helper(); return docker(append(prefix, args...)...) }
	t.Cleanup(func() { cleanup(append(prefix, "down", "--volumes", "--remove-orphans", "--rmi", "local")...) })
	compose("config", "--quiet")
	compose("up", "--build", "-d")
	id := func(service string) string { return compose("ps", "-aq", service) }
	if exit := docker("inspect", "-f", "{{.State.Status}} {{.State.ExitCode}}", id("migrate")); exit != "exited 0" {
		t.Fatal("migration", exit)
	}
	if health := docker("inspect", "-f", "{{.State.Health.Status}}", id("api")); health != "healthy" {
		t.Fatal("API health", health)
	}
	if uid := compose("exec", "-T", "api", "awk", "/^Uid:/ {print $2, $3}", "/proc/1/status"); uid != "65532 65532" {
		t.Fatal("API process UID", uid)
	}
	roles := compose("exec", "-T", "postgres", "psql", "-XAt", "-U", "postgres", "-d", "anm", "-c",
		`SELECT EXISTS(SELECT FROM pg_roles WHERE rolname='anm_app' AND NOT rolcanlogin) AND EXISTS(SELECT FROM pg_roles WHERE rolname='anm_service' AND rolcanlogin AND NOT rolsuper) AND pg_has_role('anm_service','anm_app','MEMBER')`)
	if roles != "t" {
		t.Fatal("missing initialized service roles", roles)
	}
	if ports := docker("port", id("postgres")); ports != "" {
		t.Fatal("published database port", ports)
	}
	addr := compose("port", "caddy", "80")
	client := &http.Client{Timeout: 3 * time.Second}
	checkProxy := func() {
		t.Helper()
		var health struct{ Status, Version string }
		var res *http.Response
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
			res, err = client.Get("http://" + addr + "/healthz")
			if err == nil && res.StatusCode == 200 {
				break
			}
			if res != nil {
				res.Body.Close()
			}
			time.Sleep(200 * time.Millisecond)
		}
		check(t, err)
		if res == nil || res.StatusCode != 200 {
			t.Fatal("proxied health unavailable")
		}
		check(t, json.NewDecoder(res.Body).Decode(&health))
		res.Body.Close()
		if health.Status != "ok" || health.Version == "" {
			t.Fatal("proxied health", health)
		}
	}
	checkProxy()
	for _, tc := range []struct{ host, path, key string }{{"api.localhost", "/client/v1/signing-keys", "keys"}, {"probe.localhost", "/", "ip"}} {
		req, err := http.NewRequest("GET", "http://"+addr+tc.path, nil)
		check(t, err)
		req.Host = tc.host
		req.Header.Set("X-Forwarded-For", "192.0.2.70")
		resp, err := client.Do(req)
		check(t, err)
		var data map[string]any
		err = json.NewDecoder(resp.Body).Decode(&data)
		resp.Body.Close()
		check(t, err)
		if resp.StatusCode != 200 || data[tc.key] == nil || data[tc.key] == "192.0.2.70" {
			t.Fatalf("Caddy route for %s: %d", tc.host, resp.StatusCode)
		}
	}
	api := id("api")
	for _, service := range []string{"postgres", "api", "caddy"} {
		if policy := docker("inspect", "-f", "{{.HostConfig.RestartPolicy.Name}}", id(service)); policy != "unless-stopped" {
			t.Fatalf("%s restart policy = %q", service, policy)
		}
	}
	restarts := func() int {
		n, err := strconv.Atoi(docker("inspect", "-f", "{{.RestartCount}}", api))
		check(t, err)
		return n
	}
	before := restarts()
	// The Go runtime exits on SIGQUIT. Signal the service itself so Docker
	// observes a process failure rather than an operator stopping the container.
	compose("exec", "-T", "api", "sh", "-c", "kill -QUIT 1")
	for deadline := time.Now().Add(time.Minute); ; {
		if restarts() > before && docker("inspect", "-f", "{{.State.Health.Status}}", api) == "healthy" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("API did not restart and become healthy")
		}
		time.Sleep(250 * time.Millisecond)
	}
	checkProxy()
	res, err := client.Get("http://" + addr + "/admin/v1/auth/me")
	check(t, err)
	defer res.Body.Close()
	var failure struct {
		Error struct {
			Code, Message string
			RequestID     string `json:"request_id"`
		}
	}
	check(t, json.NewDecoder(res.Body).Decode(&failure))
	if res.StatusCode != 401 || failure.Error.Code != "UNAUTHENTICATED" || failure.Error.Message == "" || failure.Error.RequestID == "" || res.Header.Get("X-Request-ID") != failure.Error.RequestID {
		t.Fatal("unexpected unauthenticated response", res.Status, failure)
	}
	if res.Header.Get("X-Frame-Options") != "DENY" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatal("missing Caddy security headers")
	}
	compose("exec", "-T", "backup", "bash", "-ec", `for i in {1..30}; do compgen -G '/backups/daily-*.dump.gpg' >/dev/null && break; sleep 1; done
 for kind in daily pre-migration; do files=(/backups/"$kind"-*.dump.gpg); test -s "${files[0]}"; done`)
	archives := func() []string {
		return strings.Fields(compose("exec", "-T", "backup", "sh", "-ec", "ls -1 /backups/pre-migration-*.dump.gpg"))
	}
	original := archives()
	if len(original) != 1 {
		t.Fatalf("initial archives = %v", original)
	}
	compose("run", "--rm", "--no-deps", "migrate")
	next := archives()
	if len(next) != 2 || !slices.Contains(next, original[0]) {
		t.Fatalf("second migration archives = %v", next)
	}
	second := next[0]
	if second == original[0] {
		second = next[1]
	}
	compose("run", "--rm", "--no-deps", "migrate")
	last := archives()
	if len(last) != 2 || slices.Contains(last, original[0]) || !slices.Contains(last, second) {
		t.Fatalf("unexpected retained archives %v after %v", last, next)
	}
	compose("exec", "-T", "backup", "sh", "-ec", "test -s /backups/daily-*.dump.gpg")
}
