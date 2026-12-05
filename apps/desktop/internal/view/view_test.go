package view

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

var t0 = time.Date(2026, 12, 5, 14, 32, 0, 0, time.UTC)

func str(s string) *string { return &s }
func num(n int) *int       { return &n }

func allocs() []port.Allocation {
	return []port.Allocation{
		{ID: "a1", Label: "美西住宅专线 01", IsDefault: true, IP: port.IPInfo{Address: "203.0.113.10", Version: 4, Country: str("美国"), Region: str("加利福尼亚"), City: str("洛杉矶"), ASN: num(64500), ISP: str("示例"), Type: "residential"},
			Node: port.NodeInfo{ID: "n1", Name: "us-w-1", Protocol: "vless", Network: "tcp", Security: "reality"}, Delay: &port.Delay{Value: 86 * time.Millisecond, OK: true, At: t0}},
		{ID: "a2", Label: "东京机房 02", IP: port.IPInfo{Address: "198.51.100.44", Version: 4, City: str("东京"), Type: "datacenter"},
			Node: port.NodeInfo{ID: "n2", Protocol: "trojan", Network: "tcp", Security: "tls"}},
	}
}

// snap is a signed-in client with a valid configuration of two allocations.
func snap(state port.ConnectionState) port.Snapshot {
	s := port.Snapshot{
		At: t0, RememberAvailable: true,
		Server:      port.ServerState{BaseURL: "https://ainm.example.com", BuiltIn: true, Trust: port.TrustTrusted},
		Session:     port.SessionState{Status: port.SessionSignedIn, User: &port.User{Username: "demo-user", DisplayName: "Demo", DeviceName: "demo-laptop", DeviceCount: 2, DeviceLimit: 3}},
		Config:      port.ConfigState{Version: 42, Valid: true, Mode: "rule", Allocations: allocs(), Selected: "a1", LeaseExpiresAt: t0.Add(23 * time.Hour)},
		Connection:  port.ConnectionStatus{State: state, Since: t0.Add(-42 * time.Minute)},
		Diagnostics: port.DiagnosticsState{Verdict: port.VerdictUnknown},
		SystemProxy: port.SystemProxyState{Enabled: true, Status: port.SystemProxyOff},
	}
	c := &s.Connection
	switch state {
	case port.StateConnecting:
		c.Step, c.AllocationID = port.StepStartKernel, "a1"
	case port.StateConnected:
		c.AllocationID = "a1"
		c.Egress = &port.Egress{IP: "203.0.113.10", Expected: "203.0.113.10", Matches: true, At: t0}
		s.LocalProxy = &port.LocalProxy{Host: "127.0.0.1", Port: 7890}
		s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyApplied, Address: "127.0.0.1:7890"}
	case port.StateReconnecting:
		c.AllocationID, c.Attempt, c.MaxAttempts = "a1", 3, 5
		c.Problem = &port.Problem{Code: port.ProblemKernelExited}
		c.Egress = &port.Egress{IP: "203.0.113.10", Expected: "203.0.113.10", Matches: true, At: t0}
		s.LocalProxy = &port.LocalProxy{Host: "127.0.0.1", Port: 7890}
		s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyApplied, Address: "127.0.0.1:7890"}
	case port.StateDisconnecting:
		s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyApplied, Address: "127.0.0.1:7890"}
	case port.StateFailed:
		c.Problem = &port.Problem{Code: port.ProblemNodeUnreachable}
	case port.StateConfigInvalid:
		c.Problem = &port.Problem{Code: port.ProblemLeaseExpired}
		s.Config.Valid, s.Config.Selected = false, ""
	case port.StateBlocked:
		c.Problem = &port.Problem{Code: port.ProblemNodeUnreachable}
	}
	return s
}

func revokedSnap(wasLive bool) (port.Snapshot, Recall) {
	before := snap(port.StateDisconnected)
	if wasLive {
		before = snap(port.StateConnected)
	}
	before.Config.Selected = "a2"
	if wasLive {
		before.Connection.AllocationID = "a2"
	}
	r := Remember(Recall{}, before)
	s := snap(port.StateDisconnected)
	s.Config.Allocations = s.Config.Allocations[:1]
	s.Config.Selected = ""
	s.Connection = port.ConnectionStatus{State: port.StateConfigInvalid, Problem: &port.Problem{Code: port.ProblemAllocationRevoked}, Since: t0}
	return s, Remember(r, s)
}

func TestConsoleStates(t *testing.T) {
	for _, tc := range []struct {
		state    port.ConnectionState
		button   string
		enabled  bool
		act      ActionKind
		ring     Tone
		motion   Motion
		selector bool
	}{
		{port.StateDisconnected, "conn.button.connect", true, ActConnect, ToneNeutral, MotionStatic, true},
		{port.StateConnecting, "conn.button.cancel", true, ActDisconnect, ToneAccent, MotionSpin, false},
		{port.StateConnected, "conn.button.disconnect", true, ActDisconnect, ToneSuccess, MotionGlow, true},
		{port.StateDisconnecting, "conn.button.disconnecting", false, ActNone, ToneNeutral, MotionStatic, false},
		{port.StateReconnecting, "conn.button.stop_reconnect", true, ActDisconnect, ToneWarning, MotionPulse, false},
		{port.StateFailed, "conn.button.retry", true, ActRetry, ToneDanger, MotionStatic, true},
		{port.StateConfigInvalid, "conn.button.refresh_config", true, ActRefreshConfig, ToneWarning, MotionStatic, true},
		{port.StateBlocked, "conn.button.restore", false, ActNone, ToneDanger, MotionStatic, true},
	} {
		t.Run(string(tc.state), func(t *testing.T) {
			v := ConsoleOf(snap(tc.state), Recall{})
			if v.Button.Key != tc.button || v.ButtonEnabled != tc.enabled || v.ButtonAction.Kind != tc.act {
				t.Errorf("button %s enabled=%v act=%s, want %s %v %s", v.Button.Key, v.ButtonEnabled, v.ButtonAction.Kind, tc.button, tc.enabled, tc.act)
			}
			if v.Ring != tc.ring || v.Motion != tc.motion {
				t.Errorf("ring %s/%s, want %s/%s", v.Ring, v.Motion, tc.ring, tc.motion)
			}
			if v.Selector.Enabled != tc.selector {
				t.Errorf("selector enabled=%v, want %v", v.Selector.Enabled, tc.selector)
			}
			if v.State.Key != "conn.state."+string(tc.state) {
				t.Errorf("state %s", v.State.Key)
			}
			if (tc.state == port.StateConnecting) != (len(v.Steps) == 4) {
				t.Errorf("steps %d", len(v.Steps))
			}
			wantCard := tc.state == port.StateFailed || tc.state == port.StateConfigInvalid
			if (v.Problem != nil) != wantCard {
				t.Errorf("problem card %v, want %v", v.Problem != nil, wantCard)
			}
			if len(v.Cards) != 6 {
				t.Errorf("%d cards", len(v.Cards))
			}
		})
	}
}

