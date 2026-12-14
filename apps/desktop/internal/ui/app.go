// Package ui is the desktop client's interface (docs/design/10-ui-ux.md
// section 3), drawn with MyGo's native UI. What each page shows comes from
// internal/view; what a control does is a port.Core call. The package
// creates no core, opens no window and touches neither the network nor the
// credential store: the shell (internal/shell) gives it a core and the
// platform's services through Deps and shows App.View in its window.
package ui

import (
	"context"
	"strings"
	"sync"
	"time"

	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/internal/view"
	"github.com/jumpsre/ainm/apps/desktop/port"
)

// License is one entry of the about page.
type License struct {
	Name    string
	License string
	Note    string // shown under the name ("" for none)
	Source  string // source code address ("" for none)
}

// Deps are what the shell gives the interface.
type Deps struct {
	Core port.Core
	// ClientVersion and KernelVersion are shown on the about page.
	ClientVersion string
	KernelVersion string
	// Licenses are the about page's list; LicenseText returns the text of
	// all of them, shipped with the program.
	Licenses    []License
	LicenseText func() string
	// BuiltinServer is the built-in server's URL (restore built-in).
	BuiltinServer string
	// Save asks where to save a file and saves it; it returns "" when the
	// user cancelled. OpenPath opens a folder or file with the system.
	Save     func(name string, data []byte) (path string, err error)
	OpenPath func(path string)
	DataDir  string
	// Linux: show the GNOME dconf hint.
	Linux bool
	// SystemLang is the system's language ("zh" or "en").
	SystemLang string
	// Go runs blocking work off the interface thread; Post runs fn on it
	// and asks for a frame. Tests run both at once.
	Go   func(fn func())
	Post func(fn func())
	// Quit disconnects, restores and quits the program.
	Quit func()
	// Now is the clock (time.Now when nil).
	Now func() time.Time
}

// Page is a page of the main window.
type Page string

const (
	PageConsole     Page = "console"
	PageDiagnostics Page = "diagnostics"
	PageTraffic     Page = "traffic"
	PageLogs        Page = "logs"
	PageSettings    Page = "settings"
)

// App is the interface's state. Everything is touched on the interface
// thread; blocking calls run through Deps.Go and come back through Post.
type App struct {
	d Deps

	snap   port.Snapshot
	at     time.Time // when snap was read, for the clocks that run between snapshots
	recall view.Recall

	page Page
	lang string // "zh" or "en"

	login    loginState
	password passwordState
	console  consoleState
	diag     diagState
	traffic  trafficState
	logs     logsState
	settings settingsState

	// dialogs
	switchTo   string // allocation of the open switch confirmation
	envOpen    bool
	envTab     int
	exportOpen bool
	changing   bool // the change password dialog of the account section
	toast      string

	// busy counts the calls in flight that disable their controls.
	busy map[string]bool

	// keys are the element keys set in the latest frame (10-ui-ux 3.11).
	keys map[string]bool

	mu       sync.Mutex
	trafficC context.CancelFunc
	trafficN int // the stream running, so that an ended one stops only itself

	confirmClose bool // the confirmation before CloseConnections
}

