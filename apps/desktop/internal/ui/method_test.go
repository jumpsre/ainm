package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// methodHarness shows the settings' general section in a window tall
// enough for the connection method to need no scrolling.
func methodHarness(t *testing.T, s port.Snapshot) *harness {
	t.Helper()
	h := newHarness(t, s, "zh")
	h.tt.SetSize(1200, 1000)
	h.app.Navigate(PageSettings)
	h.tt.Frame()
	return h
}

// idle is a client that is not connected, with the helper service in a
// state and a connection method chosen.
func idle(state port.HelperStatus, chosen port.ConnectionMode) port.Snapshot {
	return withHelper(signedIn(port.StateDisconnected), state, chosen)
}

// radio is the radio button with that accessible name.
func (h *harness) radio(key string) mui.AccessInfo {
	h.t.Helper()
	a, ok := h.tt.AccessByRole(mui.RoleRadio, h.tr(key))
	if !ok {
		h.t.Fatalf("no radio button named %q", h.tr(key))
	}
	return a
}

// button reports whether a button with that accessible name shows.
func (h *harness) button(key string) bool {
	_, ok := h.tt.AccessByRole(mui.RoleButton, h.tr(key))
	return ok
}

// pressed clicks a control and lets the frames after it pass.
func (h *harness) pressed(key string) {
	h.t.Helper()
	h.press(h.tr(key))
	h.tt.Advance(time.Second)
}

// told reports whether a toast said the text of key since the last call.
func (h *harness) told(keys ...string) bool {
	said := strings.Join(h.tt.Announcements(), "\n")
	for _, k := range keys {
		if strings.Contains(said, h.tr(k)) || h.has(h.tr(k)) {
			return true
		}
	}
	return false
}

func (h *harness) wantCalls(want ...string) {
	h.t.Helper()
	if got := strings.Join(h.rec.called(""), ","); got != strings.Join(want, ",") {
		h.t.Errorf("calls %q, want %q", got, want)
	}
}

const (
	methodSys = "settings.method.system_proxy"
	methodTUN = "settings.method.tun"
)

// The connection method in every state of the helper service: the choice,
// whether TUN can be chosen, the service's state and what its row offers
// (10-ui-ux 3.8).
func TestMethodByHelperState(t *testing.T) {
	actions := []string{"settings.method.install", "settings.method.update", "settings.method.remove"}
	for _, tc := range []struct {
		state  port.HelperStatus
		status string
		tunOff bool
		action string
	}{
		{"", "settings.method.helper_unsupported", true, ""},
		{port.HelperUnsupported, "settings.method.helper_unsupported", true, ""},
		{port.HelperNotInstalled, "settings.method.helper_not_installed", false, ""},
		{port.HelperOutdated, "settings.method.helper_outdated", false, "settings.method.update"},
		{port.HelperReady, "settings.method.helper_ready", false, "settings.method.remove"},
		{port.HelperUnavailable, "settings.method.helper_unavailable", false, "settings.method.remove"},
	} {
		h := methodHarness(t, idle(tc.state, port.ModeSystemProxy))
		h.mustHave(h.tr("settings.method.title"), h.tr("settings.method.tun_note"), h.tr("settings.method.service"), h.tr(tc.status, "version", "0.4.0"))
		if sys, tun := h.radio(methodSys), h.radio(methodTUN); !sys.Checked || tun.Checked || sys.Disabled || tun.Disabled != tc.tunOff {
			t.Errorf("%q: system proxy %+v, TUN %+v", tc.state, sys, tun)
		}
		if h.has(h.tr("settings.method.tun_unsupported")) != tc.tunOff {
			t.Errorf("%q: the note that TUN is not supported shows: %v", tc.state, !tc.tunOff)
		}
		for _, a := range actions {
			if h.button(a) != (a == tc.action) {
				t.Errorf("%q: the button %q shows: %v", tc.state, h.tr(a), a != tc.action)
			}
		}
		if h.has(h.tr("settings.method.live_note")) || h.has(h.tr("settings.method.dns_note")) {
			t.Errorf("%q: notes of a connection while not connected", tc.state)
		}
		if len(h.rec.calls) != 0 {
			t.Errorf("%q: showing the page called %q", tc.state, h.rec.calls)
		}
	}

	// TUN chosen: its radio button is the one on; without the service the
	// row offers to install it.
	h := methodHarness(t, idle(port.HelperNotInstalled, port.ModeTUN))
	if sys, tun := h.radio(methodSys), h.radio(methodTUN); sys.Checked || !tun.Checked {
		t.Errorf("TUN chosen: system proxy %+v, TUN %+v", sys, tun)
	}
	if !h.button("settings.method.install") {
		t.Error("TUN chosen without the service: no button to install it")
	}
	h.pressed("settings.method.install")
	h.wantCalls("InstallHelper")
}

