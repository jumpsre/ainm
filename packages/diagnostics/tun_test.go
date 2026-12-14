package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/mihomo"
)

type observedTunnel struct {
	name   string
	seen   bool
	t      *testing.T
	lookup func(string) error
}

func (*observedTunnel) MixedAddress() string                                     { return "" }
func (*observedTunnel) Connections(context.Context) ([]mihomo.Connection, error) { return nil, nil }
func (m *observedTunnel) QueryDNS(_ context.Context, name, typ string) ([]netip.Addr, error) {
	if typ != "A" {
		m.t.Fatalf("unexpected query %s", typ)
	}
	m.name = name
	return nil, m.lookup(name)
}
func (m *observedTunnel) DNSSeen(_ context.Context, name string) (bool, error) {
	if name != m.name {
		m.t.Fatalf("DNSSeen(%q) after system lookup for %q", name, m.name)
	}
	return m.seen, nil
}

func TestTunnelDNSEvidence(t *testing.T) {
	m := &observedTunnel{t: t}
	names := map[string]bool{}
	m.lookup = func(name string) error {
		if names[name] || !strings.HasSuffix(name, ".probe.example") {
			t.Fatalf("expected fresh absolute probe name, got %q", name)
		}
		names[name] = true
		m.name = name
		// A negative answer still records a lookup at the answering resolver.
		return &net.DNSError{IsNotFound: true, Name: name}
	}
	r := Request{ProbeHost: "probe.example"}
	m.seen = true
	requireItem(t, dns(t.Context(), m, r), port.DiagPass, "")
	m.seen = false
	requireItem(t, dns(t.Context(), m, r), port.DiagFail, port.ProblemDNSNotProxied)
	m.lookup = func(string) error { return errors.New("resolver unavailable") }
	requireItem(t, dns(t.Context(), m, r), port.DiagUnknown, port.ProblemDiagUnavailable)
}

func TestTunnelEgress(t *testing.T) {
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.IsAbs() || r.URL.Path != "/egress" {
			t.Errorf("unexpected probe request %s", r.URL)
		}
		fmt.Fprint(w, `{"ip":"192.0.2.9"}`)
	}))
	defer probe.Close()
	u, _ := url.Parse(probe.URL)
	m := &observedTunnel{t: t}
	r := Request{ExpectedIP: "192.0.2.9", EgressURL: probe.URL + "/egress", ProbeHost: u.Hostname()}
	requireItem(t, ProbeEgress(t.Context(), m, r), port.DiagPass, "")
	r.ExpectedIP = "192.0.2.10"
	i := ProbeEgress(t.Context(), m, r)
	requireItem(t, i, port.DiagFail, port.ProblemEgressMismatch)
	if i.Observed != "192.0.2.9" {
		t.Fatal("lost actual egress")
	}
	r.ProbeHost = "other.example"
	requireItem(t, ProbeEgress(t.Context(), m, r), port.DiagUnknown, port.ProblemEgressUnknown)
}
