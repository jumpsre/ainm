//go:build stack

// The headless client chain of docs/plan/M3b-plan.md section 3.4, on the
// test machine, with the real API, PostgreSQL, 3x-ui and probe that
// stack.py started. The client core is driven only through port.Core
// (clientcore.New): what the desktop interface will do in M3d. Traffic goes
// through the kernel's local mixed port; these cores leave
// ManageSystemProxy false and change no system setting (TestChain checks
// it). The system proxy's chain is in sysproxy_test.go.
//
// Users of this package: u2 (the main chain; ends disabled) and u3 (the
// server between core and API misbehaves; ends with an expired lease);
// sysproxy_test.go uses u4, u5 and u6. stackfix's own TestStack uses u1.
package chain

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore"
	"github.com/jumpsre/ainm/tests/e2e/client/stackfix"
)

// TestChain: sign in, synchronise, connect, measure the egress, switch,
// see the decoy flagged, lose the IP to a reclaim, and lose the account.
func TestChain(t *testing.T) {
	f := stackfix.Load(t)
	u := f.User(t, "u2")
	a, b, decoy := u.Allocation(t, "a"), u.Allocation(t, "b"), u.Allocation(t, "decoy")
	// Built like a CI or test build: the built-in server is the unresolvable placeholder (M3 decision 12).
	core := newCore(t, f, "https://ainm.invalid", nil, nil)
	ctx := context.Background()
	desktop := newGNOME(t)
	before := desktop.state(t)
	if s := core.Snapshot(); s.Server.Trust != port.TrustTrusted || !s.Server.BuiltIn || s.RememberAvailable {
		t.Fatalf("server %+v, remember %v", s.Server, s.RememberAvailable)
	}

	// Another server address: its keys are fetched and wait for the user to confirm the fingerprints (M3 decision 7).
	must(t, core.SetServer(ctx, f.APIURL))
	s := core.Snapshot()
	if s.Server.Trust != port.TrustPending || s.Server.BuiltIn || len(s.Server.Pending) != len(f.SigningKeys) {
		t.Fatalf("after changing the address: %+v", s.Server)
	}
	var fingerprints []string
	for i, k := range s.Server.Pending {
		if k.Fingerprint != f.SigningKeys[i].Fingerprint || k.KID != f.SigningKeys[i].KID {
			t.Fatalf("pending key %+v, published %+v", k, f.SigningKeys[i])
		}
		fingerprints = append(fingerprints, k.Fingerprint)
	}
	if e := core.Login(ctx, port.LoginRequest{Login: u.Username, Password: u.Password}); !errors.Is(e, port.ErrServerUntrusted) {
		t.Fatalf("sign-in before the fingerprints are confirmed: %v", e)
	}
	must(t, core.ConfirmServer(ctx, fingerprints))
	if s = core.Snapshot(); s.Server.Trust != port.TrustTrusted || len(s.Server.Trusted) != len(f.SigningKeys) {
		t.Fatalf("after confirming: %+v", s.Server)
	}
	signIn(t, core, u)

	// Connect to the default allocation: the egress is the expected one.
	must(t, core.Connect(ctx, ""))
	s = core.Snapshot()
	connected(t, s, a)
	if got := egressVia(t, s.LocalProxy, f.ProbeURL); got != a.ExpectedEgress {
		t.Fatalf("egress through the local port %s, expected %s", got, a.ExpectedEgress)
	}
	// Without ManageSystemProxy the core leaves the system proxy alone.
	if s.SystemProxy.Status != port.SystemProxyOff || s.SystemProxy.Address != "" {
		t.Fatalf("system proxy without ManageSystemProxy: %+v", s.SystemProxy)
	}
	desktop.expectState(t, "connected without ManageSystemProxy", before)
	// Connect ran the diagnostics: the critical checks (egress, DNS) pass.
	s = waitFor(t, core, time.Minute, "diagnostics", func(s port.Snapshot) bool { return !s.Diagnostics.CheckedAt.IsZero() && !s.Diagnostics.Running })
	must(t, core.RunDiagnostics(ctx))
	s = core.Snapshot()
	if s.Diagnostics.Verdict != port.VerdictSafe {
		t.Fatalf("verdict %s: %+v", s.Diagnostics.Verdict, s.Diagnostics.Items)
	}
	t.Logf("connected to %s: egress %s, verdict %s", a.Label, s.Connection.Egress.IP, s.Diagnostics.Verdict)

	// Switching changes the egress.
	must(t, core.SelectAllocation(ctx, b.ID))
	s = waitFor(t, core, time.Minute, "egress after switching to b", func(s port.Snapshot) bool {
		return s.Connection.AllocationID == b.ID && s.Connection.Egress != nil
	})
	connected(t, s, b)
	if got := egressVia(t, s.LocalProxy, f.ProbeURL); got != b.ExpectedEgress {
		t.Fatalf("egress after switching %s, expected %s", got, b.ExpectedEgress)
	}

	// The decoy egresses elsewhere than its IP says: connected, flagged, danger.
	must(t, core.SelectAllocation(ctx, decoy.ID))
	s = waitFor(t, core, time.Minute, "egress after switching to the decoy", func(s port.Snapshot) bool {
		return s.Connection.AllocationID == decoy.ID && s.Connection.Egress != nil
	})
	connected(t, s, decoy)
	must(t, core.RunDiagnostics(ctx))
	if s = core.Snapshot(); s.Diagnostics.Verdict != port.VerdictDanger || item(s, port.DiagEgress).Status != port.DiagFail {
		t.Fatalf("decoy: verdict %s, egress item %+v", s.Diagnostics.Verdict, item(s, port.DiagEgress))
	}

	// Back to b; the admin reclaims it: the core stops using it at once and does not pick another IP.
	must(t, core.SelectAllocation(ctx, b.ID))
	s = waitFor(t, core, time.Minute, "back on b", func(s port.Snapshot) bool { return s.Connection.AllocationID == b.ID && s.Connection.Egress != nil })
	old := s.LocalProxy
	f.AdminClient().RevokeAllocation(t, b.ID)
	s = waitFor(t, core, 2*time.Minute, "reclaim", func(s port.Snapshot) bool {
		return s.Connection.State == port.StateConfigInvalid && s.Connection.Problem != nil && s.Connection.Problem.Code == port.ProblemAllocationRevoked
	})
	closed(t, old)
	// allocation.revoked stops the connection at once; the bundle without b follows config.changed.
	s = waitFor(t, core, time.Minute, "the bundle without b", func(s port.Snapshot) bool { return !has(s, b.ID) })
	if s.Connection.State != port.StateConfigInvalid || s.LocalProxy != nil || s.Config.Selected != "" || !s.Config.Valid {
		t.Fatalf("after the reclaim: %s, proxy %v, selected %q, valid %v", s.Connection.State, s.LocalProxy, s.Config.Selected, s.Config.Valid)
	}

	// The user may choose again; then the admin disables the account.
	must(t, core.Connect(ctx, a.ID))
	old = core.Snapshot().LocalProxy
	const reason = "chain test: account disabled by the admin"
	f.AdminClient().DisableUser(t, u.ID, reason)
	s = waitFor(t, core, 2*time.Minute, "disable", func(s port.Snapshot) bool { return s.Session.Status == port.SessionBlocked })
	// The reason comes with account.disabled; when a request of the core is refused (403
	// ACCOUNT_DISABLED) before the event arrives, the core learns of it without one (port
	// AccountBlock.Reason). Either way the kind is right, and a reason shown is the admin's.
	if b := s.Session.Blocked; b == nil || b.Kind != port.BlockDisabled || b.Reason != nil && *b.Reason != reason {
		t.Fatalf("blocked %+v", s.Session.Blocked)
	}
	t.Logf("blocked: disabled, reason shown: %v", s.Session.Blocked.Reason != nil)
	if s.Connection.State != port.StateDisconnected || s.LocalProxy != nil {
		t.Fatalf("after disable: %s, proxy %v", s.Connection.State, s.LocalProxy)
	}
	closed(t, old)
	if e := core.Connect(ctx, ""); !errors.Is(e, port.ErrNotSignedIn) {
		t.Fatalf("connect while blocked: %v", e)
	}
	must(t, core.Logout(ctx))
	if s = core.Snapshot(); s.Session.Status != port.SessionSignedOut {
		t.Fatalf("after logout: %s", s.Session.Status)
	}
}

