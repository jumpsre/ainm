package ui

import (
	"context"

	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/internal/view"
	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/design-tokens/tokens"
)

type loginState struct {
	user, password string
	remember       bool
	showPassword   bool
	advanced       bool
	server         string
	serverSet      bool // server was filled from the snapshot
	last           *view.LoginAttempt
}

type passwordState struct {
	current, next, repeat string
	field                 view.PasswordField
	message               view.Text
}

// loginPage is the sign-in page (10-ui-ux 3.4).
func (a *App) loginPage(c *mui.Context, p pal, compact bool) {
	st := &a.login
	v := view.LoginOf(a.snap, st.last, a.d.Now())
	if !st.serverSet {
		st.server, st.serverSet = a.snap.Server.BaseURL, true
	}
	mui.Row(c).Grow(1).Center().Gap(48).Padding(32).Children(func() {
		if !compact {
			a.brand(c, p)
		}
		form := mui.Column(c).Width(420).Padding(32).Radius(16).Gap(16).Background(col(p.Panel)).Border(1, col(p.Line))
		form.Children(func() {
			mui.Text(c, a.tr("login.form.title")).FontSize(tokens.ClientFontSize26).Bold().Role(mui.RoleHeading)
			mui.Text(c, a.tr("login.form.lead")).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted)).Wrap()
			if !v.Ended.IsZero() {
				e := mui.Row(a.kc(c, KeyLoginEnded)).Padding(10, 12).Radius(10).Gap(8).Background(col(p.InfoBg)).Border(1, col(p.Accent)).Role(mui.RoleStatus)
				e.Children(func() {
					mui.Icon(c, iconInfo).FontSize(16).TextColor(col(p.Accent))
					mui.Text(c, a.T(v.Ended)).FontSize(tokens.ClientFontSize13).Wrap().Grow(1)
				})
			}
			if !v.Error.IsZero() {
				e := mui.Row(a.kc(c, KeyLoginError)).Padding(10, 12).Radius(10).Gap(8).Background(col(p.DangerBg)).Border(1, col(p.Danger)).Role(mui.RoleAlert)
				e.Children(func() {
					mui.Icon(c, iconXCircle).FontSize(16).TextColor(col(p.Danger))
					msg := a.T(v.Error)
					if v.Error.Key == "error.code.other" { // 3.4: a refused sign-in says so
						msg = a.trf("login.form.error_other", "code", v.Error.Args["code"])
					}
					mui.Text(c, msg).FontSize(tokens.ClientFontSize13).Wrap().Grow(1)
				})
			}
			a.field(c, p, a.tr("login.form.user"), func() {
				mui.TextInput(a.kc(c, KeyLoginUser), &st.user).Label(a.tr("login.form.user")).Invalid(v.FieldsInvalid)
			})
			a.field(c, p, a.tr("login.form.password"), func() {
				mui.Row(c).Gap(8).Children(func() {
					in := mui.TextInput(a.kc(c, KeyLoginPassword), &st.password).Label(a.tr("login.form.password")).Invalid(v.FieldsInvalid).Grow(1)
					if !st.showPassword {
						in.Password()
					}
					if in.Submitted() && v.CanSubmit {
						a.submitLogin()
					}
					if eye := mui.ButtonBase(c).Padding(8).Radius(8).Label(a.tr("login.form.show_password")).Children(func() {
						mui.Icon(c, iconEye).FontSize(16).TextColor(col(p.Muted))
					}); eye.Clicked() {
						st.showPassword = !st.showPassword
					}
				})
			})
			if v.ShowRemember {
				mui.Checkbox(a.kc(c, KeyLoginRemember), &st.remember, a.tr("login.form.remember"))
			} else {
				mui.Text(c, a.T(v.NoStore)).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).Wrap()
			}
			submit := a.primary(a.kc(c, KeyLoginSubmit), p, a.T(v.Submit), v.CanSubmit && !a.busy["login"])
			if submit.Clicked() && v.CanSubmit {
				a.submitLogin()
			}
			mui.Text(c, a.T(v.Server)).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
			mui.Collapsible(a.kc(c, KeyLoginAdvanced), a.tr("login.form.advanced"), &st.advanced, func() {
				mui.Column(c).Gap(8).PaddingY(8).Children(func() {
					if !v.ServerEditable {
						mui.Text(c, a.tr("login.form.server_locked")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
						return
					}
					mui.TextInput(a.kc(c, KeyLoginServer), &st.server).Label(a.tr("login.form.server_label"))
					mui.Row(c).Gap(8).Children(func() {
						apply := mui.Button(a.kc(c, KeyLoginServerApply), a.tr("login.form.server_apply")).Disabled(a.busy["server"])
						if apply.Clicked() {
							a.setServer(st.server)
						}
						builtin := mui.Button(a.kc(c, KeyLoginServerBuiltin), a.tr("login.form.server_builtin_restore")).Disabled(a.busy["server"] || v.BuiltIn)
						if builtin.Clicked() {
							st.server = a.d.BuiltinServer
							a.setServer(a.d.BuiltinServer)
						}
					})
				})
			})
		})
	})
	if v.Trust != nil {
		a.trustDialog(c, p, *v.Trust)
	}
}

