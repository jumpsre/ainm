//go:build stack

package clientcore

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore/internal/client"
	"github.com/jumpsre/ainm/packages/mihomo"
	"github.com/jumpsre/ainm/tests/e2e/client/stackfix"
)

// u4 exclusively exercises switching, rejection and revocation; u5–u7
// exclusively exercise disable, expiry and forced sign-out. u8 is reserved
// for the subprocess recovery test. The internal/client package owns u1–u3.
type stackClient struct {
	f               *stackfix.Fixture
	u               stackfix.User
	c               *core
	o               port.Options
	clock           *testClock
	mu              sync.Mutex
	reject, offline bool
	fault           port.ProblemCode
	ack             struct {
		Status string
		Code   port.ProblemCode `json:"error_code"`
	}
	tokens []string
}

func (s *stackClient) mode(reject, offline bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reject = reject
	s.offline = offline
}
func (s *stackClient) proxy(t *testing.T) string {
	u, e := url.Parse(s.f.APIURL)
	must(t, e)
	p := httputil.NewSingleHostReverseProxy(u)
	p.FlushInterval = -1
	pub, signer, e := ed25519.GenerateKey(rand.Reader)
	must(t, e)
	h := sha256.Sum256(pub)
	testKey := stackfix.SigningKey{KID: "cc2-fault", Alg: "Ed25519", PublicKey: base64.RawURLEncoding.EncodeToString(pub), Fingerprint: hex.EncodeToString(h[:])}
	p.ModifyResponse = func(r *http.Response) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		path := r.Request.URL.Path
		if r.StatusCode != 200 {
			return nil
		}
		if path == "/client/v1/signing-keys" || path == "/client/v1/config" && s.fault != "" {
			raw, err := io.ReadAll(r.Body)
			r.Body.Close()
			if err != nil {
				return err
			}
			if path == "/client/v1/signing-keys" {
				var keys struct{ Keys []stackfix.SigningKey }
				if err = json.Unmarshal(raw, &keys); err != nil {
					return err
				}
				keys.Keys = append(keys.Keys, testKey)
				raw, err = json.Marshal(keys)
			} else {
				var env map[string]string
				if err = json.Unmarshal(raw, &env); err != nil {
					return err
				}
				body, err := base64.RawURLEncoding.DecodeString(env["payload"])
				if err != nil {
					return err
				}
				var b client.Bundle
				if err = json.Unmarshal(body, &b); err != nil {
					return err
				}
				if s.fault == port.ProblemConfigGenerate {
					b.Policy.Rules = []mihomo.Rule{{Type: "GEOIP", Value: "US", Target: "DIRECT"}}
				} else {
					b.Allocations[0].Node.Protocol = "shadowsocks"
					b.Allocations[0].Node.Transport.Cipher = "invalid"
					b.Allocations[0].Node.Credential = mihomo.Credential{Password: "invalid-cipher-fixture"}
				}
				body, err = json.Marshal(b)
				if err != nil {
					return err
				}
				env["kid"] = testKey.KID
				env["payload"] = base64.RawURLEncoding.EncodeToString(body)
				env["signature"] = base64.RawURLEncoding.EncodeToString(ed25519.Sign(signer, body))
				raw, err = json.Marshal(env)
			}
			if err != nil {
				return err
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
			r.ContentLength = int64(len(raw))
			r.Header.Set("Content-Length", strconv.Itoa(len(raw)))
		}
		if path == "/client/v1/config" && s.reject {
			r.Body.Close()
			raw := []byte(`{"kid":"untrusted-key","signature":"bad","payload":""}`)
			r.Body = io.NopCloser(bytes.NewReader(raw))
			r.ContentLength = int64(len(raw))
			r.Header.Set("Content-Length", strconv.Itoa(len(raw)))
		}
		if path == "/client/v1/auth/login" || path == "/client/v1/auth/refresh" {
			raw, e := io.ReadAll(r.Body)
			r.Body.Close()
			if e != nil {
				return e
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var tokens struct {
				Access  string `json:"access_token"`
				Refresh string `json:"refresh_token"`
			}
			if json.Unmarshal(raw, &tokens) == nil {
				s.tokens = append(s.tokens, tokens.Access, tokens.Refresh)
			}
		}
		return nil
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/client/v1/config/ack" {
			raw, err := io.ReadAll(r.Body)
			r.Body.Close()
			if err != nil {
				http.Error(w, "read failed", 400)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
			s.mu.Lock()
			json.Unmarshal(raw, &s.ack)
			s.mu.Unlock()
		}
		s.mu.Lock()
		off := s.offline
		s.mu.Unlock()
		if off {
			conn, _, e := w.(http.Hijacker).Hijack()
			if e == nil {
				conn.Close()
			}
			return
		}
		p.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}
func stackStart(t *testing.T, key string) *stackClient {
	f := stackfix.Load(t)
	s := &stackClient{f: f, u: f.User(t, key), o: options(t), clock: newClock()}
	s.o.Clock = s.clock
	s.o.Kernel = port.Kernel{Path: f.Kernel.Path, SHA256: f.Kernel.SHA256}
	s.o.Secrets = &testSecrets{values: map[string][]byte{}}
	if dir := os.Getenv("CC2_CRASH_DIR"); dir != "" {
		s.o.DataDir = dir
	}
	if key == "u4" {
		// The test owns this executable and can damage it between restarts.
		raw, e := os.ReadFile(s.o.Kernel.Path)
		must(t, e)
		s.o.Kernel.Path = filepath.Join(t.TempDir(), "mihomo")
		must(t, os.WriteFile(s.o.Kernel.Path, raw, 0700))
	}
	base := s.proxy(t)
	v, e := New(s.o)
	must(t, e)
	s.c = v.(*core)
	t.Cleanup(func() { must(t, s.c.Close()) })
	ctx := t.Context()
	must(t, v.SetServer(ctx, base))
	var prints []string
	for _, k := range v.Snapshot().Server.Pending {
		prints = append(prints, k.Fingerprint)
	}
	must(t, v.ConfirmServer(ctx, prints))
	req := port.LoginRequest{Login: s.u.Username, Password: s.u.Password, Remember: true}
	for {
		e = v.Login(ctx, req)
		var p *port.Error
		if !errors.As(e, &p) || p.Code != port.ErrRateLimited || p.RetryAfter <= 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(p.RetryAfter):
		}
	}
	must(t, e)
	if v.Snapshot().Session.Status != port.SessionPasswordChangeRequired {
		t.Fatal("missing password change")
	}
	if key == "u4" {
		s.mode(true, false)
	}
	pass := "CC2-" + uuid.NewString()
	must(t, v.ChangePassword(ctx, s.u.Password, pass))
	s.mu.Lock()
	s.tokens = append(s.tokens, s.u.Password, pass)
	s.mu.Unlock()
	if key == "u4" {
		waitSnapshot(t, v, time.Minute, func(s port.Snapshot) bool {
			return s.Config.Version == 0 && s.Config.Invalid != nil && s.Connection.State == port.StateConfigInvalid
		})
		s.mode(false, false)
		must(t, v.RefreshConfig(ctx))
		if state := v.Snapshot(); state.Connection.State != port.StateDisconnected || !state.Config.Valid {
			t.Fatal("valid first bundle did not recover configuration")
		}
	}
	waitSnapshot(t, v, time.Minute, func(s port.Snapshot) bool { return s.Config.Valid })
	return s
}
func activeFile(t testing.TB, c *core) (int, string) {
	t.Helper()
	var pid int
	var path string
	must(t, c.store.QueryRow("SELECT pid,config_path FROM system_changes WHERE id=1").Scan(&pid, &path))
	info, e := os.Stat(path)
	must(t, e)
	if info.Mode().Perm() != 0600 {
		t.Fatal("kernel config mode", info.Mode())
	}
	return pid, path
}
func verifyProxy(t testing.TB, s port.Snapshot, probe string, want stackfix.Allocation) {
	t.Helper()
	if s.Connection.State != port.StateConnected || s.LocalProxy == nil || s.Connection.Egress == nil || s.Connection.AllocationID != want.ID || s.Connection.Egress.Matches != want.EgressMatches {
		t.Fatalf("state=%s LocalProxy=%+v AllocationID=%q Egress=%+v; want role=%s AllocationID=%q Matches=%t",
			s.Connection.State, s.LocalProxy, s.Connection.AllocationID, s.Connection.Egress, want.Role, want.ID, want.EgressMatches)
	}
	p := url.URL{Scheme: "http", Host: net.JoinHostPort(s.LocalProxy.Host, strconv.Itoa(s.LocalProxy.Port))}
	tr := &http.Transport{Proxy: http.ProxyURL(&p)}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 8 * time.Second}
	r, e := client.Get(probe)
	must(t, e)
	defer r.Body.Close()
	var result struct{ IP string }
	must(t, json.NewDecoder(r.Body).Decode(&result))
	if result.IP != s.Connection.Egress.IP || (result.IP == want.ExpectedEgress) != want.EgressMatches {
		t.Fatal("measured egress disagrees with fixture")
	}
}
func assertStopped(t testing.TB, p *port.LocalProxy, path string) {
	t.Helper()
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("kernel file survived")
	}
	conn, e := net.DialTimeout("tcp", net.JoinHostPort(p.Host, strconv.Itoa(p.Port)), time.Second)
	if e == nil {
		conn.Close()
		t.Fatal("old mixed-port still accepts connections")
	}
}
func (s *stackClient) secretMarkers() []string {
	s.mu.Lock()
	markers := append([]string{}, s.tokens...)
	s.mu.Unlock()
	s.c.mu.Lock()
	b := s.c.bundle
	s.c.mu.Unlock()
	if b != nil {
		for _, a := range b.Allocations {
			cred := a.Node.Credential
			markers = append(markers, cred.UUID, cred.Password)
		}
	}
	// The key seed and refresh token belong to the credential store only.
	store := s.o.Secrets.(*testSecrets)
	for _, v := range store.snapshot() {
		markers = append(markers, string(v), base64.RawURLEncoding.EncodeToString(v))
	}
	return markers
}
func scanSecrets(t testing.TB, s *stackClient) {
	t.Helper()
	markers := s.secretMarkers()
	logs, e := s.c.Logs(context.Background(), port.LogQuery{Limit: 1000})
	must(t, e)
	logBytes, e := json.Marshal(logs)
	must(t, e)
	data, e := os.ReadFile(filepath.Join(s.o.DataDir, "client.sqlite"))
	must(t, e)
	for _, m := range markers {
		if m != "" && (bytes.Contains(data, []byte(m)) || bytes.Contains(logBytes, []byte(m))) {
			t.Fatal("secret sentinel found in client storage")
		}
	}
}
func checkControls(t *testing.T, c port.Core, id string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream, err := c.Traffic(ctx)
	must(t, err)
	select {
	case sample, ok := <-stream:
		if !ok || sample.At.IsZero() || sample.Upload < 0 || sample.Download < 0 {
			t.Fatal("invalid traffic sample")
		}
	case <-time.After(8 * time.Second):
		t.Fatal("missing traffic sample")
	}
	cancel()
	deadline := time.After(5 * time.Second)
	for stream != nil {
		select {
		case _, ok := <-stream:
			if !ok {
				stream = nil
			}
		case <-deadline:
			t.Fatal("traffic stream did not close")
		}
	}
	_, err = c.Connections(t.Context())
	must(t, err)
	must(t, c.CloseConnections(t.Context()))
	if _, err = c.MeasureDelay(t.Context(), "unknown"); !errors.Is(err, port.ErrAllocationNotFound) {
		t.Fatal("missing allocation delay admitted")
	}
	delay, err := c.MeasureDelay(t.Context(), id)
	must(t, err)
	for _, a := range c.Snapshot().Config.Allocations {
		if a.ID == id {
			if a.Delay == nil || a.Delay.At.IsZero() || a.Delay.Value != delay {
				t.Fatal("delay result missing")
			}
			return
		}
	}
	t.Fatal("selected allocation missing")
}
func TestStackSwitchRejectRevoke(t *testing.T) {
	s := stackStart(t, "u4")
	c := s.c
	ctx := t.Context()
	must(t, c.Connect(ctx, ""))
	checkControls(t, c, s.u.Allocation(t, "a").ID)
	for _, role := range []string{"a", "decoy", "b"} {
		a := s.u.Allocation(t, role)
		if role != "a" {
			must(t, c.SelectAllocation(ctx, a.ID))
		}
		verifyProxy(t, c.Snapshot(), s.f.ProbeURL, a)
	}
	exerciseRestarts(t, s)
	pid, path := activeFile(t, c)
	s.mode(true, false)
	e := c.RefreshConfig(ctx)
	if !errors.Is(e, port.ErrConfigRejected) || c.Snapshot().Config.Rejected == nil {
		t.Fatal("new configuration was not rejected", e)
	}
	current, _ := activeFile(t, c)
	if current != pid {
		t.Fatal("kernel restarted after rejection")
	}
	b := s.u.Allocation(t, "b")
	verifyProxy(t, c.Snapshot(), s.f.ProbeURL, b)
	s.mode(false, false)
	s.mu.Lock()
	ack := s.ack
	s.mu.Unlock()
	if ack.Status != "rejected" || ack.Code != port.ProblemConfigUnknownKey {
		t.Fatal("missing rejection acknowledgement")
	}
	for _, code := range []port.ProblemCode{port.ProblemConfigGenerate, port.ProblemConfigKernelReject} {
		s.mu.Lock()
		s.fault = code
		s.mu.Unlock()
		err := c.RefreshConfig(ctx)
		var pe *port.Error
		if !errors.As(err, &pe) || pe.Code != port.ErrConfigRejected || pe.Problem == nil || pe.Problem.Code != code {
			t.Fatal("incorrect candidate failure", code, err)
		}
		s.mu.Lock()
		ack = s.ack
		s.mu.Unlock()
		if ack.Status != "failed" || ack.Code != code {
			t.Fatal("incorrect failure acknowledgement", code)
		}
		current, active := activeFile(t, c)
		if current != pid || active != path {
			t.Fatal("failed candidate replaced active kernel configuration")
		}
		verifyProxy(t, c.Snapshot(), s.f.ProbeURL, b)
	}
	s.mu.Lock()
	s.fault = ""
	s.mu.Unlock()
	scanSecrets(t, s)
	p := c.Snapshot().LocalProxy
	s.f.AdminClient().RevokeAllocation(t, b.ID)
	state := waitSnapshot(t, c, time.Minute, func(v port.Snapshot) bool { return v.Connection.State == port.StateConfigInvalid })
	if state.Config.Selected != "" || state.Connection.Problem == nil || state.Connection.Problem.Code != port.ProblemAllocationRevoked {
		t.Fatal("revocation state")
	}
	assertStopped(t, p, path)
	must(t, c.SelectAllocation(ctx, s.u.Allocation(t, "a").ID))
	if c.Snapshot().Connection.State != port.StateDisconnected {
		t.Fatal("selection did not recover from revocation")
	}
	// Revoke the second choice and recover directly through an explicit Connect.
	decoy := s.u.Allocation(t, "decoy")
	must(t, c.Connect(ctx, decoy.ID))
	s.f.AdminClient().RevokeAllocation(t, decoy.ID)
	waitSnapshot(t, c, time.Minute, func(v port.Snapshot) bool {
		return v.Connection.State == port.StateConfigInvalid && v.Connection.Problem != nil && v.Connection.Problem.Code == port.ProblemAllocationRevoked
	})
	remaining := s.u.Allocation(t, "a")
	must(t, c.Connect(ctx, remaining.ID))
	verifyProxy(t, c.Snapshot(), s.f.ProbeURL, remaining)
	// With a valid lease the selected remaining allocation stays usable offline.
	must(t, c.Connect(ctx, ""))
	verifyProxy(t, c.Snapshot(), s.f.ProbeURL, remaining)
	_, path = activeFile(t, c)
	p = c.Snapshot().LocalProxy
	s.mode(false, true)
	e = c.RefreshConfig(ctx)
	if !errors.Is(e, port.ErrServerUnreachable) {
		t.Fatal("expected offline refusal", e)
	}
	offline := c.Snapshot()
	if !offline.Sync.Offline || offline.Sync.LastSync.IsZero() || offline.Connection.State != port.StateConnected {
		t.Fatal("offline lease lost")
	}
	verifyProxy(t, offline, s.f.ProbeURL, s.u.Allocation(t, "a"))
	s.clock.advance(offline.Config.LeaseExpiresAt.Sub(s.clock.Now()) + time.Second)
	waitSnapshot(t, c, time.Minute, func(v port.Snapshot) bool {
		return v.Connection.State == port.StateConfigInvalid && v.Connection.Problem != nil && v.Connection.Problem.Code == port.ProblemLeaseExpired
	})
	assertStopped(t, p, path)
	if !errors.Is(c.Connect(ctx, ""), port.ErrConfigUnavailable) {
		t.Fatal("accepted expired lease")
	}
	must(t, c.Disconnect(ctx))
}
func TestStackTerminalSessions(t *testing.T) {
	for _, tc := range []struct{ key, action string }{{"u5", "disabled"}, {"u6", "expired"}, {"u7", "revoked"}} {
		t.Run(tc.action, func(t *testing.T) {
			s := stackStart(t, tc.key)
			c := s.c
			ctx := t.Context()
			must(t, c.Connect(ctx, ""))
			_, path := activeFile(t, c)
			p := c.Snapshot().LocalProxy
			admin := s.f.AdminClient()
			switch tc.action {
			case "disabled":
				admin.DisableUser(t, s.u.ID, "CC2 fixture disabled")
			case "revoked":
				admin.ForceLogout(t, s.u.ID)
			case "expired":
				resp, e := http.Get(s.f.APIURL + "/client/v1/signing-keys")
				must(t, e)
				resp.Body.Close()
				now, e := http.ParseTime(resp.Header.Get("Date"))
				must(t, e)
				var user struct{ Version int }
				admin.Must(t, "GET", "/users/"+s.u.ID, nil, &user, 200)
				admin.Must(t, "PATCH", "/users/"+s.u.ID, map[string]any{"version": user.Version, "expires_at": now.Add(time.Second)}, nil, 200)
			}
			deadline := time.NewTimer(2 * time.Minute)
			defer deadline.Stop()
			for c.Snapshot().Session.Status == port.SessionSignedIn {
				select {
				case <-deadline.C:
					t.Fatal("terminal event or refusal missing")
				case <-time.After(time.Second):
					c.RefreshConfig(ctx)
				}
			}
			v := waitSnapshot(t, c, time.Minute, func(v port.Snapshot) bool {
				return v.Connection.State == port.StateDisconnected && v.Config.Version == 0
			})
			switch tc.action {
			case "revoked":
				if v.Session.Status != port.SessionSignedOut || v.Session.Ended == nil || (v.Session.Ended.Reason != port.ReasonAdmin && v.Session.Ended.Reason != port.ReasonRevoked) {
					t.Fatal("missing revocation reason")
				}
			default:
				if v.Session.Status != port.SessionBlocked || v.Session.Blocked == nil || string(v.Session.Blocked.Kind) != tc.action {
					t.Fatal("missing account block")
				}
			}
			if tc.action == "disabled" {
				waitSnapshot(t, c, 5*time.Second, func(v port.Snapshot) bool {
					b := v.Session.Blocked
					return b != nil && b.Reason != nil && *b.Reason == "CC2 fixture disabled"
				})
			}
			assertStopped(t, p, path)
			var count int
			must(t, c.store.QueryRow("SELECT COUNT(*) FROM config_cache").Scan(&count))
			if count != 0 {
				t.Fatal("session cache survived")
			}
		})
	}
}

