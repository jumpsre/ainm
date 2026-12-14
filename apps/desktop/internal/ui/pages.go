package ui

import (
	"context"
	"runtime"
	"sort"
	"time"

	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/internal/view"
	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/design-tokens/tokens"
)

func osName() string { return runtime.GOOS + "/" + runtime.GOARCH }

type diagState struct {
	selected port.DiagKind
}

type trafficState struct {
	conns   []port.Connection
	loading bool
	polled  time.Time
}

type logsState struct {
	tab     int // 0 connection, 1 diagnostic, 2 app
	level   int // 0 all, 1 warning+, 2 error
	entries []port.LogEntry
	more    bool
	loaded  bool
}

type settingsState struct {
	section  int // 0 general, 1 account, 2 server, 3 about
	licenses bool
	// The dialogs before InstallHelper and UninstallHelper.
	installOpen bool
	removeOpen  bool
	// showMethod scrolls the connection method into view in the next frame.
	showMethod bool
}

// syncStreams starts the traffic stream while the kernel runs and stops it
// otherwise.
func (a *App) syncStreams() {
	c := a.snap.Connection
	live := c.State == port.StateConnected || c.State == port.StateReconnecting
	a.mu.Lock()
	running := a.trafficC != nil
	a.mu.Unlock()
	switch {
	case live && !running:
		ctx, cancel := context.WithCancel(context.Background())
		a.mu.Lock()
		a.trafficC = cancel
		a.trafficN++
		n := a.trafficN
		a.mu.Unlock()
		since := c.Since
		ended := func() {
			cancel()
			a.mu.Lock()
			if a.trafficN == n {
				a.trafficC = nil
			}
			a.mu.Unlock()
		}
		a.d.Go(func() {
			ch, err := a.d.Core.Traffic(ctx)
			if err != nil {
				a.d.Post(ended)
				return
			}
			for s := range ch {
				s := s
				a.d.Post(func() {
					a.console.samples = append(a.console.samples, s)
					if n := len(a.console.samples); n > 60 {
						a.console.samples = a.console.samples[n-60:]
					}
					a.console.totals = a.console.totals.Add(since, s)
				})
			}
			a.d.Post(ended)
		})
	case !live && running:
		a.stopTraffic()
		a.console.samples = nil
	}
}

func (a *App) stopTraffic() {
	a.mu.Lock()
	if a.trafficC != nil {
		a.trafficC()
		a.trafficC = nil
	}
	a.mu.Unlock()
}

// onPage loads what a page shows when it opens.
func (a *App) onPage() {
	switch a.page {
	case PageLogs:
		a.loadLogs(false)
	case PageTraffic:
		a.pollConnections()
	}
}

// diagnosticsPage is the diagnostics center (3.5).
func (a *App) diagnosticsPage(c *mui.Context, p pal, compact bool) {
	v := view.DiagnosticsOf(a.now())
	if a.diag.selected == "" {
		a.diag.selected = port.DiagEgress
	}
	mui.Column(c).Grow(1).Padding(24).Gap(16).Children(func() {
		mui.Row(c).Gap(12).AlignItems(mui.Center).Children(func() {
			mui.Text(c, a.tr("diag.page.title")).FontSize(tokens.ClientFontSize22).Bold().Role(mui.RoleHeading)
			a.pill(c, p, a.tr("diag.page.verdict")+a.T(v.Verdict), v.VerdictTone, KeyDiagVerdict)
			if !v.Checked.IsZero() {
				mui.Text(c, a.T(v.Checked)).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted))
			}
			mui.Spacer(c)
			if !v.RerunNote.IsZero() {
				mui.Text(c, a.T(v.RerunNote)).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
			}
			rerun := mui.Button(a.kc(c, KeyDiagRerun), a.tr("diag.page.rerun")).Disabled(!v.CanRerun || a.busy["diagnostics"])
			if rerun.Clicked() && v.CanRerun {
				a.act(view.Action{Kind: view.ActRunDiagnostics})
			}
		})
		mui.Row(c).Grow(1).Gap(16).Children(func() {
			listW := float32(260)
			if compact {
				listW = 220
			}
			mui.Column(c).Width(listW).Gap(6).Role(mui.RoleListBox).Children(func() {
				for _, it := range v.Items {
					item := mui.ButtonBase(c).Padding(10, 12).Radius(10).Gap(8).AlignItems(mui.Center).Border(1, col(p.Line)).
						Label(a.T(it.Card.Name)).Role(mui.RoleOption).Selected(a.diag.selected == it.Card.Kind)
					if a.diag.selected == it.Card.Kind {
						item.Background(col(p.PanelStrong))
					} else {
						item.Background(col(p.Panel))
					}
					item.Children(func() {
						a.statusGlyph(c, p, it.Card.Tone)
						mui.Text(c, a.T(it.Card.Name)).Grow(1).FontSize(tokens.ClientFontSize14)
						if it.Critical {
							a.smallBadge(c, p, a.tr("diag.page.critical"), view.ToneAccent)
						}
					})
					if item.Clicked() {
						a.diag.selected = it.Card.Kind
					}
				}
			})
			for _, it := range v.Items {
				if it.Card.Kind != a.diag.selected {
					continue
				}
				a.diagDetail(c, p, it)
			}
		})
		mui.Text(c, a.tr("diag.page.rule")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).Wrap()
	})
}

