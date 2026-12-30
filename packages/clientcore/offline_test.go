package clientcore

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore/internal/client"
	"github.com/jumpsre/ainm/packages/diagnostics"
	"github.com/jumpsre/ainm/packages/mihomo"
)

func testKernel(t *testing.T) port.Kernel {
	t.Helper()
	path := os.Getenv("AINM_KERNEL")
	if path == "" {
		var e error
		path, e = mihomo.Unpack(t.Context(), "", t.TempDir())
		must(t, e)
	}
	file, e := os.Open(path)
	must(t, e)
	defer file.Close()
	h := sha256.New()
	_, e = io.Copy(h, file)
	must(t, e)
	return port.Kernel{Path: path, SHA256: hex.EncodeToString(h.Sum(nil))}
}

// Seed a signed, encrypted remembered bundle. This models an earlier
// successful synchronization without requiring a management server.
func offlineOptions(t *testing.T, kernel port.Kernel, nodeURL, probeURL string, edits ...func(*client.Bundle)) port.Options {
	o := options(t)
	o.Kernel = kernel
	clock := newClock()
	o.Clock = clock
	closed, e := net.Listen("tcp4", "127.0.0.1:0")
	must(t, e)
	o.Server.BaseURL = "http://" + closed.Addr().String()
	must(t, closed.Close())
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	must(t, e)
	h := sha256.Sum256(pub)
	enc := base64.RawURLEncoding
	o.Server.Keys = []port.ServerKey{{KID: "test", PublicKey: enc.EncodeToString(pub), Fingerprint: hex.EncodeToString(h[:])}}
	store, e := client.OpenStore(o.DataDir)
	must(t, e)
	defer store.Close()
	put := func(key string, value any) {
		raw, e := json.Marshal(value)
		must(t, e)
		_, e = store.Exec("INSERT OR REPLACE INTO settings VALUES(?,?)", key, raw)
		must(t, e)
	}
	sess := port.SessionState{User: &port.User{ID: "owner"}, DeviceID: "device", Status: port.SessionSignedIn, Remembered: true}
	put("session", map[string]any{"Server": o.Server.BaseURL, "Session": sess})
	put("probe", client.ProbeConfig{EgressURL: probeURL, ProbeHost: "127.0.0.1"})
	put("lastSync", clock.Now())
	u, e := url.Parse(nodeURL)
	must(t, e)
	portNum, e := strconv.Atoi(u.Port())
	must(t, e)
	b := client.Bundle{Schema: 1, Version: 1, UserID: "owner", DeviceID: "device", IssuedAt: clock.Now(), LeaseExpiresAt: clock.Now().Add(time.Hour)}
	b.Account.Status = "active"
	b.Account.DeviceLimit = 1
	b.Sync.PollSeconds = 60
	b.ControlPlane.APIHosts = []string{"localhost"}
	b.ControlPlane.ProbeHost = "127.0.0.1"
	b.Policy.Mode = "global"
	b.Policy.Rules = []mihomo.Rule{}
	b.Policy.DNS = mihomo.DNS{EnhancedMode: "fake-ip", Nameservers: []string{"127.0.0.1"}}
	b.Policy.Diagnostics.TTLSeconds = 600
	b.Policy.Diagnostics.Critical = []port.DiagKind{port.DiagEgress}
	b.Policy.Reconnect.MaxAttempts = 2
	b.Policy.Reconnect.BackoffSeconds = []int{1, 2}
	a := client.Allocation{ID: "chosen", IP: port.IPInfo{Address: "192.0.2.11", Version: 4}}
	a.Node.ID = "node"
	a.Node.Node = mihomo.Node{Server: u.Hostname(), Port: portNum, Protocol: "http", Transport: mihomo.Transport{Security: "none", Network: "tcp"}}
	b.Allocations = []client.Allocation{a}
	for _, edit := range edits {
		edit(&b)
	}
	payload, e := json.Marshal(b)
	must(t, e)
	raw, e := json.Marshal(map[string]string{"kid": "test", "payload": enc.EncodeToString(payload), "signature": enc.EncodeToString(ed25519.Sign(priv, payload))})
	must(t, e)
	cacheKey := make([]byte, 32)
	_, e = rand.Read(cacheKey)
	must(t, e)
	block, e := aes.NewCipher(cacheKey)
	must(t, e)
	aead, e := cipher.NewGCMWithRandomNonce(block)
	must(t, e)
	_, e = store.Exec("INSERT INTO config_cache VALUES(1,?)", aead.Seal(nil, nil, raw, []byte(o.Server.BaseURL)))
	must(t, e)
	secrets := &testSecrets{values: map[string][]byte{}}
	must(t, secrets.Set(store.InstallID+"/cache", cacheKey))
	must(t, secrets.Set(store.InstallID+"/refresh", []byte("offline-refresh-sentinel")))
	o.Secrets = secrets
	return o
}