// Banners overlay the states: in every state the button, ring and selector
// stay as without a banner, and the banner shown is the highest that holds
// (10-ui-ux 3.3).
func TestStatesTimesBanners(t *testing.T) {
	scenarios := map[string]struct {
		apply func(*port.Snapshot)
		want  func(state port.ConnectionState) BannerKind
	}{
		"none":    {func(*port.Snapshot) {}, func(port.ConnectionState) BannerKind { return "" }},
		"offline": {func(s *port.Snapshot) { s.Sync.Offline = true }, func(port.ConnectionState) BannerKind { return BannerOffline }},
		"restore_failed": {func(s *port.Snapshot) {
			s.Sync.Offline = true
			s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyFailed, Problem: &port.Problem{Code: port.ProblemSystemProxyRestore}}
		}, func(port.ConnectionState) BannerKind { return BannerRestoreFailed }},
		"set_failed": {func(s *port.Snapshot) {
			s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyFailed, Problem: &port.Problem{Code: port.ProblemSystemProxySet}}
		}, func(port.ConnectionState) BannerKind { return BannerSetFailed }},
		"changed": {func(s *port.Snapshot) {
			s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyChanged}
		}, func(port.ConnectionState) BannerKind { return BannerProxyChanged }},
		"mismatch_and_changed": {func(s *port.Snapshot) {
			s.Connection.Egress = &port.Egress{IP: "198.51.100.7", Expected: "203.0.113.10"}
			s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyChanged}
		}, func(st port.ConnectionState) BannerKind {
			if st == port.StateConnected || st == port.StateReconnecting {
				return BannerMismatch
			}
			return BannerProxyChanged
		}},
	}
	for _, st := range knownConsts["ConnectionState"] {
		state := port.ConnectionState(st)
		base := ConsoleOf(snap(state), Recall{})
		for name, sc := range scenarios {
			s := snap(state)
			sc.apply(&s)
			v := ConsoleOf(s, Recall{})
			if v.Button.Key != base.Button.Key || v.ButtonEnabled != base.ButtonEnabled || v.ButtonAction != base.ButtonAction || v.Ring != base.Ring || v.Motion != base.Motion || v.Selector.Enabled != base.Selector.Enabled {
				t.Errorf("%s × %s: the banner changed the controls", st, name)
			}
			var got BannerKind
			if top := Top(Banners(s, Recall{}), Recall{}); top != nil {
				got = top.Kind
			}
			if want := sc.want(state); got != want {
				t.Errorf("%s × %s: banner %q, want %q", st, name, got, want)
			}
		}
	}
}

func TestConsoleDetails(t *testing.T) {
	v := ConsoleOf(snap(port.StateConnected), Recall{})
	if v.Duration != "00:42:00" || v.Egress != "203.0.113.10" || v.EgressNote.Key != "conn.egress.matches" || v.Latency != "86" || v.Port != "127.0.0.1:7890" || !v.EnvEnabled || v.SysProxy.Key != "conn.sysproxy.applied" {
		t.Errorf("connected details: %+v", v)
	}
	if v.Header.IP != "203.0.113.10" || v.Header.Place.Args["place"] != "美国 · 加利福尼亚 · 洛杉矶" {
		t.Errorf("header %+v", v.Header)
	}

	s := snap(port.StateConnected)
	s.Connection.Egress = &port.Egress{IP: "198.51.100.7", Expected: "203.0.113.10", At: t0}
	v = ConsoleOf(s, Recall{})
	if v.Egress != "198.51.100.7" || v.EgressTone != ToneDanger || v.EgressNote.Key != "conn.egress.mismatch" || v.Header.IPTone != ToneDanger || v.Header.Place.Key != "shell.header.mismatch" {
		t.Errorf("mismatch: %+v", v)
	}

	s = snap(port.StateConnected)
	s.Connection.Egress = nil
	if v = ConsoleOf(s, Recall{}); v.EgressNote.Key != "conn.egress.checking" || v.Header.Place.Key != "shell.header.checking" {
		t.Errorf("no egress yet: %s", v.EgressNote.Key)
	}
	s.Diagnostics.Items = []port.DiagItem{{Kind: port.DiagEgress, Status: port.DiagUnknown, Problem: &port.Problem{Code: port.ProblemEgressUnknown}}}
	if v = ConsoleOf(s, Recall{}); v.EgressNote.Key != "conn.egress.unknown" || v.NoteTone != ToneWarning {
		t.Errorf("egress unknown: %s", v.EgressNote.Key)
	}

	v = ConsoleOf(snap(port.StateReconnecting), Recall{})
	if !v.RatesZero || len(v.Sub) != 2 || v.Sub[0].Key != "conn.sub.reconnecting" || v.Sub[0].Args["n"] != 3 || v.Sub[0].Args["max"] != 5 || v.Sub[1].Key != "conn.sub.no_auto_switch" || v.EgressNote.Key != "conn.egress.last_matched" {
		t.Errorf("reconnecting: %+v", v)
	}
	if _, ok := v.Sub[0].Args["seconds"]; ok {
		t.Error("reconnecting must not show a countdown (10-ui-ux 3.12)")
	}

	v = ConsoleOf(snap(port.StateDisconnected), Recall{})
	if v.EgressCaption.Key != "conn.egress.expected" || v.Egress != "203.0.113.10" || v.Latency != "—" || v.Port != "—" || v.EnvEnabled || v.RatesLive {
		t.Errorf("disconnected: %+v", v)
	}

	d := snap(port.StateDisconnecting)
	if v = ConsoleOf(d, Recall{}); v.Sub[0].Key != "conn.sub.restoring_proxy" {
		t.Errorf("disconnecting with the proxy set: %s", v.Sub[0].Key)
	}
	d.SystemProxy.Status = port.SystemProxyOff
	if v = ConsoleOf(d, Recall{}); v.Sub[0].Key != "conn.sub.disconnecting" {
		t.Errorf("disconnecting without the proxy: %s", v.Sub[0].Key)
	}

	f := ConsoleOf(snap(port.StateFailed), Recall{})
	if f.Problem.Facts[0].Value != "node_unreachable" || f.Problem.Links[0].Action.Kind != ActShowDiagnostics || f.Problem.Links[1].Action.Kind != ActShowLogs {
		t.Errorf("failed card %+v", f.Problem)
	}
	ci := snap(port.StateConfigInvalid)
	ci.Sync.LastSync = t0.Add(-25 * time.Hour)
	if v = ConsoleOf(ci, Recall{}); len(v.Problem.Facts) != 3 || v.Problem.Facts[0].Value != "v42" {
		t.Errorf("config invalid card %+v", v.Problem)
	}
}