func (a *App) diagDetail(c *mui.Context, p pal, it view.DiagDetail) {
	mui.Column(c).Grow(1).Padding(20).Radius(12).Gap(12).Background(col(p.Panel)).Border(1, col(p.Line)).Children(func() {
		mui.Row(c).Gap(10).AlignItems(mui.Center).Children(func() {
			a.statusGlyph(c, p, it.Card.Tone)
			mui.Text(c, a.T(it.Card.Name)).FontSize(tokens.ClientFontSize18).Bold()
			mui.Text(c, a.T(it.Card.Status)).TextColor(p.cardTone(it.Card.Tone))
			if it.Critical {
				a.smallBadge(c, p, a.tr("diag.page.critical_item"), view.ToneAccent)
			} else {
				a.smallBadge(c, p, a.tr("diag.page.noncritical_item"), view.ToneMuted)
			}
		})
		mui.Text(c, a.T(it.Body)).Wrap()
		var facts []view.Fact
		if it.Observed != "" {
			facts = append(facts, view.Fact{Label: view.T("diag.detail.observed"), Value: it.Observed})
		}
		if it.Expected != "" {
			facts = append(facts, view.Fact{Label: view.T("diag.detail.expected"), Value: it.Expected})
		}
		if it.Source != "" {
			facts = append(facts, view.Fact{Label: view.T("diag.detail.source"), Value: it.Source})
		}
		if it.Checked != "" {
			facts = append(facts, view.Fact{Label: view.T("diag.detail.checked"), Value: it.Checked})
		}
		a.facts(c, p, facts, 96)
		if it.Card.Kind == port.DiagDirect && it.Card.Tone == view.ToneDanger {
			if a.d.Now().Sub(a.traffic.polled) >= 2*time.Second {
				a.pollConnections()
			}
			mui.Column(c).Gap(4).Children(func() {
				for _, cn := range a.traffic.conns {
					if !cn.Unexpected {
						continue
					}
					target := cn.Host
					if target == "" {
						target = cn.Destination
					}
					rule := cn.Rule
					if cn.RulePayload != "" {
						rule += "," + cn.RulePayload
					}
					mui.Text(c, a.trf("diag.detail.direct_item", "target", target+":"+itoa(cn.Port), "rule", rule)).Font(mono).FontSize(tokens.ClientFontSize13).TextColor(col(p.Danger))
				}
			})
			mui.Row(c).Gap(10).Children(func() {
				if mui.Button(c, a.tr("diag.detail.to_traffic")).Clicked() {
					a.Navigate(PageTraffic)
				}
				if mui.Button(c, a.tr("traffic.page.close_all")).Clicked() {
					a.closeAll()
				}
			})
		}
	})
}

// closeAll asks first; closeAllNow closes (3.5, 3.6).
func (a *App) closeAll() { a.confirmClose = true }

func (a *App) closeAllNow() {
	a.confirmClose = false
	a.do("close", func(ctx context.Context) error { return a.d.Core.CloseConnections(ctx) }, func(err error) {
		if err != nil {
			a.toast = a.T(view.ErrorText(err))
		}
		a.pollConnections()
	})
}

// pollConnections reads the active connections; the traffic page asks for
// them every 2 seconds while it shows.
func (a *App) pollConnections() {
	live := a.snap.Connection.State == port.StateConnected || a.snap.Connection.State == port.StateReconnecting
	if !live {
		a.traffic.conns = nil
		return
	}
	if a.traffic.loading {
		return
	}
	a.traffic.loading = true
	a.d.Go(func() {
		conns, err := a.d.Core.Connections(context.Background())
		a.d.Post(func() {
			a.traffic.loading = false
			a.traffic.polled = a.d.Now()
			if err == nil {
				sort.SliceStable(conns, func(i, j int) bool { return conns[i].Unexpected && !conns[j].Unexpected })
				a.traffic.conns = conns
			}
		})
	})
}

