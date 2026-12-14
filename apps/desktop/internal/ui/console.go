package ui

import (
	"context"
	"math"

	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/internal/view"
	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/design-tokens/tokens"
)

type consoleState struct {
	selectorOpen bool
	userOpen     bool
	// samples are the latest 60 traffic readings of this connection.
	samples []port.TrafficSample
	totals  view.Totals
}

// consolePage is the main console (10-ui-ux 3.2).
func (a *App) consolePage(c *mui.Context, p pal, compact bool) {
	v := view.ConsoleOf(a.now(), a.recall)
	ring, gap, left, right := float32(200), float32(56), float32(320), float32(420)
	if compact {
		ring, gap, left, right = 168, 32, 280, 380
	}
	mui.Scroll(c).Grow(1).Children(func() {
		mui.Column(c).Padding(compactPad(compact), 24, 24, 24).Gap(24).AlignItems(mui.Center).Children(func() {
			mui.Row(c).Gap(gap).AlignItems(mui.Start).Children(func() {
				mui.Column(c).Width(left).Gap(14).AlignItems(mui.Center).Children(func() {
					a.connectButton(c, p, v, ring)
					a.stateLines(c, p, v, compact)
					a.selector(c, p, v)
				})
				mui.Column(c).Width(right).Gap(16).Children(func() {
					switch {
					case v.Steps != nil:
						a.stepsView(c, p, v)
					case v.Problem != nil:
						a.problemCard(c, p, *v.Problem)
					default:
						a.egressArea(c, p, v, compact)
					}
				})
			})
			a.cardsRow(c, p, v.Cards, compact)
		})
	})
}

func compactPad(compact bool) float32 {
	if compact {
		return 20
	}
	return 32
}

// connectButton is the round main button with its ring (3.3).
func (a *App) connectButton(c *mui.Context, p pal, v view.Console, size float32) {
	from, to, glow := p.ring(v.Ring)
	reduce := c.Preferences().ReduceMotion
	btn := mui.ButtonBase(a.kc(c, KeyConnect)).Size(size, size).Radius(size / 2).Label(a.T(v.Button)).Disabled(!v.ButtonEnabled)
	spin := float32(0)
	pulse := float32(1)
	if !reduce {
		switch v.Motion {
		case view.MotionSpin:
			spin = btn.Loop("spin", 1400e6, mui.Linear) * 360
		case view.MotionPulse:
			pulse = 0.6 + 0.4*float32(math.Abs(math.Sin(float64(btn.Loop("pulse", 1600e6, mui.Linear))*math.Pi)))
		}
	}
	disc := col(p.Disc)
	focus := btn.FocusVisible()
	btn.Draw(func(pt *mui.Painter, r mui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		rad := r.W / 2
		if glow.A > 0 && v.Motion != view.MotionStatic {
			g := glow
			g.A = uint8(float32(g.A) * pulse)
			pt.FillRadialGradient(mui.Rect{X: r.X - 24, Y: r.Y - 24, W: r.W + 48, H: r.H + 48}, mui.RadialGradient{
				Stops: []mui.GradientStop{{Color: g, At: 0.55}, {Color: mui.Color{R: g.R, G: g.G, B: g.B}, At: 1}},
			}, rad+24)
		}
		ringPath := new(mui.Path).Circle(cx, cy, rad-6)
		pt.StrokePathConicGradient(ringPath, 8, mui.ConicGradient{
			Angle: spin, Stops: []mui.GradientStop{{Color: from, At: 0}, {Color: to, At: 0.5}, {Color: from, At: 1}},
		})
		pt.FillPath(new(mui.Path).Circle(cx, cy, rad-15), disc)
		if focus {
			pt.StrokePath(new(mui.Path).Circle(cx, cy, rad+3), 2, col(p.Focus))
		}
	})
	btn.Children(func() {
		color := col(p.Fg)
		if !v.ButtonEnabled {
			color = col(p.Muted)
		}
		mui.Text(c, a.T(v.Button)).FontSize(tokens.ClientFontSize22).Bold().TextColor(color)
	})
	if btn.Clicked() && v.ButtonEnabled {
		a.act(v.ButtonAction)
	}
}

