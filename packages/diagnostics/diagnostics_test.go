package diagnostics

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/mihomo"
)

type testClock struct{ at time.Time }

func (c *testClock) Now() time.Time                  { return c.at }
func (*testClock) NewTimer(time.Duration) port.Timer { panic("unexpected timer") }

func requireItem(t *testing.T, i port.DiagItem, status port.DiagStatus, code port.ProblemCode) {
	t.Helper()
	if i.Status != status || (code == "" && i.Problem != nil) || (code != "" && (i.Problem == nil || i.Problem.Code != code)) {
		t.Fatalf("%s = %+v (%+v), want %s %s", i.Kind, i, i.Problem, status, code)
	}
}

func TestLifetime(t *testing.T) {
	clock := &testClock{time.Unix(5000, 0)}
	r := Request{Critical: []port.DiagKind{port.DiagDNS, port.DiagWebRTC, port.DiagTimezone}, AllowIPv6: true}
	s := Run(context.Background(), clock, nil, r)
	if s.CheckedAt != clock.Now() || s.ExpiresAt != clock.Now().Add(600*time.Second) || s.Verdict != port.VerdictWarning {
		t.Fatal(s)
	}
	kinds := []port.DiagKind{port.DiagEgress, port.DiagDNS, port.DiagIPv6, port.DiagDirect, port.DiagWebRTC, port.DiagTimezone}
	if len(s.Items) != len(kinds) {
		t.Fatal(s.Items)
	}
	for n, i := range s.Items {
		if i.Kind != kinds[n] || i.Critical != slices.Contains(r.Critical, i.Kind) || i.Source == "" || i.CheckedAt != clock.Now() {
			t.Fatal(i)
		}
	}
	requireItem(t, s.Items[4], port.DiagComingSoon, "")
	requireItem(t, s.Items[5], port.DiagComingSoon, "")
	clock.at = s.ExpiresAt.Add(-time.Nanosecond)
	if At(s, clock.Now()).Verdict != port.VerdictWarning {
		t.Fatal("expired early")
	}
	clock.at = s.ExpiresAt
	expired := At(s, clock.Now())
	if expired.Verdict != port.VerdictUnknown || s.Items[2].Status != port.DiagPass {
		t.Fatal(expired)
	}
	for n, i := range expired.Items {
		if i.Source != s.Items[n].Source || i.CheckedAt != s.Items[n].CheckedAt || i.Observed != s.Items[n].Observed {
			t.Fatal("lost evidence", i)
		}
		if n < 4 {
			requireItem(t, i, port.DiagUnknown, port.ProblemDiagUnavailable)
		} else {
			requireItem(t, i, port.DiagComingSoon, "")
		}
	}
	if At(port.DiagnosticsState{}, clock.Now()).Verdict != port.VerdictUnknown {
		t.Fatal("empty verdict")
	}
}

func TestVerdicts(t *testing.T) {
	now := time.Unix(5000, 0)
	for _, tc := range []struct {
		critical, other port.DiagStatus
		want            port.Verdict
	}{
		{port.DiagPass, port.DiagUnknown, port.VerdictSafe},
		{port.DiagPass, port.DiagFail, port.VerdictWarning},
		{port.DiagUnknown, port.DiagPass, port.VerdictWarning},
		{port.DiagFail, port.DiagFail, port.VerdictDanger},
	} {
		s := port.DiagnosticsState{CheckedAt: now, ExpiresAt: now.Add(time.Minute), Items: []port.DiagItem{
			{Status: tc.other}, {Critical: true, Status: port.DiagComingSoon}, {Critical: true, Status: tc.critical},
		}}
		if got := At(s, now).Verdict; got != tc.want {
			t.Errorf("%+v: got %s", tc, got)
		}
	}
}

func TestRuleEvidence(t *testing.T) {
	p := Profile{mode: "rule", routes: map[ruleKey]string{key("DOMAIN", "api.test"): "DIRECT", key("IP-CIDR", "127.0.0.0/8"): "DIRECT", key("DOMAIN-SUFFIX", "private.test"): "DIRECT", key("DOMAIN", "probe.test"): "PROXY"}}
	c := mihomo.Connection{Chains: []string{"DIRECT"}}
	c.Metadata.Host = "api.test"
	c.Metadata.DestinationIP = "127.0.0.1"
	for _, tc := range []struct {
		rule, payload string
		want          bool
	}{
		{"Domain", "api.test", false}, {"IPCIDR", "127.0.0.0/8", false}, {"DomainSuffix", "private.test", false}, {"Domain", "private.test", true}, {"Domain", "probe.test", true}, {"Match", "", true}, {"", "", true},
	} {
		c.Rule, c.RulePayload = tc.rule, tc.payload
		if p.Unexpected(c) != tc.want {
			t.Error(tc)
		}
	}
	p.mode = "global"
	c.Chains = []string{"DIRECT", "GLOBAL"}
	if !p.Unexpected(c) {
		t.Fatal("GLOBAL DIRECT was allowed")
	}
	c.Chains = []string{"node", "PROXY", "GLOBAL"}
	if p.Unexpected(c) {
		t.Fatal("proxied connection flagged")
	}
}
