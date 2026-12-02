package backend_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"os"
	"os/exec"
	"path/filepath"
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
	t.Setenv("ADMIN_DOMAIN", ":80")
	t.Setenv("ADMIN_DIST", dir+"/web")
	t.Setenv("ANM_DB_NAME", "anm")
	check(t, os.Mkdir(dir+"/web", 0700))
	initCmd := func() *exec.Cmd { return exec.CommandContext(t.Context(), "sh", filepath.Join(stack, "init.sh")) }
	check(t, initCmd().Run())
	if initCmd().Run() == nil {
		t.Fatal("init overwrote existing directory")
	}
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %s: %v\n%s", args[0], err, out)
		}
		return strings.TrimSpace(string(out))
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
	overlay := filepath.Join(dir, "compose.test.yaml")
	check(t, os.WriteFile(overlay, []byte(`services:
  caddy:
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
	res, err = client.Get("http://" + addr + "/admin/v1/auth/me")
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
}