// TestMisbehavingServer: a real reverse proxy between the core and the API
// tampers with, replays and withholds the configuration; then the lease runs
// out on the core's clock.
func TestMisbehavingServer(t *testing.T) {
	f := stackfix.Load(t)
	u := f.User(t, "u3")
	a := u.Allocation(t, "a")
	server := newProxy(t, f.APIURL)
	clock := &offsetClock{}
	store := &memoryStore{values: map[string][]byte{}}
	core := newCore(t, f, server.url, clock, store)
	ctx := context.Background()

	if !core.Snapshot().RememberAvailable {
		t.Fatal("a credential store is given, but remember is unavailable")
	}
	signIn(t, core, u)
	must(t, core.Connect(ctx, ""))
	s := core.Snapshot()
	connected(t, s, a)

	// Disconnect stops the kernel: its port no longer answers.
	old := s.LocalProxy
	must(t, core.Disconnect(ctx))
	if s = core.Snapshot(); s.Connection.State != port.StateDisconnected || s.LocalProxy != nil {
		t.Fatalf("after disconnect: %s, proxy %v", s.Connection.State, s.LocalProxy)
	}
	closed(t, old)
	must(t, core.Connect(ctx, a.ID))

	// A byte of the payload changed: refused, the connection carries on.
	kernel := core.Snapshot().LocalProxy
	server.set(modeTamper)
	expectRejected(t, core, port.ProblemConfigSignature)
	stillConnected(t, core, f, a, kernel)

	// A newer version exists; then an older, genuine bundle is replayed: refused.
	server.set(modePass)
	before := core.Snapshot().Config.Version
	raiseVersion(t, f, u.ID)
	must(t, core.RefreshConfig(ctx))
	if v := core.Snapshot().Config.Version; v <= before {
		t.Fatalf("version %d after a change, before %d", v, before)
	}
	kernel = core.Snapshot().LocalProxy
	server.set(modeReplay)
	expectRejected(t, core, port.ProblemConfigRollback)
	stillConnected(t, core, f, a, kernel)

	// The server cannot be reached: the lease keeps the connection.
	server.set(modePass)
	must(t, core.RefreshConfig(ctx))
	kernel = core.Snapshot().LocalProxy
	server.set(modeOffline)
	if e := core.RefreshConfig(ctx); !errors.Is(e, port.ErrServerUnreachable) {
		t.Fatalf("refresh while unreachable: %v", e)
	}
	s = core.Snapshot()
	if !s.Sync.Offline || s.Sync.LastSync.IsZero() || !s.Config.Valid {
		t.Fatalf("offline: %+v, valid %v", s.Sync, s.Config.Valid)
	}
	stillConnected(t, core, f, a, kernel)

	// The lease ends on the core's clock: the core stops using the network.
	old = core.Snapshot().LocalProxy
	clock.advance(time.Until(s.Config.LeaseExpiresAt) + time.Minute)
	s = waitFor(t, core, 2*time.Minute, "lease end", func(s port.Snapshot) bool {
		return s.Connection.State == port.StateConfigInvalid && s.Connection.Problem != nil && s.Connection.Problem.Code == port.ProblemLeaseExpired
	})
	if s.Config.Valid || s.LocalProxy != nil {
		t.Fatalf("after the lease: valid %v, proxy %v", s.Config.Valid, s.LocalProxy)
	}
	closed(t, old)
	if e := core.Connect(ctx, ""); !errors.Is(e, port.ErrConfigUnavailable) {
		t.Fatalf("connect after the lease: %v", e)
	}
}

