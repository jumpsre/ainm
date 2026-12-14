package view

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// tunSnap is a client connected with TUN: the helper ready, no local port
// and no system proxy.
func tunSnap() port.Snapshot {
	s := snap(port.StateConnected)
	s.ConnectionMode, s.ActiveMode = port.ModeTUN, port.ModeTUN
	s.Helper = port.HelperState{State: port.HelperReady, Version: "0.4.0"}
	s.LocalProxy = nil
	s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyOff}
	return s
}

// fallbackSnap is a client that chose TUN and was connected with the system
// proxy, because the helper was not ready.
func fallbackSnap(state port.HelperStatus) port.Snapshot {
	s := snap(port.StateConnected)
	s.ConnectionMode, s.ActiveMode = port.ModeTUN, port.ModeSystemProxy
	s.Helper = port.HelperState{State: state, Problem: &port.Problem{Code: port.ProblemHelperUnavailable}}
	return s
}

// The service row and the TUN option in every helper state (10-ui-ux 3.8).
func TestMethodByHelperState(t *testing.T) {
	for _, tc := range []struct {
		state  port.HelperStatus
		tun    bool
		key    string
		tone   Tone
		action ServiceAction
		choose MethodChoice
	}{
		{"", false, "settings.method.helper_unsupported", ToneNeutral, ServiceNone, MethodKeep},
		{port.HelperUnsupported, false, "settings.method.helper_unsupported", ToneNeutral, ServiceNone, MethodKeep},
		{port.HelperNotInstalled, true, "settings.method.helper_not_installed", ToneNeutral, ServiceNone, MethodInstall},
		{port.HelperOutdated, true, "settings.method.helper_outdated", ToneWarning, ServiceUpdate, MethodSet},
		{port.HelperReady, true, "settings.method.helper_ready", ToneSuccess, ServiceRemove, MethodSet},
		{port.HelperUnavailable, true, "settings.method.helper_unavailable", ToneWarning, ServiceRemove, MethodSet},
	} {
		s := snap(port.StateDisconnected)
		s.Helper = port.HelperState{State: tc.state, Version: "v0.4.0"}
		v := SettingsOf(s)
		if v.Method != port.ModeSystemProxy || v.TUNEnabled != tc.tun || v.TUNNote.IsZero() != tc.tun {
			t.Errorf("%q: method %s, TUN enabled=%v, note %q", tc.state, v.Method, v.TUNEnabled, v.TUNNote.Key)
		}
		if v.Service.Key != tc.key || v.ServiceTone != tc.tone || v.ServiceAction != tc.action {
			t.Errorf("%q: service %s %s %q", tc.state, v.Service.Key, v.ServiceTone, v.ServiceAction)
		}
		if !v.MethodNote.IsZero() || !v.DNSNote.IsZero() || !v.ServiceProblem.IsZero() {
			t.Errorf("%q: notes without a reason: %+v", tc.state, v)
		}
		if got := ChooseMethod(s, port.ModeTUN); got != tc.choose {
			t.Errorf("%q: choosing TUN is %q, want %q", tc.state, got, tc.choose)
		}
		if got := ChooseMethod(s, port.ModeSystemProxy); got != MethodKeep {
			t.Errorf("%q: choosing the method in use is %q", tc.state, got)
		}
		s.ConnectionMode = port.ModeTUN
		if got := ChooseMethod(s, port.ModeSystemProxy); got != MethodSet {
			t.Errorf("%q: going back to the system proxy is %q", tc.state, got)
		}
		if got := ChooseMethod(s, port.ModeTUN); got != MethodKeep {
			t.Errorf("%q: choosing TUN again is %q", tc.state, got)
		}
	}
	// The installed version is shown once, with or without its "v".
	s := snap(port.StateDisconnected)
	for _, version := range []string{"0.4.0", "v0.4.0"} {
		s.Helper = port.HelperState{State: port.HelperReady, Version: version}
		if v := SettingsOf(s); v.Service.Args["version"] != "0.4.0" {
			t.Errorf("version %q shown as %v", version, v.Service.Args["version"])
		}
	}
	// With TUN chosen and the service gone, the row offers to install it.
	s.ConnectionMode, s.Helper = port.ModeTUN, port.HelperState{State: port.HelperNotInstalled}
	if v := SettingsOf(s); v.Method != port.ModeTUN || v.ServiceAction != ServiceInstall {
		t.Errorf("TUN chosen, not installed: %s %q", v.Method, v.ServiceAction)
	}
}

