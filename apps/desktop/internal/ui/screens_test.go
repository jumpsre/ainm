package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// screen is one page or dialog to render.
type screen struct {
	name  string
	snap  port.Snapshot
	setup func(h *harness)
}

func noSetup(*harness) {}

func page(p Page) func(h *harness) { return func(h *harness) { h.app.Navigate(p); h.tt.Frame() } }

// screens are the pages and states of docs/design/client-v3, for the
// render test and the screenshots (M3d decision 6).
func screens() []screen {
	withSnap := func(s port.Snapshot, f func(*port.Snapshot)) port.Snapshot { f(&s); return s }
	trusting := withSnap(signedOut(), func(s *port.Snapshot) {
		s.Server = port.ServerState{BaseURL: "https://vpn.example.org", Trust: port.TrustPending, Pending: []port.ServerKey{{KID: "k-2026-12", Fingerprint: "3f9a21c47be0d5189c2e44a10f6be7d3a8156c902bd4f17e58a3c06d91e24b7f"}}}
	})
	ended := withSnap(signedOut(), func(s *port.Snapshot) { s.Session.Ended = &port.SessionEnd{Reason: port.ReasonAdmin} })
	noStore := withSnap(signedOut(), func(s *port.Snapshot) { s.RememberAvailable = false })
	password := withSnap(signedIn(port.StateDisconnected), func(s *port.Snapshot) { s.Session.Status = port.SessionPasswordChangeRequired })
	disabled := withSnap(signedIn(port.StateDisconnected), func(s *port.Snapshot) {
		s.Session.Status, s.Session.Blocked = port.SessionBlocked, &port.AccountBlock{Kind: port.BlockDisabled, Reason: sp("合同到期，续约后恢复。")}
	})
	expired := withSnap(signedIn(port.StateDisconnected), func(s *port.Snapshot) {
		s.Session.Status, s.Session.Blocked = port.SessionBlocked, &port.AccountBlock{Kind: port.BlockExpired, ExpiredAt: &t0}
	})
	offline := withSnap(signedIn(port.StateConnected), func(s *port.Snapshot) { s.Sync.Offline = true })
	mismatch := withSnap(signedIn(port.StateConnected), func(s *port.Snapshot) {
		s.Connection.Egress = &port.Egress{IP: "198.51.100.7", Expected: "203.0.113.10", At: t0}
		s.Diagnostics.Verdict = port.VerdictDanger
	})
	setFailed := withSnap(signedIn(port.StateConnected), func(s *port.Snapshot) {
		s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyFailed, Problem: &port.Problem{Code: port.ProblemSystemProxySet}}
	})
	changed := withSnap(signedIn(port.StateConnected), func(s *port.Snapshot) {
		s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyChanged, Problem: &port.Problem{Code: port.ProblemSystemProxyChanged}}
	})
	revoked := withSnap(signedIn(port.StateDisconnected), func(s *port.Snapshot) {
		s.Config.Allocations, s.Config.Selected = s.Config.Allocations[:1], ""
		s.Connection = port.ConnectionStatus{State: port.StateConfigInvalid, Problem: &port.Problem{Code: port.ProblemAllocationRevoked}, Since: t0}
	})
	direct := withSnap(signedIn(port.StateConnected), func(s *port.Snapshot) {
		s.Diagnostics.Items[3] = port.DiagItem{Kind: port.DiagDirect, Status: port.DiagFail, Source: "kernel", Problem: &port.Problem{Code: port.ProblemUnexpectedDirect}}
		s.Diagnostics.Verdict = port.VerdictWarning
	})
	traffic := func(h *harness) {
		h.rec.conns = []port.Connection{
			{ID: "1", Network: "tcp", Host: "claude.ai", Port: 443, Chain: []string{"us-w-1"}, Rule: "MATCH", Upload: 3355443, Download: 51170508, Start: t0.Add(-30 * 60e9)},
			{ID: "2", Network: "tcp", Host: "telemetry.example.net", Port: 443, Chain: []string{"DIRECT"}, Rule: "MATCH", Upload: 2200, Download: 6400, Start: t0.Add(-60e9), Unexpected: true},
			{ID: "3", Network: "tcp", Destination: "192.168.0.20", Port: 8080, Chain: []string{"DIRECT"}, Rule: "IP-CIDR", RulePayload: "192.168.0.0/16", Start: t0.Add(-120e9)},
		}
		h.app.Navigate(PageTraffic)
		h.tt.Frame()
	}
	logs := func(h *harness) {
		h.rec.logs = []port.LogEntry{
			{At: t0.Add(-60e9), Kind: port.LogConnection, Level: "info", Message: "已连接：美西住宅专线 01，本机端口 127.0.0.1:7890"},
			{At: t0.Add(-120e9), Kind: port.LogConnection, Level: "warning", Message: "正在重连（第 1 次）：内核意外退出"},
			{At: t0.Add(-180e9), Kind: port.LogConnection, Level: "error", Message: "连接失败：10 秒内未能经节点建立连接（node_unreachable）"},
		}
		h.app.Navigate(PageLogs)
		h.tt.Frame()
	}
	settings := func(section int) func(*harness) {
		return func(h *harness) { h.app.Navigate(PageSettings); h.app.settings.section = section; h.tt.Frame() }
	}
	// The settings scrolled in a window they do not fit in: the top bar
	// stays as it is, above them (M4b-plan section 6, UIfix).
	scrolled := func(h *harness) {
		h.tt.SetSize(960, 690)
		settings(0)(h)
		if r, ok := h.tt.Find(h.tr("settings.general.appearance")); ok {
			h.tt.Scroll(r.X+10, r.Y+10, 0, 80)
		}
	}
	return append(methodScreens(), []screen{
		{"login", signedOut(), noSetup},
		{"login-trust", trusting, noSetup},
		{"login-ended", ended, noSetup},
		{"login-no-store", noStore, noSetup},
		{"password", password, noSetup},
		{"blocked-disabled", disabled, noSetup},
		{"blocked-expired", expired, noSetup},
		{"console-disconnected", signedIn(port.StateDisconnected), noSetup},
		{"console-connecting", signedIn(port.StateConnecting), noSetup},
		{"console-connected", signedIn(port.StateConnected), noSetup},
		{"console-disconnecting", signedIn(port.StateDisconnecting), noSetup},
		{"console-reconnecting", signedIn(port.StateReconnecting), noSetup},
		{"console-failed", signedIn(port.StateFailed), noSetup},
		{"console-config-invalid", signedIn(port.StateConfigInvalid), noSetup},
		{"console-offline", offline, noSetup},
		{"console-mismatch", mismatch, noSetup},
		{"console-sysproxy-failed", setFailed, noSetup},
		{"console-sysproxy-changed", changed, noSetup},
		{"console-revoked", revoked, noSetup},
		{"console-switch", signedIn(port.StateConnected), func(h *harness) { h.app.RequestSwitch("a2"); h.tt.Frame() }},
		{"console-env", signedIn(port.StateConnected), func(h *harness) { h.app.envOpen = true; h.tt.Frame() }},
		{"diagnostics", signedIn(port.StateConnected), page(PageDiagnostics)},
		{"diagnostics-direct", direct, func(h *harness) { h.app.diag.selected = port.DiagDirect; h.app.Navigate(PageDiagnostics); h.tt.Frame() }},
		{"traffic", signedIn(port.StateConnected), traffic},
		{"logs", signedIn(port.StateConnected), logs},
		{"logs-export", signedIn(port.StateConnected), func(h *harness) { logs(h); h.app.exportOpen = true; h.tt.Frame() }},
		{"settings-general", signedIn(port.StateConnected), settings(0)},
		{"settings-account", signedIn(port.StateConnected), settings(1)},
		{"settings-server", signedIn(port.StateConnected), settings(2)},
		{"settings-about", signedIn(port.StateConnected), settings(3)},
		{"settings-scrolled-960x690", tunConnected(), scrolled},
	}...)
}