func (a *App) stateLines(c *mui.Context, p pal, v view.Console, compact bool) {
	st := mui.Row(a.kc(c, KeyState)).Gap(8).AlignItems(mui.Center).Role(mui.RoleStatus)
	st.Children(func() {
		mui.Text(c, a.T(v.State)).FontSize(tokens.ClientFontSize18).Bold().TextColor(p.ringText(v.Ring))
		if v.Duration != "" {
			mui.Text(c, v.Duration).Font(mono).FontSize(tokens.ClientFontSize15).TextColor(col(p.Muted))
		}
		if !v.Method.IsZero() {
			a.smallBadge(a.kc(c, KeyMethod), p, a.T(v.Method), v.MethodTone)
		}
	})
	for i, line := range v.Sub {
		if compact && i > 0 {
			// The second line is a tooltip of the first in the compact layout.
			continue
		}
		t := mui.Text(c, a.T(line)).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted)).TextAlign(mui.Center)
		if compact && len(v.Sub) > 1 {
			t.Tooltip(a.T(v.Sub[1]))
		}
	}
}

func (p pal) ringText(t view.Tone) mui.Color {
	if t == view.ToneNeutral {
		return col(p.Muted)
	}
	return p.tone(t)
}

// selector is the allocation selector under the button (3.2).
func (a *App) selector(c *mui.Context, p pal, v view.Console) {
	sel := v.Selector
	box := mui.ButtonBase(a.kc(c, KeySelector)).Width(280).Padding(12, 14).Radius(12).Gap(10).AlignItems(mui.Center).
		Background(col(p.Panel)).Border(1, col(p.Line)).Disabled(!sel.Enabled || !sel.Dropdown && sel.Shown != "").Label(selectorName(a, sel))
	if !sel.Enabled {
		box.Opacity(0.55)
	}
	box.Children(func() {
		mui.Column(c).Grow(1).Gap(2).Children(func() {
			if sel.Shown == "" {
				mui.Text(c, a.T(sel.Placeholder)).Bold().TextColor(col(p.Fg))
				if !sel.Note.IsZero() {
					mui.Text(c, a.T(sel.Note)).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
				}
				return
			}
			mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
				mui.Text(c, sel.Name).Bold()
				a.smallBadge(c, p, a.tr("console.selector.dedicated"), view.ToneAccent)
			})
			mui.Text(c, sel.IP+" · "+sel.Place+" · "+sel.Protocol).Font(mono).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
		})
		if sel.Dropdown {
			mui.Icon(c, iconChevronDown).FontSize(16).TextColor(col(p.Muted))
		}
	})
	if box.Clicked() && sel.Enabled && sel.Dropdown {
		a.console.selectorOpen = !a.console.selectorOpen
		if a.console.selectorOpen {
			a.measureDelays()
		}
	}
	if !sel.Enabled {
		a.console.selectorOpen = false
	}
	mui.Popover(c, box, &a.console.selectorOpen, func() {
		mui.Column(c).Padding(8).Gap(4).Width(320).Children(func() {
			mui.Text(c, a.tr("console.selector.header")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).Padding(4, 6)
			for _, it := range sel.Items {
				item := mui.ButtonBase(a.kc(c, KeySelectorItem+it.ID)).Padding(10).Radius(10).Gap(10).AlignItems(mui.Center).Border(1, col(p.Line)).Label(it.Name)
				if it.Current {
					item.Border(1, col(p.Success)).Background(col(p.OkBg))
				}
				item.Children(func() {
					mui.Column(c).Grow(1).Gap(2).Children(func() {
						mui.Text(c, it.Name).Bold()
						mui.Text(c, it.IP+" · "+it.Place+" · "+it.Protocol).Font(mono).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
					})
					if it.Latency != "" {
						mui.Text(c, it.Latency+" ms").Font(mono).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
					}
					if it.Current {
						mui.Icon(c, iconCheck).FontSize(16).TextColor(col(p.Success))
					}
				})
				if item.Clicked() && !it.Current {
					a.console.selectorOpen = false
					a.RequestSwitch(it.ID)
				}
			}
		})
	})
}