// -- the core ------------------------------------------------------------------

func newCore(t *testing.T, f *stackfix.Fixture, server string, clock port.Clock, secrets port.SecretStore) port.Core {
	t.Helper()
	o := coreOptions(f, server, t.TempDir())
	if clock != nil {
		o.Clock = clock
	}
	if secrets != nil {
		o.Secrets = secrets
	}
	core, err := clientcore.New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })
	return core
}

// coreOptions are the options of a chain test's core: the fixture's kernel,
// the given server trusted with the fixture's keys, and ManageSystemProxy
// false.
func coreOptions(f *stackfix.Fixture, server, dataDir string) port.Options {
	keys := make([]port.ServerKey, 0, len(f.SigningKeys))
	for _, k := range f.SigningKeys {
		keys = append(keys, port.ServerKey{KID: k.KID, PublicKey: k.PublicKey, Fingerprint: k.Fingerprint})
	}
	return port.Options{
		DataDir: dataDir,
		Server:  port.ServerDefaults{BaseURL: server, Keys: keys},
		Kernel:  port.Kernel{Path: f.Kernel.Path, SHA256: f.Kernel.SHA256},
		Device:  port.Device{Name: "chain test", OS: runtime.GOOS, Arch: runtime.GOARCH, ClientVersion: "m3b-chain"},
	}
}

