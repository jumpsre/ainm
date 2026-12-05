package ui

import (
	"context"
	"encoding/json"
	"time"

	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/internal/view"
	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/design-tokens/tokens"
)

// dialog is a modal panel with a title, a body and a row of buttons.
func (a *App) dialog(c *mui.Context, p pal, open *bool, title string, body, buttons func()) {
	mui.DialogBase(c, open, func(backdrop, panel mui.Element) {
		backdrop.Background(col(p.Overlay))
		panel.Width(520).Padding(24).Radius(16).Gap(14).Background(col(p.Menu)).Border(1, col(p.Line)).
			Shadow(0, 20, 48, 0, col(p.Shadow)).Children(func() {
			mui.Text(c, title).FontSize(tokens.ClientFontSize20).Bold().Role(mui.RoleHeading)
			body()
			mui.Row(c).Gap(10).Justify(mui.End).Children(buttons)
		})
	})
}

// dialogs are the console's dialogs.
func (a *App) dialogs(c *mui.Context, p pal) {
	if a.switchTo != "" {
		a.switchDialog(c, p)
	}
	if a.envOpen {
		a.envDialog(c, p)
	}
	if a.exportOpen {
		a.exportDialog(c, p)
	}
}

// switchDialog confirms a switch before SelectAllocation (3.2).
func (a *App) switchDialog(c *mui.Context, p pal) {
	d := view.SwitchOf(a.snap, a.switchTo)
	if d == nil {
		a.switchTo = ""
		return
	}
	open := true
	a.dialog(c, p, &open, a.T(d.Title), func() {
		mui.Text(c, a.T(d.Message)).FontSize(tokens.ClientFontSize14).Wrap()
		mui.Column(c).Padding(14).Radius(12).Background(col(p.Panel)).Border(1, col(p.Line)).Children(func() {
			a.facts(c, p, d.Facts, 110)
		})
	}, func() {
		cancel := mui.Button(a.kc(c, KeySwitchCancel), a.tr("switch.dialog.cancel")).Focus()
		if cancel.Clicked() {
			a.switchTo = ""
		}
		ok := a.primary(a.kc(c, KeySwitchConfirm), p, a.T(d.Confirm), !a.busy["switch"]).PaddingX(20)
		if ok.Clicked() {
			target := d.Target
			a.switchTo = ""
			a.do("switch", func(ctx context.Context) error { return a.d.Core.SelectAllocation(ctx, target) }, func(err error) {
				if err != nil {
					a.toast = a.T(view.ErrorText(err))
				}
			})
		}
	})
	if !open {
		a.switchTo = ""
	}
}

// envDialog shows the proxy variables for command line tools (3.2).
func (a *App) envDialog(c *mui.Context, p pal) {
	vars := view.ProxyEnv(a.snap.LocalProxy)
	if vars == nil {
		a.envOpen = false
		return
	}
	text := view.ShellPOSIX(vars)
	if a.envTab == 1 {
		text = view.ShellPowerShell(vars)
	}
	a.dialog(c, p, &a.envOpen, a.tr("env.dialog.title"), func() {
		mui.Text(c, a.tr("env.dialog.lead")).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted)).Wrap()
		mui.Tabs(c, &a.envTab, a.tr("env.dialog.posix"), a.tr("env.dialog.powershell"))
		mui.Text(c, text).Font(mono).FontSize(tokens.ClientFontSize13).Padding(14).Radius(10).Background(col(p.Field)).Border(1, col(p.Line)).Selectable()
		mui.Text(c, a.tr("env.dialog.note")).FontSize(tokens.ClientFontSize12).TextColor(col(p.Muted)).Wrap()
	}, func() {
		if mui.Button(c, a.tr("env.dialog.close")).Clicked() {
			a.envOpen = false
		}
		cp := a.primary(c, p, a.tr("env.dialog.copy"), true).PaddingX(20)
		if cp.Clicked() {
			c.WriteClipboard(text)
			c.Announce(a.tr("env.dialog.copied"))
			a.toast = a.tr("env.dialog.copied")
		}
	})
}

