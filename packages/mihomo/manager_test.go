package mihomo

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

func kernelOptions(t *testing.T) Options {
	t.Helper()
	path := os.Getenv("AINM_KERNEL")
	if path == "" {
		var err error
		path, err = Unpack(context.Background(), "", t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
	}
	digest, err := fileDigest(path)
	if err != nil {
		t.Fatal(err)
	}
	return Options{DataDir: t.TempDir(), Binary: path, SHA256: digest}
}

func testConfig() Config {
	n := Node{Protocol: "http", Server: "127.0.0.1", Port: 12345}
	return Config{Mode: "rule", Allocations: []Allocation{{"first", n}, {"second", n}}, Selected: "second", DNS: DNS{"fake-ip", []string{"127.0.0.1:5353"}}, APIHosts: []string{"api.test", "127.0.0.1", "::1"}, ProbeHost: "probe.test", Rules: []Rule{{"IP-CIDR", "203.0.113.0/24", "REJECT"}}}
}

func TestArchive(t *testing.T) {
	cache := t.TempDir()
	dir := filepath.Join(cache, Version)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, archiveName()), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if _, err := Unpack(context.Background(), cache, out); err == nil || !strings.Contains(err.Error(), "SHA256 mismatch") {
		t.Fatalf("corrupt archive: %v", err)
	}
	files, err := os.ReadDir(out)
	if len(files) != 0 || err != nil {
		t.Fatal("partial executable", err)
	}
	if _, err := Unpack(context.Background(), "", out); err != nil {
		t.Fatal(err)
	}
}

func TestGeneration(t *testing.T) {
	c := testConfig()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ssKey := base64.StdEncoding.EncodeToString(make([]byte, 16))
	variants := []Node{
		{Protocol: "vmess", Transport: Transport{Network: "ws", WSHost: "ws.test", WSPath: "/ws", Security: "tls"}},
		{Protocol: "vless", Transport: Transport{Network: "grpc", GRPCServiceName: "service", Security: "reality", SNI: "grpc.test", RealityPublicKey: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), RealityShortID: "abcd"}},
		{Protocol: "trojan", Transport: Transport{Security: "tls"}},
		{Protocol: "shadowsocks", Transport: Transport{Cipher: "aes-128-gcm"}},
		{Protocol: "shadowsocks", Transport: Transport{Cipher: "2022-blake3-aes-128-gcm"}, Credential: Credential{Password: ssKey + ":" + ssKey}},
		{Protocol: "socks5"}, {Protocol: "http"},
	}
	for i, n := range variants {
		n.Server = "127.0.0.1"
		n.Port = 12345
		if n.Credential.Password == "" {
			n.Credential.Password = "generation-test"
		}
		n.Credential.UUID = "4decc0ee-ad17-472a-ae74-0cf66a31bef3"
		c.Allocations = append(c.Allocations, Allocation{ID: n.Protocol + "-" + string(rune('a'+i)), Node: n})
	}
	o := kernelOptions(t)
	m, err := StartBinary(context.Background(), o, c)
	if err != nil {
		t.Fatal(err)
	}
	defer stopManager(t, m)
	raw, err := os.ReadFile(m.active)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]json.RawMessage
	if err = json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"proxy-providers", "rule-providers", "external-ui", "script", "external-controller", "external-controller-tls"} {
		if _, ok := config[key]; ok {
			t.Fatal(key)
		}
	}
	if strings.Contains(string(raw), "://") || !strings.Contains(string(raw), `"support-x25519mlkem768":true`) {
		t.Fatal("unexpected generated transport")
	}
	var groups []struct {
		Type    string
		Proxies []string
	}
	if err = json.Unmarshal(config["proxy-groups"], &groups); err != nil || len(groups) != 1 || groups[0].Type != "select" || groups[0].Proxies[0] != c.Selected {
		t.Fatal("group selection", err)
	}
	var dns struct {
		Listen       string
		Mode         string `json:"enhanced-mode"`
		RespectRules bool   `json:"respect-rules"`
		IPv6         bool
		Servers      []string `json:"nameserver"`
		ProxyServers []string `json:"proxy-server-nameserver"`
	}
	if err = json.Unmarshal(config["dns"], &dns); err != nil {
		t.Fatal(err)
	}
	if !dns.RespectRules || dns.IPv6 || dns.Mode != "fake-ip" || dns.Listen != m.DNSAddress() || !reflect.DeepEqual(c.DNS.Nameservers, dns.Servers) || !reflect.DeepEqual(dns.Servers, dns.ProxyServers) {
		t.Fatal("wrong generated DNS settings")
	}
	var rules []string
	if err = json.Unmarshal(config["rules"], &rules); err != nil {
		t.Fatal(err)
	}
	want := []string{"DOMAIN,api.test,DIRECT", "IP-CIDR,127.0.0.1/32,DIRECT,no-resolve", "IP-CIDR6,::1/128,DIRECT,no-resolve", "IP-CIDR,10.0.0.0/8,DIRECT,no-resolve", "IP-CIDR,172.16.0.0/12,DIRECT,no-resolve", "IP-CIDR,192.168.0.0/16,DIRECT,no-resolve", "IP-CIDR,127.0.0.0/8,DIRECT,no-resolve", "IP-CIDR,169.254.0.0/16,DIRECT,no-resolve", "IP-CIDR6,fc00::/7,DIRECT,no-resolve", "IP-CIDR6,fe80::/10,DIRECT,no-resolve", "DOMAIN,probe.test,PROXY", "IP-CIDR,203.0.113.0/24,REJECT,no-resolve", "MATCH,PROXY"}
	if !reflect.DeepEqual(want, rules) {
		t.Errorf("rules %q", rules)
	}
	stat, err := os.Stat(m.active)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && stat.Mode().Perm() != 0600 {
		t.Fatal(stat.Mode())
	}
	c.Rules = []Rule{{"GEOIP", "CN", "DIRECT"}}
	if _, err := Generate(c); !errors.Is(err, ErrConfigGenerate) {
		t.Fatal("accepted GEOIP")
	}
}

