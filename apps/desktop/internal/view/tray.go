package view

import (
	"github.com/jumpsre/ainm/apps/desktop/port"
)

// TrayIcon is the state dot of the tray icon (10-ui-ux 3.9).
type TrayIcon string

const (
	TrayOn     TrayIcon = "on"
	TrayBusy   TrayIcon = "busy"
	TrayDanger TrayIcon = "danger"
	TrayOff    TrayIcon = "off"
)

// TrayItemKind is what a tray item does.
type TrayItemKind string

const (
	TrayStatus     TrayItemKind = "status"    // read-only line
	TraySeparator  TrayItemKind = "separator" // a line between groups
	TrayAction     TrayItemKind = "action"    // performs Action
	TraySwitchMenu TrayItemKind = "switch"    // the "切换 IP" submenu
	TrayOpen       TrayItemKind = "open"      // opens the main window
	TrayQuit       TrayItemKind = "quit"      // disconnects, restores and quits
)

// TrayItem is one item of the tray menu.
type TrayItem struct {
	Kind    TrayItemKind
	Label   Text
	Enabled bool
	Action  Action
	// Sub is the submenu of TraySwitchMenu: one item per allocation, which
	// opens the main window with the switch confirmation (Action.Allocation).
	Sub []TrayItem
	// Checked marks the current allocation in the submenu.
	Checked bool
}

// Tray is the tray menu and icon.
type Tray struct {
	Icon TrayIcon
	// Tooltip is the icon's text: "AI Network Manager · " and the status line.
	Tooltip Text
	Items   []TrayItem
}

// TrayOf builds the tray menu for s.
func TrayOf(s port.Snapshot, r Recall) Tray {
	status := trayStatus(s)
	t := Tray{Icon: trayIcon(s), Tooltip: TA("shell.tray.tooltip", "status", status)}
	sep := TrayItem{Kind: TraySeparator}
	open := TrayItem{Kind: TrayOpen, Label: T("shell.tray.open"), Enabled: true}
	quit := TrayItem{Kind: TrayQuit, Label: T("shell.tray.quit"), Enabled: true}
	if s.Session.Status != port.SessionSignedIn {
		t.Items = []TrayItem{open, quit}
		return t
	}

	c := s.Connection
	live := c.State == port.StateConnected || c.State == port.StateReconnecting
	if c.State == port.StateConnected {
		quit.Label = T("shell.tray.quit_restore")
	}
	shown := selectorOf(s, isRevoked(s)).Shown
	name := ""
	if a := allocation(s, shown); a != nil {
		name = a.Label
	}
	var conn TrayItem
	switch {
	case isRevoked(s):
		conn = TrayItem{Kind: TrayAction, Label: T("shell.tray.choose_ip"), Enabled: true, Action: Action{Kind: ActOpenSelector}}
	case live:
		conn = TrayItem{Kind: TrayAction, Label: T("shell.tray.disconnect"), Enabled: true, Action: Action{Kind: ActDisconnect}}
	case c.State == port.StateConnecting || c.State == port.StateDisconnecting:
		conn = TrayItem{Kind: TrayAction, Label: T("conn.state." + string(c.State))}
	case c.State == port.StateFailed:
		conn = TrayItem{Kind: TrayAction, Label: TA("shell.tray.retry", "name", name), Enabled: s.Config.Valid && shown != "", Action: Action{Kind: ActRetry, Allocation: shown}}
	case c.State == port.StateConfigInvalid:
		conn = TrayItem{Kind: TrayAction, Label: T("shell.tray.refresh_config"), Enabled: true, Action: Action{Kind: ActRefreshConfig}}
	case shown == "":
		conn = TrayItem{Kind: TrayAction, Label: T("shell.tray.choose_ip"), Enabled: len(s.Config.Allocations) > 0, Action: Action{Kind: ActOpenSelector}}
	default:
		conn = TrayItem{Kind: TrayAction, Label: TA("shell.tray.connect", "name", name), Enabled: s.Config.Valid, Action: Action{Kind: ActConnect, Allocation: shown}}
	}
	t.Items = []TrayItem{{Kind: TrayStatus, Label: status}, sep, conn}
	if len(s.Config.Allocations) > 1 {
		busy := c.State == port.StateConnecting || c.State == port.StateDisconnecting || c.State == port.StateReconnecting
		sw := TrayItem{Kind: TraySwitchMenu, Label: T("shell.tray.switch"), Enabled: !busy}
		for _, a := range s.Config.Allocations {
			sw.Sub = append(sw.Sub, TrayItem{Kind: TrayAction, Label: TA("shell.tray.switch_item", "name", a.Label, "ip", a.IP.Address),
				Enabled: !busy && a.ID != shown, Checked: a.ID == shown, Action: Action{Kind: ActRequestSwitch, Allocation: a.ID}})
		}
		t.Items = append(t.Items, sw)
	}
	t.Items = append(t.Items, sep, open, sep, quit)
	return t
}

func trayStatus(s port.Snapshot) Text {
	if s.Session.Status != port.SessionSignedIn {
		if s.Session.Status == port.SessionBlocked {
			return T("shell.tray.status.blocked")
		}
		return T("shell.tray.status.signed_out")
	}
	c := s.Connection
	switch {
	case isRevoked(s):
		return T("shell.tray.status.revoked")
	case c.State == port.StateConnected && c.Egress != nil:
		return TA("shell.tray.status.connected_ip", "ip", c.Egress.IP)
	}
	return T("conn.state." + string(c.State))
}

func trayIcon(s port.Snapshot) TrayIcon {
	if s.Session.Status != port.SessionSignedIn || isRevoked(s) {
		return TrayOff
	}
	switch s.Connection.State {
	case port.StateConnected:
		if s.Diagnostics.Verdict == port.VerdictDanger {
			return TrayDanger
		}
		return TrayOn
	case port.StateConnecting, port.StateReconnecting, port.StateDisconnecting, port.StateConfigInvalid:
		return TrayBusy
	case port.StateFailed, port.StateBlocked:
		return TrayDanger
	}
	return TrayOff
}