// methodScreens are the connection method's states and dialogs (10-ui-ux
// 3.3 and 3.8, M4b). The settings ones use a taller window, so that the
// whole network card shows without scrolling.
func methodScreens() []screen {
	method := func(h *harness) {
		h.tt.SetSize(1200, 1000)
		h.app.Navigate(PageSettings)
		h.tt.Frame()
	}
	tunFailed := idle(port.HelperReady, port.ModeTUN)
	tunFailed.Connection = port.ConnectionStatus{State: port.StateFailed, Since: t0, Problem: &port.Problem{Code: port.ProblemTUNFailed}}
	tunFailed.Helper.Problem = &port.Problem{Code: port.ProblemTUNFailed}
	manyUsers := tunConnected()
	manyUsers.Diagnostics.Items[1] = port.DiagItem{Kind: port.DiagDNS, Status: port.DiagFail, Critical: true, Source: "system resolver and helper DNSSeen", Problem: &port.Problem{Code: port.ProblemDNSNotProxied}}
	manyUsers.Diagnostics.Verdict = port.VerdictDanger
	installFailed := idle(port.HelperNotInstalled, port.ModeSystemProxy)
	installFailed.Helper.Problem = &port.Problem{Code: port.ProblemHelperInstall, Detail: "exit status 1"}
	return []screen{
		{"console-tun", tunConnected(), noSetup},
		{"console-fallback", fellBack(port.HelperNotInstalled), noSetup},
		{"console-tun-failed", tunFailed, noSetup},
		{"settings-method-not-installed", idle(port.HelperNotInstalled, port.ModeSystemProxy), method},
		{"settings-method-ready", tunConnected(), method},
		{"settings-method-many-users", manyUsers, method},
		{"settings-method-outdated", fellBack(port.HelperOutdated), method},
		{"settings-method-unavailable", idle(port.HelperUnavailable, port.ModeTUN), method},
		{"settings-method-install-failed", installFailed, method},
		{"settings-install", idle(port.HelperNotInstalled, port.ModeSystemProxy), func(h *harness) { method(h); h.app.settings.installOpen = true; h.tt.Frame() }},
		{"settings-remove", idle(port.HelperReady, port.ModeSystemProxy), func(h *harness) { method(h); h.app.settings.removeOpen = true; h.tt.Frame() }},
	}
}

// Every screen in both themes and both languages is saved as a PNG: to the
// test's own directory always, and to AINM_SCREENSHOT_DIR when it is set
// (CI uploads that directory; M3d decision 6).
func TestScreenshots(t *testing.T) {
	dirs := []string{t.TempDir()}
	if d := os.Getenv("AINM_SCREENSHOT_DIR"); d != "" {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, d)
	}
	n := 0
	for _, sc := range screens() {
		for _, lang := range []string{"zh", "en"} {
			for _, theme := range []string{"dark", "light"} {
				h := newHarness(t, sc.snap, lang)
				h.rec.prefs[prefTheme] = theme
				h.tt.Frame()
				sc.setup(h)
				h.tt.Advance(2 * time.Second) // let entrances and transitions finish
				img := h.tt.Image()
				if img == nil || img.Bounds().Dx() == 0 {
					t.Fatalf("%s: no image", sc.name)
				}
				name := strings.Join([]string{sc.name, theme, lang}, "-") + ".png"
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
	if len(files) != n || n != len(screens())*4 {
		t.Errorf("%d screenshots for %d screens", len(files), len(screens()))
	}
}
