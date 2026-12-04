//go:build stack

// The stack's own check: before any client code relies on it, it shows that
// the fixture is true. A user signs in through the client API (tunnelled
// from the development machine), the configuration bundle verifies with the
// published key, and a plain Mihomo kernel on this machine, given each of
// the user's allocations in turn, carries a request to the probe whose
// answer is that allocation's expected egress (and, for the decoy, is not).
package stackfix

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestStack(t *testing.T) {
	f := Load(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// The published signing keys are the fixture's.
	var published struct {
		Keys []SigningKey `json:"keys"`
	}
	clientCall(t, ctx, f, http.MethodGet, "/signing-keys", "", nil, &published, http.StatusOK)
	if len(published.Keys) == 0 || published.Keys[0] != f.SigningKeys[0] {
		t.Fatalf("published keys %+v, fixture %+v", published.Keys, f.SigningKeys)
	}

	// Sign in as u1 with a new device; the initial password must change.
	u := f.User(t, "u1")
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var login struct {
		AccessToken string `json:"access_token"`
		DeviceID    string `json:"device_id"`
		User        struct {
			MustChangePassword bool `json:"must_change_password"`
		} `json:"user"`
	}
	clientCall(t, ctx, f, http.MethodPost, "/auth/login", "", map[string]any{
		"login": u.Username, "password": u.Password, "remember": false,
		"device": map[string]any{"install_id": newUUID(), "public_key": base64.RawURLEncoding.EncodeToString(pub), "name": "stack self-test", "os": "linux", "arch": runtime.GOARCH, "client_version": "stack"},
	}, &login, http.StatusOK)
	if !login.User.MustChangePassword {
		t.Fatal("the prepared user does not have to change the initial password")
	}
	clientCall(t, ctx, f, http.MethodPost, "/auth/password", login.AccessToken, map[string]string{"current_password": u.Password, "new_password": "Stack-" + newUUID()}, nil, http.StatusNoContent)

	// The bundle verifies with the published key and holds the fixture's allocations.
	var bundle struct {
		Payload   string `json:"payload"`
		Signature string `json:"signature"`
		KID       string `json:"kid"`
	}
	clientCall(t, ctx, f, http.MethodGet, "/config", login.AccessToken, nil, &bundle, http.StatusOK)
	raw, err := base64.RawURLEncoding.DecodeString(bundle.Payload)
	if err != nil {
		t.Fatal(err)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(bundle.Signature)
	key, _ := base64.RawURLEncoding.DecodeString(f.SigningKeys[0].PublicKey)
	if bundle.KID != f.SigningKeys[0].KID || !ed25519.Verify(key, raw, sig) {
		t.Fatal("the bundle does not verify with the fixture's signing key")
	}
	var payload struct {
		DeviceID    string `json:"device_id"`
		Allocations []struct {
			AllocationID string `json:"allocation_id"`
			IP           struct {
				Address string `json:"address"`
			} `json:"ip"`
			Node struct {
				Protocol   string `json:"protocol"`
				Server     string `json:"server"`
				Port       int    `json:"port"`
				Credential struct {
					UUID string `json:"uuid"`
				} `json:"credential"`
			} `json:"node"`
		} `json:"allocations"`
		ControlPlane struct {
			ProbeHost string `json:"probe_host"`
		} `json:"control_plane"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.DeviceID != login.DeviceID || payload.ControlPlane.ProbeHost != f.ProbeHost {
		t.Fatalf("payload device %s probe host %s", payload.DeviceID, payload.ControlPlane.ProbeHost)
	}
	var probe struct {
		EgressURL string `json:"egress_url"`
		ProbeHost string `json:"probe_host"`
	}
	clientCall(t, ctx, f, http.MethodGet, "/probe/config", login.AccessToken, nil, &probe, http.StatusOK)
	if probe.EgressURL != f.ProbeURL || probe.ProbeHost != f.ProbeHost {
		t.Fatalf("probe config %+v", probe)
	}

	// The kernel is the pinned one.
	kernel, err := os.ReadFile(f.Kernel.Path)
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(kernel); hex.EncodeToString(sum[:]) != f.Kernel.SHA256 {
		t.Fatal("the kernel's SHA-256 is not the fixture's")
	}

	// The probe is not reachable directly from this machine: only through a node.
	direct := &http.Client{Timeout: 5 * time.Second}
	if res, err := direct.Get(f.ProbeURL); err == nil {
		res.Body.Close()
		t.Fatalf("the probe answered without a proxy (%d)", res.StatusCode)
	}

	for _, want := range u.Allocations {
		var found bool
		for _, a := range payload.Allocations {
			if a.AllocationID != want.ID {
				continue
			}
			found = true
			if a.IP.Address != want.ExpectedEgress || a.Node.Protocol != want.Protocol || a.Node.Server != "127.0.0.1" {
				t.Fatalf("allocation %s in the bundle: %+v", want.Role, a)
			}
			got := egressThrough(t, f, a.Node.Protocol, a.Node.Server, a.Node.Port, a.Node.Credential.UUID)
			if (got == want.ExpectedEgress) != want.EgressMatches {
				t.Fatalf("allocation %s: egress %s, expected %s (should match: %v)", want.Role, got, want.ExpectedEgress, want.EgressMatches)
			}
			t.Logf("allocation %s (%s): egress %s, expected %s", want.Role, want.Protocol, got, want.ExpectedEgress)
		}
		if !found {
			t.Fatalf("allocation %s is not in the bundle", want.Role)
		}
	}

	// The admin's session works: the user's allocations as the console sees them.
	var allocations struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	f.AdminClient().Must(t, http.MethodGet, "/users/"+u.ID+"/allocations", nil, &allocations, http.StatusOK)
	if len(allocations.Items) != len(u.Allocations) {
		t.Fatalf("the admin sees %d allocations of u1, the fixture %d", len(allocations.Items), len(u.Allocations))
	}
}

// egressThrough starts the kernel with a single node and asks the probe
// through its local port; it returns the address the probe saw.
func egressThrough(t *testing.T, f *Fixture, protocol, server string, port int, uuid string) string {
	t.Helper()
	dir := t.TempDir()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mixed := l.Addr().(*net.TCPAddr).Port
	l.Close()
	node := map[string]any{"name": "node", "type": protocol, "server": server, "port": port, "uuid": uuid, "network": "tcp", "udp": false}
	if protocol == "vmess" {
		node["alterId"] = 0
		node["cipher"] = "auto"
	}
	config, _ := json.Marshal(map[string]any{
		"mixed-port": mixed, "bind-address": "127.0.0.1", "allow-lan": false, "mode": "rule", "log-level": "warning", "ipv6": false,
		"proxies": []any{node}, "rules": []string{"MATCH,node"},
	})
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, config, 0o600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	cmd := exec.Command(f.Kernel.Path, "-d", dir, "-f", path)
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	proxy, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixed))
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	var last error
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		res, err := client.Get(f.ProbeURL)
		if err != nil {
			last = err
			continue
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		var egress struct {
			IP string `json:"ip"`
		}
		if res.StatusCode != http.StatusOK || json.Unmarshal(body, &egress) != nil {
			t.Fatalf("probe: %d %s", res.StatusCode, body)
		}
		return egress.IP
	}
	t.Fatalf("no answer from the probe through %s %s:%d: %v\nkernel output:\n%s", protocol, server, port, last, output.String())
	return ""
}

func clientCall(t *testing.T, ctx context.Context, f *Fixture, method, path, token string, body, out any, want int) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(f.APIURL, "/")+"/client/v1"+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		t.Fatalf("%s %s: %d, want %d: %s", method, path, res.StatusCode, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return formatUUID(b)
}
