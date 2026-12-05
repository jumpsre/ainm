package ui

import (
	"encoding/json"
	"strings"
	"testing"

	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/internal/view"
	"github.com/jumpsre/ainm/apps/desktop/port"
)

// The connect button does what the view model says for each state.
func TestConnectButton(t *testing.T) {
	for state, want := range map[port.ConnectionState]string{
		port.StateDisconnected: "Connect a1", port.StateConnected: "Disconnect", port.StateConnecting: "Disconnect",
		port.StateReconnecting: "Disconnect", port.StateFailed: "Connect a1", port.StateConfigInvalid: "RefreshConfig",
	} {
		s := signedIn(state)
		if state == port.StateFailed {
			s.Config.Selected = "a1"
		}
		h := newHarness(t, s, "zh")
		v := view.ConsoleOf(s, view.Recall{})
		h.press(h.app.T(v.Button))
		if got := h.rec.calls; len(got) == 0 || got[len(got)-1] != want {
			t.Errorf("%s: calls %q, want %q", state, got, want)
		}
	}
	h := newHarness(t, signedIn(port.StateDisconnecting), "zh")
	if !h.disabled(h.tr("conn.button.disconnecting")) {
		t.Error("the button is enabled while disconnecting")
	}
}

func TestConsoleShowsState(t *testing.T) {
	h := newHarness(t, signedIn(port.StateConnected), "zh")
	h.mustHave("203.0.113.10", "00:42:17", h.tr("conn.egress.measured"), "127.0.0.1:7890", h.tr("conn.sysproxy.applied"), h.tr("shell.verdict.safe"))
	h = newHarness(t, signedIn(port.StateReconnecting), "zh")
	h.mustHave(h.tr("conn.sub.no_auto_switch"))
	h = newHarness(t, signedIn(port.StateFailed), "zh")
	h.mustHave(h.tr("problem.body.node_unreachable"), "node_unreachable")
	h = newHarness(t, signedIn(port.StateConnecting), "zh")
	h.mustHave(h.tr("conn.step.validate_config"), h.tr("conn.step.verify_egress"))
}

// Every switch is confirmed first, from the selector and from the tray
// (10-ui-ux 3.2, 3.9).
func TestSwitchConfirms(t *testing.T) {
	h := newHarness(t, signedIn(port.StateConnected), "zh")
	h.press("美西住宅专线 01" + "") // the selector shows the current allocation
	h.tt.Advance(1e9)
	h.press("东京机房 02")
	h.mustHave(h.tr("switch.live.title"))
	h.press(h.tr("switch.dialog.cancel"))
	if len(h.rec.called("SelectAllocation")) != 0 {
		t.Error("cancel switched")
	}
	h.app.RequestSwitch("a2") // the tray's item
	h.tt.Frame()
	h.mustHave(h.tr("switch.live.title"), "198.51.100.44（IPv4）")
	h.press(h.tr("switch.live.confirm"))
	if got := h.rec.called("SelectAllocation"); len(got) != 1 || got[0] != "SelectAllocation a2" {
		t.Errorf("calls %q", got)
	}

	h = newHarness(t, signedIn(port.StateDisconnected), "zh")
	h.app.RequestSwitch("a2")
	h.tt.Frame()
	h.mustHave(h.tr("switch.idle.title"), h.tr("switch.idle.message", "to", "东京机房 02"))
}

func TestSelectorPressByLabel(t *testing.T) {
	// The selector's accessible name: the allocation shown.
	h := newHarness(t, signedIn(port.StateConnected), "zh")
	if _, ok := h.tt.Access("美西住宅专线 01"); !ok {
		t.Error("the selector has no name")
	}
}

// The system proxy switch calls the core both ways; banners call what the
// view model says.
func TestSystemProxy(t *testing.T) {
	h := newHarness(t, signedIn(port.StateConnected), "zh")
	h.app.Navigate(PageSettings)
	h.tt.Frame()
	h.press(h.tr("settings.general.sysproxy"))
	s := signedIn(port.StateConnected)
	s.SystemProxy = port.SystemProxyState{Enabled: false, Status: port.SystemProxyOff}
	h.set(s)
	h.press(h.tr("settings.general.sysproxy"))
	if got := h.rec.called("SetSystemProxyEnabled"); strings.Join(got, ",") != "SetSystemProxyEnabled false,SetSystemProxyEnabled true" {
		t.Errorf("calls %q", got)
	}

	s = signedIn(port.StateDisconnected)
	s.SystemProxy = port.SystemProxyState{Status: port.SystemProxyUnsupported, Problem: &port.Problem{Code: port.ProblemSystemProxyUnsupported, Detail: "XFCE"}}
	h = newHarness(t, s, "zh")
	h.app.Navigate(PageSettings)
	h.tt.Frame()
	h.mustHave(h.tr("settings.general.proxy_unsupported", "desktop", "XFCE"))
	if !h.disabled(h.tr("settings.general.sysproxy")) {
		t.Error("the switch is enabled where it is not supported")
	}

	s = signedIn(port.StateDisconnected)
	s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyFailed, Problem: &port.Problem{Code: port.ProblemSystemProxyRestore}}
	h = newHarness(t, s, "zh")
	h.mustHave(h.tr("banner.restore_failed.title"))
	h.press(h.tr("banner.action.retry_restore"))
	if got := h.rec.called("SetSystemProxyEnabled"); strings.Join(got, ",") != "SetSystemProxyEnabled false,SetSystemProxyEnabled true" {
		t.Errorf("retry restore calls %q", got)
	}

	s = signedIn(port.StateConnected)
	s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyFailed, Problem: &port.Problem{Code: port.ProblemSystemProxySet}}
	h = newHarness(t, s, "zh")
	h.press(h.tr("banner.action.retry"))
	if got := h.rec.called("SetSystemProxyEnabled"); strings.Join(got, ",") != "SetSystemProxyEnabled true" {
		t.Errorf("retry calls %q", got)
	}

	s = signedIn(port.StateConnected)
	s.Sync.Offline = true
	h = newHarness(t, s, "zh")
	h.press(h.tr("banner.action.refresh"))
	if len(h.rec.called("RefreshConfig")) != 1 {
		t.Error("refresh not called")
	}
}