// All sockets are loopback. The node accepts CONNECT only to these two
// listeners. Nothing in this test needs external DNS or a public probe.
func localNode(t *testing.T, probe, tlsProbe *httptest.Server) *httptest.Server {
	t.Helper()
	plain := probe.Listener.Addr().String()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" {
			if r.URL.Host != plain {
				http.Error(w, "refused", 403)
				return
			}
			probe.Config.Handler.ServeHTTP(w, r)
			return
		}
		target := r.Host
		switch target {
		case "127.0.0.1:443":
			target = tlsProbe.Listener.Addr().String()
		case plain:
		default:
			http.Error(w, "refused", 403)
			return
		}
		up, e := net.DialTimeout("tcp", target, time.Second)
		if e != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		defer up.Close()
		conn, buf, e := w.(http.Hijacker).Hijack()
		if e != nil {
			return
		}
		defer conn.Close()
		fmt.Fprint(buf, "HTTP/1.1 200 OK\r\n\r\n")
		if buf.Flush() != nil {
			return
		}
		go func() { io.Copy(up, buf); up.Close() }()
		io.Copy(conn, up)
	})
	return httptest.NewServer(handler)
}
func TestOfflineUnreadableProbeAndExpiry(t *testing.T) {
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer probe.Close()
	tlsProbe := httptest.NewTLSServer(http.NotFoundHandler())
	defer tlsProbe.Close()
	node := localNode(t, probe, tlsProbe)
	defer node.Close()
	o := offlineOptions(t, testKernel(t), node.URL, probe.URL)
	c, e := New(o)
	must(t, e)
	defer c.Close()
	must(t, c.Connect(t.Context(), "chosen"))
	s := c.Snapshot()
	if s.Connection.State != port.StateConnected || s.Connection.Egress != nil {
		t.Fatal("unreadable egress interrupted the connection")
	}
	s = waitSnapshot(t, c, 30*time.Second, func(v port.Snapshot) bool { return !v.Diagnostics.CheckedAt.IsZero() })
	if item := s.Diagnostics.Items[0]; item.Status != port.DiagUnknown || item.Problem == nil || item.Problem.Code != port.ProblemEgressUnknown {
		t.Fatal("unreadable diagnostic")
	}
	if !errors.Is(c.RefreshConfig(t.Context()), port.ErrServerUnreachable) || !c.Snapshot().Sync.Offline {
		t.Fatal("management outage missing")
	}
	clock := o.Clock.(*testClock)
	clock.advance(time.Hour + time.Second)
	waitSnapshot(t, c, time.Minute, func(v port.Snapshot) bool {
		return v.Connection.State == port.StateConfigInvalid && v.Connection.Problem != nil && v.Connection.Problem.Code == port.ProblemLeaseExpired
	})
	if !errors.Is(c.Connect(context.Background(), ""), port.ErrConfigUnavailable) {
		t.Fatal("expired cache accepted")
	}
}

func TestLaunchAfterValidationPortsTaken(t *testing.T) {
	// Exercise the Windows port selection with real TCP/UDP sockets
	// and a real kernel even when the stack runner is Linux.
	t.Run(runtime.GOOS, func(t *testing.T) { launchAfterPortsTaken(t, runtime.GOOS) })
	if runtime.GOOS != "windows" {
		t.Run("windows", func(t *testing.T) { launchAfterPortsTaken(t, "windows") })
	}
}

