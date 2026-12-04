package clientcore

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

func must(t testing.TB, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func options(t testing.TB) port.Options {
	pub, _, e := ed25519.GenerateKey(rand.Reader)
	must(t, e)
	h := sha256.Sum256(pub)
	return port.Options{DataDir: t.TempDir(), Device: port.Device{Name: "desktop", OS: runtime.GOOS, Arch: runtime.GOARCH, ClientVersion: "cc2"}, Kernel: port.Kernel{Path: "missing", SHA256: strings.Repeat("0", 64)}, Server: port.ServerDefaults{BaseURL: "https://built-in.invalid", Keys: []port.ServerKey{{KID: "built-in", PublicKey: base64.RawURLEncoding.EncodeToString(pub), Fingerprint: hex.EncodeToString(h[:])}}}}
}
func TestLifecycle(t *testing.T) {
	o := options(t)
	c, e := New(o)
	must(t, e)
	defer c.Close()
	_, e = New(o)
	if !errors.Is(e, port.ErrInvalidState) {
		t.Fatalf("directory lock: %v", e)
	}
	ch, cancel := c.Subscribe()
	defer cancel()
	if len(ch) != 0 {
		t.Fatal("initial notification")
	}
	for range 3 {
		must(t, c.RunDiagnostics(t.Context()))
	}
	if len(ch) != 1 {
		t.Fatal("notifications were not coalesced")
	}
	<-ch
	s := c.Snapshot()
	if s.Connection.State != port.StateDisconnected || len(s.Diagnostics.Items) != 6 {
		t.Fatal("initial diagnostics")
	}
	for _, i := range s.Diagnostics.Items[:4] {
		if i.Status != port.DiagUnknown || i.Problem == nil || i.Problem.Code != port.ProblemDiagUnavailable {
			t.Fatal(i.Kind)
		}
	}
	must(t, c.SetPreference("theme", "dark"))
	cancel()
	cancel()
	if _, ok := <-ch; ok {
		t.Fatal("subscription still active")
	}
	must(t, c.Close())
	must(t, c.Close())
	last := c.Snapshot()
	if v, ok := c.Preference("theme"); v != "" || ok {
		t.Fatal("closed preferences")
	}
	ctx := t.Context()
	_, traffic := c.Traffic(ctx)
	_, conns := c.Connections(ctx)
	_, delay := c.MeasureDelay(ctx, "")
	_, logs := c.Logs(ctx, port.LogQuery{})
	for _, e := range []error{c.SetServer(ctx, ""), c.ConfirmServer(ctx, nil), c.Login(ctx, port.LoginRequest{}), c.Logout(ctx), c.ChangePassword(ctx, "", ""), c.Connect(ctx, ""), c.Disconnect(ctx), c.SelectAllocation(ctx, ""), c.RefreshConfig(ctx), c.RunDiagnostics(ctx), c.CloseConnections(ctx), traffic, conns, delay, logs, c.SetPreference("", "")} {
		if !errors.Is(e, port.ErrClosed) {
			t.Fatalf("after Close: %v", e)
		}
	}
	ch, cancel = c.Subscribe()
	cancel()
	if _, ok := <-ch; ok || last.Seq != c.Snapshot().Seq {
		t.Fatal("closed snapshot changed")
	}
	c, e = New(o)
	must(t, e)
	defer c.Close()
	v, ok := c.Preference("theme")
	if !ok || v != "dark" {
		t.Fatal("persisted preference missing")
	}
}
func TestOptions(t *testing.T) {
	o := options(t)
	for _, edit := range []func(*port.Options){func(o *port.Options) { o.DataDir = "" }, func(o *port.Options) { o.Kernel.Path = "" }, func(o *port.Options) { o.Kernel.SHA256 = strings.Repeat("A", 64) }, func(o *port.Options) { o.Device.OS = "other" }, func(o *port.Options) { o.Device.Arch = "386" }, func(o *port.Options) { o.Device.Name = "" }} {
		v := o
		edit(&v)
		_, e := New(v)
		if !errors.Is(e, port.ErrValidationFailed) {
			t.Fatal(e)
		}
	}
	o.Server.BaseURL = "http://example.org"
	_, e := New(o)
	if !errors.Is(e, port.ErrInvalidURL) {
		t.Fatal(e)
	}
}

type testClock struct {
	mu     sync.Mutex
	at     time.Time
	timers map[*testTimer]time.Time
}
type testTimer struct {
	duration time.Duration
	clock    *testClock
	ch       chan time.Time
}

func (t *testTimer) C() <-chan time.Time { return t.ch }
func (t *testTimer) Stop() bool {
	c := t.clock
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.timers[t]
	delete(c.timers, t)
	return ok
}
func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.at }
func (c *testClock) NewTimer(d time.Duration) port.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &testTimer{duration: d, clock: c, ch: make(chan time.Time, 1)}
	if d <= 0 {
		t.ch <- c.at
	} else {
		c.timers[t] = c.at.Add(d)
	}
	return t
}
func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
	for t, at := range c.timers {
		if !at.After(c.at) {
			t.ch <- c.at
			delete(c.timers, t)
		}
	}
}
func newClock() *testClock { return &testClock{at: time.Now(), timers: make(map[*testTimer]time.Time)} }