func (a *App) brand(c *mui.Context, p pal) {
	mui.Column(c).Width(420).Gap(18).Children(func() {
		mui.Row(c).Gap(12).AlignItems(mui.Center).Children(func() {
			mui.Icon(c, iconShield).FontSize(40).TextColor(col(p.Accent))
			mui.Text(c, a.tr("login.brand.name")).FontSize(tokens.ClientFontSize30).Bold()
		})
		mui.Text(c, a.tr("login.brand.tagline")).FontSize(tokens.ClientFontSize16).TextColor(col(p.Muted)).Wrap()
		for _, k := range []string{"login.brand.point1", "login.brand.point2", "login.brand.point3"} {
			mui.Row(c).Gap(10).AlignItems(mui.Center).Children(func() {
				mui.Icon(c, iconCheck).FontSize(16).TextColor(col(p.Success))
				mui.Text(c, a.tr(k)).FontSize(tokens.ClientFontSize14)
			})
		}
	})
}

// field is a labelled form control.
func (a *App) field(c *mui.Context, p pal, label string, fn func()) {
	mui.Column(c).Gap(6).Children(func() {
		mui.Text(c, label).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted))
		fn()
	})
}

// primary is a main button in the action gradient (2.2.1).
func (a *App) primary(c *mui.Context, p pal, label string, enabled bool) mui.Element {
	b := mui.ButtonBase(c).Height(48).Radius(10).Center().Label(label).Disabled(!enabled).
		LinearGradient(mui.LinearGradient{Angle: 90, Stops: p.action()})
	if !enabled {
		b.Opacity(0.5)
	}
	b.Children(func() {
		mui.Text(c, label).FontSize(tokens.ClientFontSize16).Bold().TextColor(col(p.ActionInk))
	})
	return b
}

func (a *App) submitLogin() {
	st := &a.login
	req := port.LoginRequest{Login: st.user, Password: st.password, Remember: st.remember && a.snap.RememberAvailable}
	at := a.d.Now()
	a.do("login", func(ctx context.Context) error { return a.d.Core.Login(ctx, req) }, func(err error) {
		if err != nil {
			st.last = &view.LoginAttempt{Err: err, At: at}
			return
		}
		st.last, st.password = nil, ""
	})
}

func (a *App) setServer(url string) {
	at := a.d.Now()
	a.do("server", func(ctx context.Context) error { return a.d.Core.SetServer(ctx, url) }, func(err error) {
		if err != nil {
			a.login.last = &view.LoginAttempt{Err: err, At: at}
		} else {
			a.login.last = nil
		}
		a.login.server = a.snap.Server.BaseURL
	})
}

