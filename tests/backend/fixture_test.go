package backend_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jumpsre/ainm/services/api/xui"
)

type panelRelease struct {
	version, image string
}

var panel342 = panelRelease{"3.4.2", "ghcr.io/mhsanaei/3x-ui@sha256:329688a8b48a3979044db4162425935642137ecfba325e83bb811ae4b2800beb"}
var panel312 = panelRelease{"3.12.0", "ghcr.io/mhsanaei/3x-ui@sha256:5c7afa4188dcc2220b3f8a19993b0a8c8f9ff1804803259d3dad2595bc7c9ed5"}

func panelMatrix(t *testing.T, run func(*testing.T, panelRelease)) {
	t.Helper()
	for _, release := range []panelRelease{panel342, panel312} {
		t.Run(release.version, func(t *testing.T) { run(t, release) })
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func nonce(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func docker(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return dockerOutput(t, ctx, args...)
}

func dockerOutput(t *testing.T, ctx context.Context, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(ctx, "docker", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		if args[0] == "exec" {
			t.Fatalf("docker exec: %v", err)
		}
		t.Fatalf("docker %s: %v: %s", args[0], err, stderr.String())
	}
	return strings.TrimSpace(string(b))
}

type fixture struct {
	release         panelRelease
	id, base, admin string
	ports           [2]string
	inbounds        [2]int
	p               *xui.Panel
}

func (f *fixture) logOnFailure(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		if t.Failed() {
			f.logTail(t)
		}
	})
}

func (f *fixture) logTail(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "logs", "--tail", "200", f.id).CombinedOutput()
	t.Logf("docker logs --tail 200 %s (%v)\n%s", f.id, err, out)
}

func (f *fixture) syncToken(t *testing.T) string {
	t.Helper()
	if f.release == panel342 {
		return f.admin
	}
	return f.token(t, "node-sync")
}