// The export shows a preview, then saves a report that holds the state and
// the logs and none of the secrets (10-ui-ux 3.7).
func TestExport(t *testing.T) {
	s := signedIn(port.StateConnected)
	h := newHarness(t, s, "zh")
	h.rec.logs = []port.LogEntry{{At: t0.Add(-time1h), Kind: port.LogConnection, Level: "info", Message: "已连接：美西住宅专线 01"}, {At: t0.Add(-8 * 24 * time1h), Kind: port.LogApp, Level: "info", Message: "too-old-entry"}}
	h.app.Navigate(PageLogs)
	h.tt.Frame()
	h.press(h.tr("logs.page.export"))
	h.mustHave(h.tr("export.dialog.title"), h.tr("export.item.no_passwords"), h.tr("export.item.no_nodes"))
	if len(h.saved) != 0 {
		t.Fatal("saved before the user chose to")
	}
	h.press(h.tr("export.dialog.save"))
	if len(h.saved) != 1 {
		t.Fatalf("saved %d files", len(h.saved))
	}
	for name, data := range h.saved {
		if !strings.HasPrefix(name, "ainm-report-") || !strings.HasSuffix(name, ".json") {
			t.Errorf("file name %s", name)
		}
		var r Report
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatal(err)
		}
		if r.Account.Username != "demo-user" || r.Account.Device != "demo-laptop" || r.Connection.State != "connected" || r.Connection.Egress != "203.0.113.10" ||
			r.Diagnostics.Verdict != "safe" || r.Config.Version != 42 || r.Client.Version != "0.3.0" || r.Client.Kernel != "v1.19.34" || len(r.Logs) != 1 {
			t.Errorf("report %+v", r)
		}
		for _, secret := range []string{"sentinel-server.example", "sentinel-node-name", "sentinel-device-id", "3f9a21c4", "too-old-entry", "n1", "reality"} {
			if strings.Contains(string(data), secret) {
				t.Errorf("the report contains %q", secret)
			}
		}
	}
}

// Both catalogs translate every key the view model produces and every key
// this package uses, with the same placeholders, and none is empty.
func TestCatalogs(t *testing.T) {
	placeholders := func(s string) string {
		var out []string
		for _, part := range strings.Split(s, "{")[1:] {
			if i := strings.IndexByte(part, '}'); i > 0 {
				out = append(out, part[:i])
			}
		}
		return strings.Join(out, ",")
	}
	for _, k := range view.Keys() {
		for lang, cat := range catalogs {
			if v, ok := cat[k]; !ok || strings.TrimSpace(v) == "" {
				t.Errorf("%s: no text for view key %q", lang, k)
			}
		}
	}
	for k, z := range zh {
		e, ok := en[k]
		if !ok {
			t.Errorf("en: no text for %q", k)
			continue
		}
		if placeholders(z) != placeholders(e) && !(strings.Contains(z, "{") == false && strings.Contains(e, "{") == false) {
			t.Errorf("%q: placeholders differ: %q / %q", k, z, e)
		}
	}
	for k := range en {
		if _, ok := zh[k]; !ok {
			t.Errorf("zh: no text for %q", k)
		}
	}
}

// All pages render in both languages, all three theme choices and the
// compact size, and show no message key instead of a text.
func TestAllPagesRender(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		for _, theme := range []string{"dark", "light", "system"} {
			for _, sc := range screens() {
				h := newHarness(t, sc.snap, lang)
				h.rec.prefs[prefTheme] = theme
				sc.setup(h)
				for _, size := range [][2]int{{1200, 760}, {960, 640}} {
					h.tt.SetSize(size[0], size[1])
					h.tt.Frame()
					for _, text := range h.tt.Texts() {
						if catalogKey(text) {
							t.Errorf("%s/%s/%s: shows the key %q", lang, theme, sc.name, text)
						}
					}
				}
			}
		}
	}
}

