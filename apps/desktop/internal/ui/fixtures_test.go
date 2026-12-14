package ui

import (
	"strings"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

var t0 = time.Date(2026, 12, 5, 14, 32, 0, 0, time.UTC)

func sp(s string) *string { return &s }
func ip(n int) *int       { return &n }

// The fixtures are example data in the documentation ranges, as the design
// drafts use.
func fixtureAllocs() []port.Allocation {
	return []port.Allocation{
		{ID: "a1", Label: "美西住宅专线 01", IsDefault: true, IP: port.IPInfo{Address: "203.0.113.10", Version: 4, Country: sp("美国"), Region: sp("加利福尼亚"), City: sp("洛杉矶"), ASN: ip(64500), ISP: sp("示例网络"), Type: "residential"},
			Node: port.NodeInfo{ID: "n1", Name: "sentinel-node-name", Protocol: "vless", Network: "tcp", Security: "reality"}, Delay: &port.Delay{Value: 86 * time.Millisecond, OK: true, At: t0}},
		{ID: "a2", Label: "东京机房 02", IP: port.IPInfo{Address: "198.51.100.44", Version: 4, Country: sp("日本"), City: sp("东京"), ASN: ip(64501), Type: "datacenter"},
			Node: port.NodeInfo{ID: "n2", Protocol: "trojan", Network: "tcp", Security: "tls"}},
	}
}

func signedIn(state port.ConnectionState) port.Snapshot {
	email := "demo@example.com"
	exp := t0.Add(207 * 24 * time.Hour)
	s := port.Snapshot{
		At: t0, RememberAvailable: true,
		Server: port.ServerState{BaseURL: "https://sentinel-server.example", BuiltIn: true, Trust: port.TrustTrusted,
			Trusted: []port.ServerKey{{KID: "k-2026-12", Fingerprint: strings.Repeat("3f9a21c4", 8)}}},
		Session: port.SessionState{Status: port.SessionSignedIn, Remembered: true, DeviceID: "sentinel-device-id",
			User: &port.User{ID: "u1", Username: "demo-user", DisplayName: "示例用户", Email: &email, ExpiresAt: &exp, DeviceName: "demo-laptop", DeviceCount: 2, DeviceLimit: 3}},
		Config:      port.ConfigState{Version: 42, Valid: true, Mode: "rule", Allocations: fixtureAllocs(), Selected: "a1", IssuedAt: t0.Add(-time.Hour), LeaseExpiresAt: t0.Add(23 * time.Hour)},
		Connection:  port.ConnectionStatus{State: state, Since: t0.Add(-42*time.Minute - 17*time.Second)},
		Sync:        port.SyncState{Channel: port.ChannelEvents, LastSync: t0.Add(-time.Minute)},
		Diagnostics: port.DiagnosticsState{Verdict: port.VerdictUnknown, Items: comingSoon()},
		SystemProxy: port.SystemProxyState{Enabled: true, Status: port.SystemProxyOff},
	}
	c := &s.Connection
	switch state {
	case port.StateConnecting:
		c.Step, c.AllocationID = port.StepStartKernel, "a1"
	case port.StateConnected, port.StateReconnecting:
		c.AllocationID = "a1"
		c.Egress = &port.Egress{IP: "203.0.113.10", Expected: "203.0.113.10", Matches: true, At: t0}
		s.LocalProxy = &port.LocalProxy{Host: "127.0.0.1", Port: 7890}
		s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyApplied, Address: "127.0.0.1:7890"}
		s.Diagnostics = passing()
		if state == port.StateReconnecting {
			c.Attempt, c.MaxAttempts, c.Problem = 3, 5, &port.Problem{Code: port.ProblemKernelExited}
			s.Diagnostics.Verdict = port.VerdictWarning
		}
	case port.StateDisconnecting:
		s.SystemProxy.Status = port.SystemProxyApplied
	case port.StateFailed:
		c.Problem = &port.Problem{Code: port.ProblemNodeUnreachable}
	case port.StateConfigInvalid:
		c.Problem = &port.Problem{Code: port.ProblemLeaseExpired}
		s.Config.Valid, s.Config.Selected = false, ""
		s.Sync.LastSync = t0.Add(-25 * time.Hour)
	}
	return s
}

func comingSoon() []port.DiagItem {
	return []port.DiagItem{{Kind: port.DiagEgress, Status: port.DiagUnknown, Critical: true}, {Kind: port.DiagDNS, Status: port.DiagUnknown, Critical: true},
		{Kind: port.DiagIPv6, Status: port.DiagUnknown}, {Kind: port.DiagDirect, Status: port.DiagUnknown},
		{Kind: port.DiagWebRTC, Status: port.DiagComingSoon}, {Kind: port.DiagTimezone, Status: port.DiagComingSoon}}
}

func passing() port.DiagnosticsState {
	return port.DiagnosticsState{Verdict: port.VerdictSafe, CheckedAt: t0.Add(-3 * time.Minute), ExpiresAt: t0.Add(7 * time.Minute), Items: []port.DiagItem{
		{Kind: port.DiagEgress, Status: port.DiagPass, Critical: true, Expected: "203.0.113.10", Observed: "203.0.113.10", Source: "https://probe.example.com/egress", CheckedAt: t0.Add(-3 * time.Minute)},
		{Kind: port.DiagDNS, Status: port.DiagPass, Critical: true, Source: "kernel", CheckedAt: t0.Add(-3 * time.Minute)},
		{Kind: port.DiagIPv6, Status: port.DiagPass, CheckedAt: t0.Add(-3 * time.Minute)},
		{Kind: port.DiagDirect, Status: port.DiagPass, Source: "kernel", CheckedAt: t0.Add(-3 * time.Minute)},
		{Kind: port.DiagWebRTC, Status: port.DiagComingSoon}, {Kind: port.DiagTimezone, Status: port.DiagComingSoon},
	}}
}

// withHelper is s with the helper service in a state and a connection
// method chosen (M4b).
func withHelper(s port.Snapshot, state port.HelperStatus, chosen port.ConnectionMode) port.Snapshot {
	s.ConnectionMode, s.Helper = chosen, port.HelperState{State: state}
	switch state {
	case port.HelperReady:
		s.Helper.Version = "0.4.0"
	case port.HelperOutdated:
		s.Helper.Version = "0.3.9"
	}
	return s
}

// tunConnected is a client connected with TUN: no local port and no
// system proxy.
func tunConnected() port.Snapshot {
	s := withHelper(signedIn(port.StateConnected), port.HelperReady, port.ModeTUN)
	s.ActiveMode, s.LocalProxy = port.ModeTUN, nil
	s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyOff}
	return s
}

// fellBack is a client that chose TUN and was connected with the system
// proxy, because the helper was not ready.
func fellBack(state port.HelperStatus) port.Snapshot {
	s := withHelper(signedIn(port.StateConnected), state, port.ModeTUN)
	s.ActiveMode = port.ModeSystemProxy
	s.Helper.Problem = &port.Problem{Code: port.ProblemHelperUnavailable}
	return s
}

func signedOut() port.Snapshot {
	return port.Snapshot{At: t0, RememberAvailable: true,
		Server:      port.ServerState{BaseURL: "https://ainm.invalid", BuiltIn: true, Trust: port.TrustTrusted},
		Session:     port.SessionState{Status: port.SessionSignedOut},
		SystemProxy: port.SystemProxyState{Enabled: true, Status: port.SystemProxyOff},
	}
}