type testSecrets struct {
	values map[string][]byte
	mu     sync.Mutex
}

func (s *testSecrets) snapshot() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out [][]byte
	for _, v := range s.values {
		out = append(out, bytes.Clone(v))
	}
	return out
}
func (s *testSecrets) Get(k string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.values[k]
	if !ok {
		return nil, port.ErrSecretNotFound
	}
	return bytes.Clone(v), nil
}
func (s *testSecrets) Set(k string, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[k] = bytes.Clone(v)
	return nil
}
func (s *testSecrets) Delete(k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, k)
	return nil
}
func waitSnapshot(t testing.TB, c port.Core, d time.Duration, match func(port.Snapshot) bool) port.Snapshot {
	t.Helper()
	ch, cancel := c.Subscribe()
	defer cancel()
	ctx, done := context.WithTimeout(context.Background(), d)
	defer done()
	for {
		s := c.Snapshot()
		if s.Connection.State == port.StateBlocked {
			t.Fatal("M3 entered blocked")
		}
		if match(s) {
			return s
		}
		select {
		case <-ctx.Done():
			t.Fatalf("state deadline: session=%s connection=%s step=%s", s.Session.Status, s.Connection.State, s.Connection.Step)
		case <-ch:
		}
	}
}
func TestDiagnosticDeadline(t *testing.T) {
	clock := newClock()
	o := options(t)
	o.Clock = clock
	c, e := New(o)
	must(t, e)
	defer c.Close()
	must(t, c.RunDiagnostics(t.Context()))
	s := c.Snapshot()
	ch, cancel := c.Subscribe()
	defer cancel()
	clock.advance(s.Diagnostics.ExpiresAt.Sub(s.At) + time.Second)
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("deadline notification missing")
	}
	if c.Snapshot().Diagnostics.Verdict != port.VerdictUnknown {
		t.Fatal("expired verdict")
	}
}
func TestDisconnectDuringEachStep(t *testing.T) {
	order := []port.ConnectStep{port.StepValidateConfig, port.StepStartKernel, port.StepEstablish, port.StepVerifyEgress}
	for index, target := range order {
		t.Run(string(target), func(t *testing.T) {
			o := options(t)
			clock := newClock()
			o.Clock = clock
			v, e := New(o)
			must(t, e)
			c := v.(*core)
			defer c.Close()
			ctx, cancel := context.WithCancel(c.ctx)
			a := &attempt{ctx: ctx, cancel: cancel, done: make(chan struct{})}
			c.mu.Lock()
			c.active = a
			c.setState(port.StateConnecting, "user-choice", nil)
			c.mu.Unlock()
			entered := make(chan struct{})
			var seen []port.ConnectStep
			var stages []stage
			for _, step := range order {
				stages = append(stages, stage{step, func() *port.Problem {
					s := c.Snapshot()
					if s.Connection.Step != step || s.Connection.State != port.StateConnecting {
						t.Errorf("unexpected step %s", s.Connection.Step)
					}
					seen = append(seen, step)
					if step == target {
						close(entered)
						<-a.ctx.Done()
					}
					return nil
				}})
			}
			go func() { c.finish(a, c.runSteps(a, stages...)) }()
			<-entered
			clock.advance(time.Second)
			must(t, c.Disconnect(t.Context()))
			if len(seen) != index+1 || c.Snapshot().Connection.State != port.StateDisconnected || c.Snapshot().Connection.Problem != nil {
				t.Fatal("cancellation crossed a step boundary")
			}
		})
	}
}

func TestConnectionFailures(t *testing.T) {
	for _, code := range []port.ProblemCode{port.ProblemConfigGenerate, port.ProblemConfigKernelReject, port.ProblemKernelStart, port.ProblemKernelIntegrity, port.ProblemNodeUnreachable, port.ProblemLeaseExpired} {
		t.Run(string(code), func(t *testing.T) {
			o := options(t)
			o.Clock = newClock()
			v, e := New(o)
			must(t, e)
			c := v.(*core)
			defer c.Close()
			ctx, cancel := context.WithCancel(c.ctx)
			a := &attempt{ctx: ctx, cancel: cancel, done: make(chan struct{})}
			c.mu.Lock()
			c.active = a
			c.setState(port.StateConnecting, "user-choice", nil)
			c.mu.Unlock()
			p := c.runSteps(a, stage{port.StepValidateConfig, func() *port.Problem { return reason(code) }}, stage{port.StepStartKernel, func() *port.Problem { t.Fatal("continued after failed step"); return nil }})
			c.finish(a, p)
			want := port.StateFailed
			if code == port.ProblemLeaseExpired {
				want = port.StateConfigInvalid
			}
			s := c.Snapshot()
			if s.Connection.State != want || s.Connection.Problem == nil || s.Connection.Problem.Code != code {
				t.Fatal(s.Connection.State)
			}
			must(t, c.Disconnect(t.Context()))
			if c.Snapshot().Connection.State != port.StateDisconnected {
				t.Fatal("failed to reset")
			}
		})
	}
}
