package view

import (
	"fmt"
	"strings"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// Console is the main console (10-ui-ux 3.2, 3.3).
type Console struct {
	Header Header

	// The connect button: ring color and motion, label, whether it can be
	// pressed and what it does.
	Ring          Tone
	Motion        Motion
	Button        Text
	ButtonEnabled bool
	ButtonAction  Action

	// State is the state name, Duration the time connected (hh:mm:ss, ""
	// when not connected), Sub the lines under it (the second is shown as a
	// tooltip in the compact layout).
	State    Text
	Duration string
	Sub      []Text

	// Method is the method of the connection in place, shown next to the
	// state ("系统代理" or "全局接管（TUN）"); zero when there is none.
	// MethodTone is warning when it is not the one the user chose.
	Method     Text
	MethodTone Tone

	Selector Selector

	// The egress area.
	EgressCaption Text
	Egress        string
	EgressTone    Tone
	EgressNote    Text
	NoteTone      Tone

	// Latency is the delay of the allocation in use in milliseconds ("—"
	// when unknown). Rates come from Core.Traffic; RatesLive says whether
	// to show them (otherwise "—"), and RatesZero whether they are 0
	// (reconnecting: traffic stopped).
	Latency   string
	RatesLive bool
	RatesZero bool

	// The local port and system proxy row; PortHidden under TUN, which has
	// neither a local port nor a system proxy.
	Port         string
	SysProxy     Text
	SysProxyTone Tone
	EnvEnabled   bool
	PortHidden   bool

	// Steps is set while connecting (four steps); Problem for a failure or
	// an invalid configuration (not for a revoked allocation, which is a
	// banner).
	Steps   []Step
	Problem *ProblemCard

	Cards []DiagCard
}

// Header is the bar above every page but the sign-in pages.
type Header struct {
	Verdict     Text
	VerdictTone Tone
	// IP is the measured egress ("—" when not proxied); IPTone is danger
	// when it is not the expected one.
	IP     string
	IPTone Tone
	Place  Text
}

// Selector is the allocation selector under the connect button.
type Selector struct {
	Enabled bool
	// Dropdown is whether it opens (more than one allocation).
	Dropdown bool
	// Shown is the allocation shown; "" with Placeholder set when none can
	// be shown.
	Shown       string
	Name        string
	IP          string
	Place       string
	Protocol    string
	Placeholder Text
	Note        Text
	Items       []SelectorItem
}

// SelectorItem is one allocation in the dropdown.
type SelectorItem struct {
	ID       string
	Name     string
	IP       string
	Place    string
	Protocol string
	Current  bool
	// Latency in milliseconds when connected and measured, else "".
	Latency string
}

// Step is one connecting step.
type Step struct {
	Label Text
	State StepState
	// Took is the step's duration in seconds ("0.2"), for finished steps
	// whose start and end were seen; "" otherwise.
	Took string
}

// StepState is how far a step is.
type StepState string

const (
	StepDone StepState = "done"
	StepNow  StepState = "now"
	StepTodo StepState = "todo"
)

// ProblemCard replaces the right column on a failure or an invalid
// configuration.
type ProblemCard struct {
	Tone  Tone
	Title Text
	Body  Text
	Facts []Fact
	Links []BannerAction
}

// Fact is a labelled value: Value as it is, or ValueText translated.
type Fact struct {
	Label     Text
	Value     string
	ValueText Text
}

// DiagCard is one of the six check cards.
type DiagCard struct {
	Kind      port.DiagKind
	Name      Text
	Status    Text
	Tone      Tone
	Note      Text
	Clickable bool
}

// ConsoleOf builds the console for s.
func ConsoleOf(s port.Snapshot, r Recall) Console {
	c := s.Connection
	live := c.State == port.StateConnected || c.State == port.StateReconnecting
	revoked := isRevoked(s)
	v := Console{Header: HeaderOf(s), Cards: Cards(s)}

	v.Selector = selectorOf(s, revoked)
	shown := v.Selector.Shown
	var alloc *port.Allocation
	if a := allocation(s, shown); a != nil {
		alloc = a
	}

	v.State = T("conn.state." + string(c.State))
	switch c.State {
	case port.StateDisconnected:
		v.Ring, v.Motion = ToneNeutral, MotionStatic
		v.Button = T("conn.button.connect")
		v.ButtonEnabled = s.Session.Status == port.SessionSignedIn && s.Config.Valid && shown != ""
		v.ButtonAction = Action{Kind: ActConnect, Allocation: shown}
		v.Sub = []Text{T("conn.sub.will_use")}
	case port.StateConnecting:
		v.Ring, v.Motion = ToneAccent, MotionSpin
		v.Button, v.ButtonEnabled, v.ButtonAction = T("conn.button.cancel"), true, Action{Kind: ActDisconnect}
		n := stepIndex(c.Step) + 1
		v.Sub = []Text{TA("conn.sub.step", "n", n, "total", len(steps), "step", stepText(c.Step))}
		v.Steps = stepsOf(c.Step, r)
	case port.StateConnected:
		v.Ring, v.Motion = ToneSuccess, MotionGlow
		v.Button, v.ButtonEnabled, v.ButtonAction = T("conn.button.disconnect"), true, Action{Kind: ActDisconnect}
		v.Duration = Clock(since(c.Since, s.At))
	case port.StateDisconnecting:
		v.Ring, v.Motion = ToneNeutral, MotionStatic
		v.Button = T("conn.button.disconnecting")
		if s.SystemProxy.Status == port.SystemProxyApplied {
			v.Sub = []Text{T("conn.sub.restoring_proxy")}
		} else {
			v.Sub = []Text{T("conn.sub.disconnecting")}
		}
	case port.StateReconnecting:
		v.Ring, v.Motion = ToneWarning, MotionPulse
		v.Button, v.ButtonEnabled, v.ButtonAction = T("conn.button.stop_reconnect"), true, Action{Kind: ActDisconnect}
		v.Sub = []Text{TA("conn.sub.reconnecting", "n", c.Attempt, "max", c.MaxAttempts, "reason", problemOr(c.Problem)), T("conn.sub.no_auto_switch")}
	case port.StateFailed:
		v.Ring, v.Motion = ToneDanger, MotionStatic
		v.Button = T("conn.button.retry")
		v.ButtonEnabled = s.Config.Valid && shown != ""
		v.ButtonAction = Action{Kind: ActRetry, Allocation: shown}
		v.Sub = []Text{problemOr(c.Problem), T("conn.sub.no_auto_switch")}
		v.Problem = problemCard(s, ToneDanger)
	case port.StateConfigInvalid:
		if revoked {
			// 3.3: a revoked allocation is a banner; connecting waits for a choice.
			v.State = T("conn.state.disconnected")
			v.Ring, v.Motion = ToneNeutral, MotionStatic
			v.Button = T("conn.button.connect")
			v.Sub = []Text{T("conn.sub.choose_ip")}
			break
		}
		v.Ring, v.Motion = ToneWarning, MotionStatic
		v.Button, v.ButtonEnabled, v.ButtonAction = T("conn.button.refresh_config"), true, Action{Kind: ActRefreshConfig}
		v.Sub = []Text{problemOr(c.Problem)}
		v.Problem = problemCard(s, ToneWarning)
	case port.StateBlocked:
		// M4 (strict mode); the M3 core never enters it.
		v.Ring, v.Motion = ToneDanger, MotionStatic
		v.Button = T("conn.button.restore")
		v.Sub = []Text{problemOr(c.Problem)}
	default:
		v.Ring, v.Motion = ToneNeutral, MotionStatic
		v.Button = T("conn.button.connect")
	}
	busy := c.State == port.StateConnecting || c.State == port.StateDisconnecting || c.State == port.StateReconnecting
	if busy {
		v.Selector.Enabled = false
	}
	if v.Method = MethodText(s.ActiveMode); !v.Method.IsZero() {
		v.MethodTone = ToneMuted
		if fellBack(s) {
			v.MethodTone = ToneWarning
		}
	}

	// The egress area.
	expectedIP := ""
	if alloc != nil {
		expectedIP = alloc.IP.Address
	}
	switch {
	case revoked || alloc == nil && !live:
		v.EgressCaption, v.Egress, v.EgressTone = T("conn.egress.expected"), "—", ToneNeutral
		v.EgressNote, v.NoteTone = T("conn.egress.after_connect"), ToneMuted
	case c.State == port.StateConnected:
		v.EgressCaption = T("conn.egress.measured")
		switch e := c.Egress; {
		case e != nil && e.Matches:
			v.Egress, v.EgressTone = e.IP, ToneDefault
			v.EgressNote, v.NoteTone = TA("conn.egress.matches", "time", TimeOfDay(e.At)), ToneMuted
		case e != nil:
			v.Egress, v.EgressTone = e.IP, ToneDanger
			v.EgressNote, v.NoteTone = TA("conn.egress.mismatch", "expected", e.Expected), ToneDanger
		case egressUnknown(s):
			v.Egress, v.EgressTone = expectedIP, ToneMuted
			v.EgressNote, v.NoteTone = T("conn.egress.unknown"), ToneWarning
		default:
			v.Egress, v.EgressTone = expectedIP, ToneMuted
			v.EgressNote, v.NoteTone = T("conn.egress.checking"), ToneMuted
		}
	case c.State == port.StateReconnecting:
		v.EgressCaption = T("conn.egress.measured")
		switch e := c.Egress; {
		case e != nil && e.Matches:
			v.Egress, v.EgressTone, v.EgressNote, v.NoteTone = e.IP, ToneDefault, T("conn.egress.last_matched"), ToneMuted
		case e != nil:
			v.Egress, v.EgressTone, v.EgressNote, v.NoteTone = e.IP, ToneDanger, T("conn.egress.last_mismatched"), ToneDanger
		default:
			v.Egress, v.EgressTone, v.EgressNote, v.NoteTone = expectedIP, ToneMuted, T("conn.egress.checking"), ToneMuted
		}
	default:
		v.EgressCaption, v.Egress, v.EgressTone = T("conn.egress.expected"), expectedIP, ToneNeutral
		v.EgressNote, v.NoteTone = T("conn.egress.after_connect"), ToneMuted
	}

	v.Latency = "—"
	if c.State == port.StateConnected && alloc != nil && alloc.Delay != nil && alloc.Delay.OK {
		v.Latency = Millis(alloc.Delay.Value)
	}
	v.RatesLive = live
	v.RatesZero = c.State == port.StateReconnecting

	v.Port = "—"
	if p := s.LocalProxy; p != nil {
		v.Port = fmt.Sprintf("%s:%d", p.Host, p.Port)
		v.EnvEnabled = true
	}
	v.SysProxy, v.SysProxyTone = sysProxyText(s.SystemProxy)
	v.PortHidden = s.ActiveMode == port.ModeTUN
	return v
}

// HeaderOf builds the header for s.
func HeaderOf(s port.Snapshot) Header {
	h := Header{IP: "—", IPTone: ToneDefault, Place: T("shell.header.not_proxied")}
	h.Verdict, h.VerdictTone = VerdictText(s.Diagnostics.Verdict)
	c := s.Connection
	if c.State != port.StateConnected && c.State != port.StateReconnecting {
		return h
	}
	switch e := c.Egress; {
	case e == nil:
		h.Place = T("shell.header.checking")
	case !e.Matches:
		h.IP, h.IPTone, h.Place = e.IP, ToneDanger, T("shell.header.mismatch")
	default:
		h.IP = e.IP
		if a := allocation(s, c.AllocationID); a != nil {
			h.Place = TA("shell.header.place", "place", Place(a.IP))
		}
	}
	return h
}

// VerdictText maps the core's verdict (3.2); the interface never computes it.
func VerdictText(v port.Verdict) (Text, Tone) {
	switch v {
	case port.VerdictSafe:
		return T("shell.verdict.safe"), ToneSuccess
	case port.VerdictWarning:
		return T("shell.verdict.warning"), ToneWarning
	case port.VerdictDanger:
		return T("shell.verdict.danger"), ToneDanger
	}
	return T("shell.verdict.unknown"), ToneNeutral
}

// Place joins an IP's country, region and city with " · ".
func Place(ip port.IPInfo) string {
	var parts []string
	for _, p := range []*string{ip.Country, ip.Region, ip.City} {
		if p != nil && *p != "" {
			parts = append(parts, *p)
		}
	}
	return strings.Join(parts, " · ")
}

func city(ip port.IPInfo) string {
	if ip.City != nil && *ip.City != "" {
		return *ip.City
	}
	return Place(ip)
}

// selectorOf chooses the allocation to show: the one in use or being
// connected, else the selected one, else (not after a revocation) the
// default, else the first.
func selectorOf(s port.Snapshot, revoked bool) Selector {
	allocs := s.Config.Allocations
	sel := Selector{Enabled: s.Session.Status == port.SessionSignedIn && len(allocs) > 0, Dropdown: len(allocs) > 1}
	shown := s.Connection.AllocationID
	if shown == "" {
		shown = s.Config.Selected
	}
	if shown == "" && !revoked {
		shown = DefaultAllocation(s.Config)
	}
	if allocation(s, shown) == nil {
		shown = ""
	}
	for _, a := range allocs {
		it := SelectorItem{ID: a.ID, Name: a.Label, IP: a.IP.Address, Place: city(a.IP), Protocol: protocolText(a.Node), Current: a.ID == shown}
		if s.Connection.State == port.StateConnected && a.Delay != nil && a.Delay.OK {
			it.Latency = Millis(a.Delay.Value)
		}
		sel.Items = append(sel.Items, it)
	}
	switch {
	case shown != "":
		a := allocation(s, shown)
		sel.Shown, sel.Name, sel.IP, sel.Place, sel.Protocol = a.ID, a.Label, a.IP.Address, city(a.IP), protocolText(a.Node)
	case len(allocs) == 0:
		sel.Placeholder = T("conn.selector.none")
	default:
		sel.Placeholder = T("conn.selector.choose")
		sel.Note = TA("conn.selector.available", "n", len(allocs))
	}
	return sel
}

// DefaultAllocation is the allocation Connect("") uses when nothing is
// selected: the bundle's default, else its first; "" when there is none.
func DefaultAllocation(c port.ConfigState) string {
	for _, a := range c.Allocations {
		if a.IsDefault {
			return a.ID
		}
	}
	if len(c.Allocations) > 0 {
		return c.Allocations[0].ID
	}
	return ""
}

func allocation(s port.Snapshot, id string) *port.Allocation {
	if id == "" {
		return nil
	}
	for i := range s.Config.Allocations {
		if s.Config.Allocations[i].ID == id {
			return &s.Config.Allocations[i]
		}
	}
	return nil
}

func protocolText(n port.NodeInfo) string { return strings.ToUpper(n.Protocol) }

func stepIndex(st port.ConnectStep) int {
	for i, x := range steps {
		if x == st {
			return i
		}
	}
	return 0
}

func stepText(st port.ConnectStep) Text {
	if k, ok := stepKeys[string(st)]; ok {
		return T(k)
	}
	return T(stepKeys[string(port.StepValidateConfig)])
}

func stepsOf(current port.ConnectStep, r Recall) []Step {
	now := stepIndex(current)
	out := make([]Step, len(steps))
	for i, st := range steps {
		out[i] = Step{Label: stepText(st), State: StepTodo}
		switch {
		case i < now:
			out[i].State = StepDone
			start, ok1 := r.StepStarts[st]
			end, ok2 := r.StepStarts[steps[i+1]]
			if ok1 && ok2 && !end.Before(start) {
				out[i].Took = Seconds(end.Sub(start))
			}
		case i == now:
			out[i].State = StepNow
		}
	}
	return out
}

func problemOr(p *port.Problem) Text {
	if p == nil {
		return T("problem.title.none")
	}
	return ProblemTitle(*p)
}

func problemCard(s port.Snapshot, tone Tone) *ProblemCard {
	c := s.Connection
	card := &ProblemCard{Tone: tone, Title: problemOr(c.Problem), Body: T("problem.body.none")}
	if c.Problem != nil {
		card.Body = ProblemBody(*c.Problem)
	}
	if c.State == port.StateFailed {
		if c.Problem != nil {
			card.Facts = append(card.Facts, Fact{Label: T("conn.fact.code"), Value: string(c.Problem.Code)})
		}
		if !c.Since.IsZero() {
			card.Facts = append(card.Facts, Fact{Label: T("conn.fact.time"), Value: WithSeconds(c.Since)})
		}
	} else {
		if s.Config.Version > 0 {
			card.Facts = append(card.Facts, Fact{Label: T("conn.fact.config_version"), Value: fmt.Sprintf("v%d", s.Config.Version)})
		}
		if !s.Config.LeaseExpiresAt.IsZero() {
			card.Facts = append(card.Facts, Fact{Label: T("conn.fact.lease_expires"), Value: DateTime(s.Config.LeaseExpiresAt)})
		}
		if !s.Sync.LastSync.IsZero() {
			card.Facts = append(card.Facts, Fact{Label: T("conn.fact.last_sync"), Value: DateTime(s.Sync.LastSync)})
		}
	}
	card.Links = []BannerAction{{T("conn.link.diagnostics"), Action{Kind: ActShowDiagnostics}}, {T("conn.link.logs"), Action{Kind: ActShowLogs}}}
	return card
}

func egressUnknown(s port.Snapshot) bool {
	for _, it := range s.Diagnostics.Items {
		if it.Kind == port.DiagEgress && it.Problem != nil && it.Problem.Code == port.ProblemEgressUnknown {
			return true
		}
	}
	return false
}

// sysProxyText is the system proxy part of the local port row.
func sysProxyText(sp port.SystemProxyState) (Text, Tone) {
	switch sp.Status {
	case port.SystemProxyApplied:
		return T("conn.sysproxy.applied"), ToneSuccess
	case port.SystemProxyUnsupported:
		return T("conn.sysproxy.unsupported"), ToneNeutral
	case port.SystemProxyChanged:
		return T("conn.sysproxy.changed"), ToneWarning
	case port.SystemProxyFailed:
		if sp.Problem != nil && sp.Problem.Code == port.ProblemSystemProxyRestore {
			return T("conn.sysproxy.restore_failed"), ToneDanger
		}
		return T("conn.sysproxy.set_failed"), ToneWarning
	}
	return T("conn.sysproxy.off"), ToneNeutral
}

// Cards are the six check cards in their fixed order (3.2).
func Cards(s port.Snapshot) []DiagCard {
	c := s.Connection.State
	live := c == port.StateConnected || c == port.StateReconnecting
	out := make([]DiagCard, 0, len(diagKinds))
	for _, kind := range diagKinds {
		it, ok := diagItem(s, kind)
		if !ok {
			it = port.DiagItem{Kind: kind, Status: port.DiagUnknown}
			if kind == port.DiagWebRTC || kind == port.DiagTimezone {
				it.Status = port.DiagComingSoon
			}
		}
		card := DiagCard{Kind: kind, Name: T(diagNameKeys[string(kind)]), Clickable: true}
		switch {
		case it.Status == port.DiagComingSoon:
			card.Status, card.Tone, card.Note, card.Clickable = T("diag.status.coming_soon"), ToneMuted, T("diag.note.coming_soon"), false
		case s.Diagnostics.Running:
			card.Status, card.Tone, card.Note = T("diag.status.running"), ToneAccent, T("diag.note.running")
		case it.Status == port.DiagPass:
			card.Status, card.Tone, card.Note = T("diag.status.pass"), ToneSuccess, passNote(kind)
		case it.Status == port.DiagFail:
			card.Status, card.Tone, card.Note = T("diag.status.fail"), ToneDanger, problemOr(it.Problem)
			if kind == port.DiagEgress && it.Observed != "" {
				card.Note = TA("diag.fail.egress", "observed", it.Observed)
			}
		default:
			card.Status, card.Tone = T("diag.status.unknown"), ToneNeutral
			switch {
			case c == port.StateConnecting:
				card.Note = T("diag.note.after_connect_auto")
			case !live:
				card.Note = T("diag.note.after_connect")
			case it.Problem != nil:
				card.Note = ProblemTitle(*it.Problem)
			default:
				card.Note = T("diag.note.not_run")
			}
		}
		out = append(out, card)
	}
	return out
}

func diagItem(s port.Snapshot, kind port.DiagKind) (port.DiagItem, bool) {
	for _, it := range s.Diagnostics.Items {
		if it.Kind == kind {
			return it, true
		}
	}
	return port.DiagItem{}, false
}

// passNote is a passed check's note; a check without one of its own (not
// in M3) gets the generic note.
func passNote(kind port.DiagKind) Text {
	if k, ok := diagNoteKeys[string(kind)]; ok {
		return T(k)
	}
	return T("diag.pass.generic")
}