// exportDialog previews and saves a diagnostic report (3.7).
func (a *App) exportDialog(c *mui.Context, p pal) {
	a.dialog(c, p, &a.exportOpen, a.tr("export.dialog.title"), func() {
		mui.Text(c, a.tr("export.dialog.lead")).FontSize(tokens.ClientFontSize13).TextColor(col(p.Muted)).Wrap()
		mui.Row(c).Gap(16).Children(func() {
			list := func(title string, keys []string, tone view.Tone) {
				mui.Column(c).Grow(1).Basis(0).Gap(6).Children(func() {
					mui.Text(c, title).Bold().FontSize(tokens.ClientFontSize13)
					for _, k := range keys {
						mui.Row(c).Gap(6).Children(func() {
							icon := iconCheck
							if tone == view.ToneDanger {
								icon = iconX
							}
							mui.Icon(c, icon).FontSize(14).TextColor(p.tone(tone))
							mui.Text(c, a.tr(k)).FontSize(tokens.ClientFontSize12).Wrap().Grow(1)
						})
					}
				})
			}
			list(a.tr("export.dialog.includes"), []string{"export.item.versions", "export.item.connection", "export.item.config", "export.item.account", "export.item.logs"}, view.ToneSuccess)
			list(a.tr("export.dialog.excludes"), []string{"export.item.no_passwords", "export.item.no_nodes", "export.item.no_device_key", "export.item.no_bundle"}, view.ToneDanger)
		})
		preview := reportPreview(a.snap, a.d.ClientVersion, a.d.KernelVersion, a.d.Now())
		mui.Text(c, preview).Font(mono).FontSize(tokens.ClientFontSize11).Padding(12).Radius(10).MaxHeight(180).Clip().Background(col(p.Field)).Border(1, col(p.Line))
	}, func() {
		if mui.Button(c, a.tr("export.dialog.cancel")).Clicked() {
			a.exportOpen = false
		}
		save := a.primary(a.kc(c, KeyExportSave), p, a.tr("export.dialog.save"), !a.busy["export"]).PaddingX(20)
		if save.Clicked() {
			a.saveReport()
		}
	})
}

// saveReport collects the last 7 days of logs, builds the report and
// saves it where the user chooses.
func (a *App) saveReport() {
	snap := a.snap
	now := a.d.Now()
	name := view.ReportName(now)
	var saved string
	a.do("export", func(ctx context.Context) error {
		logs, err := recentLogs(ctx, a.d.Core, snap.At.Add(-7*24*time.Hour))
		if err != nil {
			return err
		}
		data, err := buildReport(snap, logs, a.d.ClientVersion, a.d.KernelVersion, now)
		if err != nil {
			return err
		}
		saved, err = a.d.Save(name, data)
		return err
	}, func(err error) {
		switch {
		case err != nil:
			a.toast = a.T(view.ErrorText(err))
		case saved != "":
			a.exportOpen = false
			a.toast = a.trf("export.dialog.saved", "path", saved)
		}
	})
}

// recentLogs reads every log entry since from, newest first.
func recentLogs(ctx context.Context, core port.Core, from time.Time) ([]port.LogEntry, error) {
	var out []port.LogEntry
	seen := map[port.LogEntry]bool{}
	before := time.Time{}
	for {
		page, err := core.Logs(ctx, port.LogQuery{Before: before, Limit: 1000})
		if err != nil {
			return nil, err
		}
		added := 0
		for _, e := range page {
			if e.At.Before(from) {
				return out, nil
			}
			if !seen[e] {
				seen[e] = true
				out = append(out, e)
				added++
			}
		}
		if len(page) < 1000 || added == 0 {
			return out, nil
		}
		// Before is strict: ask again from just after the oldest time seen,
		// so that entries sharing it with the page's last are not skipped.
		before = page[len(page)-1].At.Add(time.Nanosecond)
	}
}

// Report is the diagnostic report (10-ui-ux 3.7). It holds the snapshot's
// state and the stored, already redacted logs: no tokens, passwords,
// credentials, node addresses or ports, device keys or bundle.
type Report struct {
	Format      string            `json:"format"`
	GeneratedAt time.Time         `json:"generated_at"`
	Client      reportVersions    `json:"client"`
	Account     reportAccount     `json:"account"`
	Connection  reportConnection  `json:"connection"`
	Diagnostics reportDiagnostics `json:"diagnostics"`
	Config      reportConfig      `json:"config"`
	Sync        reportSync        `json:"sync"`
	SystemProxy reportSystemProxy `json:"system_proxy"`
	Logs        []reportLog       `json:"logs"`
}

type reportVersions struct {
	Version string `json:"version"`
	Kernel  string `json:"kernel"`
	OS      string `json:"os"`
}

type reportAccount struct {
	Username string `json:"username,omitempty"`
	Device   string `json:"device,omitempty"`
	Status   string `json:"session"`
	Block    string `json:"block,omitempty"`
}

type reportConnection struct {
	State      string `json:"state"`
	Problem    string `json:"problem,omitempty"`
	Allocation string `json:"allocation,omitempty"`
	Egress     string `json:"egress,omitempty"`
	Expected   string `json:"expected,omitempty"`
	Matches    *bool  `json:"egress_matches,omitempty"`
}

