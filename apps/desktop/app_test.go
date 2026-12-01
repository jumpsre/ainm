package main

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// newTester builds the view without a window, in English and light theme.
func newTester(t *testing.T, a *app) *ui.Tester {
	t.Helper()
	a.langChoice = langChoiceEN
	a.themeMode = themeLight
	return ui.NewTester(a.view, 1200, 760)
}

func click(t *testing.T, tt *ui.Tester, s string) {
	t.Helper()
	if err := tt.Click(s); err != nil {
		t.Fatalf("click %q: %v; texts %q", s, err, tt.Texts())
	}
}

// The main button walks the demonstration through its states, and the
// button's caption and the status line follow.
func TestConnectButton(t *testing.T) {
	a := &app{}
	tt := newTester(t, a)
	if !tt.HasText("Not connected") || !tt.HasText("Connect") {
		t.Fatalf("initial texts %q", tt.Texts())
	}

	click(t, tt, "Connect")
	tt.Frame()
	if a.conn.state != stateConnecting || !tt.HasText("Connecting…") || !tt.HasText("Cancel") {
		t.Fatalf("after Connect: state %d, texts %q", a.conn.state, tt.Texts())
	}

	tt.Advance(demoConnectDelay + 100*time.Millisecond)
	tt.Frame()
	if a.conn.state != stateConnected || !tt.HasText("Connected (demo)") || !tt.HasText("Disconnect") {
		t.Fatalf("after the delay: state %d, texts %q", a.conn.state, tt.Texts())
	}
	if !tt.HasText("Duration") {
		t.Errorf("the connected state shows no duration: %q", tt.Texts())
	}

	click(t, tt, "Disconnect")
	tt.Frame()
	if a.conn.state != stateDisconnecting || !tt.HasText("Disconnecting…") {
		t.Fatalf("after Disconnect: state %d, texts %q", a.conn.state, tt.Texts())
	}
	tt.Advance(demoDisconnectDelay + 100*time.Millisecond)
	tt.Frame()
	if a.conn.state != stateDisconnected || !tt.HasText("Not connected") {
		t.Fatalf("at the end: state %d, texts %q", a.conn.state, tt.Texts())
	}
}

// A connection attempt can be cancelled.
func TestCancelConnecting(t *testing.T) {
	a := &app{}
	tt := newTester(t, a)
	click(t, tt, "Connect")
	tt.Frame()
	click(t, tt, "Cancel")
	tt.Frame()
	tt.Advance(2 * demoConnectDelay)
	tt.Frame()
	if a.conn.state != stateDisconnected {
		t.Fatalf("state %d after cancelling, want disconnected", a.conn.state)
	}
}

// The demonstration is labelled as one in both languages.
func TestDemoIsLabelled(t *testing.T) {
	a := &app{}
	tt := newTester(t, a)
	if !tt.HasText("DEMO") || !tt.HasText("No network connection is made") {
		t.Errorf("English demo label missing: %q", tt.Texts())
	}
	click(t, tt, "简体中文")
	tt.Frame()
	if !tt.HasText("演示") || !tt.HasText("不会建立任何网络连接") {
		t.Errorf("Chinese demo label missing: %q", tt.Texts())
	}
}

// Choosing a language changes the interface's text and reports the choice.
func TestLanguageSwitch(t *testing.T) {
	var chosen []string
	a := &app{onLanguage: func(tag string) { chosen = append(chosen, tag) }}
	tt := newTester(t, a)

	click(t, tt, "简体中文")
	tt.Frame()
	if !tt.HasText("未连接") || !tt.HasText("连接") || tt.HasText("Not connected") {
		t.Fatalf("after choosing Chinese: %q", tt.Texts())
	}
	click(t, tt, "English")
	tt.Frame()
	if !tt.HasText("Not connected") || tt.HasText("未连接") {
		t.Fatalf("after choosing English: %q", tt.Texts())
	}
	if len(chosen) != 2 || chosen[0] != langZH || chosen[1] != langEN {
		t.Errorf("reported choices %q, want [zh-Hans en]", chosen)
	}
}

// With the language on Auto, the interface follows the system locale.
func TestLanguageFollowsLocale(t *testing.T) {
	a := &app{}
	tt := ui.NewTester(a.view, 1200, 760)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText("未连接") {
		t.Errorf("zh-Hans locale: %q", tt.Texts())
	}
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("Not connected") {
		t.Errorf("en locale: %q", tt.Texts())
	}
}