// signIn signs a fixture user in; the first sign-in must change the password.
func signIn(t *testing.T, core port.Core, u stackfix.User) {
	t.Helper()
	ctx := context.Background()
	must(t, core.Login(ctx, port.LoginRequest{Login: u.Username, Password: u.Password}))
	if s := core.Snapshot(); s.Session.Status != port.SessionPasswordChangeRequired {
		t.Fatalf("first sign-in: %s", s.Session.Status)
	}
	if e := core.Connect(ctx, ""); !errors.Is(e, port.ErrNotSignedIn) && !errors.Is(e, port.ErrPasswordChangeRequired) {
		t.Fatalf("connect before the password change: %v", e)
	}
	must(t, core.ChangePassword(ctx, u.Password, "Chain-"+u.Key+"-"+fmt.Sprint(time.Now().UnixNano())))
	s := waitFor(t, core, time.Minute, "configuration", func(s port.Snapshot) bool { return s.Config.Valid })
	if s.Session.Status != port.SessionSignedIn || s.Session.User == nil || s.Session.User.ID != u.ID || len(s.Config.Allocations) != len(u.Allocations) {
		t.Fatalf("signed in: %s, user %+v, %d allocations", s.Session.Status, s.Session.User, len(s.Config.Allocations))
	}
}

func connected(t *testing.T, s port.Snapshot, want stackfix.Allocation) {
	t.Helper()
	c := s.Connection
	if c.State != port.StateConnected || c.AllocationID != want.ID || s.LocalProxy == nil || c.Egress == nil {
		t.Fatalf("connected to %s: state %s, allocation %s, proxy %v, egress %+v", want.Role, c.State, c.AllocationID, s.LocalProxy, c.Egress)
	}
	if c.Egress.Expected != want.ExpectedEgress || c.Egress.Matches != want.EgressMatches {
		t.Fatalf("%s: egress %+v, expected %s (matches %v)", want.Role, c.Egress, want.ExpectedEgress, want.EgressMatches)
	}
}

func stillConnected(t *testing.T, core port.Core, f *stackfix.Fixture, a stackfix.Allocation, before *port.LocalProxy) {
	t.Helper()
	s := core.Snapshot()
	connected(t, s, a)
	// The same kernel port: the refusal did not reconnect behind the scenes.
	if before != nil && *s.LocalProxy != *before {
		t.Fatalf("local port %v, before %v", s.LocalProxy, before)
	}
	if got := egressVia(t, s.LocalProxy, f.ProbeURL); got != a.ExpectedEgress {
		t.Fatalf("egress %s, expected %s", got, a.ExpectedEgress)
	}
}