func TestConnectingSteps(t *testing.T) {
	s := snap(port.StateConnecting)
	s.Connection.Step = port.StepValidateConfig
	r := Remember(Recall{}, s)
	s.Connection.Step, s.At = port.StepStartKernel, t0.Add(200*time.Millisecond)
	r = Remember(r, s)
	v := ConsoleOf(s, r)
	if v.Steps[0].State != StepDone || v.Steps[0].Took != "0.2" || v.Steps[1].State != StepNow || v.Steps[2].State != StepTodo {
		t.Errorf("steps %+v", v.Steps)
	}
	if v.Sub[0].Args["n"] != 2 || v.Sub[0].Args["total"] != 4 {
		t.Errorf("sub %+v", v.Sub[0])
	}
	// A new attempt starts its steps again.
	s.Connection.Since = t0.Add(time.Minute)
	s.Connection.Step = port.StepEstablish
	r = Remember(r, s)
	if v = ConsoleOf(s, r); v.Steps[0].Took != "" {
		t.Errorf("a new attempt kept the old timings: %+v", v.Steps)
	}
}

func TestRevoked(t *testing.T) {
	for _, live := range []bool{true, false} {
		s, r := revokedSnap(live)
		v := ConsoleOf(s, r)
		if v.Problem != nil || v.ButtonEnabled || v.Button.Key != "conn.button.connect" || v.Ring != ToneNeutral || v.State.Key != "conn.state.disconnected" {
			t.Errorf("live=%v: %+v", live, v)
		}
		if v.Selector.Shown != "" || v.Selector.Placeholder.Key != "conn.selector.choose" || v.Selector.Note.Args["n"] != 1 {
			t.Errorf("live=%v selector %+v", live, v.Selector)
		}
		top := Top(Banners(s, r), r)
		if top == nil || top.Kind != BannerRevoked || top.Title.Key != "banner.revoked.title_named" || top.Title.Args["name"] != "东京机房 02" {
			t.Fatalf("live=%v banner %+v", live, top)
		}
		wantBody := "banner.revoked.body"
		if live {
			wantBody = "banner.revoked.body_was_connected"
		}
		if top.Body[0].Key != wantBody || top.Actions[0].Action.Kind != ActDismiss {
			t.Errorf("live=%v body %s", live, top.Body[0].Key)
		}
		if tr := TrayOf(s, r); tr.Items[2].Action.Kind != ActOpenSelector || tr.Items[2].Label.Key != "shell.tray.choose_ip" || tr.Icon != TrayOff {
			t.Errorf("live=%v tray %+v", live, tr.Items[2])
		}
	}
	// Without a name seen in this run.
	s, _ := revokedSnap(false)
	r := Remember(Recall{}, s)
	if top := Top(Banners(s, r), r); top.Title.Key != "banner.revoked.title" {
		t.Errorf("unnamed banner %s", top.Title.Key)
	}
	// No allocations left.
	s.Config.Allocations = nil
	if v := ConsoleOf(s, r); v.Selector.Placeholder.Key != "conn.selector.none" || v.Selector.Enabled {
		t.Errorf("no allocations %+v", v.Selector)
	}
}

// Selected is empty after a first sign-in and after a lease recovery:
// that is not a revocation, the default is shown and connecting works.
func TestNothingSelectedIsNotRevoked(t *testing.T) {
	s := snap(port.StateDisconnected)
	s.Config.Selected = ""
	s.Config.Allocations[0].IsDefault, s.Config.Allocations[1].IsDefault = false, true
	v := ConsoleOf(s, Recall{})
	if !v.ButtonEnabled || v.ButtonAction.Allocation != "a2" || v.Selector.Shown != "a2" {
		t.Errorf("default not used: %+v", v)
	}
	if tr := TrayOf(s, Recall{}); tr.Items[2].Label.Key != "shell.tray.connect" || !tr.Items[2].Enabled {
		t.Errorf("tray %+v", tr.Items[2])
	}
	s.Config.Allocations[1].IsDefault = false
	if v = ConsoleOf(s, Recall{}); v.Selector.Shown != "a1" {
		t.Errorf("first not used: %s", v.Selector.Shown)
	}
}