func stopManager(t *testing.T, m *Manager) {
	t.Helper()
	if err := m.Stop(); err != nil {
		t.Error(err)
	}
}
func assertSelected(t *testing.T, m *Manager, group, id string) {
	t.Helper()
	var state struct{ Now string }
	if err := m.request(context.Background(), "GET", "/proxies/"+group, nil, &state); err != nil || state.Now != id {
		t.Fatalf("%s selected %q want %q: %v", group, state.Now, id, err)
	}
}

type testClock struct {
	mu     sync.Mutex
	now    time.Time
	timers chan *testTimer
}
type testTimer struct {
	delay time.Duration
	ch    chan time.Time
}

func (t *testTimer) C() <-chan time.Time { return t.ch }
func (t *testTimer) Stop() bool          { return true }
func (c *testClock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *testClock) NewTimer(d time.Duration) port.Timer {
	t := &testTimer{d, make(chan time.Time, 1)}
	c.timers <- t
	return t
}
func (c *testClock) advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}
func next[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case item := <-ch:
		return item
	case <-time.After(12 * time.Second):
		t.Fatal("timeout waiting for kernel")
		var zero T
		return zero
	}
}
func kill(t *testing.T, pid int) {
	t.Helper()
	p, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Release()
	if err = p.Kill(); err != nil {
		t.Fatal(err)
	}
}

// Check both the committed file and the real kernel. Requiring exactly one
// GLOBAL member also detects an implicit DIRECT-first group that a controller
// PUT might have repaired before this observation.
func assertInitialGlobal(t *testing.T, m *Manager, selected string) {
	t.Helper()
	raw, err := os.ReadFile(m.active)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Groups []struct {
			Name, Type string
			Proxies    []string
		} `json:"proxy-groups"`
	}
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var global, allocations []string
	for _, g := range doc.Groups {
		if g.Type != "select" {
			t.Fatalf("unexpected group type %s", g.Type)
		}
		switch g.Name {
		case "GLOBAL":
			global = g.Proxies
		case Group:
			allocations = g.Proxies
		}
	}
	if !reflect.DeepEqual(global, []string{Group}) || len(allocations) == 0 || allocations[0] != selected {
		t.Fatalf("staged GLOBAL=%v, allocation order=%v", global, allocations)
	}
	var live struct {
		Now string
		All []string
	}
	if err = m.request(context.Background(), "GET", "/proxies/GLOBAL", nil, &live); err != nil {
		t.Fatal(err)
	}
	if live.Now != Group || !reflect.DeepEqual(live.All, []string{Group}) {
		t.Fatalf("kernel GLOBAL=%+v", live)
	}
	assertSelected(t, m, Group, selected)
}

