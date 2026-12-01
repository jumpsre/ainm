package main

import (
	"errors"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/packages/design-tokens/tokens"
)

// Indexes of the language control.
const (
	langChoiceAuto = iota
	langChoiceEN
	langChoiceZH
)

// app is the state the main window shows. Everything here is touched on
// the main thread only; the sampler goroutine publishes through
// Window.Update.
type app struct {
	conn  demoMachine
	rates throughput

	themeMode  int // themeSystem, themeLight, themeDark
	langChoice int // langChoiceAuto, langChoiceEN, langChoiceZH

	// Effects on the application, injected so the view is testable without
	// a running app. Either may be nil.
	onThemeMode func(mode int)
	onLanguage  func(tag string) // "" follows the system
	// onState is told when the connection state changes, with how long the
	// new state lasts if it is transitional (0 otherwise).
	onState func(s connState, pending time.Duration)

	pts [][2]float32 // scratch for the chart
}

// press is the main button, from the window or the tray.
func (a *app) press(now time.Time) {
	before := a.conn.state
	a.conn.press(now)
	a.changed(before, now)
}

// step completes a transitional state whose time has come. The view calls
// it on every build; a timer calls it while the window is hidden.
func (a *app) step(now time.Time) {
	before := a.conn.state
	a.conn.advance(now)
	a.changed(before, now)
}

func (a *app) changed(before connState, now time.Time) {
	if a.conn.state != before && a.onState != nil {
		a.onState(a.conn.state, a.conn.pending(now))
	}
}

// lang is the language the interface is shown in.
func (a *app) lang(c *ui.Context) string {
	switch a.langChoice {
	case langChoiceEN:
		return langEN
	case langChoiceZH:
		return langZH
	}
	return resolveLang(c.Locale())
}

// dark reports whether the window is shown in the dark theme.
func (a *app) dark(c *ui.Context) bool {
	switch a.themeMode {
	case themeLight:
		return false
	case themeDark:
		return true
	}
	return c.Theme().Dark
}

func (a *app) view(c *ui.Context) {
	dark := a.dark(c)
	pal := tokens.Light
	if dark {
		pal = tokens.Dark
	}
	c.SetTheme(palette(pal, dark))
	t := c.Theme()
	lang := a.lang(c)
	T := func(key string) string { return tr(lang, key) }

	now := c.Now()
	a.step(now)
	if d := a.conn.pending(now); d > 0 {
		c.After(d)
	} else if a.conn.state == stateConnected {
		c.After(time.Second)
	}

	ui.Column(c).Fill().Background(t.Background).Children(func() {
		a.topBar(c, pal, T)
		ui.Column(c).Grow(1).Center().Gap(tokens.Space6).Padding(tokens.Space6).Children(func() {
			a.console(c, pal, now, T)
			a.rateCard(c, pal, T)
		})
		a.settings(c, T)
	})
}

func (a *app) topBar(c *ui.Context, pal tokens.Palette, T func(string) string) {
	t := c.Theme()
	ui.Row(c).FillWidth().Gap(tokens.Space3).Padding(tokens.Space3, tokens.Space4).
		Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Text(c, T("app.title")).FontSize(tokens.FontSizeMd).Bold()
		ui.Text(c, T("demo.badge")).FontSize(tokens.FontSizeXs).Bold().
			TextColor(col(pal.Surface)).Background(col(pal.Warning)).
			Padding(2, tokens.Space2).Radius(tokens.RadiusSm)
		ui.Text(c, T("demo.notice")).FontSize(tokens.FontSizeSm).TextColor(t.TextMuted).Grow(1)
	})
}