// New returns the interface for d.Core.
func New(d Deps) *App {
	if d.Go == nil {
		d.Go = func(fn func()) { go fn() }
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Post == nil {
		d.Post = func(fn func()) { fn() }
	}
	a := &App{d: d, page: PageConsole, busy: map[string]bool{}, keys: map[string]bool{}}
	a.lang = a.chosenLang()
	a.Refresh()
	return a
}

// Refresh reads the core's snapshot; the shell calls it on the interface
// thread whenever Core.Subscribe says something changed.
func (a *App) Refresh() {
	a.snap = a.d.Core.Snapshot()
	a.at = a.d.Now()
	a.recall = view.Remember(a.recall, a.snap)
	a.syncStreams()
}

// Snapshot is the snapshot the interface shows.
func (a *App) Snapshot() port.Snapshot { return a.snap }

// Recall is what the interface remembers between snapshots.
func (a *App) Recall() view.Recall { return a.recall }

// now is the snapshot's time moved on by the time since it was read, for
// clocks such as the connection's duration.
func (a *App) now() port.Snapshot {
	s := a.snap
	if !a.at.IsZero() {
		if d := a.d.Now().Sub(a.at); d > 0 {
			s.At = s.At.Add(d)
		}
	}
	return s
}

// Navigate shows a page of the main window.
func (a *App) Navigate(p Page) {
	a.page = p
	a.onPage()
}

// CurrentPage is the page shown.
func (a *App) CurrentPage() Page { return a.page }

// RequestSwitch opens the switch confirmation for an allocation, as the
// tray's "切换 IP" items do (10-ui-ux 3.9).
func (a *App) RequestSwitch(allocation string) {
	if view.SwitchOf(a.snap, allocation) == nil {
		return
	}
	a.page = PageConsole
	a.switchTo = allocation
}

// OpenSelector shows the console with the allocation selector open.
func (a *App) OpenSelector() {
	a.page = PageConsole
	a.console.selectorOpen = true
}

// Tray is the tray menu and icon for the current snapshot.
func (a *App) Tray() view.Tray { return view.TrayOf(a.snap, a.recall) }

// T translates a view text in the current language.
func (a *App) T(t view.Text) string { return translate(a.lang, t) }

// Lang is the current language ("zh" or "en").
func (a *App) Lang() string { return a.lang }

// Keys are the element keys of the latest frame.
func (a *App) Keys() map[string]bool { return a.keys }

// Preferences (stored by the core).
const (
	prefTheme = "ui.theme" // dark, light or system; dark when unset (M3 decision 10)
	prefLang  = "ui.lang"  // zh, en or system; system when unset
)

// ThemeChoice is the theme preference: "dark", "light" or "system".
func (a *App) ThemeChoice() string {
	if v, ok := a.d.Core.Preference(prefTheme); ok && (v == "light" || v == "system" || v == "dark") {
		return v
	}
	return "dark"
}

// Dark says whether to draw the dark theme, given the system's.
func (a *App) Dark(systemDark bool) bool {
	switch a.ThemeChoice() {
	case "light":
		return false
	case "system":
		return systemDark
	}
	return true
}

func (a *App) langChoice() string {
	if v, ok := a.d.Core.Preference(prefLang); ok && (v == "zh" || v == "en" || v == "system") {
		return v
	}
	return "system"
}

func (a *App) chosenLang() string {
	if c := a.langChoice(); c != "system" {
		return c
	}
	if strings.HasPrefix(a.d.SystemLang, "zh") {
		return "zh"
	}
	if a.d.SystemLang == "" {
		return "zh"
	}
	return "en"
}

func (a *App) setPref(key, value string) {
	if err := a.d.Core.SetPreference(key, value); err != nil {
		a.toast = a.T(view.ErrorText(err))
	}
	a.lang = a.chosenLang()
}

// do runs a core call off the interface thread and refreshes when it
// returns; done (on the interface thread) gets its error. name marks the
// call busy meanwhile ("" for none).
func (a *App) do(name string, call func(ctx context.Context) error, done func(error)) {
	if name != "" {
		if a.busy[name] {
			return
		}
		a.busy[name] = true
	}
	a.d.Go(func() {
		err := call(context.Background())
		a.d.Post(func() {
			if name != "" {
				delete(a.busy, name)
			}
			a.Refresh()
			if done != nil {
				done(err)
			}
		})
	})
}

// act performs a view action.
func (a *App) act(x view.Action) {
	c := a.d.Core
	report := func(err error) {
		if err != nil {
			a.toast = a.T(view.ErrorText(err))
		}
	}
	switch x.Kind {
	case view.ActConnect, view.ActRetry:
		a.do("connect", func(ctx context.Context) error { return c.Connect(ctx, x.Allocation) }, func(error) {})
	case view.ActDisconnect:
		a.do("disconnect", func(ctx context.Context) error { return c.Disconnect(ctx) }, report)
	case view.ActRefreshConfig:
		a.do("refresh", func(ctx context.Context) error { return c.RefreshConfig(ctx) }, report)
	case view.ActRunDiagnostics:
		a.do("diagnostics", func(ctx context.Context) error { return c.RunDiagnostics(ctx) }, report)
	case view.ActSetSystemProxy:
		a.do("sysproxy", func(ctx context.Context) error { return c.SetSystemProxyEnabled(ctx, x.Enabled) }, report)
	case view.ActRetryRestore:
		a.do("sysproxy", func(ctx context.Context) error {
			if err := c.SetSystemProxyEnabled(ctx, false); err != nil {
				return err
			}
			return c.SetSystemProxyEnabled(ctx, x.Enabled)
		}, report)
	case view.ActDismiss:
		if b := view.Top(view.Banners(a.snap, a.recall), a.recall); b != nil {
			a.recall = view.Dismiss(a.recall, b.ID)
		}
	case view.ActOpenSelector:
		a.OpenSelector()
	case view.ActShowLogs:
		a.Navigate(PageLogs)
	case view.ActShowDiagnostics:
		a.Navigate(PageDiagnostics)
	case view.ActRequestSwitch:
		a.RequestSwitch(x.Allocation)
	case view.ActShowMethod:
		a.Navigate(PageSettings)
		a.settings.section, a.settings.showMethod = 0, true
	}
}

// kc gives the next control built with c its fixed key (10-ui-ux 3.11)
// and records it: c.Key, which stateful controls need before construction.
func (a *App) kc(c *mui.Context, k string) *mui.Context {
	a.keys[k] = true
	return c.Key(k)
}