// measureDelays measures the allocations without a recent delay while
// connected (3.2).
func (a *App) measureDelays() {
	if a.snap.Connection.State != port.StateConnected {
		return
	}
	for _, al := range a.snap.Config.Allocations {
		if al.Delay != nil && a.snap.At.Sub(al.Delay.At) < 60e9 {
			continue
		}
		id := al.ID
		a.d.Go(func() {
			_, _ = a.d.Core.MeasureDelay(context.Background(), id)
			a.d.Post(a.Refresh)
		})
	}
}

func (a *App) smallBadge(c *mui.Context, p pal, text string, t view.Tone) {
	mui.Text(c, text).FontSize(tokens.ClientFontSize11).Bold().PaddingX(6).PaddingY(1).Radius(6).Background(p.toneBg(t)).TextColor(p.tone(t))
}

// egressArea is the right column when connected or idle (3.2).
func (a *App) egressArea(c *mui.Context, p pal, v view.Console, compact bool) {
	ipSize := float32(tokens.ClientFontSize42)
	if compact {
		ipSize = tokens.ClientFontSize34
	}
	mui.Text(c, a.T(v.EgressCaption)).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted))
	ip := mui.Text(a.kc(c, KeyEgress), v.Egress).Font(mono).FontSize(ipSize).Bold().TextColor(p.toneOr(v.EgressTone))
	if v.EgressTone == view.ToneNeutral || v.EgressTone == view.ToneMuted {
		ip.TextColor(col(p.Muted))
	}
	mui.Text(c, a.T(v.EgressNote)).FontSize(tokens.ClientFontSize13).TextColor(p.toneOr(v.NoteTone))

	up, down := "—", "—"
	if v.RatesLive {
		up, down = view.Rate(0), view.Rate(0)
		if n := len(a.console.samples); n > 0 && !v.RatesZero {
			up, down = view.Rate(a.console.samples[n-1].Upload), view.Rate(a.console.samples[n-1].Download)
		}
	}
	mui.Row(c).Gap(12).Children(func() {
		a.metric(c, p, a.tr("console.metric.latency"), v.Latency, "ms", col(p.Success), v.Latency != "—")
		a.metric(c, p, a.tr("console.metric.up"), up, "", col(p.Accent2), v.RatesLive)
		a.metric(c, p, a.tr("console.metric.down"), down, "", col(p.Accent), v.RatesLive)
	})
	if !v.PortHidden {
		mui.Row(c).Padding(10, 12).Radius(10).Gap(10).AlignItems(mui.Center).Background(col(p.Panel)).Border(1, col(p.Line)).Children(func() {
			mui.Text(c, a.tr("console.port.label")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).NoWrap()
			mui.Text(a.kc(c, KeyPort), v.Port).Font(mono).FontSize(tokens.ClientFontSize13).NoWrap()
			mui.Text(c, a.tr("console.port.sysproxy")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).NoWrap()
			mui.Text(a.kc(c, KeySysProxy), a.T(v.SysProxy)).FontSize(tokens.ClientFontSize13).Bold().NoWrap().TextColor(p.toneOr(v.SysProxyTone))
			mui.Spacer(c)
			env := mui.Button(a.kc(c, KeyEnv), a.tr("console.port.env")).Disabled(!v.EnvEnabled)
			if env.Clicked() && v.EnvEnabled {
				a.envOpen = true
			}
		})
	}
	if !compact {
		a.chart(c, p, 64, v.RatesLive)
	}
}