// trustDialog asks to confirm a new server's keys (3.4).
func (a *App) trustDialog(c *mui.Context, p pal, d view.TrustDialog) {
	open := true
	defer func() {
		if !open && !a.busy["server"] { // Esc or the backdrop: as "取消，使用内置服务器"
			a.setServer(a.d.BuiltinServer)
		}
	}()
	a.dialog(c, p, &open, a.tr("login.trust.title"), func() {
		mui.Text(c, a.tr("login.trust.lead")).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted)).Wrap()
		a.facts(c, p, []view.Fact{{Label: view.T("login.trust.server"), Value: d.URL}}, 96)
		fp := mui.Column(a.kc(c, KeyTrustFingerprints)).Gap(10)
		fp.Children(func() {
			for _, k := range d.Keys {
				mui.Column(c).Padding(12).Radius(10).Gap(4).Background(col(p.Field)).Border(1, col(p.Line)).Children(func() {
					mui.Text(c, a.tr("login.trust.kid")+"  "+k.KID).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
					mui.Text(c, a.tr("login.trust.fingerprint")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
					mui.Text(c, k.Lines[0]).Font(mono).FontSize(tokens.ClientFontSize13).Selectable()
					mui.Text(c, k.Lines[1]).Font(mono).FontSize(tokens.ClientFontSize13).Selectable()
				})
			}
		})
	}, func() {
		cancel := mui.Button(a.kc(c, KeyTrustCancel), a.tr("login.trust.cancel")).Disabled(a.busy["server"]).Focus()
		if cancel.Clicked() {
			a.setServer(a.d.BuiltinServer)
		}
		ok := a.primary(a.kc(c, KeyTrustConfirm), p, a.tr("login.trust.confirm"), !a.busy["server"]).PaddingX(18)
		if ok.Clicked() {
			fps := d.Fingerprints
			a.do("server", func(ctx context.Context) error { return a.d.Core.ConfirmServer(ctx, fps) }, func(err error) {
				if err != nil {
					a.login.last = &view.LoginAttempt{Err: err, At: a.d.Now()}
				}
			})
		}
	})
}

// passwordPage is the forced password change (3.4).
func (a *App) passwordPage(c *mui.Context, p pal) {
	st := &a.password
	user := ""
	if u := a.snap.Session.User; u != nil {
		user = u.Username
	}
	mui.Row(c).Grow(1).Center().Children(func() {
		mui.Column(c).Width(440).Padding(32).Radius(16).Gap(16).Background(col(p.Panel)).Border(1, col(p.Line)).Children(func() {
			mui.Row(c).Gap(12).AlignItems(mui.Center).Children(func() {
				mui.Row(c).Size(40, 40).Radius(20).Center().Background(col(p.WarningBg)).Children(func() {
					mui.Icon(c, iconLock).FontSize(20).TextColor(col(p.WarningFg))
				})
				mui.Column(c).Gap(2).Children(func() {
					mui.Text(c, a.tr("password.form.title")).FontSize(tokens.ClientFontSize20).Bold().Role(mui.RoleHeading)
					mui.Text(c, a.trf("password.form.subtitle", "user", user)).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted))
				})
			})
			mui.Text(c, a.tr("password.form.lead")).FontSize(tokens.ClientFontSize14).TextColor(col(p.Muted)).Wrap()
			msg := func(f view.PasswordField) {
				if st.field == f && !st.message.IsZero() {
					mui.Text(c, a.T(st.message)).FontSize(tokens.ClientFontSize12).TextColor(col(p.Danger)).Role(mui.RoleAlert).Wrap()
				}
			}
			a.field(c, p, a.tr("password.form.current"), func() {
				mui.TextInput(a.kc(c, KeyPasswordCurrent), &st.current).Password().Label(a.tr("password.form.current")).Invalid(st.field == view.FieldCurrent)
				msg(view.FieldCurrent)
			})
			a.field(c, p, a.tr("password.form.next"), func() {
				mui.TextInput(a.kc(c, KeyPasswordNext), &st.next).Password().Label(a.tr("password.form.next")).Invalid(st.field == view.FieldNext)
				mui.Text(c, a.tr("password.form.next_hint")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).Wrap()
				msg(view.FieldNext)
			})
			a.field(c, p, a.tr("password.form.repeat"), func() {
				mui.TextInput(a.kc(c, KeyPasswordRepeat), &st.repeat).Password().Label(a.tr("password.form.repeat")).Invalid(st.field == view.FieldRepeat)
				msg(view.FieldRepeat)
			})
			msg(view.FieldForm)
			submit := a.primary(a.kc(c, KeyPasswordSubmit), p, a.tr("password.form.submit"), !a.busy["password"])
			if submit.Clicked() {
				a.submitPassword()
			}
			if mui.Button(c, a.tr("password.form.logout")).AlignSelf(mui.Center).Clicked() {
				a.logout()
			}
		})
	})
}

