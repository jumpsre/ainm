package ui

import (
	"context"
	"errors"

	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/internal/view"
	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/design-tokens/tokens"
)

var settingsSections = []string{"settings.section.general", "settings.section.account", "settings.section.server", "settings.section.about"}

// settingsPage has four sections (10-ui-ux 3.8).
func (a *App) settingsPage(c *mui.Context, p pal) {
	v := view.SettingsOf(a.now())
	// Stretched, the section is as high as the page and scrolls in it: a row
	// centers its children, and a section higher than the page would go
	// over the top bar.
	mui.Row(c).Grow(1).Padding(24).Gap(20).AlignItems(mui.Stretch).Children(func() {
		mui.Column(c).Width(180).Gap(4).Role(mui.RoleTabList).Vertical().Children(func() {
			for i, k := range settingsSections {
				b := mui.ButtonBase(a.kc(c, k)).Height(38).PaddingX(12).Radius(10).AlignItems(mui.Center).Role(mui.RoleTab).Selected(a.settings.section == i).Label(a.tr(k))
				if a.settings.section == i {
					b.Background(col(p.PanelStrong))
				}
				b.Children(func() { mui.Text(c, a.tr(k)) })
				if b.Clicked() {
					a.settings.section = i
				}
			}
			c.OnShortcut(0, mui.KeyDown, func() { a.settings.section = min(a.settings.section+1, 3) })
			c.OnShortcut(0, mui.KeyUp, func() { a.settings.section = max(a.settings.section-1, 0) })
		})
		mui.Scroll(c).Grow(1).Children(func() {
			mui.Column(c).Gap(16).MaxWidth(640).Children(func() {
				switch a.settings.section {
				case 1:
					a.settingsAccount(c, p, v)
				case 2:
					a.settingsServer(c, p, v)
				case 3:
					a.settingsAbout(c, p)
				default:
					a.settingsGeneral(c, p, v)
				}
			})
		})
	})
}

func (a *App) card(c *mui.Context, p pal, title string, fn func()) {
	mui.Column(c).Padding(18).Radius(12).Gap(12).Background(col(p.Panel)).Border(1, col(p.Line)).Children(func() {
		mui.Text(c, title).Bold().FontSize(tokens.ClientFontSize15)
		fn()
	})
}

func (a *App) settingsGeneral(c *mui.Context, p pal, v view.Settings) {
	a.card(c, p, a.tr("settings.general.appearance"), func() {
		a.field(c, p, a.tr("settings.general.theme"), func() {
			idx := map[string]int{"dark": 0, "light": 1, "system": 2}[a.ThemeChoice()]
			prev := idx
			mui.Segmented(a.kc(c, KeySettingsTheme), &idx, a.tr("settings.general.theme_dark"), a.tr("settings.general.theme_light"), a.tr("settings.general.theme_system"))
			if idx != prev {
				a.setPref(prefTheme, []string{"dark", "light", "system"}[idx])
			}
		})
		a.field(c, p, a.tr("settings.general.language"), func() {
			idx := map[string]int{"zh": 0, "en": 1, "system": 2}[a.langChoice()]
			prev := idx
			mui.Segmented(a.kc(c, KeySettingsLanguage), &idx, "中文", "English", a.tr("settings.general.lang_system"))
			if idx != prev {
				a.setPref(prefLang, []string{"zh", "en", "system"}[idx])
			}
		})
	})
	a.card(c, p, a.tr("settings.general.network"), func() {
		mui.Row(c).Gap(12).AlignItems(mui.Center).Children(func() {
			mui.Column(c).Grow(1).Gap(4).Children(func() {
				mui.Text(c, a.tr("settings.general.sysproxy")).FontSize(tokens.ClientFontSize14)
				mui.Text(c, a.T(v.ProxyNow)).FontSize(tokens.ClientFontSize12).TextColor(p.toneOr(v.ProxyNowTone))
			})
			on := v.ProxyEnabled
			mui.Switch(a.kc(c, KeySettingsSysProxy), &on).Label(a.tr("settings.general.sysproxy")).Disabled(!v.ProxyCanChange || a.busy["sysproxy"])
			if on != v.ProxyEnabled && v.ProxyCanChange {
				enabled := on
				a.act(view.Action{Kind: view.ActSetSystemProxy, Enabled: enabled})
			}
		})
		mui.Text(c, a.tr("settings.general.sysproxy_note")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).Wrap()
		if a.d.Linux {
			mui.Text(c, a.tr("banner.set_failed.dconf_hint")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
		}
		mui.Divider(c)
		mui.Row(c).Gap(12).AlignItems(mui.Center).Children(func() {
			mui.Text(c, a.tr("settings.general.mode")).Grow(1)
			a.smallBadge(c, p, a.T(v.Mode), view.ToneAccent)
		})
		mui.Text(c, a.tr("settings.general.mode_note")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).Wrap()
		mui.Divider(c)
		sec := mui.Column(c).Gap(12)
		sec.Children(func() { a.methodSection(c, p, v) })
		if a.settings.showMethod {
			// The fallback banner's "查看原因" brings it into view, once.
			a.settings.showMethod = false
			sec.ScrollIntoView()
		}
	})
	a.card(c, p, a.tr("settings.general.window"), func() {
		mui.Text(c, a.tr("settings.general.window_note")).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted)).Wrap()
	})
	if a.settings.installOpen {
		a.installDialog(c, p)
	}
	if a.settings.removeOpen {
		a.removeDialog(c, p)
	}
}