func TestBannerPriority(t *testing.T) {
	s, r := revokedSnap(true)
	s.Sync.Offline = true
	s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyFailed, Problem: &port.Problem{Code: port.ProblemSystemProxyRestore}}
	got := kinds(Banners(s, r))
	if fmt.Sprint(got) != "[revoked restore_failed offline]" {
		t.Errorf("order %v", got)
	}
	if top := Top(Banners(s, r), r); top.Kind != BannerRevoked {
		t.Errorf("top %s", top.Kind)
	}
	r = Dismiss(r, "revoked:a2")
	if top := Top(Banners(s, r), r); top.Kind != BannerRestoreFailed {
		t.Errorf("after dismissal %s", top.Kind)
	}
	// The dismissal goes once the condition is gone, so it shows again later.
	r = Remember(r, snap(port.StateDisconnected))
	if len(r.Dismissed) != 0 {
		t.Errorf("dismissal kept: %v", r.Dismissed)
	}

	c := snap(port.StateConnected)
	c.Connection.Egress.Matches, c.Connection.Egress.IP = false, "198.51.100.7"
	c.Sync.Offline, c.Sync.LastSync = true, t0.Add(-12*time.Minute)
	c.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyChanged, Problem: &port.Problem{Code: port.ProblemSystemProxyChanged}}
	bs := Banners(c, Recall{})
	if fmt.Sprint(kinds(bs)) != "[mismatch proxy_changed offline]" {
		t.Errorf("order %v", kinds(bs))
	}
	if bs[0].Body[0].Args["observed"] != "198.51.100.7" || bs[0].Actions[0].Action.Kind != ActRunDiagnostics {
		t.Errorf("mismatch banner %+v", bs[0])
	}
	if a := bs[1].Actions[0].Action; a.Kind != ActSetSystemProxy || !a.Enabled {
		t.Errorf("changed while connected: %+v", a)
	}
	if a := bs[2].Actions[0].Action; a.Kind != ActRefreshConfig || bs[2].Tone != ToneNeutral || len(bs[2].Body) != 3 {
		t.Errorf("offline %+v", bs[2])
	}

	d := snap(port.StateDisconnected)
	d.SystemProxy = port.SystemProxyState{Enabled: false, Status: port.SystemProxyChanged}
	if a := Banners(d, Recall{})[0].Actions[0].Action; a.Kind != ActDismiss {
		t.Errorf("changed while disconnected: %+v", a)
	}
	d.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyFailed, Problem: &port.Problem{Code: port.ProblemSystemProxySet}}
	b := Banners(d, Recall{})[0]
	if b.Kind != BannerSetFailed || b.Tone != ToneWarning || b.LinuxHint.Key == "" || b.Actions[0].Action != (Action{Kind: ActSetSystemProxy, Enabled: true}) {
		t.Errorf("set failed %+v", b)
	}
	d.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyFailed, Problem: &port.Problem{Code: port.ProblemSystemProxyRestore}}
	b = Banners(d, Recall{})[0]
	if b.Kind != BannerRestoreFailed || b.Tone != ToneDanger || b.Actions[0].Action != (Action{Kind: ActRetryRestore, Enabled: true}) || b.Actions[1].Action.Kind != ActShowLogs {
		t.Errorf("restore failed while disconnected %+v", b)
	}
	cr := snap(port.StateConnected)
	cr.SystemProxy = d.SystemProxy
	if b = Banners(cr, Recall{})[0]; len(b.Actions) != 1 || b.Actions[0].Action.Kind != ActShowLogs {
		t.Errorf("restore failed while connected offers %+v", b.Actions)
	}
	// Unsupported is no banner; nothing while signed out.
	d.SystemProxy = port.SystemProxyState{Status: port.SystemProxyUnsupported}
	if len(Banners(d, Recall{})) != 0 {
		t.Error("unsupported made a banner")
	}
	d.Session.Status = port.SessionSignedOut
	d.Sync.Offline = true
	if len(Banners(d, Recall{})) != 0 {
		t.Error("banner while signed out")
	}
}

func kinds(bs []Banner) []BannerKind {
	var out []BannerKind
	for _, b := range bs {
		out = append(out, b.Kind)
	}
	return out
}

func TestVerdictAndCards(t *testing.T) {
	for v, want := range map[port.Verdict][2]string{
		port.VerdictSafe: {"shell.verdict.safe", "success"}, port.VerdictWarning: {"shell.verdict.warning", "warning"},
		port.VerdictDanger: {"shell.verdict.danger", "danger"}, port.VerdictUnknown: {"shell.verdict.unknown", "neutral"},
	} {
		if txt, tone := VerdictText(v); txt.Key != want[0] || string(tone) != want[1] {
			t.Errorf("%s: %s %s", v, txt.Key, tone)
		}
	}
	s := snap(port.StateConnected)
	s.Diagnostics = port.DiagnosticsState{Verdict: port.VerdictSafe, Items: []port.DiagItem{
		{Kind: port.DiagEgress, Status: port.DiagPass}, {Kind: port.DiagDNS, Status: port.DiagPass},
		{Kind: port.DiagIPv6, Status: port.DiagFail, Problem: &port.Problem{Code: port.ProblemIPv6Exposed}},
		{Kind: port.DiagDirect, Status: port.DiagUnknown},
		{Kind: port.DiagWebRTC, Status: port.DiagComingSoon}, {Kind: port.DiagTimezone, Status: port.DiagComingSoon},
	}}
	cards := Cards(s)
	var order []string
	for _, c := range cards {
		order = append(order, string(c.Kind))
	}
	if strings.Join(order, ",") != "egress,dns,ipv6,direct,webrtc,timezone" {
		t.Errorf("order %v", order)
	}
	if cards[0].Status.Key != "diag.status.pass" || cards[2].Tone != ToneDanger || cards[2].Note.Key != "problem.title.ipv6_exposed" || cards[3].Note.Key != "diag.note.not_run" {
		t.Errorf("cards %+v", cards)
	}
	if cards[4].Clickable || cards[4].Status.Key != "diag.status.coming_soon" || cards[5].Clickable {
		t.Errorf("coming soon %+v", cards[4])
	}
	s.Diagnostics.Running = true
	if c := Cards(s); c[0].Status.Key != "diag.status.running" || c[4].Status.Key != "diag.status.coming_soon" {
		t.Errorf("running %+v", c[0])
	}
	if c := Cards(snap(port.StateConnecting)); c[0].Note.Key != "diag.note.after_connect_auto" || c[5].Status.Key != "diag.status.coming_soon" {
		t.Errorf("connecting, no items: %+v", c)
	}
	if c := Cards(snap(port.StateDisconnected)); c[1].Note.Key != "diag.note.after_connect" {
		t.Errorf("disconnected: %+v", c[1])
	}
}