// Choosing a theme repaints the window with that theme's background and
// reports the choice.
func TestThemeSwitch(t *testing.T) {
	var modes []int
	a := &app{onThemeMode: func(m int) { modes = append(modes, m) }}
	tt := newTester(t, a)
	corner := func() (r, g, b uint8) {
		// Bottom-left corner of the central area, clear of every widget.
		px := tt.Image().RGBAAt(4, 300)
		return px.R, px.G, px.B
	}

	want := lightPalette().Background
	if r, g, b := corner(); r != want.R || g != want.G || b != want.B {
		t.Fatalf("light background is %d,%d,%d, want %v", r, g, b, want)
	}
	click(t, tt, "Dark")
	tt.Frame()
	want = darkPalette().Background
	if r, g, b := corner(); r != want.R || g != want.G || b != want.B {
		t.Fatalf("dark background is %d,%d,%d, want %v", r, g, b, want)
	}
	if len(modes) != 1 || modes[0] != themeDark {
		t.Errorf("reported modes %v, want [%d]", modes, themeDark)
	}

	// On System the window follows the system appearance, both ways.
	click(t, tt, "System")
	tt.Frame()
	tt.SetDark(true)
	tt.Frame()
	if r, g, b := corner(); r != want.R || g != want.G || b != want.B {
		t.Errorf("system dark background is %d,%d,%d, want %v", r, g, b, want)
	}
	tt.SetDark(false)
	tt.Frame()
	want = lightPalette().Background
	if r, g, b := corner(); r != want.R || g != want.G || b != want.B {
		t.Errorf("system light background is %d,%d,%d, want %v", r, g, b, want)
	}
}

// The rate card shows what was measured, and says so when nothing was.
func TestRateCard(t *testing.T) {
	a := &app{}
	tt := newTester(t, a)
	if !tt.HasText("Waiting for the second sample…") {
		t.Fatalf("before any sample: %q", tt.Texts())
	}

	start := time.Unix(1000, 0)
	a.rates.add(counters{rx: 0, tx: 0}, start)
	a.rates.add(counters{rx: 2 << 20, tx: 512}, start.Add(time.Second))
	tt.Frame()
	if !tt.HasText("2.0 MB/s") || !tt.HasText("512 B/s") {
		t.Fatalf("after two samples: %q", tt.Texts())
	}

	a.rates.fail(errCountersUnsupported)
	tt.Frame()
	if !tt.HasText("Not supported on this platform yet") || tt.HasText("MB/s") {
		t.Fatalf("unsupported platform: %q", tt.Texts())
	}

	a.rates.fail(errors.New("boom"))
	tt.Frame()
	if !tt.HasText("Could not read the interface counters") || tt.HasText("MB/s") {
		t.Fatalf("read error: %q", tt.Texts())
	}
}

// A state change is reported once, with how long a transitional state
// lasts, whether it comes from the button or from the clock.
func TestStateChangeReported(t *testing.T) {
	type change struct {
		s       connState
		pending time.Duration
	}
	var got []change
	a := &app{onState: func(s connState, d time.Duration) { got = append(got, change{s, d}) }}
	tt := newTester(t, a)

	click(t, tt, "Connect")
	tt.Frame()
	tt.Advance(demoConnectDelay + 100*time.Millisecond)
	tt.Frame()
	tt.Frame() // further frames report nothing new
	if len(got) != 2 || got[0].s != stateConnecting || got[0].pending <= 0 || got[0].pending > demoConnectDelay || got[1] != (change{stateConnected, 0}) {
		t.Fatalf("reported %+v", got)
	}

	// The tray's path: press and step without any frame in between.
	now := tt.Now()
	a.press(now)
	a.step(now.Add(demoDisconnectDelay))
	if len(got) != 4 || got[2].s != stateDisconnecting || got[3] != (change{stateDisconnected, 0}) {
		t.Fatalf("reported %+v", got)
	}
}

// The chart draws the measured history in the accent color, and nothing
// before there is a history.
func TestChartDraws(t *testing.T) {
	a := &app{}
	tt := newTester(t, a)
	accent := lightPalette().Accent
	count := func() int {
		r, ok := tt.Find("Throughput over the last 60 seconds")
		if !ok {
			return -1
		}
		img, n := tt.Image(), 0
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			for x := int(r.X); x < int(r.X+r.W); x++ {
				if px := img.RGBAAt(x, y); px.R == accent.R && px.G == accent.G && px.B == accent.B {
					n++
				}
			}
		}
		return n
	}
	if n := count(); n != -1 {
		t.Fatalf("a chart is shown before any rate exists (%d accent pixels)", n)
	}

	at := time.Unix(1000, 0)
	var rx uint64
	a.rates.add(counters{}, at)
	for i, step := range []uint64{1000, 9000, 2000, 7000, 500, 8000} {
		rx += step
		a.rates.add(counters{rx: rx}, at.Add(time.Duration(i+1)*time.Second))
	}
	tt.Frame()
	if n := count(); n < 100 {
		t.Fatalf("the chart drew %d accent pixels for six samples, want a line", n)
	}
}
