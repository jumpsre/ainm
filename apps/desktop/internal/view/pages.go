package view

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// Switch is the confirmation before SelectAllocation (10-ui-ux 3.2).
type Switch struct {
	// Live: connected or reconnecting (the switch interrupts connections).
	Live    bool
	Title   Text
	Message Text
	Confirm Text
	Facts   []Fact
	// Target is the allocation to pass to SelectAllocation.
	Target string
}

// SwitchOf builds the dialog for switching to target; nil when target is
// not an allocation of the bundle.
func SwitchOf(s port.Snapshot, target string) *Switch {
	to := allocation(s, target)
	if to == nil {
		return nil
	}
	c := s.Connection
	v := &Switch{Target: target, Live: c.State == port.StateConnected || c.State == port.StateReconnecting}
	if v.Live {
		from := ""
		if a := allocation(s, c.AllocationID); a != nil {
			from = a.Label
		}
		v.Title, v.Confirm = T("switch.live.title"), T("switch.live.confirm")
		v.Message = TA("switch.live.message", "from", from, "to", to.Label)
	} else {
		v.Title, v.Confirm = T("switch.idle.title"), T("switch.idle.confirm")
		v.Message = TA("switch.idle.message", "to", to.Label)
	}
	ip := to.IP
	v.Facts = append(v.Facts,
		Fact{Label: T("switch.fact.ip"), ValueText: TA("switch.fact.ip_value", "ip", ip.Address, "version", ip.Version)},
		Fact{Label: T("switch.fact.place"), Value: Place(ip)},
	)
	asn := ""
	switch {
	case ip.ASN != nil && ip.ISP != nil:
		asn = fmt.Sprintf("AS%d · %s", *ip.ASN, *ip.ISP)
	case ip.ASN != nil:
		asn = fmt.Sprintf("AS%d", *ip.ASN)
	case ip.ISP != nil:
		asn = *ip.ISP
	}
	v.Facts = append(v.Facts, Fact{Label: T("switch.fact.asn"), Value: asn}, Fact{Label: T("switch.fact.type"), ValueText: ipTypeText(ip.Type)})
	n := to.Node
	v.Facts = append(v.Facts, Fact{Label: T("switch.fact.protocol"), Value: strings.ToUpper(n.Protocol) + " · " + strings.ToUpper(n.Network) + " · " + strings.ToUpper(n.Security)})
	if to.ExpiresAt != nil {
		v.Facts = append(v.Facts, Fact{Label: T("switch.fact.expires"), Value: Date(*to.ExpiresAt)})
	} else {
		v.Facts = append(v.Facts, Fact{Label: T("switch.fact.expires"), ValueText: T("switch.fact.no_expiry")})
	}
	return v
}

// EnvVar is one proxy environment variable for command line tools.
type EnvVar struct{ Name, Value string }

// ProxyEnv is the variables for the local port, in the order of 3.2
// (HTTPS, HTTP, ALL, NO_PROXY); nil without a local port.
func ProxyEnv(p *port.LocalProxy) []EnvVar {
	if p == nil {
		return nil
	}
	hp := net.JoinHostPort(p.Host, fmt.Sprint(p.Port))
	return []EnvVar{
		{"HTTPS_PROXY", "http://" + hp},
		{"HTTP_PROXY", "http://" + hp},
		{"ALL_PROXY", "socks5://" + hp},
		{"NO_PROXY", "localhost,127.0.0.1,::1"},
	}
}

// ShellPOSIX renders the variables for sh, bash and zsh.
func ShellPOSIX(vars []EnvVar) string {
	var b strings.Builder
	for _, v := range vars {
		fmt.Fprintf(&b, "export %s=\"%s\"\n", v.Name, v.Value)
	}
	return b.String()
}

// ShellPowerShell renders the variables for Windows PowerShell.
func ShellPowerShell(vars []EnvVar) string {
	var b strings.Builder
	for _, v := range vars {
		fmt.Fprintf(&b, "$env:%s=\"%s\"\n", v.Name, v.Value)
	}
	return b.String()
}

// Diagnostics is the diagnostics page (3.5).
type Diagnostics struct {
	Verdict     Text
	VerdictTone Tone
	// Checked is "检测于 … · 有效至 …（还剩 …）"; zero when never run.
	Checked   Text
	CanRerun  bool
	RerunNote Text
	Running   bool
	Items     []DiagDetail
}

// DiagDetail is one check of the list and its detail.
type DiagDetail struct {
	Card     DiagCard
	Critical bool
	Observed string
	Expected string
	Source   string
	Checked  string
	Body     Text
}