// Choosing TUN without the service asks first; cancelling changes nothing,
// and "安装服务" installs it and then chooses TUN (10-ui-ux 3.8).
func TestInstallDialog(t *testing.T) {
	h := methodHarness(t, idle(port.HelperNotInstalled, port.ModeSystemProxy))
	h.pressed(methodTUN)
	h.mustHave(h.tr("settings.install.title"), h.tr("settings.install.why"), h.tr("settings.install.what"))
	h.wantCalls()
	h.pressed("switch.dialog.cancel")
	if h.has(h.tr("settings.install.what")) {
		t.Error("the dialog stays after 取消")
	}
	h.wantCalls()
	if !h.radio(methodSys).Checked || h.radio(methodTUN).Checked {
		t.Error("cancelling changed the choice")
	}

	h.rec.after["InstallHelper"] = func(r *recorder) {
		r.mu.Lock()
		r.snap.Helper = port.HelperState{State: port.HelperReady, Version: "0.4.0"}
		r.mu.Unlock()
	}
	h.rec.after["SetConnectionMode"] = func(r *recorder) {
		r.mu.Lock()
		r.snap.ConnectionMode = port.ModeTUN
		r.mu.Unlock()
	}
	h.pressed(methodTUN)
	h.pressed("settings.install.confirm")
	h.wantCalls("InstallHelper", "SetConnectionMode tun")
	if h.has(h.tr("settings.install.what")) {
		t.Error("the dialog stays after 安装服务")
	}
	if !h.radio(methodTUN).Checked {
		t.Error("TUN is not chosen after the installation")
	}
	h.mustHave(h.tr("settings.method.helper_ready", "version", "0.4.0"))
	if h.told("error.code.helper_cancelled", "error.code.helper_failed") {
		t.Error("an error after a successful installation")
	}
}

// A cancelled approval is not an error and changes nothing; a failed
// installation shows the reason and a link to the logs (10-ui-ux 3.8).
func TestInstallCancelledAndFailed(t *testing.T) {
	h := methodHarness(t, idle(port.HelperNotInstalled, port.ModeSystemProxy))
	h.rec.errs["InstallHelper"] = &port.Error{Code: port.ErrHelperCancelled}
	h.pressed(methodTUN)
	h.pressed("settings.install.confirm")
	h.wantCalls("InstallHelper")
	if h.told("error.code.helper_cancelled", "error.code.helper_failed", "problem.body.helper_install") {
		t.Error("a cancelled approval is shown as an error")
	}
	if h.button("banner.action.show_logs") || h.radio(methodTUN).Checked {
		t.Error("a cancelled approval changed the page")
	}

	h = methodHarness(t, idle(port.HelperNotInstalled, port.ModeSystemProxy))
	h.rec.errs["InstallHelper"] = &port.Error{Code: port.ErrHelperFailed}
	h.pressed(methodTUN)
	h.change(func(s *port.Snapshot) {
		s.Helper.Problem = &port.Problem{Code: port.ProblemHelperInstall, Detail: "exit status 1"}
	})
	h.pressed("settings.install.confirm")
	h.wantCalls("InstallHelper")
	h.mustHave(h.tr("problem.body.helper_install"))
	if h.has("exit status 1") {
		t.Error("the English detail is shown")
	}
	if h.radio(methodTUN).Checked {
		t.Error("TUN is chosen after a failed installation")
	}
	h.pressed("banner.action.show_logs")
	if h.app.CurrentPage() != PageLogs {
		t.Errorf("查看日志 opened %s", h.app.CurrentPage())
	}

	// Another refusal is told, so the silence above means something.
	h = methodHarness(t, idle(port.HelperReady, port.ModeSystemProxy))
	h.rec.errs["SetConnectionMode"] = &port.Error{Code: port.ErrInvalidState}
	h.pressed(methodTUN)
	if !h.told("error.code.invalid_state") {
		t.Error("a refused change of method is not told")
	}
}