func (a *app) console(c *ui.Context, pal tokens.Palette, now time.Time, T func(string) string) {
	t := c.Theme()
	state := a.conn.state
	ring := stateColor(pal, state)
	const size = 176

	ui.Column(c).Gap(tokens.Space4).AlignItems(ui.Center).Children(func() {
		btn := ui.ButtonBase(c.Key("connect")).Size(size, size).Radius(size/2).
			Background(t.Surface).Border(6, ring).Center().
			Disabled(state == stateDisconnecting)
		btn.Children(func() {
			ui.Text(c, T(state.actionKey())).FontSize(tokens.FontSizeLg).Bold().TextColor(ring)
		})
		if btn.Clicked() {
			a.press(now)
			c.Invalidate()
		}

		ui.Text(c, T(state.messageKey())).FontSize(tokens.FontSizeMd).TextColor(ring)
		if state == stateConnected {
			ui.Row(c).Gap(tokens.Space2).Children(func() {
				ui.Text(c, T("duration")).FontSize(tokens.FontSizeSm).TextColor(t.TextMuted)
				ui.Text(c, formatDuration(now.Sub(a.conn.since))).FontSize(tokens.FontSizeSm).
					Font("monospace").FontFeatures("tnum")
			})
		}
	})
}

func (a *app) rateCard(c *ui.Context, pal tokens.Palette, T func(string) string) {
	t := c.Theme()
	ui.Column(c).Width(520).Gap(tokens.Space3).Padding(tokens.Space4).
		Background(t.Surface).Border(1, t.Border).Radius(tokens.RadiusLg).Children(func() {
		ui.Text(c, T("rate.title")).FontSize(tokens.FontSizeSm).TextColor(t.TextMuted)
		switch {
		case errors.Is(a.rates.err, errCountersUnsupported):
			ui.Text(c, T("rate.unsupported")).TextColor(col(pal.Neutral))
		case a.rates.err != nil:
			ui.Text(c, T("rate.error")).TextColor(col(pal.Danger))
		case !a.rates.ready:
			ui.Text(c, T("rate.waiting")).TextColor(col(pal.Neutral))
		default:
			ui.Row(c).Gap(tokens.Space8).Children(func() {
				a.rate(c, T("rate.up"), a.rates.up)
				a.rate(c, T("rate.down"), a.rates.down)
			})
			a.chart(c, col(pal.Primary), T("rate.chart"))
		}
	})
}

func (a *app) rate(c *ui.Context, label string, bps float64) {
	t := c.Theme()
	ui.Column(c).Gap(tokens.Space1).Children(func() {
		ui.Text(c, label).FontSize(tokens.FontSizeXs).TextColor(t.TextMuted)
		ui.Text(c, formatRate(bps)).FontSize(tokens.FontSizeLg).Bold().Font("monospace").FontFeatures("tnum")
	})
}

// chart draws the throughput history as a line, scaled to its own maximum.
func (a *app) chart(c *ui.Context, line ui.Color, label string) {
	hist := a.rates.hist
	ui.Box(c).FillWidth().Height(72).Label(label).Role(ui.RoleImage).Draw(func(p *ui.Painter, r ui.Rect) {
		n := len(hist)
		if n < 2 {
			return
		}
		peak := 1.0
		for _, v := range hist {
			peak = math.Max(peak, v)
		}
		a.pts = a.pts[:0]
		for i, v := range hist {
			x := r.X + r.W*float32(i)/float32(n-1)
			y := r.Y + r.H - r.H*float32(v/peak)
			a.pts = append(a.pts, [2]float32{x, y})
		}
		p.StrokePolyline(a.pts, 2, line)
	})
}

func (a *app) settings(c *ui.Context, T func(string) string) {
	t := c.Theme()
	ui.Row(c).FillWidth().Gap(tokens.Space6).Padding(tokens.Space3, tokens.Space4).
		Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Row(c).Gap(tokens.Space2).Children(func() {
			ui.Text(c, T("settings.theme")).FontSize(tokens.FontSizeSm).TextColor(t.TextMuted)
			if ui.Segmented(c.Key("theme"), &a.themeMode, T("theme.system"), T("theme.light"), T("theme.dark")).Changed() {
				if a.onThemeMode != nil {
					a.onThemeMode(a.themeMode)
				}
			}
		})
		ui.Row(c).Gap(tokens.Space2).Children(func() {
			ui.Text(c, T("settings.language")).FontSize(tokens.FontSizeSm).TextColor(t.TextMuted)
			if ui.Segmented(c.Key("language"), &a.langChoice, T("lang.auto"), "English", "简体中文").Changed() {
				if a.onLanguage != nil {
					a.onLanguage([...]string{"", langEN, langZH}[a.langChoice])
				}
			}
		})
	})
}