func launchAfterPortsTaken(t *testing.T, goos string) {
	probe := httptest.NewServer(http.NotFoundHandler())
	defer probe.Close()
	tlsProbe := httptest.NewTLSServer(http.NotFoundHandler())
	defer tlsProbe.Close()
	node := localNode(t, probe, tlsProbe)
	defer node.Close()
	o := offlineOptions(t, testKernel(t), node.URL, probe.URL)
	v, err := New(o)
	must(t, err)
	defer v.Close()
	c := v.(*core)
	a, b, err := c.admit("chosen")
	must(t, err)
	defer c.finish(a, nil)
	cfg := kernelConfig(b, a.id)
	g, problem := c.validate(a.ctx, cfg)
	if problem != nil {
		t.Fatalf("validate: %+v", problem)
	}
	profile, err := diagnostics.NewProfile(g)
	must(t, err)

	// Model another process taking both ephemeral ports while -t runs.
	// Keep the listeners until the real manager has finished starting.
	for _, portNumber := range []int{g.MixedPort, g.DNSPort} {
		listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(portNumber)))
		must(t, err)
		defer listener.Close()
		if portNumber == g.MixedPort {
			// Control: the old configuration would point the SOCKS handshake
			// at the competing listener. Confirm that it receives the greeting.
			greeting := make(chan byte, 1)
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					greeting <- 0
					return
				}
				defer conn.Close()
				var version [1]byte
				_, _ = io.ReadFull(conn, version[:])
				greeting <- version[0]
			}()
			problem := establish(a.ctx, listener.Addr().String(), cfg.ProbeHost)
			if problem == nil || problem.Code != port.ProblemNodeUnreachable {
				t.Fatalf("stale mixed port: %+v", problem)
			}
			select {
			case version := <-greeting:
				if version != 5 {
					t.Fatalf("unexpected SOCKS version %d", version)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("competing listener never received SOCKS greeting")
			}
		}
	}
	if problem := c.launch(a, &cfg, profile, goos); problem != nil {
		t.Fatalf("launch: %+v", problem)
	}
	for _, actual := range []int{cfg.MixedPort, cfg.DNSPort} {
		if goos == "windows" && actual >= 49152 {
			t.Fatalf("manager staged dynamic port %d", actual)
		}
		if actual == 0 || actual == g.MixedPort || actual == g.DNSPort {
			t.Fatalf("launch reused unavailable port %d", actual)
		}
	}
	if problem := c.manager.checkReachability(a.ctx, cfg.Selected, cfg.ProbeHost); problem != nil {
		t.Fatalf("establish with launch ports: %+v", problem)
	}
	if proxy := c.Snapshot().LocalProxy; proxy == nil || proxy.Port != cfg.MixedPort || cfg.MixedPort == cfg.DNSPort {
		t.Fatalf("published proxy %+v, mixed=%d dns=%d", proxy, cfg.MixedPort, cfg.DNSPort)
	}
}