// With the service there, choosing a method sets it at once; while
// connected the page says what that does (10-ui-ux 3.8).
func TestChooseMethod(t *testing.T) {
	for _, state := range []port.HelperStatus{port.HelperReady, port.HelperOutdated, port.HelperUnavailable} {
		h := methodHarness(t, idle(state, port.ModeSystemProxy))
		h.pressed(methodTUN)
		h.wantCalls("SetConnectionMode tun")
	}
	h := methodHarness(t, tunConnected())
	h.mustHave(h.tr("settings.method.live_note"))
	h.pressed(methodSys)
	h.wantCalls("SetConnectionMode system_proxy")

	// Several users: lookups stay outside the tunnel, and the page says so.
	s := tunConnected()
	if h = methodHarness(t, s); h.has(h.tr("settings.method.dns_note")) {
		t.Error("the note shows with a passed DNS check")
	}
	s.Diagnostics.Items[1] = port.DiagItem{Kind: port.DiagDNS, Status: port.DiagFail, Critical: true, Problem: &port.Problem{Code: port.ProblemDNSNotProxied}}
	methodHarness(t, s).mustHave(h.tr("settings.method.dns_note"))
}

// Updating runs the installation again; removing is confirmed first, and
// a cancelled approval is not an error (10-ui-ux 3.8).
func TestUpdateAndRemoveService(t *testing.T) {
	h := methodHarness(t, idle(port.HelperOutdated, port.ModeTUN))
	h.pressed("settings.method.update")
	h.wantCalls("InstallHelper")

	h = methodHarness(t, idle(port.HelperReady, port.ModeSystemProxy))
	h.pressed("settings.method.remove")
	h.mustHave(h.tr("settings.remove.title"), h.tr("settings.remove.message"))
	h.wantCalls()
	h.pressed("switch.dialog.cancel")
	if h.has(h.tr("settings.remove.message")) {
		t.Error("the confirmation stays after 取消")
	}
	h.wantCalls()

	h.rec.after["UninstallHelper"] = func(r *recorder) {
		r.mu.Lock()
		r.snap.Helper = port.HelperState{State: port.HelperNotInstalled}
		r.mu.Unlock()
	}
	h.pressed("settings.method.remove")
	h.pressed("settings.remove.confirm")
	h.wantCalls("UninstallHelper")
	h.mustHave(h.tr("settings.method.helper_not_installed"))
	if h.has(h.tr("settings.remove.message")) || h.button("settings.method.remove") {
		t.Error("the page still offers to remove the service")
	}

	h = methodHarness(t, idle(port.HelperUnavailable, port.ModeSystemProxy))
	h.rec.errs["UninstallHelper"] = &port.Error{Code: port.ErrHelperCancelled}
	h.pressed("settings.method.remove")
	h.pressed("settings.remove.confirm")
	h.wantCalls("UninstallHelper")
	if h.told("error.code.helper_cancelled", "error.code.helper_failed", "problem.body.helper_uninstall") || h.button("banner.action.show_logs") {
		t.Error("a cancelled approval is shown as an error")
	}

	h = methodHarness(t, idle(port.HelperReady, port.ModeSystemProxy))
	h.rec.errs["UninstallHelper"] = &port.Error{Code: port.ErrHelperFailed}
	h.pressed("settings.method.remove")
	h.change(func(s *port.Snapshot) { s.Helper.Problem = &port.Problem{Code: port.ProblemHelperUninstall} })
	h.pressed("settings.remove.confirm")
	h.mustHave(h.tr("problem.body.helper_uninstall"), h.tr("settings.method.helper_ready", "version", "0.4.0"))
	if !h.button("banner.action.show_logs") {
		t.Error("no link to the logs after a failed removal")
	}
}