func exerciseRestarts(t *testing.T, s *stackClient) {
	t.Helper()
	c := s.c
	b := s.u.Allocation(t, "b")
	old := c.Snapshot().LocalProxy
	kill := func() { pid, _ := activeFile(t, c); p, e := os.FindProcess(pid); must(t, e); must(t, p.Kill()) }
	advance := func(n int) {
		state := waitSnapshot(t, c, time.Minute, func(v port.Snapshot) bool {
			return v.Connection.State == port.StateReconnecting && v.Connection.Attempt == n
		})
		if state.Config.Selected != b.ID || state.Connection.AllocationID != b.ID {
			t.Fatal("reconnect switched allocation")
		}
		c.mu.Lock()
		delays := c.bundle.Policy.Reconnect.BackoffSeconds
		c.mu.Unlock()
		delay := time.Duration(delays[min(n, len(delays))-1]) * time.Second
		s.clock.advance(delay - time.Nanosecond)
		if got := c.Snapshot().Connection; got.State != port.StateReconnecting || got.Attempt != n {
			t.Fatal("retried before backoff")
		}
		s.clock.advance(time.Nanosecond)
	}
	kill()
	advance(1)
	state := waitSnapshot(t, c, time.Minute, func(v port.Snapshot) bool { return v.Connection.State == port.StateConnected })
	if *state.LocalProxy != *old {
		t.Fatal("reconnect moved the mixed-port")
	}
	verifyProxy(t, state, s.f.ProbeURL, b)
	kill()
	state = waitSnapshot(t, c, time.Minute, func(v port.Snapshot) bool {
		return v.Connection.State == port.StateReconnecting && v.Connection.Attempt == 1
	})
	// Replace only this test's private executable while no kernel is running.
	path := s.o.Kernel.Path
	must(t, os.Rename(path, path+".good"))
	must(t, os.WriteFile(path, []byte("bad digest"), 0600))
	for n := 1; n <= state.Connection.MaxAttempts; n++ {
		advance(n)
	}
	state = waitSnapshot(t, c, time.Minute, func(v port.Snapshot) bool { return v.Connection.State == port.StateFailed })
	if state.Connection.Problem == nil || state.Connection.Problem.Code != port.ProblemKernelIntegrity || state.LocalProxy != nil {
		t.Fatal("integrity failure did not stop reconnection")
	}
	e := c.Connect(t.Context(), "")
	var pe *port.Error
	if !errors.As(e, &pe) || pe.Problem == nil || pe.Problem.Code != port.ProblemKernelIntegrity {
		t.Fatal("fresh connect bypassed integrity check")
	}
	failed := c.Snapshot().Connection
	if failed.State != port.StateFailed || failed.Step != port.StepStartKernel || failed.Problem == nil || failed.Problem.Code != port.ProblemKernelIntegrity {
		t.Fatalf("unexpected failed connection: %+v", failed)
	}
	must(t, os.Remove(path))
	must(t, os.Rename(path+".good", path))
	must(t, c.Disconnect(t.Context()))
	must(t, c.Connect(t.Context(), ""))
	verifyProxy(t, c.Snapshot(), s.f.ProbeURL, b)
}