// Every text a view produces is in Keys(), and keys have the form
// domain.page.element.
func TestKeysComplete(t *testing.T) {
	known := map[string]bool{}
	for _, k := range Keys() {
		known[k] = true
		if !regexp.MustCompile(`^[a-z0-9_]+\.[a-z0-9_]+\.[a-z0-9_.]+$`).MatchString(k) {
			t.Errorf("key %q is not domain.page.element", k)
		}
	}
	seen := map[string]bool{}
	visit := func(v any) { collect(reflect.ValueOf(v), seen) }
	consts := knownConsts
	var snaps []port.Snapshot
	for _, st := range consts["ConnectionState"] {
		snaps = append(snaps, snap(port.ConnectionState(st)))
	}
	rs, rr := revokedSnap(true)
	snaps = append(snaps, rs)
	for _, sp := range []port.SystemProxyState{
		{Status: port.SystemProxyFailed, Problem: &port.Problem{Code: port.ProblemSystemProxyRestore}},
		{Status: port.SystemProxyFailed, Problem: &port.Problem{Code: port.ProblemSystemProxySet}},
		{Status: port.SystemProxyChanged}, {Status: port.SystemProxyUnsupported, Problem: &port.Problem{Code: port.ProblemSystemProxyUnsupported, Detail: "XFCE"}},
	} {
		s := snap(port.StateConnected)
		s.SystemProxy, s.Sync.Offline, s.Sync.LastSync = sp, true, t0.Add(-3*time.Hour)
		s.Config.Rejected = &port.RejectedConfig{Problem: port.Problem{Code: port.ProblemConfigSignature}, At: t0}
		s.Diagnostics = port.DiagnosticsState{Verdict: port.VerdictDanger, CheckedAt: t0, ExpiresAt: t0.Add(10 * time.Minute), Items: []port.DiagItem{{Kind: port.DiagEgress, Status: port.DiagFail, Observed: "198.51.100.7", Problem: &port.Problem{Code: port.ProblemEgressMismatch}}}}
		snaps = append(snaps, s)
	}
	for _, s := range snaps {
		r := Remember(rr, s)
		visit(ConsoleOf(s, r))
		visit(Banners(s, r))
		visit(TrayOf(s, r))
		visit(DiagnosticsOf(s))
		visit(SettingsOf(s))
		visit(SwitchOf(s, "a2"))
		visit(LoginOf(s, nil, t0))
	}
	so := snap(port.StateDisconnected)
	so.Session = port.SessionState{Status: port.SessionSignedOut}
	visit(TrayOf(so, Recall{}))
	so.Server = port.ServerState{BaseURL: "https://other.example", Trust: port.TrustPending, Pending: []port.ServerKey{{KID: "k1", Fingerprint: strings.Repeat("ab", 32)}}}
	for _, reason := range consts["EndReason"] {
		so.Session.Ended = &port.SessionEnd{Reason: port.EndReason(reason)}
		visit(LoginOf(so, nil, t0))
	}
	for _, code := range consts["ErrorCode"] {
		visit(ErrorText(&port.Error{Code: port.ErrorCode(code)}))
		_, txt := PasswordError(&port.Error{Code: port.ErrorCode(code)})
		visit(txt)
	}
	for _, code := range consts["ProblemCode"] {
		visit(ProblemTitle(port.Problem{Code: port.ProblemCode(code)}))
		visit(ProblemBody(port.Problem{Code: port.ProblemCode(code)}))
	}
	visit(LoginOf(so, &LoginAttempt{Err: &port.Error{Code: port.ErrRateLimited, RetryAfter: 42 * time.Second}, At: t0}, t0))
	bl := snap(port.StateDisconnected)
	bl.Session.Status = port.SessionBlocked
	for _, k := range []port.BlockKind{port.BlockDisabled, port.BlockExpired} {
		bl.Session.Blocked = &port.AccountBlock{Kind: k, Reason: str("合同到期"), ExpiredAt: &t0}
		visit(BlockedOf(bl))
		bl.SystemProxy = port.SystemProxyState{Status: port.SystemProxyFailed, Problem: &port.Problem{Code: port.ProblemSystemProxyRestore}}
		visit(BlockedOf(bl))
		visit(TrayOf(bl, Recall{}))
	}
	for _, m := range []string{"rule", "global", "direct", "other"} {
		visit(ModeText(m))
	}
	for _, typ := range []string{"residential", "datacenter", "mobile", "other", "x"} {
		visit(ipTypeText(typ))
	}
	for _, o := range []Outbound{OutProxy, OutUnexpected, OutServer, OutLAN, OutPolicy} {
		visit(OutboundText(o, "n"))
	}
	for _, l := range []string{"debug", "info", "warning", "error"} {
		txt, _ := LevelText(l)
		visit(txt)
	}
	visit(Ago(t0.Add(-30*time.Second), t0))
	visit(Ago(t0.Add(-3*24*time.Hour), t0))
	visit(Remaining(t0.Add(-time.Second), t0))
	visit(Remaining(t0.Add(30*time.Minute), t0))
	visit(Remaining(t0.Add(72*time.Hour), t0))
	msg, _ := PasswordCheck("a", "b")
	visit(msg)
	visit(BlockedAction(port.BlockDisabled))
	visit(BlockedAction(port.BlockExpired))
	var missing []string
	for k := range seen {
		if !known[k] {
			missing = append(missing, k)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("keys produced but not in Keys(): %v", missing)
	}
	if len(seen) < 150 {
		t.Errorf("only %d keys were produced; the walk misses views", len(seen))
	}
}

// collect walks any value and records the keys of every Text in it.
func collect(v reflect.Value, seen map[string]bool) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			collect(v.Elem(), seen)
		}
	case reflect.Struct:
		if txt, ok := v.Interface().(Text); ok {
			if txt.Key != "" {
				seen[txt.Key] = true
			}
			for _, a := range txt.Args {
				collect(reflect.ValueOf(a), seen)
			}
			return
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				collect(v.Field(i), seen)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			collect(v.Index(i), seen)
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			collect(v.MapIndex(k), seen)
		}
	}
}