// No Select call is made in this lifecycle. Global readiness only reads
// the kernel's selectors, so every observation is the kernel's own default.
func TestGlobalInitialSelection(t *testing.T) {
	ctx := context.Background()
	c := testConfig()
	c.Mode = "global"
	o := kernelOptions(t)
	clock := &testClock{now: time.Unix(123456, 0), timers: make(chan *testTimer, 1)}
	o.Clock = clock
	restarted := make(chan Event, 1)
	o.Notify = func(e Event) {
		if e.Kind == "restarted" {
			restarted <- e
		}
	}
	m, err := StartBinary(ctx, o, c)
	if err != nil {
		t.Fatal(err)
	}
	defer stopManager(t, m)
	assertInitialGlobal(t, m, c.Selected)

	pid := m.PID()
	kill(t, pid)
	timer := next(t, clock.timers)
	timer.ch <- clock.advance(timer.delay)
	e := next(t, restarted)
	if e.PID == pid || e.PID != m.PID() {
		t.Fatalf("unexpected restarted PID %d", e.PID)
	}
	assertInitialGlobal(t, m, c.Selected)

	c.Selected = "first"
	if err = m.Reload(ctx, c); err != nil {
		t.Fatal(err)
	}
	if m.PID() != e.PID {
		t.Fatal("reload replaced the kernel")
	}
	assertInitialGlobal(t, m, c.Selected)
}