func expectRejected(t *testing.T, core port.Core, want port.ProblemCode) {
	t.Helper()
	e := core.RefreshConfig(context.Background())
	var pe *port.Error
	if !errors.As(e, &pe) || pe.Code != port.ErrConfigRejected || pe.Problem == nil || pe.Problem.Code != want {
		t.Fatalf("refresh: %v, want %s", e, want)
	}
	if r := core.Snapshot().Config.Rejected; r == nil || r.Problem.Code != want {
		t.Fatalf("rejected %+v, want %s", r, want)
	}
}

func waitFor(t *testing.T, core port.Core, limit time.Duration, what string, ok func(port.Snapshot) bool) port.Snapshot {
	t.Helper()
	changes, cancel := core.Subscribe()
	defer cancel()
	deadline := time.After(limit)
	for {
		s := core.Snapshot()
		if s.Connection.State == port.StateBlocked {
			t.Fatal("the M3 core entered blocked")
		}
		if ok(s) {
			return s
		}
		select {
		case <-changes:
		case <-time.After(time.Second):
		case <-deadline:
			t.Fatalf("%s: not reached in %s; state %s, session %s, problem %+v, config valid %v", what, limit, s.Connection.State, s.Session.Status, s.Connection.Problem, s.Config.Valid)
		}
	}
}

func item(s port.Snapshot, kind port.DiagKind) port.DiagItem {
	for _, i := range s.Diagnostics.Items {
		if i.Kind == kind {
			return i
		}
	}
	return port.DiagItem{}
}

func has(s port.Snapshot, id string) bool {
	for _, a := range s.Config.Allocations {
		if a.ID == id {
			return true
		}
	}
	return false
}

// raiseVersion changes the user's device limit: the server issues a new configuration version.
func raiseVersion(t *testing.T, f *stackfix.Fixture, userID string) {
	t.Helper()
	admin := f.AdminClient()
	var user struct {
		Version     int `json:"version"`
		DeviceLimit int `json:"device_limit"`
	}
	admin.Must(t, http.MethodGet, "/users/"+userID, nil, &user, http.StatusOK)
	admin.Must(t, http.MethodPatch, "/users/"+userID, map[string]int{"version": user.Version, "device_limit": user.DeviceLimit + 1}, nil, http.StatusOK)
}

// -- the network ---------------------------------------------------------------

// egressVia asks the probe through the kernel's local port.
func egressVia(t *testing.T, p *port.LocalProxy, probe string) string {
	t.Helper()
	if p == nil {
		t.Fatal("no local proxy")
	}
	proxy, _ := url.Parse(fmt.Sprintf("http://%s:%d", p.Host, p.Port))
	client := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	res, err := client.Get(probe)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var egress struct {
		IP string `json:"ip"`
	}
	if err := json.NewDecoder(res.Body).Decode(&egress); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("probe: %d %v", res.StatusCode, err)
	}
	return egress.IP
}

// closed asserts that the kernel's former local port no longer carries traffic.
func closed(t *testing.T, p *port.LocalProxy) {
	t.Helper()
	if p == nil {
		t.Fatal("no former local proxy to check")
	}
	if c, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", p.Host, p.Port), 2*time.Second); err == nil {
		c.Close()
		t.Fatalf("the former local port %d still accepts connections", p.Port)
	}
}

type mode int

const (
	modePass mode = iota
	modeTamper
	modeReplay
	modeOffline
)

// proxy stands between the core and the API: a real HTTP reverse proxy that
// can change a byte of the configuration payload, replay the first bundle it
// saw, or stop answering (connections are closed without a reply).
type proxy struct {
	url    string
	mu     sync.Mutex
	mode   mode
	first  []byte
	server *http.Server
	conns  map[net.Conn]bool
}