func TestTray(t *testing.T) {
	labels := func(tr Tray) string {
		var out []string
		for _, it := range tr.Items {
			l := string(it.Kind)
			if it.Label.Key != "" {
				l += ":" + it.Label.Key
			}
			if (it.Kind == TrayAction || it.Kind == TraySwitchMenu) && !it.Enabled {
				l += "(off)"
			}
			out = append(out, l)
		}
		return strings.Join(out, " ")
	}
	for name, tc := range map[string]struct {
		s    port.Snapshot
		want string
		icon TrayIcon
	}{
		"connected":    {snap(port.StateConnected), "status:shell.tray.status.connected_ip separator action:shell.tray.disconnect switch:shell.tray.switch separator open:shell.tray.open separator quit:shell.tray.quit_restore", TrayOn},
		"reconnecting": {snap(port.StateReconnecting), "status:conn.state.reconnecting separator action:shell.tray.disconnect switch:shell.tray.switch(off) separator open:shell.tray.open separator quit:shell.tray.quit", TrayBusy},
		"disconnected": {snap(port.StateDisconnected), "status:conn.state.disconnected separator action:shell.tray.connect switch:shell.tray.switch separator open:shell.tray.open separator quit:shell.tray.quit", TrayOff},
		"connecting":   {snap(port.StateConnecting), "status:conn.state.connecting separator action:conn.state.connecting(off) switch:shell.tray.switch(off) separator open:shell.tray.open separator quit:shell.tray.quit", TrayBusy},
		"failed":       {snap(port.StateFailed), "status:conn.state.failed separator action:shell.tray.retry switch:shell.tray.switch separator open:shell.tray.open separator quit:shell.tray.quit", TrayDanger},
		"invalid":      {snap(port.StateConfigInvalid), "status:conn.state.config_invalid separator action:shell.tray.refresh_config switch:shell.tray.switch separator open:shell.tray.open separator quit:shell.tray.quit", TrayBusy},
	} {
		tr := TrayOf(tc.s, Recall{})
		if got := labels(tr); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, tc.want)
		}
		if tr.Icon != tc.icon || tr.Tooltip.Key != "shell.tray.tooltip" {
			t.Errorf("%s: icon %s", name, tr.Icon)
		}
	}
	so := snap(port.StateDisconnected)
	so.Session = port.SessionState{Status: port.SessionSignedOut}
	if got := labels(TrayOf(so, Recall{})); got != "open:shell.tray.open quit:shell.tray.quit" {
		t.Errorf("signed out: %s", got)
	}
	c := snap(port.StateConnected)
	sw := TrayOf(c, Recall{}).Items[3]
	if len(sw.Sub) != 2 || !sw.Sub[0].Checked || sw.Sub[0].Enabled || sw.Sub[1].Action != (Action{Kind: ActRequestSwitch, Allocation: "a2"}) {
		t.Errorf("switch submenu %+v", sw.Sub)
	}
	c.Diagnostics.Verdict = port.VerdictDanger
	if TrayOf(c, Recall{}).Icon != TrayDanger {
		t.Error("danger verdict not shown")
	}
	one := snap(port.StateDisconnected)
	one.Config.Allocations = one.Config.Allocations[:1]
	for _, it := range TrayOf(one, Recall{}).Items {
		if it.Kind == TraySwitchMenu {
			t.Error("switch submenu with one allocation")
		}
	}
}

func TestLogin(t *testing.T) {
	s := snap(port.StateDisconnected)
	s.Session = port.SessionState{Status: port.SessionSignedOut}
	for code, key := range map[port.ErrorCode]string{
		port.ErrInvalidCredentials: "error.code.invalid_credentials", port.ErrDeviceLimitReached: "error.code.device_limit_reached",
		port.ErrRateLimited: "error.code.rate_limited", port.ErrAccountDisabled: "error.code.account_disabled",
		port.ErrServiceExpired: "error.code.service_expired", port.ErrDeviceDisabled: "error.code.device_disabled",
		port.ErrServerUnreachable: "error.code.server_unreachable", port.ErrServiceUnavailable: "error.code.server_unreachable",
		port.ErrServerUntrusted: "error.code.server_untrusted", port.ErrServerKeyChanged: "error.code.server_key_changed",
		port.ErrInvalidURL: "error.code.invalid_url", port.ErrValidationFailed: "error.code.validation_failed",
		port.ErrRememberUnavailable: "error.code.remember_unavailable", port.ErrInternal: "error.code.other",
	} {
		v := LoginOf(s, &LoginAttempt{Err: &port.Error{Code: code, DeviceLimit: &port.DeviceLimit{Limit: 3, Used: 3}}, At: t0}, t0)
		if v.Error.Key != key {
			t.Errorf("%s: %s, want %s", code, v.Error.Key, key)
		}
		if v.FieldsInvalid != (code == port.ErrInvalidCredentials) {
			t.Errorf("%s: fields invalid %v", code, v.FieldsInvalid)
		}
	}
	if v := LoginOf(s, &LoginAttempt{Err: &port.Error{Code: port.ErrDeviceLimitReached, DeviceLimit: &port.DeviceLimit{Limit: 3}}}, t0); v.Error.Args["limit"] != 3 {
		t.Errorf("device limit %+v", v.Error)
	}
	if txt := ErrorText(errors.New("plain")); txt.Key != "error.code.other" {
		t.Errorf("plain error %+v", txt)
	}
	if txt := ErrorText(fmt.Errorf("wrapped: %w", &port.Error{Code: port.ErrInvalidURL})); txt.Key != "error.code.invalid_url" {
		t.Errorf("wrapped error %+v", txt)
	}
	if txt := ErrorText(&port.Error{Code: "NEW_CODE"}); txt.Key != "error.code.other" || txt.Args["code"] != "NEW_CODE" {
		t.Errorf("unknown code %+v", txt)
	}

	limited := &LoginAttempt{Err: &port.Error{Code: port.ErrRateLimited, RetryAfter: 42 * time.Second}, At: t0}
	v := LoginOf(s, limited, t0.Add(500*time.Millisecond))
	if v.CanSubmit || v.Submit.Key != "login.form.retry_in" || v.Submit.Args["seconds"] != 42 || v.Error.Args["seconds"] != 42 {
		t.Errorf("rate limited %+v", v)
	}
	if v = LoginOf(s, limited, t0.Add(43*time.Second)); !v.CanSubmit || v.Submit.Key != "login.form.submit" {
		t.Errorf("after the limit %+v", v)
	}

	s.RememberAvailable = false
	if v = LoginOf(s, nil, t0); v.ShowRemember || v.NoStore.Key != "login.form.no_store" {
		t.Errorf("no store %+v", v)
	}
	if v.Server.Key != "login.form.server_builtin" || v.Server.Args["url"] != "ainm.example.com" || !v.ServerEditable {
		t.Errorf("server line %+v", v.Server)
	}

	s.Server = port.ServerState{BaseURL: "https://other.example", Trust: port.TrustPending, Pending: []port.ServerKey{{KID: "k-2026-12", Fingerprint: "3f9a21c47be0d5189c2e44a10f6be7d3a8156c902bd4f17e58a3c06d91e24b7f"}}}
	v = LoginOf(s, nil, t0)
	if v.CanSubmit || v.Trust == nil || v.Trust.Keys[0].Lines[0] != "3f9a 21c4 7be0 d518 9c2e 44a1 0f6b e7d3" || v.Trust.Keys[0].Lines[1] != "a815 6c90 2bd4 f17e 58a3 c06d 91e2 4b7f" || len(v.Trust.Fingerprints) != 1 {
		t.Errorf("trust %+v", v.Trust)
	}

	s.Server = port.ServerState{BaseURL: "https://ainm.example.com", BuiltIn: true, Trust: port.TrustTrusted}
	s.Session.Ended = &port.SessionEnd{Reason: port.ReasonDeviceRebound}
	if v = LoginOf(s, nil, t0); v.Ended.Key != "login.ended.notice" || v.Ended.Args["reason"].(Text).Key != "login.ended.device_rebound" {
		t.Errorf("ended %+v", v.Ended)
	}
	s.SystemProxy.Status = port.SystemProxyFailed
	if v = LoginOf(s, nil, t0); v.Ended.Key != "login.ended.notice_proxy_not_restored" {
		t.Errorf("ended without restore %+v", v.Ended)
	}
	s.Session.Ended = nil
	if v = LoginOf(s, nil, t0); !v.Ended.IsZero() {
		t.Error("a notice after the user's own logout")
	}
}