func TestSupervision(t *testing.T) {
	ctx := context.Background()
	o := kernelOptions(t)
	// Only the private copy is modified, after the child has exited.
	src, err := os.Open(o.Binary)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.OpenFile(filepath.Join(t.TempDir(), filepath.Base(o.Binary)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	if err = dst.Close(); err != nil {
		t.Fatal(err)
	}
	o.Binary = dst.Name()
	events := make(chan Event, 24)
	o.Notify = func(e Event) { events <- e }
	clock := &testClock{now: time.Unix(123456, 0), timers: make(chan *testTimer, 8)}
	o.Clock = clock
	o.Restart = &RestartPolicy{MaxAttempts: 1, Backoff: []time.Duration{3 * time.Second}, Window: time.Minute}
	c := testConfig()
	c.Mode = "global"
	m, err := StartBinary(ctx, o, c)
	if err != nil {
		t.Fatal(err)
	}
	defer stopManager(t, m)
	event := func(kind string) Event {
		t.Helper()
		e := next(t, events)
		if e.Kind != kind {
			t.Fatalf("got %s want %s", e.Kind, kind)
		}
		return e
	}
	started := event("started")
	if started.PID != m.PID() || started.Binary != o.Binary || started.ConfigPath != m.active {
		t.Fatal("missing process metadata")
	}
	mixed, dns := m.MixedAddress(), m.DNSAddress()
	assertSelected(t, m, Group, c.Selected)
	assertSelected(t, m, "GLOBAL", Group)
	if err = m.Select(ctx, "first"); err != nil {
		t.Fatal(err)
	}
	event("config-applied")
	c.Selected = ""
	c.DNS.EnhancedMode = "redir-host"
	if err = m.Reload(ctx, c); err != nil {
		t.Fatal(err)
	}
	applied := event("config-applied")
	assertSelected(t, m, Group, "first")
	assertSelected(t, m, "GLOBAL", Group)
	if _, err = os.Stat(started.ConfigPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("old file remains")
	}
	invalid := testConfig()
	invalid.Allocations[0].Node = Node{Protocol: "shadowsocks", Server: "127.0.0.1", Port: 12345, Transport: Transport{Cipher: "invalid"}}
	if err = m.Reload(ctx, invalid); err == nil || !strings.Contains(err.Error(), "mihomo -t") {
		t.Fatalf("invalid candidate: %v", err)
	}
	assertSelected(t, m, Group, "first")
	if m.PID() != started.PID {
		t.Fatal("reload replaced child")
	}
	for i := 0; i < 2; i++ {
		if i == 1 {
			clock.advance(2 * time.Minute)
		}
		kill(t, m.PID())
		event("exited")
		event("restarting")
		timer := next(t, clock.timers)
		if timer.delay != 3*time.Second {
			t.Fatal(timer.delay)
		}
		timer.ch <- clock.advance(timer.delay)
		e := event("started")
		event("restarted")
		if e.Attempt != 1 || e.PID == started.PID || e.ConfigPath != applied.ConfigPath || e.Binary != o.Binary {
			t.Fatal("restart metadata")
		}
		assertSelected(t, m, Group, "first")
		assertSelected(t, m, "GLOBAL", Group)
	}
	if mixed != m.MixedAddress() || dns != m.DNSAddress() {
		t.Fatal("listener endpoints changed")
	}
	kill(t, m.PID())
	event("exited")
	event("exhausted")
	stopManager(t, m)
	if _, err = os.Stat(m.dir); !os.IsNotExist(err) {
		t.Fatal("runtime files remain")
	}
	c.Selected = "first"
	m, err = StartBinary(ctx, o, c)
	if err != nil {
		t.Fatal(err)
	}
	defer stopManager(t, m)
	event("started")
	kill(t, m.PID())
	event("exited")
	event("restarting")
	if err = os.WriteFile(o.Binary, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	timer := next(t, clock.timers)
	timer.ch <- clock.advance(timer.delay)
	exhausted := event("exhausted")
	if exhausted.Err == nil || !strings.Contains(exhausted.Err.Error(), "SHA256 mismatch") || m.PID() != 0 {
		t.Fatal("restart did not reject executable digest")
	}
	if _, err = StartBinary(ctx, o, testConfig()); err == nil || !strings.Contains(err.Error(), "SHA256 mismatch") {
		t.Fatal("first start accepted altered executable")
	}
}

// A valid candidate reaches the controller, but the active mode fails the
// readiness check. Roll back both mode and selection in the same PID.
func TestRollbackAfterApply(t *testing.T) {
	ctx := context.Background()
	c := testConfig()
	m, err := StartBinary(ctx, kernelOptions(t), c)
	if err != nil {
		t.Fatal(err)
	}
	defer stopManager(t, m)
	original, pid := m.active, m.PID()
	c.Mode = "direct"
	c.MixedPort = m.cfg.MixedPort
	c.DNSPort = m.cfg.DNSPort
	candidate, err := Generate(c)
	if err != nil {
		t.Fatal(err)
	}
	// The candidate file requests direct, while the readiness check expects global.
	candidate.mode = "global"
	m.mu.Lock()
	err = m.replace(ctx, candidate)
	m.mu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "configuration pending") {
		t.Fatal("candidate readiness unexpectedly passed", err)
	}
	var state struct{ Mode string }
	if err = m.request(ctx, "GET", "/configs", nil, &state); err != nil || !strings.EqualFold(state.Mode, "rule") {
		t.Fatal("did not restore rule mode", err)
	}
	assertSelected(t, m, Group, c.Selected)
	if m.PID() != pid || m.active != original {
		t.Fatal("failed candidate became active")
	}
	paths, err := filepath.Glob(filepath.Join(m.dir, "config-*.json"))
	if err != nil || !reflect.DeepEqual(paths, []string{original}) {
		t.Fatal("uncommitted config remains", err)
	}
}

// Exercise redir-host against another real local kernel. Both A queries
// should yield the address allocated by the upstream kernel's fake-IP pool.
func TestDNSNameserverWithPort(t *testing.T) {
	ctx := context.Background()
	c := testConfig()
	o := kernelOptions(t)
	upstream, err := StartBinary(ctx, o, c)
	if err != nil {
		t.Fatal(err)
	}
	defer stopManager(t, upstream)
	c.DNS = DNS{"redir-host", []string{upstream.DNSAddress()}}
	downstream, err := StartBinary(ctx, o, c)
	if err != nil {
		t.Fatal(err)
	}
	defer stopManager(t, downstream)
	first, err := upstream.QueryDNS(ctx, "nameserver-port.test", "A")
	if err != nil || len(first) != 1 {
		t.Fatal("upstream A query", err)
	}
	second, err := downstream.QueryDNS(ctx, "nameserver-port.test", "A")
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatal("redir-host did not use the configured port", err)
	}
}