// The banner after a fallback opens the connection method, and the
// console names the method in place (10-ui-ux 3.3).
func TestFallbackBannerAndConsoleMethod(t *testing.T) {
	h := newHarness(t, fellBack(port.HelperNotInstalled), "zh")
	h.mustHave(h.tr("banner.fallback.title"))
	if k := h.app.Keys(); !k[KeyBanner] || !k[KeyBannerAction] || !k[KeyMethod] || !k[KeyPort] {
		t.Errorf("keys after a fallback: %v", k)
	}
	if b, ok := h.tt.Find(h.tr("conn.method.system_proxy")); !ok || b.W <= 0 {
		t.Error("the console does not name the system proxy")
	}
	h.pressed("banner.action.show_reason")
	if h.app.CurrentPage() != PageSettings || h.app.settings.section != 0 || h.app.settings.showMethod {
		t.Errorf("查看原因 opened %s, section %d", h.app.CurrentPage(), h.app.settings.section)
	}
	h.mustHave(h.tr("settings.method.title"), h.tr("problem.body.helper_unavailable"), h.tr("settings.method.helper_not_installed"))
	h.wantCalls()

	h = newHarness(t, tunConnected(), "zh")
	h.mustHave(h.tr("conn.method.tun"))
	if k := h.app.Keys(); !k[KeyMethod] || k[KeyPort] || k[KeySysProxy] || k[KeyEnv] || k[KeyBanner] {
		t.Errorf("keys with TUN: %v", k)
	}
	if h.has(h.tr("banner.fallback.title")) {
		t.Error("the fallback banner shows with TUN in place")
	}

	h = newHarness(t, idle(port.HelperReady, port.ModeTUN), "zh")
	if k := h.app.Keys(); k[KeyMethod] || !k[KeyPort] {
		t.Errorf("keys while not connected: %v", k)
	}
	if h.has(h.tr("conn.method.tun")) {
		t.Error("a method is named while not connected")
	}

	// A failed TUN start is a failed connection with its reason.
	f := idle(port.HelperReady, port.ModeTUN)
	f.Connection = port.ConnectionStatus{State: port.StateFailed, Since: t0, Problem: &port.Problem{Code: port.ProblemTUNFailed}}
	f.Helper.Problem = &port.Problem{Code: port.ProblemTUNFailed}
	h = newHarness(t, f, "zh")
	h.mustHave(h.tr("problem.title.tun_failed"), h.tr("problem.body.tun_failed"), "tun_failed")
}