func (a *App) metric(c *mui.Context, p pal, label, value, unit string, accent mui.Color, live bool) {
	mui.Column(c).Grow(1).Padding(10, 12).Radius(10).Gap(4).Background(col(p.Panel)).Border(1, col(p.Line)).Children(func() {
		mui.Text(c, label).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
		mui.Row(c).Gap(4).AlignItems(mui.End).Children(func() {
			t := mui.Text(c, value).Font(mono).FontSize(tokens.ClientFontSize20).Bold()
			if live {
				t.TextColor(accent)
			} else {
				t.TextColor(col(p.Muted))
			}
			if unit != "" && value != "—" {
				mui.Text(c, unit).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
			}
		})
	})
}

// chart draws the last 60 seconds of up and down rates.
func (a *App) chart(c *mui.Context, p pal, height float32, live bool) {
	samples := a.console.samples
	upC, downC := col(p.Accent2), col(p.Accent)
	if !live {
		upC, downC = col(p.Neutral2), col(p.Neutral2)
	}
	mui.Box(c).Height(height).Radius(10).Background(col(p.Panel)).Border(1, col(p.Line)).AccessHidden(true).Draw(func(pt *mui.Painter, r mui.Rect) {
		var top int64 = 1
		for _, s := range samples {
			top = max(top, s.Upload, s.Download)
		}
		line := func(get func(port.TrafficSample) int64, color mui.Color) {
			if len(samples) < 2 {
				return
			}
			path := new(mui.Path)
			for i, s := range samples {
				x := r.X + 6 + (r.W-12)*float32(60-len(samples)+i)/59
				y := r.Y + r.H - 6 - (r.H-12)*float32(get(s))/float32(top)
				if i == 0 {
					path.MoveTo(x, y)
				} else {
					path.LineTo(x, y)
				}
			}
			pt.StrokePath(path, 2, color)
		}
		line(func(s port.TrafficSample) int64 { return s.Download }, downC)
		line(func(s port.TrafficSample) int64 { return s.Upload }, upC)
	})
}

// stepsView shows the four connecting steps (3.2).
func (a *App) stepsView(c *mui.Context, p pal, v view.Console) {
	mui.Text(c, a.tr("console.steps.title")).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted))
	mui.Column(c).Gap(8).Children(func() {
		for _, st := range v.Steps {
			mui.Row(c).Padding(12, 14).Radius(10).Gap(10).AlignItems(mui.Center).Background(col(p.Panel)).Border(1, col(p.Line)).Children(func() {
				switch st.State {
				case view.StepDone:
					mui.Icon(c, iconCheck).FontSize(16).TextColor(col(p.Success))
				case view.StepNow:
					spin := mui.Icon(c, iconLoader).FontSize(16).TextColor(col(p.Accent))
					if !c.Preferences().ReduceMotion {
						spin.Rotate(spin.Loop("spin", 1000e6, mui.Linear) * 360)
					}
				default:
					mui.Icon(c, iconCircle).FontSize(16).TextColor(col(p.Neutral))
				}
				t := mui.Text(c, a.T(st.Label)).Grow(1)
				switch st.State {
				case view.StepNow:
					t.Bold()
				case view.StepTodo:
					t.TextColor(col(p.Muted))
				}
				switch {
				case st.Took != "":
					mui.Text(c, a.trf("console.steps.took", "s", st.Took)).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
				case st.State == view.StepNow:
					mui.Text(c, a.tr("console.steps.now")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Accent))
				}
			})
		}
	})
}

// problemCard replaces the right column on a failure (3.2).
func (a *App) problemCard(c *mui.Context, p pal, card view.ProblemCard) {
	mui.Column(c).Padding(18).Radius(12).Gap(10).Background(p.toneBg(card.Tone)).Border(1, p.toneLine(card.Tone)).Role(mui.RoleAlert).Children(func() {
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			mui.Icon(c, iconTriangle).FontSize(18).TextColor(p.toneLine(card.Tone))
			mui.Text(c, a.T(card.Title)).Bold().FontSize(tokens.ClientFontSize16)
		})
		mui.Text(c, a.T(card.Body)).FontSize(tokens.ClientFontSize14).Wrap()
		a.facts(c, p, card.Facts, 96)
		mui.Row(c).Gap(12).Children(func() {
			for _, l := range card.Links {
				if mui.Button(c, a.T(l.Label)).Clicked() {
					a.act(l.Action)
				}
			}
		})
	})
}