func newProxy(t *testing.T, api string) *proxy {
	t.Helper()
	target, _ := url.Parse(api)
	p := &proxy{conns: map[net.Conn]bool{}}
	rp := httputil.NewSingleHostReverseProxy(target)
	rp.FlushInterval = -1
	rp.ModifyResponse = func(res *http.Response) error {
		if res.Request.Method != http.MethodGet || res.Request.URL.Path != "/client/v1/config" || res.StatusCode != http.StatusOK {
			return nil
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			return err
		}
		p.mu.Lock()
		if p.first == nil {
			p.first = body
		}
		switch p.mode {
		case modeTamper:
			body = tamper(body)
		case modeReplay:
			body = p.first
		}
		p.mu.Unlock()
		res.Body = io.NopCloser(strings.NewReader(string(body)))
		res.ContentLength = int64(len(body))
		res.Header.Set("Content-Length", fmt.Sprint(len(body)))
		return nil
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p.url = "http://" + l.Addr().String()
	p.server = &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p.mu.Lock()
			offline := p.mode == modeOffline
			p.mu.Unlock()
			if offline {
				if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
					c.Close()
				}
				return
			}
			rp.ServeHTTP(w, r)
		}),
		ConnState: func(c net.Conn, s http.ConnState) {
			p.mu.Lock()
			defer p.mu.Unlock()
			if s == http.StateClosed || s == http.StateHijacked {
				delete(p.conns, c)
			} else {
				p.conns[c] = true
			}
		},
	}
	go p.server.Serve(l)
	t.Cleanup(func() { p.server.Close() })
	return p
}

func (p *proxy) set(m mode) {
	p.mu.Lock()
	p.mode = m
	var open []net.Conn
	if m == modeOffline {
		// Open connections (the event stream among them) end as well.
		for c := range p.conns {
			open = append(open, c)
		}
	}
	p.mu.Unlock()
	for _, c := range open {
		c.Close()
	}
}

// tamper changes one byte of the signed payload.
func tamper(body []byte) []byte {
	var bundle map[string]any
	if json.Unmarshal(body, &bundle) != nil {
		return body
	}
	payload, _ := base64.RawURLEncoding.DecodeString(bundle["payload"].(string))
	i := strings.Index(string(payload), `"version"`)
	if i < 0 {
		i = len(payload) / 2
	}
	payload[i+1] ^= 0x01
	bundle["payload"] = base64.RawURLEncoding.EncodeToString(payload)
	out, _ := json.Marshal(bundle)
	return out
}

// -- time and secrets --------------------------------------------------------

// offsetClock is real time plus an offset the test can move forward.
type offsetClock struct {
	mu     sync.Mutex
	offset time.Duration
}

func (c *offsetClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.offset)
}

func (c *offsetClock) advance(d time.Duration) {
	c.mu.Lock()
	c.offset += d
	c.mu.Unlock()
}

func (c *offsetClock) NewTimer(d time.Duration) port.Timer {
	t := &offsetTimer{ch: make(chan time.Time, 1), stop: make(chan struct{})}
	deadline := c.Now().Add(d)
	go func() {
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for {
			if now := c.Now(); !now.Before(deadline) {
				t.mu.Lock()
				if !t.stopped {
					t.fired = true
					t.ch <- now
				}
				t.mu.Unlock()
				return
			}
			select {
			case <-tick.C:
			case <-t.stop:
				return
			}
		}
	}()
	return t
}

type offsetTimer struct {
	mu             sync.Mutex
	ch             chan time.Time
	stop           chan struct{}
	stopped, fired bool
}

func (t *offsetTimer) C() <-chan time.Time { return t.ch }

func (t *offsetTimer) Stop() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped || t.fired {
		return false
	}
	t.stopped = true
	close(t.stop)
	return true
}

// memoryStore is a credential store kept in memory: port.SecretStore's
// contract, without a system keychain on the test machine.
type memoryStore struct {
	mu     sync.Mutex
	values map[string][]byte
}

func (m *memoryStore) Get(key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.values[key]
	if !ok {
		return nil, port.ErrSecretNotFound
	}
	return append([]byte(nil), v...), nil
}

func (m *memoryStore) Set(key string, value []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[key] = append([]byte(nil), value...)
	return nil
}

func (m *memoryStore) Delete(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.values, key)
	return nil
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