// methodSection is the connection method and the helper service (3.8).
func (a *App) methodSection(c *mui.Context, p pal, v view.Settings) {
	busy := a.busy["helper"]
	note := func(text string, color mui.Color) {
		mui.Text(c, text).FontSize(tokens.ClientFontSize12).TextColor(color).Wrap()
	}
	mui.Text(c, a.tr("settings.method.title")).FontSize(tokens.ClientFontSize14)
	mode := v.Method
	mui.RadioGroup(a.kc(c, KeySettingsMethod), func() {
		mui.Radio(a.kc(c, KeyMethodSystemProxy), &mode, port.ModeSystemProxy, a.tr("settings.method.system_proxy")).Disabled(busy)
		mui.Radio(a.kc(c, KeyMethodTUN), &mode, port.ModeTUN, a.tr("settings.method.tun")).Description(a.tr("settings.method.tun_note")).Disabled(busy || !v.TUNEnabled)
	}).Label(a.tr("settings.method.title")).Gap(8)
	if mode != v.Method && !busy {
		a.chooseMethod(mode)
	}
	note(a.tr("settings.method.tun_note"), col(p.Muted))
	if !v.TUNNote.IsZero() {
		note(a.T(v.TUNNote), col(p.Muted))
	}
	if !v.MethodNote.IsZero() {
		note(a.T(v.MethodNote), col(p.Muted))
	}
	if !v.DNSNote.IsZero() {
		note(a.T(v.DNSNote), col(p.WarningFg))
	}
	mui.Row(c).Gap(12).AlignItems(mui.Center).Children(func() {
		mui.Text(c, a.tr("settings.method.service")).FontSize(tokens.ClientFontSize14)
		a.smallBadge(a.kc(c, KeyHelperStatus), p, a.T(v.Service), v.ServiceTone)
		mui.Spacer(c)
		switch v.ServiceAction {
		case view.ServiceInstall:
			if mui.Button(a.kc(c, KeyHelperAction), a.tr("settings.method.install")).Disabled(busy).Clicked() {
				a.installHelper(false)
			}
		case view.ServiceUpdate:
			if mui.Button(a.kc(c, KeyHelperAction), a.tr("settings.method.update")).Disabled(busy).Clicked() {
				a.installHelper(false)
			}
		case view.ServiceRemove:
			if mui.Button(a.kc(c, KeyHelperAction), a.tr("settings.method.remove")).Disabled(busy).Clicked() {
				a.settings.removeOpen = true
			}
		}
	})
	if !v.ServiceProblem.IsZero() {
		mui.Row(c).Gap(10).AlignItems(mui.Center).Children(func() {
			mui.Text(c, a.T(v.ServiceProblem)).Grow(1).FontSize(tokens.ClientFontSize13).TextColor(p.tone(v.ServiceProblemTone)).Role(mui.RoleAlert).Wrap()
			if v.ServiceLogs && mui.Button(c, a.tr("banner.action.show_logs")).Clicked() {
				a.act(view.Action{Kind: view.ActShowLogs})
			}
		})
	}
}

// chooseMethod does what choosing a connection method means now: nothing,
// SetConnectionMode, or the install dialog first.
func (a *App) chooseMethod(mode port.ConnectionMode) {
	switch view.ChooseMethod(a.snap, mode) {
	case view.MethodInstall:
		a.settings.installOpen = true
	case view.MethodSet:
		a.do("helper", func(ctx context.Context) error { return a.d.Core.SetConnectionMode(ctx, mode) }, a.helperDone)
	}
}