func TestMethodNotes(t *testing.T) {
	for _, st := range knownConsts["ConnectionState"] {
		state := port.ConnectionState(st)
		live := state == port.StateConnecting || state == port.StateConnected || state == port.StateReconnecting
		if v := SettingsOf(snap(state)); v.MethodNote.IsZero() == live {
			t.Errorf("%s: note %q", st, v.MethodNote.Key)
		}
	}

	// Lookups outside the tunnel are told only for a TUN connection whose
	// DNS check found them there.
	notProxied := port.DiagItem{Kind: port.DiagDNS, Status: port.DiagFail, Problem: &port.Problem{Code: port.ProblemDNSNotProxied}}
	s := tunSnap()
	if v := SettingsOf(s); !v.DNSNote.IsZero() {
		t.Error("a note before the DNS check")
	}
	s.Diagnostics.Items = []port.DiagItem{{Kind: port.DiagDNS, Status: port.DiagPass}}
	if v := SettingsOf(s); !v.DNSNote.IsZero() {
		t.Error("a note with a passed DNS check")
	}
	s.Diagnostics.Items = []port.DiagItem{notProxied}
	if v := SettingsOf(s); v.DNSNote.Key != "settings.method.dns_note" {
		t.Errorf("no note: %+v", v.DNSNote)
	}
	sp := snap(port.StateConnected)
	sp.ActiveMode, sp.Diagnostics.Items = port.ModeSystemProxy, []port.DiagItem{notProxied}
	if v := SettingsOf(sp); !v.DNSNote.IsZero() {
		t.Error("a note with the system proxy")
	}

	for code, want := range map[port.ProblemCode]struct {
		tone Tone
		logs bool
	}{
		port.ProblemHelperInstall:     {ToneDanger, true},
		port.ProblemHelperUninstall:   {ToneDanger, true},
		port.ProblemTUNFailed:         {ToneDanger, true},
		port.ProblemHelperUnavailable: {ToneWarning, false},
	} {
		s := snap(port.StateDisconnected)
		s.Helper = port.HelperState{State: port.HelperNotInstalled, Problem: &port.Problem{Code: code, Detail: "exit status 1"}}
		v := SettingsOf(s)
		if v.ServiceProblem.Key != "problem.body."+string(code) || v.ServiceProblemTone != want.tone || v.ServiceLogs != want.logs {
			t.Errorf("%s: %s %s logs=%v", code, v.ServiceProblem.Key, v.ServiceProblemTone, v.ServiceLogs)
		}
	}
}

// The fallback banner sits between "changed by another program" and
// "offline", and the console names the method in place (10-ui-ux 3.3).
func TestFallbackBanner(t *testing.T) {
	s := fallbackSnap(port.HelperNotInstalled)
	s.Sync.Offline = true
	bs := Banners(s, Recall{})
	if fmt.Sprint(kinds(bs)) != "[fallback offline]" {
		t.Fatalf("order %v", kinds(bs))
	}
	b := bs[0]
	if b.Tone != ToneWarning || b.Title.Key != "banner.fallback.title" || len(b.Actions) != 1 || b.Actions[0].Action != (Action{Kind: ActShowMethod}) || b.Actions[0].Label.Key != "banner.action.show_reason" {
		t.Errorf("banner %+v", b)
	}
	s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyChanged}
	if got := kinds(Banners(s, Recall{})); fmt.Sprint(got) != "[proxy_changed fallback offline]" {
		t.Errorf("order %v", got)
	}
	s.Connection.Egress = &port.Egress{IP: "198.51.100.7", Expected: "203.0.113.10"}
	if top := Top(Banners(s, Recall{}), Recall{}); top.Kind != BannerMismatch {
		t.Errorf("top %s", top.Kind)
	}

	if v := ConsoleOf(fallbackSnap(port.HelperOutdated), Recall{}); v.Method.Key != "conn.method.system_proxy" || v.MethodTone != ToneWarning || v.PortHidden {
		t.Errorf("fallback console: %s %s hidden=%v", v.Method.Key, v.MethodTone, v.PortHidden)
	}

	// No banner when the connection uses the chosen method, or none is up.
	for name, s := range map[string]port.Snapshot{"tun": tunSnap(), "system proxy": snap(port.StateConnected), "disconnected": snap(port.StateDisconnected)} {
		if name == "disconnected" {
			s.ConnectionMode = port.ModeTUN
		}
		if name == "system proxy" {
			s.ConnectionMode, s.ActiveMode = port.ModeSystemProxy, port.ModeSystemProxy
		}
		if got := kinds(Banners(s, Recall{})); len(got) != 0 {
			t.Errorf("%s: banners %v", name, got)
		}
	}
}

