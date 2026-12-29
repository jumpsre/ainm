package ui

import (
	"context"
	"time"

	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/internal/view"
	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/design-tokens/tokens"
)

// Breakpoints of the compact layout (10-ui-ux 3.1).
const (
	compactWidth  = 1100
	compactHeight = 720
)

// View is the main window's content.
func (a *App) View(c *mui.Context) {
	a.keys = map[string]bool{}
	p := palette(a.Dark(c.Theme().Dark))
	w, h := c.Size()
	compact := w < compactWidth || h < compactHeight
	mui.Themed(c, p.theme(c.Theme())).Fill().Children(func() {
		root := mui.Column(c).Fill().Background(col(p.Bg))
		root.Children(func() {
			a.backdrop(c, p, a.snap.Session.Status == port.SessionBlocked)
			switch a.snap.Session.Status {
			case port.SessionSignedIn:
				a.main(c, p, compact)
			case port.SessionPasswordChangeRequired:
				a.passwordPage(c, p)
			case port.SessionBlocked:
				a.blockedPage(c, p)
			default:
				a.loginPage(c, p, compact)
			}
			a.toastView(c, p)
		})
	})
	// The connection's duration and the countdowns move every second.
	c.After(time.Second)
}

// backdrop draws the grid and the glow behind everything (2.2.1).
func (a *App) backdrop(c *mui.Context, p pal, blocked bool) {
	glow := col(p.BgGlow)
	if blocked {
		glow = col(p.BgGlowBlocked)
	}
	grid := col(p.Grid)
	mui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).ZIndex(-1).PassThrough().AccessHidden(true).Draw(func(pt *mui.Painter, r mui.Rect) {
		pt.FillRadialGradient(r, mui.RadialGradient{
			Center: mui.Point{X: 0.5, Y: 0.4}, Radius: 900,
			Stops: []mui.GradientStop{{Color: glow, At: 0}, {Color: mui.Color{R: glow.R, G: glow.G, B: glow.B}, At: 1}},
		}, 0)
		for x := r.X; x < r.X+r.W; x += 32 {
			pt.Line(x, r.Y, x, r.Y+r.H, 1, grid)
		}
		for y := r.Y; y < r.Y+r.H; y += 32 {
			pt.Line(r.X, y, r.X+r.W, y, 1, grid)
		}
	})
}

// main is the signed-in window: banner, navigation, header and the page.
func (a *App) main(c *mui.Context, p pal, compact bool) {
	banner := view.Top(view.Banners(a.snap, a.recall), a.recall)
	if banner != nil {
		a.bannerView(c, p, *banner)
	}
	mui.Row(c).Grow(1).AlignItems(mui.Stretch).Children(func() {
		a.nav(c, p, compact)
		mui.Column(c).Grow(1).AlignItems(mui.Stretch).Children(func() {
			a.header(c, p)
			mui.Column(c).Grow(1).Children(func() {
				switch a.page {
				case PageDiagnostics:
					a.diagnosticsPage(c, p, compact)
				case PageTraffic:
					a.trafficPage(c, p, compact)
				case PageLogs:
					a.logsPage(c, p)
				case PageSettings:
					a.settingsPage(c, p)
				default:
					a.consolePage(c, p, compact)
				}
			})
		})
	})
	a.dialogs(c, p)
	if a.confirmClose {
		a.dialog(c, p, &a.confirmClose, a.tr("traffic.close.title"), func() {
			mui.Text(c, a.tr("traffic.close.message")).Wrap()
		}, func() {
			if mui.Button(c, a.tr("switch.dialog.cancel")).Focus().Clicked() {
				a.confirmClose = false
			}
			if a.primary(c, p, a.tr("traffic.close.confirm"), true).PaddingX(20).Clicked() {
				a.closeAllNow()
			}
		})
	}
}

var navPages = []Page{PageConsole, PageDiagnostics, PageTraffic, PageLogs, PageSettings}

func (a *App) nav(c *mui.Context, p pal, compact bool) {
	width := float32(176)
	if compact {
		width = 68
	}
	mui.Column(c).Width(width).Padding(12).Gap(4).Background(col(p.Nav)).BorderWidth(0, 1, 0, 0).BorderColor(col(p.Line)).Role(mui.RoleNavigation).Children(func() {
		mui.Row(c).Height(48).AlignItems(mui.Center).Gap(8).PaddingX(6).Children(func() {
			mui.Icon(c, iconShield).FontSize(22).TextColor(col(p.Accent))
			if !compact {
				mui.Text(c, "AINM").Bold().FontSize(tokens.ClientFontSize15)
			}
		})
		for i, pg := range navPages {
			if i == 3 {
				mui.Spacer(c) // logs and settings sit at the bottom
			}
			a.navItem(c, p, pg, compact)
		}
	})
}

func (a *App) navItem(c *mui.Context, p pal, pg Page, compact bool) {
	label := a.tr("nav.item." + string(pg))
	selected := a.page == pg
	item := mui.ButtonBase(a.kc(c, KeyNav+string(pg))).Height(40).PaddingX(12).Radius(10).Gap(10).AlignItems(mui.Center).Label(label)
	if selected {
		item.Background(col(p.PanelStrong))
	} else if item.Hovered() {
		item.Background(col(p.Panel))
	}
	item.Selected(selected)
	if compact {
		item.Tooltip(label).Justify(mui.Center)
	}
	item.Children(func() {
		color := col(p.Muted)
		if selected {
			color = col(p.Fg)
		}
		mui.Icon(c, navIcons[pg]).FontSize(18).TextColor(color)
		if !compact {
			mui.Text(c, label).TextColor(color).FontSize(tokens.ClientFontSize14)
		}
	})
	if item.Clicked() {
		a.Navigate(pg)
	}
}