type reportDiagnostics struct {
	Verdict   string       `json:"verdict"`
	CheckedAt *time.Time   `json:"checked_at,omitempty"`
	Items     []reportItem `json:"items"`
}

type reportItem struct {
	Kind     string `json:"kind"`
	Status   string `json:"status"`
	Critical bool   `json:"critical"`
	Observed string `json:"observed,omitempty"`
	Expected string `json:"expected,omitempty"`
	Problem  string `json:"problem,omitempty"`
}

type reportConfig struct {
	Version        int64      `json:"version"`
	Valid          bool       `json:"valid"`
	Mode           string     `json:"mode,omitempty"`
	LeaseExpiresAt *time.Time `json:"lease_expires_at,omitempty"`
	Rejected       string     `json:"rejected,omitempty"`
}

type reportSync struct {
	Offline  bool       `json:"offline"`
	Channel  string     `json:"channel"`
	LastSync *time.Time `json:"last_sync,omitempty"`
}

type reportSystemProxy struct {
	Enabled bool   `json:"enabled"`
	Status  string `json:"status"`
	Problem string `json:"problem,omitempty"`
}

type reportLog struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
}

func newReport(s port.Snapshot, client, kernel string, now time.Time) Report {
	r := Report{Format: "ainm-diagnostic-report/1", GeneratedAt: now.UTC(), Client: reportVersions{Version: client, Kernel: kernel, OS: osName()}}
	if u := s.Session.User; u != nil {
		r.Account.Username, r.Account.Device = u.Username, u.DeviceName
	}
	r.Account.Status = string(s.Session.Status)
	if b := s.Session.Blocked; b != nil {
		r.Account.Block = string(b.Kind)
	}
	c := s.Connection
	r.Connection.State = string(c.State)
	if c.Problem != nil {
		r.Connection.Problem = string(c.Problem.Code)
	}
	for _, al := range s.Config.Allocations {
		if al.ID == c.AllocationID {
			r.Connection.Allocation = al.Label
		}
	}
	if e := c.Egress; e != nil {
		m := e.Matches
		r.Connection.Egress, r.Connection.Expected, r.Connection.Matches = e.IP, e.Expected, &m
	}
	d := s.Diagnostics
	r.Diagnostics.Verdict = string(d.Verdict)
	if !d.CheckedAt.IsZero() {
		t := d.CheckedAt.UTC()
		r.Diagnostics.CheckedAt = &t
	}
	r.Diagnostics.Items = []reportItem{}
	for _, it := range d.Items {
		ri := reportItem{Kind: string(it.Kind), Status: string(it.Status), Critical: it.Critical, Observed: it.Observed, Expected: it.Expected}
		if it.Problem != nil {
			ri.Problem = string(it.Problem.Code)
		}
		r.Diagnostics.Items = append(r.Diagnostics.Items, ri)
	}
	r.Config = reportConfig{Version: s.Config.Version, Valid: s.Config.Valid, Mode: s.Config.Mode}
	if !s.Config.LeaseExpiresAt.IsZero() {
		t := s.Config.LeaseExpiresAt.UTC()
		r.Config.LeaseExpiresAt = &t
	}
	if rj := s.Config.Rejected; rj != nil {
		r.Config.Rejected = string(rj.Problem.Code)
	}
	r.Sync = reportSync{Offline: s.Sync.Offline, Channel: string(s.Sync.Channel)}
	if !s.Sync.LastSync.IsZero() {
		t := s.Sync.LastSync.UTC()
		r.Sync.LastSync = &t
	}
	r.SystemProxy = reportSystemProxy{Enabled: s.SystemProxy.Enabled, Status: string(s.SystemProxy.Status)}
	if pr := s.SystemProxy.Problem; pr != nil {
		r.SystemProxy.Problem = string(pr.Code)
	}
	r.Logs = []reportLog{}
	return r
}

// buildReport is the report file: the snapshot's state and the logs.
func buildReport(s port.Snapshot, logs []port.LogEntry, client, kernel string, now time.Time) ([]byte, error) {
	r := newReport(s, client, kernel, now)
	for _, e := range logs {
		r.Logs = append(r.Logs, reportLog{At: e.At.UTC(), Kind: string(e.Kind), Level: e.Level, Message: e.Message})
	}
	return json.MarshalIndent(r, "", "  ")
}

// reportPreview is the start of the report without logs, for the dialog.
func reportPreview(s port.Snapshot, client, kernel string, now time.Time) string {
	data, err := json.MarshalIndent(newReport(s, client, kernel, now), "", "  ")
	if err != nil {
		return ""
	}
	return string(data)
}