func (f *fixture) token(t *testing.T, scope string) string {
	t.Helper()
	args := []string{"exec", f.id, "/app/x-ui", "setting", "-getApiToken"}
	if f.release == panel342 {
		if scope != "admin" {
			t.Fatal("3.4.x only issues unscoped admin tokens")
		}
	} else {
		args = append(args, "-tokenName", "m0-"+scope, "-tokenScope", scope)
	}
	out := docker(t, args...)
	for _, line := range strings.Split(out, "\n") {
		if s, ok := strings.CutPrefix(strings.TrimSpace(line), "apiToken:"); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	t.Fatalf("no %s token returned", scope)
	return ""
}
func (f *fixture) address(t *testing.T, port int) string {
	addr := docker(t, "port", f.id, fmt.Sprintf("%d/tcp", port))
	if !strings.HasPrefix(addr, "127.0.0.1:") || strings.Contains(addr, "\n") {
		t.Fatalf("unexpected port binding %q", addr)
	}
	return addr
}

type response struct {
	Success *bool
	Msg     string
	Obj     json.RawMessage
}

func (f *fixture) request(t *testing.T, token, method, path string, body any) (int, response) {
	t.Helper()
	var r io.Reader
	contentType := "application/json"
	if form, ok := body.(url.Values); ok {
		contentType = "application/x-www-form-urlencoded"
		r = strings.NewReader(form.Encode())
	} else if body != nil {
		b, e := json.Marshal(body)
		check(t, e)
		r = bytes.NewReader(b)
	}
	req, e := http.NewRequest(method, f.base+"/panel/api/"+path, r)
	check(t, e)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	client := http.Client{Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	check(t, e)
	defer res.Body.Close()
	var v response
	if res.StatusCode != http.StatusNotFound && res.StatusCode != http.StatusUnauthorized {
		check(t, json.NewDecoder(res.Body).Decode(&v))
		if v.Success == nil {
			t.Fatal("missing success flag")
		}
	}
	return res.StatusCode, v
}
func (f *fixture) setupRequest(t *testing.T, path string, body any) json.RawMessage {
	t.Helper()
	code, v := f.request(t, f.admin, "POST", path, body)
	if code != 200 || v.Success == nil || !*v.Success {
		t.Fatalf("%s: HTTP %d: %s", path, code, v.Msg)
	}
	return v.Obj
}

type restartMode int

const (
	panelDefault restartMode = iota
	restartDisabled
)

func buildEchoOrigin(t *testing.T, release panelRelease) string {
	t.Helper()
	args := []string{"image", "inspect", "--format", "{{.Architecture}}", release.image}
	archBytes, err := exec.CommandContext(t.Context(), "docker", args...).Output()
	var arch string
	if err == nil {
		arch = strings.TrimSpace(string(archBytes))
		t.Logf("reusing local %s image %s", release.version, release.image)
	} else {
		docker(t, "pull", release.image)
		arch = docker(t, args...)
	}
	binary := filepath.Join(t.TempDir(), "echo-origin")
	build := exec.Command("go", "build", "-o", binary, "./testdata/echo")
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	if b, e := build.CombinedOutput(); e != nil {
		t.Fatalf("build echo origin: %v: %s", e, b)
	}
	return binary
}

func startPanel(t *testing.T, mode restartMode, binary string, release panelRelease) *fixture {
	t.Helper()
	// Initialize credentials before the panel starts listening. No host mounts.
	const boot = `set -eu
if [ -f /tmp/panel.sql ]; then
  /app/x-ui migrate-db -restore /tmp/panel.sql -out /etc/x-ui/x-ui.db
fi
/app/x-ui setting -username m0-admin -password "$(cat /proc/sys/kernel/random/uuid)" -port 2053 -webBasePath / | grep -F "Username and password updated successfully" >/dev/null
/tmp/echo-origin &
exec /app/DockerEntrypoint.sh`
	// The daemon may create the container even if the CLI times out before returning its ID.
	f := &fixture{release: release, id: "ainm-test-panel-" + nonce(16)}
	t.Cleanup(func() { docker(t, "rm", "-fv", f.id) })
	docker(t, "create", "--name", f.id, "--entrypoint", "/bin/sh", "-e", "XUI_ENABLE_FAIL2BAN=false", "-p", "127.0.0.1::2053", "-p", "127.0.0.1::21001", "-p", "127.0.0.1::21002", release.image, "-ec", boot)
	f.logOnFailure(t)
	docker(t, "cp", binary, f.id+":/tmp/echo-origin")
	if release != panel342 {
		seedPath := "testdata/panel.sql"
		if mode == restartDisabled {
			seed, err := os.ReadFile(seedPath)
			check(t, err)
			seed = append(seed, "INSERT INTO settings(key,value) VALUES ('restartXrayOnClientDisable','false');\n"...)
			seedPath = filepath.Join(t.TempDir(), "panel.sql")
			check(t, os.WriteFile(seedPath, seed, 0600))
		}
		docker(t, "cp", seedPath, f.id+":/tmp/panel.sql")
	}
	docker(t, "start", f.id)
	f.base = "http://" + f.address(t, 2053)
	for i := range f.ports {
		f.ports[i] = f.address(t, 21001+i)
	}
	// Wait for the web listener before issuing CLI tokens against the new DB.
	h := http.Client{Timeout: time.Second}
	deadline := time.Now().Add(45 * time.Second)
	for {
		r, e := h.Get(f.base + "/")
		if e == nil {
			r.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("panel readiness: %v", e)
		}
		time.Sleep(200 * time.Millisecond)
	}
	f.admin = f.token(t, "admin")
	var e error
	f.p, e = xui.New(f.base, f.admin)
	check(t, e)
	// 3.4.2 starts listening before its background sampler publishes the
	// first server/status object. Wait for the connector to read that object.
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	for {
		_, err := f.p.Status(ctx)
		if err == nil {
			break
		}
		if release != panel342 || !errors.Is(err, xui.ErrResponse) {
			t.Fatalf("reading initial panel status: %v", err)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("panel did not publish initial status: %v", err)
		case <-time.After(250 * time.Millisecond):
		}
	}
	if release != panel342 && release != panel312 {
		return f
	} // Only status and bearer authentication are needed from older releases.
	if release == panel342 {
		configureFreshPanel(t, f, mode)
	}
	var settings struct {
		Restart *bool `json:"restartXrayOnClientDisable"`
	}
	check(t, json.Unmarshal(f.setupRequest(t, "setting/all", nil), &settings))
	if settings.Restart == nil {
		t.Fatal("setting/all omitted restartXrayOnClientDisable")
	}
	if *settings.Restart != (mode == panelDefault) {
		t.Fatalf("restartXrayOnClientDisable=%t, want %t", *settings.Restart, mode == panelDefault)
	}
	return f
}

// Retain the fresh panel's native stats and policy configuration. Its default
// routing blocks loopback, so restrict proxy egress to the test echo server.
func configureFreshPanel(t *testing.T, f *fixture, mode restartMode) {
	t.Helper()
	var wrapper string
	check(t, json.Unmarshal(f.setupRequest(t, "xray/", nil), &wrapper))
	var config struct {
		Template map[string]json.RawMessage `json:"xraySetting"`
	}
	check(t, json.Unmarshal([]byte(wrapper), &config))
	if config.Template == nil {
		t.Fatal("panel omitted Xray template")
	}
	config.Template["routing"] = json.RawMessage(`{"rules":[
		{"type":"field","inboundTag":["api"],"outboundTag":"api"},
		{"type":"field","ip":["127.0.0.1"],"port":"18080","outboundTag":"direct"},
		{"type":"field","network":"tcp,udp","outboundTag":"blocked"}
	]}`)
	template, err := json.Marshal(config.Template)
	check(t, err)
	f.setupRequest(t, "xray/update", url.Values{"xraySetting": {string(template)}})
	if mode == restartDisabled {
		var settings map[string]json.RawMessage
		check(t, json.Unmarshal(f.setupRequest(t, "setting/all", nil), &settings))
		settings["restartXrayOnClientDisable"] = json.RawMessage("false")
		f.setupRequest(t, "setting/update", settings)
	}
}

func start(t *testing.T, mode restartMode, release panelRelease) *fixture {
	t.Helper()
	f := startPanel(t, mode, buildEchoOrigin(t, release), release)
	for i := range f.ports {
		f.setupRequest(t, "inbounds/add", map[string]any{
			"enable": true, "remark": fmt.Sprintf("m0-%d", i), "port": 21001 + i, "protocol": "vless",
			"settings":       map[string]any{"clients": []any{}, "decryption": "none"},
			"streamSettings": map[string]string{"network": "tcp", "security": "none"},
			"sniffing":       map[string]bool{"enabled": false},
		})
	}
	rows, e := f.p.Inbounds(context.Background())
	check(t, e)
	if len(rows) != 2 {
		t.Fatalf("synced %d inbounds, want 2", len(rows))
	}
	for _, r := range rows {
		i := r.Port - 21001
		if i < 0 || i > 1 || r.ID <= 0 || f.inbounds[i] != 0 || r.Protocol != "vless" || r.Remark != fmt.Sprintf("m0-%d", i) || !r.Enable || string(r.Settings["decryption"]) != `"none"` {
			t.Fatalf("unexpected inbound id=%d port=%d", r.ID, r.Port)
		}
		f.inbounds[i] = r.ID
	}
	t.Logf("已同步两个 VLESS 入站 %v；restartXrayOnClientDisable=%t", f.inbounds, mode == panelDefault)
	return f
}