func TestConnectCancellationAndHealthMonitor(t *testing.T) {
	// The probe can accept TCP and stall the HTTP reply. This isolates
	// cancellation in verify_egress from a failed establish step.
	entered := make(chan struct{}, 1)
	var stall atomic.Bool
	stall.Store(true)
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stall.Load() {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			return
		}
		io.WriteString(w, `{"ip":"192.0.2.11"}`)
	}))
	defer probe.Close()
	tlsProbe := httptest.NewTLSServer(http.NotFoundHandler())
	defer tlsProbe.Close()
	node := localNode(t, probe, tlsProbe)
	defer node.Close()
	o := offlineOptions(t, testKernel(t), node.URL, probe.URL)
	v, e := New(o)
	must(t, e)
	defer v.Close()
	clock := o.Clock.(*testClock)
	c := v.(*core)
	for _, callerCancel := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- c.Connect(ctx, "chosen") }()
		select {
		case <-entered:
		case e := <-done:
			cancel()
			s := c.Snapshot().Connection
			t.Fatalf("ended before verifying egress (callerCancel=%t): %v, state=%s, problem=%+v", callerCancel, e, s.State, s.Problem)
		case <-time.After(30 * time.Second):
			cancel()
			t.Fatalf("verification never reached probe (callerCancel=%t): step=%s", callerCancel, c.Snapshot().Connection.Step)
		}
		if s := c.Snapshot(); s.Connection.Step != port.StepVerifyEgress {
			cancel()
			t.Fatal("unexpected cancellation step", s.Connection.Step)
		}
		if !errors.Is(c.SelectAllocation(t.Context(), "chosen"), port.ErrInvalidState) {
			cancel()
			t.Fatal("switch admitted during connect")
		}
		if callerCancel {
			cancel()
		} else {
			must(t, c.Disconnect(t.Context()))
		}
		e := <-done
		cancel()
		var pe *port.Error
		if callerCancel && !errors.Is(e, context.Canceled) || !callerCancel && (!errors.As(e, &pe) || pe.Code != port.ErrConnectFailed || pe.Problem != nil) {
			t.Fatal("unexpected cancellation result", e)
		}
		if c.Snapshot().Connection.State != port.StateDisconnected || c.Snapshot().LocalProxy != nil {
			t.Fatal("cancelled kernel survived")
		}
		c.control.Lock()
		pending := c.cleanup != nil
		c.control.Unlock()
		if pending {
			t.Fatalf("kernel cleanup incomplete after cancellation (callerCancel=%t)", callerCancel)
		}
	}
	stall.Store(false)
	must(t, c.Connect(t.Context(), "chosen"))
	waitSnapshot(t, c, 30*time.Second, func(s port.Snapshot) bool { return !s.Diagnostics.CheckedAt.IsZero() && !s.Diagnostics.Running })
	node.Close()
	advanceHealth := func() {
		t.Helper()
		end := time.Now().Add(15 * time.Second)
		for {
			clock.mu.Lock()
			ready := false
			for timer, at := range clock.timers {
				if timer.duration == 30*time.Second && at.Equal(clock.at.Add(30*time.Second)) {
					ready = true
					break
				}
			}
			clock.mu.Unlock()
			if ready {
				clock.advance(30 * time.Second)
				return
			}
			if time.Now().After(end) {
				t.Fatal("health monitor did not schedule its next check")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	advanceHealth()
	advanceHealth()
	s := waitSnapshot(t, c, time.Minute, func(s port.Snapshot) bool {
		return s.Connection.State == port.StateReconnecting && s.Connection.Attempt == 1
	})
	if s.Connection.Problem == nil || s.Connection.Problem.Code != port.ProblemNodeUnreachable {
		t.Fatal("node failure was not reported")
	}
	// Hold kernel cleanup so disconnecting can be observed before the
	// operation reaches disconnected. No caller sees an alternate allocation.
	done := make(chan error, 1)
	func() {
		c.control.Lock()
		defer c.control.Unlock()
		go func() { done <- v.Disconnect(t.Context()) }()
		waitSnapshot(t, v, 5*time.Second, func(s port.Snapshot) bool { return s.Connection.State == port.StateDisconnecting })
	}()
	must(t, <-done)
	if c.Snapshot().Connection.State != port.StateDisconnected {
		t.Fatal("reconnect continued")
	}
}

func TestWindowsListenerPortsDuringStaging(t *testing.T) {
	// Only the second and fourth candidates are available. Verify that
	// the manager stages those exact ports outside the automatic pool.
	cfg := mihomo.Config{
		Mode: "global", Selected: "chosen", ProbeHost: "127.0.0.1", APIHosts: []string{"localhost"},
		Allocations: []mihomo.Allocation{{ID: "chosen", Node: mihomo.Node{Protocol: "http", Server: "127.0.0.1", Port: 50000}}},
		DNS:         mihomo.DNS{EnhancedMode: "fake-ip", Nameservers: []string{"127.0.0.1"}},
	}
	var free []int
	calls := 0
	if !windowsListenerPorts(&cfg, func(port int) bool {
		calls++
		if port < 32768 || port >= 49152 {
			t.Fatalf("candidate in wrong range: %d", port)
		}
		if calls == 2 || calls == 4 {
			free = append(free, port)
			return true
		}
		return false
	}) {
		t.Fatal("no ports selected")
	}
	if calls != 4 || cfg.MixedPort == cfg.DNSPort || cfg.MixedPort != free[0] || cfg.DNSPort != free[1] {
		t.Fatalf("selection ignored occupied ports: %+v", cfg)
	}
	staged, err := mihomo.Generate(cfg)
	must(t, err)
	if staged.MixedPort != cfg.MixedPort || staged.DNSPort != cfg.DNSPort {
		t.Fatal("manager replaced explicit ports")
	}
	if !windowsListenerPorts(&cfg, func(int) bool { t.Fatal("reselected ports on reconnect"); return false }) {
		t.Fatal("reconnect failed")
	}
}