// Screen readers get a name for every control of the connection method
// and its dialogs, and the keys of the elements are set (10-ui-ux 3.8,
// 3.10, 3.11).
func TestMethodAccessibleNames(t *testing.T) {
	named := func(name string, h *harness) {
		t.Helper()
		for _, a := range h.tt.AccessAll() {
			switch a.Role {
			case mui.RoleButton, mui.RoleRadio, mui.RoleSwitch:
				if strings.TrimSpace(a.Name) == "" {
					t.Errorf("%s: a control at %v has no name", name, a.Bounds)
				}
			}
		}
	}
	keys := func(name string, h *harness, keys ...string) {
		t.Helper()
		for _, k := range keys {
			if !h.app.Keys()[k] {
				t.Errorf("%s: no element with key %q", name, k)
			}
		}
	}
	for _, lang := range []string{"zh", "en"} {
		h := newHarness(t, idle(port.HelperReady, port.ModeSystemProxy), lang)
		h.tt.SetSize(1200, 1000)
		h.app.Navigate(PageSettings)
		h.tt.Frame()
		named(lang, h)
		keys(lang, h, KeySettingsMethod, KeyMethodSystemProxy, KeyMethodTUN, KeyHelperStatus, KeyHelperAction)
		if _, ok := h.tt.AccessByRole(mui.RoleRadioGroup, h.tr("settings.method.title")); !ok {
			t.Errorf("%s: the radio group has no name", lang)
		}
		if tun := h.radio(methodTUN); !strings.Contains(tun.Description, h.tr("settings.method.tun_note")) {
			t.Errorf("%s: TUN is described as %q", lang, tun.Description)
		}
		if !h.button("settings.method.remove") {
			t.Errorf("%s: no button named %q", lang, h.tr("settings.method.remove"))
		}
		h.app.settings.removeOpen = true
		h.tt.Frame()
		named(lang+" remove", h)
		keys(lang+" remove", h, KeyHelperRemove)
		if !h.button("settings.remove.confirm") || !h.button("switch.dialog.cancel") {
			t.Errorf("%s: the confirmation's buttons have no names", lang)
		}

		h = newHarness(t, idle(port.HelperNotInstalled, port.ModeSystemProxy), lang)
		h.tt.SetSize(1200, 1000)
		h.app.Navigate(PageSettings)
		h.app.settings.installOpen = true
		h.tt.Frame()
		named(lang+" install", h)
		keys(lang+" install", h, KeyHelperInstall)
		if !h.button("settings.install.confirm") || !h.button("switch.dialog.cancel") {
			t.Errorf("%s: the install dialog's buttons have no names", lang)
		}
		h.mustHave(h.tr("settings.install.title"), h.tr("settings.install.why"), h.tr("settings.install.what"))
	}
}

// The connection method's screens under the third theme choice, "跟随系统",
// with a light and a dark system (TestScreenshots saves the dark and the
// light choice), in both languages.
func TestMethodScreenshotsSystemTheme(t *testing.T) {
	dirs := []string{t.TempDir()}
	if d := os.Getenv("AINM_SCREENSHOT_DIR"); d != "" {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, d)
	}
	n := 0
	for _, sc := range methodScreens() {
		for _, lang := range []string{"zh", "en"} {
			for _, system := range []string{"dark", "light"} {
				h := newHarness(t, sc.snap, lang)
				h.rec.prefs[prefTheme] = "system"
				h.tt.SetDark(system == "dark")
				h.tt.Frame()
				sc.setup(h)
				h.tt.Advance(2 * time.Second)
				if h.app.ThemeChoice() != "system" {
					t.Fatalf("%s: theme choice %s", sc.name, h.app.ThemeChoice())
				}
				img := h.tt.Image()
				if img == nil || img.Bounds().Dx() == 0 {
					t.Fatalf("%s: no image", sc.name)
				}
				name := strings.Join([]string{sc.name, "system", system, lang}, "-") + ".png"
				for _, d := range dirs {
					f, err := os.Create(filepath.Join(d, name))
					if err != nil {
						t.Fatal(err)
					}
					if err := png.Encode(f, img); err != nil {
						t.Fatal(err)
					}
					f.Close()
				}
				n++
			}
		}
	}
	files, _ := filepath.Glob(filepath.Join(dirs[0], "*.png"))
	if len(files) != n || n != len(methodScreens())*4 {
		t.Errorf("%d screenshots for %d screens", len(files), len(methodScreens()))
	}
}