func (a *App) submitPassword() {
	st := &a.password
	if m, ok := view.PasswordCheck(st.next, st.repeat); !ok {
		st.field, st.message = view.FieldRepeat, m
		return
	}
	cur, next := st.current, st.next
	a.do("password", func(ctx context.Context) error { return a.d.Core.ChangePassword(ctx, cur, next) }, func(err error) {
		if err != nil {
			st.field, st.message = view.PasswordError(err)
			return
		}
		*st = passwordState{}
		a.page = PageConsole
	})
}

// blockedPage is the full page of a disabled or expired account (3.4).
func (a *App) blockedPage(c *mui.Context, p pal) {
	b := view.BlockedOf(a.snap)
	if b == nil {
		return
	}
	mui.Row(c).Grow(1).Center().Children(func() {
		mui.Column(c).Width(520).Gap(20).AlignItems(mui.Center).Children(func() {
			mui.Row(c).Size(88, 88).Radius(44).Center().Background(p.toneBg(b.Tone)).Border(1, p.toneLine(b.Tone)).Children(func() {
				mui.Icon(c, iconShieldX).FontSize(40).TextColor(p.toneLine(b.Tone))
			})
			mui.Text(a.kc(c, KeyBlockedTitle), a.T(b.Title)).FontSize(tokens.ClientFontSize26).Bold().Role(mui.RoleHeading)
			mui.Text(c, a.T(b.Lead)).TextColor(col(p.Muted)).TextAlign(mui.Center).Wrap()
			facts := mui.Column(a.kc(c, KeyBlockedReason)).Padding(16, 20).Radius(12).Gap(10).Background(col(p.Panel)).Border(1, col(p.Line)).AlignSelf(mui.Stretch)
			facts.Children(func() { a.facts(c, p, b.Facts, 96) })
			mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
				icon := iconCheck
				if b.ProxyTone == view.ToneDanger {
					icon = iconXCircle
				}
				mui.Icon(c, icon).FontSize(16).TextColor(p.tone(b.ProxyTone))
				mui.Text(c, a.T(b.Proxy)).FontSize(tokens.ClientFontSize13).TextColor(p.tone(b.ProxyTone))
			})
			mui.Row(c).Gap(12).Children(func() {
				if b.RetryRestore != nil {
					if mui.Button(c, a.tr("banner.action.retry_restore")).Clicked() {
						a.act(*b.RetryRestore)
					}
				}
				ex := mui.Button(a.kc(c, KeyBlockedExport), a.tr("blocked.page.export"))
				if ex.Clicked() {
					a.exportOpen = true
				}
				lo := mui.Button(a.kc(c, KeyBlockedLogout), a.tr("blocked.page.logout"))
				if lo.Clicked() {
					a.logout()
				}
			})
		})
	})
	if a.exportOpen {
		a.exportDialog(c, p)
	}
}