// DiagnosticsOf builds the diagnostics page.
func DiagnosticsOf(s port.Snapshot) Diagnostics {
	d := s.Diagnostics
	v := Diagnostics{Running: d.Running}
	v.Verdict, v.VerdictTone = VerdictText(d.Verdict)
	if !d.CheckedAt.IsZero() {
		v.Checked = TA("diag.page.checked", "at", WithSeconds(d.CheckedAt), "until", TimeOfDay(d.ExpiresAt), "left", Remaining(d.ExpiresAt, s.At))
	}
	live := s.Connection.State == port.StateConnected || s.Connection.State == port.StateReconnecting
	v.CanRerun = live && !d.Running
	if !live {
		v.RerunNote = T("diag.page.connect_first")
	}
	for _, card := range Cards(s) {
		it, _ := diagItem(s, card.Kind)
		det := DiagDetail{Card: card, Critical: it.Critical, Observed: it.Observed, Expected: it.Expected, Source: it.Source}
		if !it.CheckedAt.IsZero() {
			det.Checked = WithSeconds(it.CheckedAt)
		}
		switch {
		case it.Status == port.DiagComingSoon || card.Kind == port.DiagWebRTC && it.Kind == "" || card.Kind == port.DiagTimezone && it.Kind == "":
			det.Body = T("diag.detail.coming_soon")
		case it.Problem != nil:
			det.Body = ProblemBody(*it.Problem)
		case it.Status == port.DiagPass:
			det.Body = passNote(card.Kind)
		default:
			det.Body = T("diag.note.not_run")
		}
		v.Items = append(v.Items, det)
	}
	return v
}

// Outbound is how a connection leaves (3.6).
type Outbound string

const (
	OutProxy      Outbound = "proxy"
	OutUnexpected Outbound = "direct_unexpected"
	OutServer     Outbound = "direct_server"
	OutLAN        Outbound = "direct_lan"
	OutPolicy     Outbound = "direct_policy"
)

// Classify says how a connection leaves, by 3.6's rules. serverURL is
// Snapshot.Server.BaseURL.
func Classify(c port.Connection, serverURL string) Outbound {
	direct := len(c.Chain) == 0
	for _, x := range c.Chain {
		if strings.EqualFold(x, "DIRECT") {
			direct = true
		}
	}
	switch {
	case c.Unexpected:
		return OutUnexpected
	case !direct:
		return OutProxy
	case serverHost(serverURL) != "" && strings.EqualFold(c.Host, serverHost(serverURL)):
		return OutServer
	case private(c.Host) || private(c.Destination) || (strings.EqualFold(c.Rule, "IP-CIDR") || strings.EqualFold(c.Rule, "IP-CIDR6")) && privatePrefix(c.RulePayload):
		return OutLAN
	}
	return OutPolicy
}

// OutboundText is the outbound column: the node name through the proxy,
// else the direct category.
func OutboundText(o Outbound, node string) Text {
	if o == OutProxy {
		return TA("traffic.out.proxy", "node", node)
	}
	return T("traffic.out." + string(o))
}

func serverHost(u string) string {
	h := hostOf(u)
	if host, _, err := net.SplitHostPort(h); err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.Trim(h, "[]")
}

func private(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && (a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast())
}

func privatePrefix(payload string) bool {
	p, err := netip.ParsePrefix(strings.TrimSpace(strings.Split(payload, ",")[0]))
	return err == nil && (p.Addr().IsPrivate() || p.Addr().IsLoopback() || p.Addr().IsLinkLocalUnicast())
}

// Totals accumulates the traffic of one connection from Core.Traffic's
// rates: an approximation (samples may be dropped; a gap longer than 5
// seconds counts as 5).
type Totals struct {
	Of       time.Time // the connection's ConnectionStatus.Since
	Up, Down float64
	Last     time.Time
}

// Add returns the totals after a sample of the connection started at of.
func (t Totals) Add(of time.Time, sample port.TrafficSample) Totals {
	if !t.Of.Equal(of) {
		t = Totals{Of: of}
	}
	if !t.Last.IsZero() && sample.At.After(t.Last) {
		dt := sample.At.Sub(t.Last)
		if dt > 5*time.Second {
			dt = 5 * time.Second
		}
		t.Up += float64(sample.Upload) * dt.Seconds()
		t.Down += float64(sample.Download) * dt.Seconds()
	}
	if sample.At.After(t.Last) {
		t.Last = sample.At
	}
	return t
}

// LevelFilter is the logs page's level filter (3.7).
type LevelFilter string

const (
	LevelAll     LevelFilter = "all"
	LevelWarning LevelFilter = "warning"
	LevelError   LevelFilter = "error"
)