func TestPassword(t *testing.T) {
	if _, ok := PasswordCheck("abcdefghijklm", "abcdefghijkl"); ok {
		t.Error("different passwords passed")
	}
	if _, ok := PasswordCheck("same", "same"); !ok {
		t.Error("same passwords refused")
	}
	if f, txt := PasswordError(&port.Error{Code: port.ErrValidationFailed}); f != FieldNext || txt.Key != "password.form.rules" {
		t.Errorf("validation: %s %s", f, txt.Key)
	}
	if f, txt := PasswordError(&port.Error{Code: port.ErrInvalidCredentials}); f != FieldCurrent || txt.Key != "password.form.wrong_current" {
		t.Errorf("wrong current: %s %s", f, txt.Key)
	}
	if f, _ := PasswordError(&port.Error{Code: port.ErrServerUnreachable}); f != FieldForm {
		t.Errorf("other: %s", f)
	}
}

func TestBlocked(t *testing.T) {
	s := snap(port.StateDisconnected)
	if BlockedOf(s) != nil {
		t.Error("blocked page while signed in")
	}
	s.Session.Status = port.SessionBlocked
	s.Session.Blocked = &port.AccountBlock{Kind: port.BlockDisabled, Reason: str("合同到期，续约后恢复。")}
	b := BlockedOf(s)
	if b.Tone != ToneDanger || b.Title.Key != "blocked.disabled.title" || len(b.Facts) != 3 || b.Facts[1].Value != "合同到期，续约后恢复。" || b.Facts[2].ValueText.Key != "blocked.action.contact" || b.RetryRestore != nil || b.Proxy.Key != "blocked.proxy.restored" {
		t.Errorf("disabled %+v", b)
	}
	s.Session.Blocked.Reason = nil
	if b = BlockedOf(s); len(b.Facts) != 2 {
		t.Errorf("no reason: %+v", b.Facts)
	}
	s.Session.Blocked = &port.AccountBlock{Kind: port.BlockExpired}
	s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyFailed, Problem: &port.Problem{Code: port.ProblemSystemProxyRestore}}
	b = BlockedOf(s)
	if b.Tone != ToneWarning || len(b.Facts) != 2 || b.Facts[1].ValueText.Key != "blocked.action.renew" || b.RetryRestore == nil || *b.RetryRestore != (Action{Kind: ActRetryRestore, Enabled: true}) || b.ProxyTone != ToneDanger {
		t.Errorf("expired %+v", b)
	}
}

func TestSwitch(t *testing.T) {
	if SwitchOf(snap(port.StateConnected), "nope") != nil {
		t.Error("dialog for an unknown allocation")
	}
	v := SwitchOf(snap(port.StateConnected), "a2")
	if !v.Live || v.Title.Key != "switch.live.title" || v.Message.Args["from"] != "美西住宅专线 01" || v.Message.Args["to"] != "东京机房 02" || v.Target != "a2" {
		t.Errorf("live %+v", v)
	}
	if v.Facts[0].ValueText.Args["ip"] != "198.51.100.44" || v.Facts[0].ValueText.Args["version"] != 4 || v.Facts[4].Value != "TROJAN · TCP · TLS" || v.Facts[5].ValueText.Key != "switch.fact.no_expiry" {
		t.Errorf("facts %+v", v.Facts)
	}
	v = SwitchOf(snap(port.StateDisconnected), "a1")
	if v.Live || v.Title.Key != "switch.idle.title" || v.Facts[2].Value != "AS64500 · 示例" {
		t.Errorf("idle %+v", v)
	}
}

func TestProxyEnv(t *testing.T) {
	if ProxyEnv(nil) != nil {
		t.Error("variables without a port")
	}
	vars := ProxyEnv(&port.LocalProxy{Host: "127.0.0.1", Port: 7890})
	want := "HTTPS_PROXY=http://127.0.0.1:7890 HTTP_PROXY=http://127.0.0.1:7890 ALL_PROXY=socks5://127.0.0.1:7890 NO_PROXY=localhost,127.0.0.1,::1"
	var got []string
	for _, v := range vars {
		got = append(got, v.Name+"="+v.Value)
	}
	if strings.Join(got, " ") != want {
		t.Errorf("vars %v", got)
	}
	if !strings.HasPrefix(ShellPOSIX(vars), `export HTTPS_PROXY="http://127.0.0.1:7890"`) || !strings.HasPrefix(ShellPowerShell(vars), `$env:HTTPS_PROXY="http://127.0.0.1:7890"`) {
		t.Errorf("shells:\n%s\n%s", ShellPOSIX(vars), ShellPowerShell(vars))
	}
}

