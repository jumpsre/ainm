package view

import (
	"github.com/jumpsre/ainm/apps/desktop/port"
)

// ActionKind is what a control does. Each maps to port.Core calls, as the
// constants say; the interface performs them.
type ActionKind string

const (
	ActNone ActionKind = ""
	// ActConnect: Connect(ctx, Action.Allocation) ("" lets the core choose
	// Config.Selected, else the default).
	ActConnect ActionKind = "connect"
	// ActDisconnect: Disconnect (also "取消" while connecting and "停止重连").
	ActDisconnect ActionKind = "disconnect"
	// ActRetry: Connect(ctx, Action.Allocation) after a failure.
	ActRetry ActionKind = "retry"
	// ActRefreshConfig: RefreshConfig.
	ActRefreshConfig ActionKind = "refresh_config"
	// ActRunDiagnostics: RunDiagnostics.
	ActRunDiagnostics ActionKind = "run_diagnostics"
	// ActSetSystemProxy: SetSystemProxyEnabled(ctx, Action.Enabled).
	ActSetSystemProxy ActionKind = "set_system_proxy"
	// ActRetryRestore: SetSystemProxyEnabled(ctx, false), then
	// SetSystemProxyEnabled(ctx, Action.Enabled) to keep the user's
	// preference (only offered while not connected or reconnecting, where
	// true is only stored; port SetSystemProxyEnabled).
	ActRetryRestore ActionKind = "retry_restore"
	// ActDismiss: no call; close the banner (Dismiss).
	ActDismiss ActionKind = "dismiss"
	// ActOpenSelector: no call; open the allocation selector.
	ActOpenSelector ActionKind = "open_selector"
	// ActShowLogs: no call; go to the logs page.
	ActShowLogs ActionKind = "show_logs"
	// ActShowDiagnostics: no call; go to the diagnostics page.
	ActShowDiagnostics ActionKind = "show_diagnostics"
	// ActRequestSwitch: no call; open the main window with the switch
	// confirmation for Action.Allocation (SwitchOf), whose confirm button
	// calls SelectAllocation.
	ActRequestSwitch ActionKind = "request_switch"
	// ActShowMethod: no call; go to the connection method in the settings'
	// general section.
	ActShowMethod ActionKind = "show_method"
)

// Action is a control's behavior.
type Action struct {
	Kind       ActionKind
	Allocation string
	Enabled    bool
}

// BannerKind is a banner's condition, in priority order (10-ui-ux 3.3).
type BannerKind string

const (
	BannerRevoked       BannerKind = "revoked"
	BannerMismatch      BannerKind = "mismatch"
	BannerRestoreFailed BannerKind = "restore_failed"
	BannerSetFailed     BannerKind = "set_failed"
	BannerProxyChanged  BannerKind = "proxy_changed"
	BannerFallback      BannerKind = "fallback"
	BannerOffline       BannerKind = "offline"
)

// Banner is one banner under the header.
type Banner struct {
	// ID identifies the condition for dismissal.
	ID   string
	Kind BannerKind
	// Tone is the banner's color (danger, warning or neutral) and icon.
	Tone  Tone
	Title Text
	Body  []Text
	// LinuxHint is shown only on Linux (the GNOME backend needs dconf).
	LinuxHint Text
	// Actions are the banner's buttons, the main one first.
	Actions []BannerAction
}

// BannerAction is a banner button.
type BannerAction struct {
	Label  Text
	Action Action
}