// FilterLogs keeps the entries the filter shows; debug only under "all".
func FilterLogs(entries []port.LogEntry, f LevelFilter) []port.LogEntry {
	var out []port.LogEntry
	for _, e := range entries {
		switch f {
		case LevelWarning:
			if e.Level != "warning" && e.Level != "error" {
				continue
			}
		case LevelError:
			if e.Level != "error" {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

// LevelText and LevelTone are a log entry's level badge.
func LevelText(level string) (Text, Tone) {
	switch level {
	case "error":
		return T("logs.level.error"), ToneDanger
	case "warning":
		return T("logs.level.warning"), ToneWarning
	case "debug":
		return T("logs.level.debug"), ToneMuted
	}
	return T("logs.level.info"), ToneAccent
}

// ReportName is the default file name of a diagnostic report.
func ReportName(at time.Time) string {
	return "ainm-report-" + at.Local().Format("20060102-1504") + ".json"
}

// ServiceAction is what the helper service row offers (3.8).
type ServiceAction string

const (
	ServiceNone ServiceAction = ""
	// ServiceInstall and ServiceUpdate: InstallHelper.
	ServiceInstall ServiceAction = "install"
	ServiceUpdate  ServiceAction = "update"
	// ServiceRemove: UninstallHelper, after a confirmation.
	ServiceRemove ServiceAction = "remove"
)

// MethodChoice is what choosing a connection method does (3.8).
type MethodChoice string

const (
	// MethodKeep: no call (it is the choice already, or TUN where this
	// system has no helper).
	MethodKeep MethodChoice = ""
	// MethodSet: SetConnectionMode.
	MethodSet MethodChoice = "set"
	// MethodInstall: no call yet; open the install dialog, whose confirm
	// button calls InstallHelper and then SetConnectionMode(ModeTUN).
	// Cancelling leaves the choice as it was.
	MethodInstall MethodChoice = "install"
)

// ChooseMethod says what choosing mode does in s.
func ChooseMethod(s port.Snapshot, mode port.ConnectionMode) MethodChoice {
	switch {
	case mode == method(s):
		return MethodKeep
	case mode != port.ModeTUN:
		return MethodSet
	case s.Helper.State == port.HelperNotInstalled:
		return MethodInstall
	case s.Helper.State == port.HelperReady || s.Helper.State == port.HelperOutdated || s.Helper.State == port.HelperUnavailable:
		return MethodSet
	}
	return MethodKeep
}

// method is the chosen connection method; the system proxy until TUN is
// chosen.
func method(s port.Snapshot) port.ConnectionMode {
	if s.ConnectionMode == port.ModeTUN {
		return port.ModeTUN
	}
	return port.ModeSystemProxy
}

// Settings are the values of the settings page (3.8) that come from the
// snapshot.
type Settings struct {
	// General.
	ProxyEnabled   bool
	ProxyCanChange bool
	ProxyNow       Text
	ProxyNowTone   Tone
	Mode           Text
	// The connection method (M4b). Method is the user's choice; TUNNote
	// says why TUN cannot be chosen (zero when it can), MethodNote what a
	// change does to the connection in place, and DNSNote that lookups stay
	// outside the tunnel (a computer with several users, plan decision 7).
	Method     port.ConnectionMode
	TUNEnabled bool
	TUNNote    Text
	MethodNote Text
	DNSNote    Text
	// The helper service row: its state, what the row offers, and why the
	// latest installation, removal or TUN connection failed (zero when
	// none did), with a link to the logs when ServiceLogs.
	Service            Text
	ServiceTone        Tone
	ServiceAction      ServiceAction
	ServiceProblem     Text
	ServiceProblemTone Tone
	ServiceLogs        bool
	// Account.
	Username     string
	DisplayName  string
	Email        string
	ServiceUntil Text
	Device       Text
	Remembered   Text
	// Server.
	ServerURL     string
	ServerBuiltIn bool
	Trust         Text
	Fingerprints  []string
	SyncChannel   Text
	LastSync      Text
	ConfigVersion string
	LeaseUntil    string
	Rejected      Text
}

// SettingsOf builds the settings values.
func SettingsOf(s port.Snapshot) Settings {
	sp := s.SystemProxy
	v := Settings{ProxyEnabled: sp.Enabled, ProxyCanChange: sp.Status != port.SystemProxyUnsupported}
	switch sp.Status {
	case port.SystemProxyApplied:
		v.ProxyNow, v.ProxyNowTone = TA("settings.general.proxy_applied", "address", sp.Address), ToneSuccess
	case port.SystemProxyUnsupported:
		detail := ""
		if sp.Problem != nil {
			detail = sp.Problem.Detail
		}
		v.ProxyNow, v.ProxyNowTone = TA("settings.general.proxy_unsupported", "desktop", detail), ToneNeutral
	default:
		v.ProxyNow, v.ProxyNowTone = sysProxyText(sp)
	}
	v.Mode = ModeText(s.Config.Mode)

	h := s.Helper
	v.Method = method(s)
	v.Service, v.ServiceTone = T(helperKeys[string(port.HelperUnsupported)]), ToneNeutral
	if k, ok := helperKeys[string(h.State)]; ok {
		v.Service = TA(k, "version", strings.TrimPrefix(h.Version, "v"))
	}
	switch h.State {
	case port.HelperReady:
		v.TUNEnabled, v.ServiceTone, v.ServiceAction = true, ToneSuccess, ServiceRemove
	case port.HelperNotInstalled:
		v.TUNEnabled = true
		// Choosing TUN installs it; once TUN is the choice, only the row can.
		if v.Method == port.ModeTUN {
			v.ServiceAction = ServiceInstall
		}
	case port.HelperOutdated:
		v.TUNEnabled, v.ServiceTone, v.ServiceAction = true, ToneWarning, ServiceUpdate
	case port.HelperUnavailable:
		v.TUNEnabled, v.ServiceTone, v.ServiceAction = true, ToneWarning, ServiceRemove
	default:
		v.TUNNote = T("settings.method.tun_unsupported")
	}
	if c := s.Connection.State; c == port.StateConnecting || c == port.StateConnected || c == port.StateReconnecting {
		v.MethodNote = T("settings.method.live_note")
	}
	if it, ok := diagItem(s, port.DiagDNS); ok && s.ActiveMode == port.ModeTUN && it.Status == port.DiagFail && it.Problem != nil && it.Problem.Code == port.ProblemDNSNotProxied {
		v.DNSNote = T("settings.method.dns_note")
	}
	if p := h.Problem; p != nil {
		v.ServiceProblem, v.ServiceProblemTone, v.ServiceLogs = ProblemBody(*p), ToneDanger, true
		if p.Code == port.ProblemHelperUnavailable {
			v.ServiceProblemTone, v.ServiceLogs = ToneWarning, false
		}
	}

	if u := s.Session.User; u != nil {
		v.Username, v.DisplayName = u.Username, u.DisplayName
		if u.Email != nil {
			v.Email = *u.Email
		}
		if u.ExpiresAt != nil {
			v.ServiceUntil = TA("settings.account.until", "date", Date(*u.ExpiresAt), "left", Remaining(*u.ExpiresAt, s.At))
		} else {
			v.ServiceUntil = T("settings.account.no_expiry")
		}
		v.Device = TA("settings.account.device", "name", u.DeviceName, "used", u.DeviceCount, "limit", u.DeviceLimit)
	}
	if s.Session.Remembered {
		v.Remembered = T("settings.account.remembered")
	} else if !s.RememberAvailable {
		v.Remembered = T("settings.account.no_store")
	} else {
		v.Remembered = T("settings.account.not_remembered")
	}

	v.ServerURL, v.ServerBuiltIn = s.Server.BaseURL, s.Server.BuiltIn
	v.Trust = T("settings.server.trust_" + string(s.Server.Trust))
	for _, k := range s.Server.Trusted {
		lines := FingerprintLines(k.Fingerprint)
		v.Fingerprints = append(v.Fingerprints, k.KID+"  "+lines[0]+" "+lines[1])
	}
	switch s.Sync.Channel {
	case port.ChannelEvents:
		v.SyncChannel = T("settings.server.sync_events")
	case port.ChannelPolling:
		v.SyncChannel = T("settings.server.sync_polling")
	default:
		v.SyncChannel = T("settings.server.sync_none")
	}
	if !s.Sync.LastSync.IsZero() {
		v.LastSync = TA("settings.server.last_sync", "at", DateTime(s.Sync.LastSync), "ago", Ago(s.Sync.LastSync, s.At))
	}
	if s.Config.Version > 0 {
		v.ConfigVersion = fmt.Sprintf("v%d", s.Config.Version)
	}
	if !s.Config.LeaseExpiresAt.IsZero() {
		v.LeaseUntil = DateTime(s.Config.LeaseExpiresAt)
	}
	if r := s.Config.Rejected; r != nil {
		v.Rejected = TA("settings.server.rejected", "reason", ProblemTitle(r.Problem), "at", DateTime(r.At))
	}
	return v
}