func catalogKey(s string) bool {
	_, ok := zh[s]
	return ok && strings.Count(s, ".") >= 2 && !strings.ContainsAny(s, " 　")
}

// The compact layout: icons in the navigation, three cards a row.
func TestCompactLayout(t *testing.T) {
	h := newHarness(t, signedIn(port.StateConnected), "zh")
	h.tt.SetSize(960, 640)
	h.tt.Frame()
	if a, ok := h.tt.AccessByRole(mui.RoleButton, h.tr("nav.item.traffic")); !ok || a.Bounds.W > 50 {
		t.Errorf("the compact navigation item is %v wide (an icon, with its name for screen readers and as a tooltip)", a.Bounds.W)
	}
	xs := map[float32]bool{}
	ys := map[float32]bool{}
	for _, a := range h.tt.AccessAll() {
		for _, k := range []string{"diag.name.egress", "diag.name.dns", "diag.name.ipv6", "diag.name.direct", "diag.name.webrtc", "diag.name.timezone"} {
			if strings.HasPrefix(a.Name, h.tr(k)+" ") && a.Role == mui.RoleButton {
				xs[a.Bounds.X], ys[a.Bounds.Y] = true, true
			}
		}
	}
	if len(xs) != 3 || len(ys) != 2 {
		t.Errorf("cards in %d columns and %d rows, want 3 and 2", len(xs), len(ys))
	}
	h.tt.SetSize(1200, 760)
	h.tt.Frame()
	if a, _ := h.tt.AccessByRole(mui.RoleButton, h.tr("nav.item.traffic")); a.Bounds.W < 100 {
		t.Errorf("the wide navigation item is %v wide", a.Bounds.W)
	}
}

// The keys of 10-ui-ux 3.11 are on their elements.
func TestElementKeys(t *testing.T) {
	check := func(name string, h *harness, keys ...string) {
		t.Helper()
		for _, k := range keys {
			if !h.app.Keys()[k] {
				t.Errorf("%s: no element with key %q", name, k)
			}
		}
	}
	h := newHarness(t, signedOut(), "zh")
	h.press(h.tr("login.form.advanced"))
	h.tt.Advance(1e9)
	check("login", h, "login.user", "login.password", "login.remember", "login.submit", "login.advanced", "login.server", "login.server.apply", "login.server.builtin")
	h.rec.errs["Login"] = &port.Error{Code: port.ErrInvalidCredentials}
	h.press(h.tr("login.form.submit"))
	check("login error", h, "login.error")
	s := signedOut()
	s.Session.Ended = &port.SessionEnd{Reason: port.ReasonAdmin}
	check("ended", newHarness(t, s, "zh"), "login.ended")
	s.Server = port.ServerState{BaseURL: "https://x.example", Trust: port.TrustPending, Pending: []port.ServerKey{{KID: "k", Fingerprint: strings.Repeat("ab", 32)}}}
	check("trust", newHarness(t, s, "zh"), "trust.fingerprints", "trust.confirm", "trust.cancel")
	p := signedIn(port.StateDisconnected)
	p.Session.Status = port.SessionPasswordChangeRequired
	check("password", newHarness(t, p, "zh"), "password.current", "password.next", "password.repeat", "password.submit")
	b := signedIn(port.StateDisconnected)
	b.Session.Status, b.Session.Blocked = port.SessionBlocked, &port.AccountBlock{Kind: port.BlockDisabled, Reason: sp("x")}
	check("blocked", newHarness(t, b, "zh"), "blocked.title", "blocked.reason", "blocked.export", "blocked.logout")
	c := signedIn(port.StateConnected)
	c.Sync.Offline = true
	h = newHarness(t, c, "zh")
	check("console", h, "console.connect", "console.state", "console.egress", "console.selector", "console.port", "console.sysproxy", "console.banner", "console.banner.action",
		"nav.console", "nav.diagnostics", "nav.traffic", "nav.logs", "nav.settings", "user.menu")
	h.press("美西住宅专线 01")
	h.tt.Advance(1e9)
	check("selector", h, "console.selector.item.a1", "console.selector.item.a2")
	h.app.RequestSwitch("a2")
	h.tt.Frame()
	check("switch", h, "switch.confirm", "switch.cancel")
	h = newHarness(t, signedIn(port.StateConnected), "zh")
	h.press("示例用户")
	h.tt.Advance(1e9)
	check("user menu", h, "user.logout")
	h.app.Navigate(PageDiagnostics)
	h.tt.Frame()
	check("diagnostics", h, "diag.rerun", "diag.verdict")
	h.app.Navigate(PageLogs)
	h.tt.Frame()
	check("logs", h, "export.open")
	h.app.exportOpen = true
	h.tt.Frame()
	check("export", h, "export.save")
}

const time1h = 3600 * 1e9