// trafficPage shows rates, totals and active connections (3.6).
func (a *App) trafficPage(c *mui.Context, p pal, compact bool) {
	s := a.now()
	live := s.Connection.State == port.StateConnected || s.Connection.State == port.StateReconnecting
	if live && a.d.Now().Sub(a.traffic.polled) >= 2*time.Second {
		a.pollConnections()
	}
	node := ""
	for _, al := range s.Config.Allocations {
		if al.ID == s.Connection.AllocationID {
			node = al.Label
		}
	}
	mui.Scroll(c).Grow(1).Children(func() {
		mui.Column(c).Padding(24).Gap(16).Children(func() {
			mui.Row(c).Gap(12).AlignItems(mui.Center).Children(func() {
				mui.Text(c, a.tr("traffic.page.title")).FontSize(tokens.ClientFontSize22).Bold().Role(mui.RoleHeading)
				if live {
					mui.Text(c, a.trf("traffic.page.session", "time", view.Clock(s.At.Sub(s.Connection.Since)), "node", node)).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted))
				}
				mui.Spacer(c)
				mui.Text(c, a.tr("traffic.page.privacy")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
			})
			up, down := "—", "—"
			if n := len(a.console.samples); live && n > 0 {
				up, down = view.Rate(a.console.samples[n-1].Upload), view.Rate(a.console.samples[n-1].Download)
			}
			totUp, totDown := "—", "—"
			if live {
				totUp, totDown = a.trf("traffic.page.about", "v", view.Bytes(int64(a.console.totals.Up))), a.trf("traffic.page.about", "v", view.Bytes(int64(a.console.totals.Down)))
			}
			count := "—"
			if live {
				count = a.trf("traffic.page.count", "n", len(a.traffic.conns))
			}
			mui.Row(c).Gap(12).Wrap().Children(func() {
				a.metric(c, p, a.tr("console.metric.up"), up, "", col(p.Accent2), live)
				a.metric(c, p, a.tr("console.metric.down"), down, "", col(p.Accent), live)
				a.metric(c, p, a.tr("traffic.page.total_up"), totUp, "", col(p.Fg), live)
				a.metric(c, p, a.tr("traffic.page.total_down"), totDown, "", col(p.Fg), live)
				a.metric(c, p, a.tr("traffic.page.active"), count, "", col(p.Fg), live)
			})
			if live {
				a.chart(c, p, 140, true)
			} else {
				mui.Text(c, a.tr("traffic.page.empty")).Padding(40).TextAlign(mui.Center).TextColor(col(p.Muted)).Background(col(p.Panel)).Radius(12)
			}
			mui.Row(c).Children(func() {
				mui.Text(c, a.tr("traffic.page.connections")).Bold()
				mui.Spacer(c)
				if b := mui.Button(c, a.tr("traffic.page.close_all")).Disabled(!live || len(a.traffic.conns) == 0); b.Clicked() {
					a.closeAll()
				}
			})
			a.connTable(c, p, a.traffic.conns, s.Server.BaseURL, node, compact)
		})
	})
}

