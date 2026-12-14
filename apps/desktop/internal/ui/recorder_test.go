package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// recorder is the other side of port.Core in the page tests: it returns
// the snapshot a test gives it and records which methods the pages call.
// It checks the interface's behavior only; the real core is exercised on
// the test machine (docs/plan/M3d-plan.md section 6.1). It lives in a
// _test.go file, so no build of the program contains it.
type recorder struct {
	mu    sync.Mutex
	snap  port.Snapshot
	calls []string
	// errs makes a method fail; after runs after a method succeeds (to
	// move the snapshot on, as the core would).
	errs  map[string]error
	after map[string]func(r *recorder)
	prefs map[string]string
	logs  []port.LogEntry
	conns []port.Connection
}

func newRecorder(s port.Snapshot) *recorder {
	return &recorder{snap: s, errs: map[string]error{}, after: map[string]func(*recorder){}, prefs: map[string]string{}}
}

func (r *recorder) call(name string, args ...any) error {
	r.mu.Lock()
	r.calls = append(r.calls, strings.TrimSpace(name+" "+fmt.Sprint(args...)))
	err, after := r.errs[name], r.after[name]
	r.mu.Unlock()
	if err == nil && after != nil {
		after(r)
	}
	return err
}

// called reports the calls whose text starts with prefix.
func (r *recorder) called(prefix string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, c := range r.calls {
		if strings.HasPrefix(c, prefix) {
			out = append(out, c)
		}
	}
	return out
}