// header is the bar above the pages: verdict, egress, user menu (3.1). It
// is opaque and painted above the page, so that nothing of a page shows
// through it or over it.
func (a *App) header(c *mui.Context, p pal) {
	h := view.HeaderOf(a.snap)
	mui.Row(c).Height(56).PaddingX(24).AlignItems(mui.Center).Gap(16).Background(col(p.Bg)).BorderWidth(0, 0, 1, 0).BorderColor(col(p.Line)).ZIndex(1).Children(func() {
		a.pill(c, p, a.T(h.Verdict), h.VerdictTone, KeyHeaderVerdict)
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			mui.Text(c, h.IP).Font(mono).FontSize(tokens.ClientFontSize15).Bold().TextColor(p.toneOr(h.IPTone))
			mui.Text(c, a.T(h.Place)).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted))
		})
		mui.Spacer(c)
		a.userMenu(c, p)
	})
}

func (p pal) toneOr(t view.Tone) mui.Color {
	if t == view.ToneDefault || t == "" {
		return col(p.Fg)
	}
	return p.tone(t)
}

func (a *App) userMenu(c *mui.Context, p pal) {
	name := ""
	if u := a.snap.Session.User; u != nil {
		name = u.DisplayName
		if name == "" {
			name = u.Username
		}
	}
	anchor := mui.Button(a.kc(c, KeyUserMenu), name)
	if anchor.Clicked() {
		a.console.userOpen = !a.console.userOpen
	}
	mui.Popover(c, anchor, &a.console.userOpen, func() {
		mui.Column(c).Padding(6).Gap(2).MinWidth(180).Children(func() {
			if b := mui.Button(c, a.tr("shell.user.account")); b.Clicked() {
				a.console.userOpen = false
				a.Navigate(PageSettings)
				a.settings.section = 1
			}
			b := mui.Button(a.kc(c, KeyUserLogout), a.tr("shell.user.logout"))
			if b.Clicked() {
				a.console.userOpen = false
				a.logout()
			}
		})
	})
}

func (a *App) logout() {
	a.do("logout", func(ctx context.Context) error { return a.d.Core.Logout(ctx) }, func(err error) {
		if err != nil {
			a.toast = a.T(view.ErrorText(err))
		}
		a.page = PageConsole
	})
}

// pill is a small rounded status label.
func (a *App) pill(c *mui.Context, p pal, text string, t view.Tone, k string) {
	cc := c
	if k != "" {
		cc = a.kc(c, k)
	}
	e := mui.Row(cc).PaddingX(10).Height(26).Radius(13).Gap(6).AlignItems(mui.Center).Background(p.toneBg(t)).Border(1, p.toneLine(t)).Role(mui.RoleStatus).Label(text)
	e.Children(func() {
		mui.Box(c).Size(8, 8).Radius(4).Background(p.toneLine(t))
		mui.Text(c, text).FontSize(tokens.ClientFontSize13).Bold().TextColor(p.toneOr(t))
	})
}

// bannerView draws the banner under the header (3.3).
func (a *App) bannerView(c *mui.Context, p pal, b view.Banner) {
	e := mui.Row(a.kc(c, KeyBanner)).PaddingX(24).PaddingY(10).Gap(12).AlignItems(mui.Center).Background(p.toneBg(b.Tone)).BorderWidth(0, 0, 1, 0).BorderColor(p.toneLine(b.Tone)).Role(mui.RoleAlert)
	e.Children(func() {
		icon := iconCloudOff
		switch b.Tone {
		case view.ToneWarning:
			icon = iconTriangle
		case view.ToneDanger:
			icon = iconXCircle
		}
		mui.Icon(c, icon).FontSize(18).TextColor(p.toneLine(b.Tone))
		mui.Row(c).Grow(1).Gap(6).Wrap().AlignItems(mui.Center).Children(func() {
			mui.Text(c, a.T(b.Title)).Bold().FontSize(tokens.ClientFontSize14)
			for i, part := range b.Body {
				if b.Kind == view.BannerOffline && i > 0 {
					mui.Text(c, "·").TextColor(col(p.Muted))
				}
				mui.Text(c, a.T(part)).FontSize(tokens.ClientFontSize14)
			}
			if a.d.Linux && !b.LinuxHint.IsZero() {
				mui.Text(c, a.T(b.LinuxHint)).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted))
			}
		})
		for i, act := range b.Actions {
			bc := c
			if i == 0 {
				bc = a.kc(c, KeyBannerAction)
			}
			btn := mui.Button(bc, a.T(act.Label))
			if btn.Clicked() {
				a.act(act.Action)
			}
		}
	})
}

func (a *App) toastView(c *mui.Context, p pal) {
	if a.toast == "" {
		return
	}
	msg := a.toast
	a.toast = ""
	c.Toast(msg)
}