func (a *App) connTable(c *mui.Context, p pal, conns []port.Connection, server, node string, compact bool) {
	cols := []string{"traffic.col.target", "traffic.col.network", "traffic.col.outbound", "traffic.col.rule", "traffic.col.up", "traffic.col.down", "traffic.col.duration"}
	widths := []float32{0, 60, 160, 160, 80, 80, 80}
	hide := func(i int) bool { return compact && (i == 1 || i == 3) }
	row := func(bg mui.Color, fn func(i int) (string, mui.Color, bool)) {
		mui.Row(c).PaddingX(12).Height(36).AlignItems(mui.Center).Gap(8).Background(bg).Children(func() {
			for i := range cols {
				if hide(i) {
					continue
				}
				text, color, bold := fn(i)
				t := mui.Text(c, text).FontSize(tokens.ClientFontSize13).TextColor(color).NoWrap().Ellipsis("…")
				if bold {
					t.Bold()
				}
				if widths[i] == 0 {
					t.Grow(1).Basis(0)
				} else {
					t.Width(widths[i])
				}
			}
		})
	}
	mui.Column(c).Radius(12).Clip().Border(1, col(p.Line)).Children(func() {
		row(col(p.PanelStrong), func(i int) (string, mui.Color, bool) { return a.tr(cols[i]), col(p.Muted), false })
		for i, cn := range conns {
			out := view.Classify(cn, server)
			bg := col(p.Panel)
			if i%2 == 1 {
				bg = col(p.Row)
			}
			color := col(p.Fg)
			if out == view.OutUnexpected {
				bg, color = col(p.DangerBg), col(p.Danger)
			}
			target := cn.Host
			if target == "" {
				target = cn.Destination
			}
			row(bg, func(j int) (string, mui.Color, bool) {
				switch j {
				case 0:
					return target + ":" + itoa(cn.Port), color, out == view.OutUnexpected
				case 1:
					return cn.Network, col(p.Muted), false
				case 2:
					return a.T(view.OutboundText(out, node)), color, out == view.OutUnexpected
				case 3:
					rule := cn.Rule
					if cn.RulePayload != "" {
						rule += "," + cn.RulePayload
					}
					return rule, col(p.Muted), false
				case 4:
					return view.Bytes(cn.Upload), col(p.Muted), false
				case 5:
					return view.Bytes(cn.Download), col(p.Muted), false
				}
				return view.Clock(a.snap.At.Sub(cn.Start)), col(p.Muted), false
			})
		}
	})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

var logKinds = []port.LogKind{port.LogConnection, port.LogDiagnostic, port.LogApp}

func (a *App) loadLogs(more bool) {
	st := &a.logs
	q := port.LogQuery{Kind: logKinds[st.tab], Limit: 200}
	if more && len(st.entries) > 0 {
		q.Before = st.entries[len(st.entries)-1].At
	}
	tab := st.tab
	a.d.Go(func() {
		entries, err := a.d.Core.Logs(context.Background(), q)
		a.d.Post(func() {
			if err != nil || tab != st.tab {
				return
			}
			if more {
				st.entries = append(st.entries, entries...)
			} else {
				st.entries = entries
			}
			st.more, st.loaded = len(entries) == q.Limit, true
		})
	})
}

// logsPage shows the three logs and the export (3.7).
func (a *App) logsPage(c *mui.Context, p pal) {
	st := &a.logs
	mui.Column(c).Grow(1).Padding(24).Gap(14).Children(func() {
		mui.Row(c).Gap(12).AlignItems(mui.Center).Children(func() {
			mui.Text(c, a.tr("logs.page.title")).FontSize(tokens.ClientFontSize22).Bold().Role(mui.RoleHeading)
			mui.Spacer(c)
			ex := mui.Button(a.kc(c, KeyExportOpen), a.tr("logs.page.export"))
			if ex.Clicked() {
				a.exportOpen = true
			}
		})
		mui.Row(c).Gap(16).AlignItems(mui.Center).Children(func() {
			tab := st.tab
			mui.Tabs(c, &st.tab, a.tr("logs.tab.connection"), a.tr("logs.tab.diagnostic"), a.tr("logs.tab.app"))
			if tab != st.tab {
				st.entries, st.loaded = nil, false
				a.loadLogs(false)
			}
			mui.Spacer(c)
			mui.Segmented(c, &st.level, a.tr("logs.filter.all"), a.tr("logs.filter.warning"), a.tr("logs.filter.error"))
		})
		filter := []view.LevelFilter{view.LevelAll, view.LevelWarning, view.LevelError}[st.level]
		shown := view.FilterLogs(st.entries, filter)
		mui.Scroll(c).Grow(1).Radius(12).Border(1, col(p.Line)).Background(col(p.Panel)).Role(mui.RoleLog).Children(func() {
			mui.Column(c).Children(func() {
				if st.loaded && len(shown) == 0 {
					mui.Text(c, a.tr("logs.page.empty")).Padding(24).TextColor(col(p.Muted))
				}
				for i, e := range shown {
					bg := mui.Color{}
					if i%2 == 1 {
						bg = col(p.Row)
					}
					lvl, tone := view.LevelText(e.Level)
					mui.Row(c).PaddingX(14).PaddingY(8).Gap(12).AlignItems(mui.Start).Background(bg).Children(func() {
						mui.Text(c, e.At.Local().Format("01-02 15:04:05")).Font(mono).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).Shrink(0)
						mui.Text(c, a.T(lvl)).FontSize(tokens.ClientFontSize11).Bold().Width(44).TextAlign(mui.Center).Radius(6).Background(p.toneBg(tone)).TextColor(p.tone(tone)).Shrink(0)
						mui.Text(c, e.Message).FontSize(tokens.ClientFontSize13).Wrap().Grow(1).Selectable()
					})
				}
				if st.more {
					if mui.Button(c, a.tr("logs.page.more")).Margin(12).Clicked() {
						a.loadLogs(true)
					}
				}
			})
		})
	})
}