func TestClassify(t *testing.T) {
	srv := "https://ainm.example.com:8443"
	for _, tc := range []struct {
		c    port.Connection
		want Outbound
	}{
		{port.Connection{Host: "claude.ai", Chain: []string{"us-w-1"}}, OutProxy},
		{port.Connection{Host: "telemetry.example.net", Chain: []string{"DIRECT"}, Unexpected: true}, OutUnexpected},
		{port.Connection{Host: "ainm.example.com", Chain: []string{"DIRECT"}, Rule: "DOMAIN"}, OutServer},
		{port.Connection{Destination: "192.168.0.20", Chain: []string{"DIRECT"}}, OutLAN},
		{port.Connection{Host: "nas.lan", Chain: []string{"DIRECT"}, Rule: "IP-CIDR", RulePayload: "192.168.0.0/16"}, OutLAN},
		{port.Connection{Host: "localhost", Chain: []string{"DIRECT"}}, OutLAN},
		{port.Connection{Host: "nas6.lan", Chain: []string{"DIRECT"}, Rule: "IP-CIDR6", RulePayload: "fc00::/7"}, OutLAN},
		{port.Connection{Host: "cdn.example", Chain: []string{"DIRECT"}, Rule: "DOMAIN-SUFFIX"}, OutPolicy},
	} {
		if got := Classify(tc.c, srv); got != tc.want {
			t.Errorf("%+v: %s, want %s", tc.c, got, tc.want)
		}
	}
	if txt := OutboundText(OutProxy, "us-w-1"); txt.Args["node"] != "us-w-1" {
		t.Errorf("%+v", txt)
	}
}

func TestTotals(t *testing.T) {
	of := t0
	var tot Totals
	tot = tot.Add(of, port.TrafficSample{At: t0, Upload: 100, Download: 1000})
	tot = tot.Add(of, port.TrafficSample{At: t0.Add(time.Second), Upload: 100, Download: 1000})
	tot = tot.Add(of, port.TrafficSample{At: t0.Add(61 * time.Second), Upload: 10, Download: 10}) // a gap counts 5 s
	if tot.Up != 150 || tot.Down != 1050 {
		t.Errorf("totals %+v", tot)
	}
	tot = tot.Add(t0.Add(time.Hour), port.TrafficSample{At: t0.Add(time.Hour), Upload: 1})
	if tot.Up != 0 || tot.Down != 0 {
		t.Errorf("a new connection kept the totals %+v", tot)
	}
}

func TestLogsAndFormat(t *testing.T) {
	entries := []port.LogEntry{{Level: "debug"}, {Level: "info"}, {Level: "warning"}, {Level: "error"}}
	for f, n := range map[LevelFilter]int{LevelAll: 4, LevelWarning: 2, LevelError: 1} {
		if got := len(FilterLogs(entries, f)); got != n {
			t.Errorf("%s: %d entries, want %d", f, got, n)
		}
	}
	for in, want := range map[int64]string{0: "0 B", 512: "512 B", 1229: "1.2 KB", 8808038: "8.4 MB", 3 << 30: "3.0 GB"} {
		if got := Bytes(in); got != want {
			t.Errorf("Bytes(%d) = %s, want %s", in, got, want)
		}
	}
	if Rate(1229) != "1.2 KB/s" || Clock(42*time.Minute+17*time.Second) != "00:42:17" || Clock(27*time.Hour) != "27:00:00" || Millis(86*time.Millisecond) != "86" || Seconds(200*time.Millisecond) != "0.2" {
		t.Error("formats")
	}
	for d, want := range map[time.Duration]string{-time.Second: "time.left.none", 30 * time.Second: "time.left.minutes", 23 * time.Hour: "time.left.hours", 207 * 24 * time.Hour: "time.left.days"} {
		if got := Remaining(t0.Add(d), t0); got.Key != want {
			t.Errorf("Remaining(%s) = %s, want %s", d, got.Key, want)
		}
	}
	if got := Remaining(t0.Add(207*24*time.Hour), t0); got.Args["n"] != 207 {
		t.Errorf("days %+v", got)
	}
	if got := Ago(t0.Add(-12*time.Minute), t0); got.Key != "time.ago.minutes" || got.Args["n"] != 12 {
		t.Errorf("ago %+v", got)
	}
	if !strings.HasPrefix(ReportName(t0), "ainm-report-2026120") || !strings.HasSuffix(ReportName(t0), ".json") {
		t.Errorf("report name %s", ReportName(t0))
	}
}

func TestSettings(t *testing.T) {
	s := snap(port.StateConnected)
	exp := t0.Add(207 * 24 * time.Hour)
	s.Session.User.ExpiresAt, s.Session.User.Email = &exp, str("demo@example.com")
	s.Session.Remembered = true
	s.Server.Trusted = []port.ServerKey{{KID: "k1", Fingerprint: strings.Repeat("0123", 16)}}
	s.Sync = port.SyncState{Channel: port.ChannelEvents, LastSync: t0.Add(-time.Minute)}
	v := SettingsOf(s)
	if !v.ProxyEnabled || !v.ProxyCanChange || v.ProxyNow.Args["address"] != "127.0.0.1:7890" || v.Mode.Key != "settings.general.mode_rule" {
		t.Errorf("general %+v", v)
	}
	if v.ServiceUntil.Args["left"].(Text).Args["n"] != 207 || v.Device.Args["used"] != 2 || v.Remembered.Key != "settings.account.remembered" || v.Email != "demo@example.com" {
		t.Errorf("account %+v", v)
	}
	if v.Trust.Key != "settings.server.trust_trusted" || len(v.Fingerprints) != 1 || v.SyncChannel.Key != "settings.server.sync_events" || v.ConfigVersion != "v42" {
		t.Errorf("server %+v", v)
	}
	s.SystemProxy = port.SystemProxyState{Status: port.SystemProxyUnsupported, Problem: &port.Problem{Code: port.ProblemSystemProxyUnsupported, Detail: "XFCE"}}
	if v = SettingsOf(s); v.ProxyCanChange || v.ProxyNow.Args["desktop"] != "XFCE" {
		t.Errorf("unsupported %+v", v)
	}
	if m := ModeText("Global"); m.Key != "settings.general.mode_global" {
		t.Errorf("mode %+v", m)
	}
}