// installHelper installs or updates the helper service, and then chooses
// TUN when the installation was asked for by choosing it.
func (a *App) installHelper(thenTUN bool) {
	a.do("helper", func(ctx context.Context) error {
		if err := a.d.Core.InstallHelper(ctx); err != nil || !thenTUN {
			return err
		}
		return a.d.Core.SetConnectionMode(ctx, port.ModeTUN)
	}, a.helperDone)
}

// helperDone reports what a helper call returned. A cancelled approval is
// not an error (3.8), and a failed installation or removal shows in the
// service row, from Snapshot.Helper.Problem.
func (a *App) helperDone(err error) {
	if err != nil && !errors.Is(err, port.ErrHelperCancelled) && !errors.Is(err, port.ErrHelperFailed) {
		a.toast = a.T(view.ErrorText(err))
	}
}

// installDialog says why an administrator's approval is needed and what
// the service does, before InstallHelper (3.8).
func (a *App) installDialog(c *mui.Context, p pal) {
	st := &a.settings
	a.dialog(c, p, &st.installOpen, a.tr("settings.install.title"), func() {
		mui.Text(c, a.tr("settings.install.why")).FontSize(tokens.ClientFontSize14).Wrap()
		mui.Text(c, a.tr("settings.install.what")).FontSize(tokens.ClientFontSize14).Wrap()
		if a.d.Linux {
			mui.Text(c, a.tr("settings.install.package_hint")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).Wrap()
		}
	}, func() {
		if mui.Button(c, a.tr("switch.dialog.cancel")).Focus().Clicked() {
			st.installOpen = false
		}
		if a.primary(a.kc(c, KeyHelperInstall), p, a.tr("settings.install.confirm"), !a.busy["helper"]).PaddingX(20).Clicked() {
			st.installOpen = false
			a.installHelper(true)
		}
	})
}

// removeDialog confirms before UninstallHelper (3.8).
func (a *App) removeDialog(c *mui.Context, p pal) {
	st := &a.settings
	a.dialog(c, p, &st.removeOpen, a.tr("settings.remove.title"), func() {
		mui.Text(c, a.tr("settings.remove.message")).FontSize(tokens.ClientFontSize14).Wrap()
	}, func() {
		if mui.Button(c, a.tr("switch.dialog.cancel")).Focus().Clicked() {
			st.removeOpen = false
		}
		if a.primary(a.kc(c, KeyHelperRemove), p, a.tr("settings.remove.confirm"), !a.busy["helper"]).PaddingX(20).Clicked() {
			st.removeOpen = false
			a.do("helper", func(ctx context.Context) error { return a.d.Core.UninstallHelper(ctx) }, a.helperDone)
		}
	})
}

func (a *App) settingsAccount(c *mui.Context, p pal, v view.Settings) {
	a.card(c, p, a.tr("settings.section.account"), func() {
		a.facts(c, p, []view.Fact{
			{Label: view.T("settings.account.username"), Value: v.Username},
			{Label: view.T("settings.account.display_name"), Value: v.DisplayName},
			{Label: view.T("settings.account.email"), Value: v.Email},
			{Label: view.T("settings.account.service"), ValueText: v.ServiceUntil},
			{Label: view.T("settings.account.devices"), ValueText: v.Device},
			{Label: view.T("settings.account.remember"), ValueText: v.Remembered},
		}, 110)
		mui.Row(c).Gap(10).Children(func() {
			if mui.Button(c, a.tr("settings.account.change_password")).Clicked() {
				a.password = passwordState{}
				a.settings.licenses = false
				a.changing = true
			}
			lo := mui.Button(c, a.tr("shell.user.logout"))
			if lo.Clicked() {
				a.logout()
			}
		})
		mui.Text(c, a.tr("settings.account.footnote")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).Wrap()
	})
	if a.changing {
		a.changePasswordDialog(c, p)
	}
}