func (r *recorder) Snapshot() port.Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snap
}
func (r *recorder) Subscribe() (<-chan struct{}, func()) { return make(chan struct{}), func() {} }
func (r *recorder) SetServer(_ context.Context, u string) error {
	return r.call("SetServer", u)
}
func (r *recorder) ConfirmServer(_ context.Context, fps []string) error {
	return r.call("ConfirmServer", strings.Join(fps, ","))
}
func (r *recorder) Login(_ context.Context, req port.LoginRequest) error {
	return r.call("Login", req.Login, " remember=", req.Remember)
}
func (r *recorder) ChangePassword(_ context.Context, cur, next string) error {
	return r.call("ChangePassword", cur, " ", next)
}
func (r *recorder) Logout(context.Context) error               { return r.call("Logout") }
func (r *recorder) Connect(_ context.Context, id string) error { return r.call("Connect", id) }
func (r *recorder) Disconnect(context.Context) error           { return r.call("Disconnect") }
func (r *recorder) SelectAllocation(_ context.Context, id string) error {
	return r.call("SelectAllocation", id)
}
func (r *recorder) RefreshConfig(context.Context) error  { return r.call("RefreshConfig") }
func (r *recorder) RunDiagnostics(context.Context) error { return r.call("RunDiagnostics") }
func (r *recorder) Traffic(context.Context) (<-chan port.TrafficSample, error) {
	ch := make(chan port.TrafficSample, 3)
	at := r.Snapshot().At
	for i := 0; i < 3; i++ {
		ch <- port.TrafficSample{At: at.Add(time.Duration(i) * time.Second), Upload: 1258291, Download: 8808038}
	}
	close(ch)
	return ch, nil
}
func (r *recorder) Connections(context.Context) ([]port.Connection, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.conns, nil
}
func (r *recorder) CloseConnections(context.Context) error { return r.call("CloseConnections") }
func (r *recorder) MeasureDelay(_ context.Context, id string) (time.Duration, error) {
	return 0, r.call("MeasureDelay", id)
}
func (r *recorder) Logs(_ context.Context, q port.LogQuery) ([]port.LogEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	limit := q.Limit
	if limit == 0 {
		limit = 200
	}
	var out []port.LogEntry
	for _, e := range r.logs { // newest first, as the core returns them
		if (q.Kind == "" || e.Kind == q.Kind) && (q.Before.IsZero() || e.At.Before(q.Before)) && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}
func (r *recorder) Preference(k string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.prefs[k]
	return v, ok
}
func (r *recorder) SetPreference(k, v string) error {
	r.mu.Lock()
	r.prefs[k] = v
	r.mu.Unlock()
	return r.call("SetPreference", k, "=", v)
}
func (r *recorder) SetSystemProxyEnabled(_ context.Context, on bool) error {
	return r.call("SetSystemProxyEnabled", on)
}
func (r *recorder) SetConnectionMode(_ context.Context, mode port.ConnectionMode) error {
	return r.call("SetConnectionMode", mode)
}
func (r *recorder) InstallHelper(context.Context) error   { return r.call("InstallHelper") }
func (r *recorder) UninstallHelper(context.Context) error { return r.call("UninstallHelper") }
func (r *recorder) Close() error                          { return nil }

var _ port.Core = (*recorder)(nil)

// harness is an App on a recorder in an in-memory tester.
type harness struct {
	t     *testing.T
	rec   *recorder
	app   *App
	tt    *mui.Tester
	saved map[string][]byte
}

func newHarness(t *testing.T, s port.Snapshot, lang string) *harness {
	t.Helper()
	h := &harness{t: t, rec: newRecorder(s), saved: map[string][]byte{}}
	h.rec.prefs[prefLang] = lang
	h.app = New(Deps{
		Core: h.rec, ClientVersion: "0.3.0", KernelVersion: "v1.19.34",
		Licenses:      []License{{Name: "Mihomo", License: "GPL-3.0", Note: "作为未修改的独立程序随客户端分发", Source: "https://github.com/MetaCubeX/mihomo/tree/v1.19.34"}, {Name: "Lucide", License: "ISC"}},
		LicenseText:   func() string { return "GNU GENERAL PUBLIC LICENSE" },
		BuiltinServer: "https://ainm.invalid",
		Save: func(name string, data []byte) (string, error) {
			h.saved[name] = data
			return "/tmp/" + name, nil
		},
		Go: func(fn func()) { fn() }, Post: func(fn func()) { fn() },
		Now: func() time.Time { return s.At },
	})
	h.tt = mui.NewTester(h.app.View, 1200, 760)
	return h
}

// set replaces the snapshot, as a change from the core.
func (h *harness) set(s port.Snapshot) {
	h.rec.mu.Lock()
	h.rec.snap = s
	h.rec.mu.Unlock()
	h.app.Refresh()
	h.tt.Frame()
}

// change edits the core's snapshot without telling the interface, which
// reads it when its next call returns.
func (h *harness) change(f func(s *port.Snapshot)) {
	h.rec.mu.Lock()
	f(&h.rec.snap)
	h.rec.mu.Unlock()
}

// controlRoles are the roles press and disabled look for.
var controlRoles = []mui.Role{mui.RoleButton, mui.RoleSwitch, mui.RoleCheckBox, mui.RoleTab, mui.RoleOption, mui.RoleTextField, mui.RoleRadio}

// press clicks the control with that role and accessible name.
func (h *harness) press(name string) {
	h.t.Helper()
	for _, role := range controlRoles {
		if a, ok := h.tt.AccessByRole(role, name); ok {
			if a.Disabled {
				h.t.Fatalf("%q is disabled", name)
			}
			b := a.Bounds
			h.tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
			return
		}
	}
	if err := h.tt.Click(name); err != nil {
		h.t.Fatalf("no control named %q (%v); texts: %q", name, err, h.tt.Texts())
	}
}

// disabled reports whether the control with that name is disabled.
func (h *harness) disabled(name string) bool {
	h.t.Helper()
	for _, role := range controlRoles {
		if a, ok := h.tt.AccessByRole(role, name); ok {
			return a.Disabled
		}
	}
	h.t.Fatalf("no control named %q", name)
	return false
}

// fill types text into the field with that accessible name.
func (h *harness) fill(name, text string) {
	h.t.Helper()
	h.press(name)
	h.tt.Type(text)
}

func (h *harness) has(text string) bool { return h.tt.HasText(text) }

func (h *harness) mustHave(texts ...string) {
	h.t.Helper()
	for _, s := range texts {
		if !h.tt.HasText(s) {
			h.t.Errorf("%q is not shown; texts: %q", s, h.tt.Texts())
		}
	}
}

func (h *harness) tr(key string, pairs ...any) string { return h.app.trf(key, pairs...) }
