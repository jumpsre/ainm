package diagnostics

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/mihomo"
)

// Request describes one run against a stable selection. EgressURL comes
// from /probe/config and ExpectedIP from that allocation's ip.address.
type Request struct {
	Profile                          Profile
	EgressURL, ExpectedIP, ProbeHost string
	AllowIPv6                        bool // signed policy, independently of the applied profile
	Critical                         []port.DiagKind
	TTL                              time.Duration // zero uses the default ten minutes
}

// Run reads the supplied manager and timestamps results with clock.
func Run(ctx context.Context, clock port.Clock, m *mihomo.Manager, r Request) port.DiagnosticsState {
	var s port.DiagnosticsState
	record := func(item port.DiagItem) {
		item.CheckedAt = clock.Now()
		item.Critical = slices.Contains(r.Critical, item.Kind)
		s.Items = append(s.Items, item)
	}
	record(egress(ctx, m, r))
	record(dns(ctx, m, r))
	record(ipv6(ctx, m, r))
	record(direct(ctx, m, r.Profile))
	for _, kind := range []port.DiagKind{port.DiagWebRTC, port.DiagTimezone} {
		record(port.DiagItem{Kind: kind, Status: port.DiagComingSoon, Source: "client capabilities"})
	}
	s.CheckedAt = clock.Now()
	if r.TTL == 0 {
		r.TTL = 10 * time.Minute
	}
	s.ExpiresAt = s.CheckedAt.Add(r.TTL)
	return At(s, s.CheckedAt)
}

// At evaluates a stored run at the snapshot time, preserving its evidence.
func At(state port.DiagnosticsState, at time.Time) port.DiagnosticsState {
	state.Verdict = port.VerdictUnknown
	if state.CheckedAt.IsZero() || len(state.Items) == 0 {
		return state
	}
	if !at.Before(state.ExpiresAt) {
		state.Items = slices.Clone(state.Items)
		for i, item := range state.Items {
			if item.Status != port.DiagComingSoon {
				state.Items[i] = problem(item, port.DiagUnknown, port.ProblemDiagUnavailable, "result expired")
			}
		}
		return state
	}
	state.Verdict = port.VerdictSafe
	for _, item := range state.Items {
		switch {
		case item.Critical && item.Status == port.DiagFail:
			state.Verdict = port.VerdictDanger
			return state
		case item.Status == port.DiagFail || (item.Critical && item.Status == port.DiagUnknown):
			state.Verdict = port.VerdictWarning
		}
	}
	return state
}

func problem(i port.DiagItem, status port.DiagStatus, code port.ProblemCode, detail string) port.DiagItem {
	i.Status = status
	i.Problem = &port.Problem{Code: code, Detail: detail}
	return i
}

const testName = "diagnostics.ainm.test"

// The pinned kernel's default fake-ip-range is 198.18.0.1/16.
var fakeRange = netip.MustParsePrefix("198.18.0.0/16")

func addresses(ips []netip.Addr) string {
	var out []string
	for _, ip := range ips {
		out = append(out, ip.String())
	}
	return strings.Join(out, ", ")
}

func dns(ctx context.Context, m *mihomo.Manager, r Request) port.DiagItem {
	i := port.DiagItem{Kind: port.DiagDNS, Source: "kernel DNS (A)", Expected: "fake-ip address"}
	if r.Profile.dnsMode != "fake-ip" || m == nil {
		return problem(i, port.DiagUnknown, port.ProblemDiagUnavailable, "fake-ip resolver unavailable")
	}
	ips, err := m.QueryDNS(ctx, testName, "A")
	if err != nil || len(ips) == 0 {
		return problem(i, port.DiagUnknown, port.ProblemDiagUnavailable, "no A answer")
	}
	i.Observed = addresses(ips)
	for _, ip := range ips {
		if !fakeRange.Contains(ip) {
			return problem(i, port.DiagFail, port.ProblemDNSNotProxied, "")
		}
	}
	i.Status = port.DiagPass
	return i
}

func ipv6(ctx context.Context, m *mihomo.Manager, r Request) port.DiagItem {
	i := port.DiagItem{Kind: port.DiagIPv6, Source: "policy"}
	if r.AllowIPv6 {
		i.Status = port.DiagPass
		i.Observed = "IPv6 enabled by policy"
		return i
	}
	i.Expected = "IPv6 disabled and no AAAA answers"
	i.Source = "generated configuration and kernel DNS (AAAA)"
	if r.Profile.mode == "" {
		return problem(i, port.DiagUnknown, port.ProblemDiagUnavailable, "configuration unavailable")
	}
	enabled := r.Profile.ipv6 || r.Profile.dnsIPv6
	i.Observed = fmt.Sprintf("ipv6=%t, dns.ipv6=%t", r.Profile.ipv6, r.Profile.dnsIPv6)
	if m != nil {
		ips, err := m.QueryDNS(ctx, testName, "AAAA")
		if err == nil {
			if len(ips) > 0 {
				i.Observed += ", AAAA: " + addresses(ips)
				return problem(i, port.DiagFail, port.ProblemIPv6Exposed, "")
			}
			i.Observed += ", no AAAA answers"
			if !enabled {
				i.Status = port.DiagPass
				return i
			}
		}
	}
	if enabled {
		return problem(i, port.DiagFail, port.ProblemIPv6Exposed, "configuration enables IPv6")
	}
	return problem(i, port.DiagUnknown, port.ProblemDiagUnavailable, "AAAA query unavailable")
}

func direct(ctx context.Context, m *mihomo.Manager, p Profile) port.DiagItem {
	i := port.DiagItem{Kind: port.DiagDirect, Expected: "0 unexpected DIRECT connections", Source: "kernel connections and generated rules"}
	if p.mode == "direct" {
		i.Observed = "direct mode"
		return problem(i, port.DiagFail, port.ProblemUnexpectedDirect, "")
	}
	if m == nil || p.mode == "" {
		return problem(i, port.DiagUnknown, port.ProblemDiagUnavailable, "kernel or configuration unavailable")
	}
	conns, err := m.Connections(ctx)
	if err != nil {
		return problem(i, port.DiagUnknown, port.ProblemDiagUnavailable, "cannot read active connections")
	}
	count := 0
	for _, c := range conns {
		if p.Unexpected(c) {
			count++
		}
	}
	i.Observed = fmt.Sprintf("%d unexpected DIRECT connections", count)
	if count > 0 {
		return problem(i, port.DiagFail, port.ProblemUnexpectedDirect, "")
	}
	i.Status = port.DiagPass
	return i
}