// Banners are the banner conditions that hold in s, highest priority
// first. Show the first one not dismissed (Top).
func Banners(s port.Snapshot, r Recall) []Banner {
	if s.Session.Status != port.SessionSignedIn {
		return nil
	}
	var out []Banner
	c := s.Connection
	live := c.State == port.StateConnected || c.State == port.StateReconnecting

	if isRevoked(s) {
		b := Banner{ID: "revoked:" + r.Revoked, Kind: BannerRevoked, Tone: ToneDanger}
		if r.RevokedLabel != "" {
			b.Title = TA("banner.revoked.title_named", "name", r.RevokedLabel)
		} else {
			b.Title = T("banner.revoked.title")
		}
		if r.RevokedLive {
			b.Body = []Text{T("banner.revoked.body_was_connected")}
		} else {
			b.Body = []Text{T("banner.revoked.body")}
		}
		b.Actions = []BannerAction{{T("banner.action.ok"), Action{Kind: ActDismiss}}}
		out = append(out, b)
	}

	if live {
		if observed, expected, ok := mismatch(s); ok {
			out = append(out, Banner{ID: "mismatch", Kind: BannerMismatch, Tone: ToneDanger,
				Title:   T("banner.mismatch.title"),
				Body:    []Text{TA("banner.mismatch.body", "observed", observed, "expected", expected)},
				Actions: []BannerAction{{T("banner.action.recheck"), Action{Kind: ActRunDiagnostics}}},
			})
		}
	}

	sp := s.SystemProxy
	switch {
	case sp.Status == port.SystemProxyFailed && sp.Problem != nil && sp.Problem.Code == port.ProblemSystemProxyRestore:
		b := Banner{ID: "restore_failed", Kind: BannerRestoreFailed, Tone: ToneDanger,
			Title: T("banner.restore_failed.title"),
			Body:  []Text{T("banner.restore_failed.body")},
		}
		if !live && c.State != port.StateConnecting && c.State != port.StateDisconnecting {
			b.Actions = append(b.Actions, BannerAction{T("banner.action.retry_restore"), Action{Kind: ActRetryRestore, Enabled: sp.Enabled}})
		}
		b.Actions = append(b.Actions, BannerAction{T("banner.action.show_logs"), Action{Kind: ActShowLogs}})
		out = append(out, b)
	case sp.Status == port.SystemProxyFailed:
		out = append(out, Banner{ID: "set_failed", Kind: BannerSetFailed, Tone: ToneWarning,
			Title:     T("banner.set_failed.title"),
			Body:      []Text{T("banner.set_failed.body")},
			LinuxHint: T("banner.set_failed.dconf_hint"),
			Actions:   []BannerAction{{T("banner.action.retry"), Action{Kind: ActSetSystemProxy, Enabled: true}}},
		})
	case sp.Status == port.SystemProxyChanged:
		b := Banner{ID: "proxy_changed", Kind: BannerProxyChanged, Tone: ToneWarning,
			Title: T("banner.proxy_changed.title"),
			Body:  []Text{T("banner.proxy_changed.body")},
		}
		if live {
			b.Actions = []BannerAction{{T("banner.action.reapply"), Action{Kind: ActSetSystemProxy, Enabled: true}}}
		} else {
			b.Actions = []BannerAction{{T("banner.action.ok"), Action{Kind: ActDismiss}}}
		}
		out = append(out, b)
	}

	if fellBack(s) {
		out = append(out, Banner{ID: "fallback", Kind: BannerFallback, Tone: ToneWarning,
			Title:   T("banner.fallback.title"),
			Actions: []BannerAction{{T("banner.action.show_reason"), Action{Kind: ActShowMethod}}},
		})
	}

	if s.Sync.Offline {
		parts := []Text{T("banner.offline.unreachable")}
		if !s.Sync.LastSync.IsZero() {
			parts = append(parts, TA("banner.offline.last_sync", "ago", Ago(s.Sync.LastSync, s.At)))
		}
		if !s.Config.LeaseExpiresAt.IsZero() && s.Config.Valid {
			parts = append(parts, TA("banner.offline.lease_left", "left", Remaining(s.Config.LeaseExpiresAt, s.At)))
		}
		out = append(out, Banner{ID: "offline", Kind: BannerOffline, Tone: ToneNeutral,
			Title:   T("banner.offline.title"),
			Body:    parts,
			Actions: []BannerAction{{T("banner.action.refresh"), Action{Kind: ActRefreshConfig}}},
		})
	}
	return out
}

// Top is the banner to show: the first one the user has not dismissed.
func Top(banners []Banner, r Recall) *Banner {
	for i := range banners {
		if !r.Dismissed[banners[i].ID] {
			return &banners[i]
		}
	}
	return nil
}

// isRevoked: the allocation in use or selected was revoked (3.3).
func isRevoked(s port.Snapshot) bool {
	c := s.Connection
	return c.State == port.StateConfigInvalid && c.Problem != nil && c.Problem.Code == port.ProblemAllocationRevoked
}

// fellBack: TUN was chosen but the connection in place uses the system
// proxy, because the helper was not ready (3.3, M4b).
func fellBack(s port.Snapshot) bool {
	return s.ConnectionMode == port.ModeTUN && s.ActiveMode == port.ModeSystemProxy
}

// mismatch reports a measured egress that is not the expected one, from the
// connection's measurement or the egress check.
func mismatch(s port.Snapshot) (observed, expected string, ok bool) {
	if e := s.Connection.Egress; e != nil && !e.Matches && e.IP != "" {
		return e.IP, e.Expected, true
	}
	for _, it := range s.Diagnostics.Items {
		if it.Kind == port.DiagEgress && it.Status == port.DiagFail && it.Problem != nil && it.Problem.Code == port.ProblemEgressMismatch {
			return it.Observed, it.Expected, true
		}
	}
	return "", "", false
}