// changePasswordDialog changes the password from the account section.
func (a *App) changePasswordDialog(c *mui.Context, p pal) {
	st := &a.password
	a.dialog(c, p, &a.changing, a.tr("settings.account.change_password"), func() {
		msg := func(f view.PasswordField) {
			if st.field == f && !st.message.IsZero() {
				mui.Text(c, a.T(st.message)).FontSize(tokens.ClientFontSize12).TextColor(col(p.Danger)).Role(mui.RoleAlert).Wrap()
			}
		}
		a.field(c, p, a.tr("settings.account.current_password"), func() {
			mui.TextInput(c, &st.current).Password().Label(a.tr("settings.account.current_password"))
			msg(view.FieldCurrent)
		})
		a.field(c, p, a.tr("password.form.next"), func() {
			mui.TextInput(c, &st.next).Password().Label(a.tr("password.form.next"))
			mui.Text(c, a.tr("password.form.next_hint")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).Wrap()
			msg(view.FieldNext)
		})
		a.field(c, p, a.tr("password.form.repeat"), func() {
			mui.TextInput(c, &st.repeat).Password().Label(a.tr("password.form.repeat"))
			msg(view.FieldRepeat)
		})
		msg(view.FieldForm)
	}, func() {
		if mui.Button(c, a.tr("switch.dialog.cancel")).Clicked() {
			a.changing = false
		}
		if a.primary(c, p, a.tr("settings.account.change_password"), !a.busy["password"]).PaddingX(20).Clicked() {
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
				a.changing = false
				a.toast = a.tr("settings.account.password_changed")
			})
		}
	})
}

func (a *App) settingsServer(c *mui.Context, p pal, v view.Settings) {
	a.card(c, p, a.tr("settings.section.server"), func() {
		server := v.ServerURL
		if v.ServerBuiltIn {
			server = a.trf("settings.server.builtin", "url", v.ServerURL)
		}
		a.facts(c, p, []view.Fact{
			{Label: view.T("settings.server.address"), Value: server},
			{Label: view.T("settings.server.trust"), ValueText: v.Trust},
			{Label: view.T("settings.server.sync"), ValueText: v.SyncChannel},
			{Label: view.T("settings.server.last_sync_label"), ValueText: v.LastSync},
			{Label: view.T("settings.server.config_version"), Value: v.ConfigVersion},
			{Label: view.T("settings.server.lease"), Value: v.LeaseUntil},
		}, 110)
		if len(v.Fingerprints) > 0 {
			mui.Text(c, a.tr("settings.server.fingerprints")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
			for _, f := range v.Fingerprints {
				mui.Text(c, f).Font(mono).FontSize(tokens.ClientFontSize12).Wrap().Selectable()
			}
		}
		if !v.Rejected.IsZero() {
			mui.Text(c, a.T(v.Rejected)).FontSize(tokens.ClientFontSize13).TextColor(col(p.WarningFg)).Wrap()
		}
		refresh := mui.Button(c, a.tr("settings.server.refresh")).Disabled(a.busy["refresh"])
		if refresh.Clicked() {
			a.act(view.Action{Kind: view.ActRefreshConfig})
		}
		mui.Text(c, a.tr("login.form.server_locked")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted))
	})
}

func (a *App) settingsAbout(c *mui.Context, p pal) {
	a.card(c, p, a.tr("settings.section.about"), func() {
		a.facts(c, p, []view.Fact{
			{Label: view.T("settings.about.client"), Value: a.d.ClientVersion},
			{Label: view.T("settings.about.kernel"), Value: "Mihomo " + a.d.KernelVersion},
		}, 110)
	})
	a.card(c, p, a.tr("settings.about.licenses"), func() {
		for _, l := range a.d.Licenses {
			mui.Column(c).Gap(2).Children(func() {
				mui.Row(c).Gap(8).Children(func() {
					mui.Text(c, l.Name).Bold()
					a.smallBadge(c, p, l.License, view.ToneMuted)
				})
				if l.Note != "" {
					mui.Text(c, l.Note).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).Wrap()
				}
				if l.Source != "" {
					mui.Text(c, l.Source).Font(mono).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).Selectable()
				}
			})
		}
		mui.Row(c).Gap(10).Children(func() {
			if mui.Button(c, a.tr("settings.about.view_licenses")).Clicked() {
				a.settings.licenses = true
			}
			if mui.Button(c, a.tr("settings.about.open_data")).Disabled(a.d.OpenPath == nil).Clicked() && a.d.OpenPath != nil {
				a.d.OpenPath(a.d.DataDir)
			}
		})
	})
	if a.settings.licenses {
		text := ""
		if a.d.LicenseText != nil {
			text = a.d.LicenseText()
		}
		a.dialog(c, p, &a.settings.licenses, a.tr("settings.about.licenses"), func() {
			mui.Scroll(c).Height(360).Children(func() {
				mui.Text(c, text).Font(mono).FontSize(tokens.ClientFontSize11).Wrap().Selectable()
			})
		}, func() {
			if mui.Button(c, a.tr("env.dialog.close")).Clicked() {
				a.settings.licenses = false
			}
		})
	}
}