// facts lists labelled values.
func (a *App) facts(c *mui.Context, p pal, fs []view.Fact, labelWidth float32) {
	mui.Column(c).Gap(6).Children(func() {
		for _, f := range fs {
			mui.Row(c).Gap(16).Children(func() {
				mui.Text(c, a.T(f.Label)).Width(labelWidth).Shrink(0).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted))
				val := f.Value
				if !f.ValueText.IsZero() {
					val = a.T(f.ValueText)
				}
				mui.Text(c, val).FontSize(tokens.ClientFontSize13).Wrap().Grow(1)
			})
		}
	})
}

// cardsRow shows the six check cards: 6 in a row, 3 by 2 when compact.
func (a *App) cardsRow(c *mui.Context, p pal, cards []view.DiagCard, compact bool) {
	cols := 6
	if compact {
		cols = 3
	}
	g := mui.Grid(c).Columns(cols).Gap(12).Width(float32(min(cols, 6)) * 150)
	if !compact {
		g.Width(840)
	}
	g.Children(func() {
		for _, card := range cards {
			a.diagCard(c, p, card, compact)
		}
	})
}

func (a *App) diagCard(c *mui.Context, p pal, card view.DiagCard, compact bool) {
	pad := float32(14)
	if compact {
		pad = 10
	}
	e := mui.ButtonBase(a.kc(c, KeyCard+string(card.Kind))).Padding(pad).Radius(12).Gap(6).Column().AlignItems(mui.Start).Background(col(p.Card)).
		Label(a.T(card.Name) + " " + a.T(card.Status)).Disabled(!card.Clickable)
	e.Children(func() {
		mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
			a.statusGlyph(c, p, card.Tone)
			mui.Text(c, a.T(card.Name)).FontSize(tokens.ClientFontSize13).Bold().TextColor(col(p.Fg))
		})
		mui.Text(c, a.T(card.Status)).FontSize(tokens.ClientFontSize13).TextColor(p.cardTone(card.Tone))
		mui.Text(c, a.T(card.Note)).FontSize(tokens.ClientFontSize12).TextColor(col(p.CardMuted)).Wrap()
	})
	if e.Clicked() && card.Clickable {
		a.diag.selected = card.Kind
		a.Navigate(PageDiagnostics)
	}
}

func (p pal) cardTone(t view.Tone) mui.Color {
	switch t {
	case view.ToneDanger:
		return col(p.Danger)
	case view.ToneSuccess:
		return col(p.Success)
	case view.ToneAccent:
		return col(p.Accent)
	}
	return col(p.CardMuted)
}

// statusGlyph is the round status badge: a symbol and a color, never the
// color alone (3.10).
func (a *App) statusGlyph(c *mui.Context, p pal, t view.Tone) {
	bg, icon := col(p.Neutral), iconCircle
	switch t {
	case view.ToneSuccess:
		bg, icon = col(p.SuccessDot), iconCheck
	case view.ToneDanger:
		bg, icon = col(p.Danger), iconX
	case view.ToneWarning:
		bg, icon = col(p.Warning), iconTriangle
	case view.ToneAccent:
		bg, icon = col(p.Accent), iconClock
	case view.ToneMuted:
		mui.Box(c).Size(18, 18).Radius(9).Border(2, col(p.RingIdle)).AccessHidden(true)
		return
	}
	mui.Row(c).Size(18, 18).Radius(9).Background(bg).Center().AccessHidden(true).Children(func() {
		mui.Icon(c, icon).FontSize(11).TextColor(col(p.BadgeGlyph))
	})
}

// selectorName is the selector's accessible name: the allocation shown or
// the placeholder.
func selectorName(a *App, sel view.Selector) string {
	if sel.Shown != "" {
		return sel.Name
	}
	return a.T(sel.Placeholder)
}
