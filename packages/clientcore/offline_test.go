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
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore/internal/client"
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
			t.Fatalf("ended before verifying egress: %v", e)
		case <-time.After(30 * time.Second):
			cancel()
			t.Fatal("verification never reached probe")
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