func TestConsoleMethod(t *testing.T) {
	v := ConsoleOf(tunSnap(), Recall{})
	if v.Method.Key != "conn.method.tun" || v.MethodTone != ToneMuted || !v.PortHidden || v.EnvEnabled {
		t.Errorf("TUN: %s %s hidden=%v env=%v", v.Method.Key, v.MethodTone, v.PortHidden, v.EnvEnabled)
	}
	s := snap(port.StateConnected)
	s.ConnectionMode, s.ActiveMode = port.ModeSystemProxy, port.ModeSystemProxy
	if v = ConsoleOf(s, Recall{}); v.Method.Key != "conn.method.system_proxy" || v.MethodTone != ToneMuted || v.PortHidden {
		t.Errorf("system proxy: %s %s hidden=%v", v.Method.Key, v.MethodTone, v.PortHidden)
	}
	// Not connected: there is no method in place, whatever was chosen.
	d := snap(port.StateDisconnected)
	d.ConnectionMode = port.ModeTUN
	if v = ConsoleOf(d, Recall{}); !v.Method.IsZero() || v.PortHidden {
		t.Errorf("disconnected: %q hidden=%v", v.Method.Key, v.PortHidden)
	}
	// A failed TUN start is a connection failure with its own reason.
	f := snap(port.StateFailed)
	f.ConnectionMode = port.ModeTUN
	f.Connection.Problem = &port.Problem{Code: port.ProblemTUNFailed}
	f.Helper = port.HelperState{State: port.HelperReady, Version: "0.4.0", Problem: &port.Problem{Code: port.ProblemTUNFailed}}
	if v = ConsoleOf(f, Recall{}); v.Problem == nil || v.Problem.Title.Key != "problem.title.tun_failed" || len(Banners(f, Recall{})) != 0 {
		t.Errorf("TUN failed: %+v", v.Problem)
	}
}

// Every text of the connection method views is in Keys().
func TestMethodKeysKnown(t *testing.T) {
	known := map[string]bool{}
	for _, k := range Keys() {
		known[k] = true
	}
	seen := map[string]bool{}
	visit := func(v any) { collect(reflect.ValueOf(v), seen) }
	snaps := []port.Snapshot{tunSnap()}
	for _, st := range knownConsts["HelperStatus"] {
		s := fallbackSnap(port.HelperStatus(st))
		s.Diagnostics.Items = []port.DiagItem{{Kind: port.DiagDNS, Status: port.DiagFail, Problem: &port.Problem{Code: port.ProblemDNSNotProxied}}}
		snaps = append(snaps, s)
		s.ActiveMode = port.ModeTUN
		snaps = append(snaps, s)
	}
	for _, s := range snaps {
		visit(ConsoleOf(s, Recall{}))
		visit(Banners(s, Recall{}))
		visit(SettingsOf(s))
	}
	for _, want := range []string{"banner.fallback.title", "banner.action.show_reason", "conn.method.tun", "conn.method.system_proxy",
		"settings.method.dns_note", "settings.method.live_note", "settings.method.tun_unsupported", "settings.method.helper_ready"} {
		if !seen[want] {
			t.Errorf("%s was not produced", want)
		}
	}
	for k := range seen {
		if !known[k] {
			t.Errorf("%s is produced but not in Keys()", k)
		}
	}
}
