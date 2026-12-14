package diagnostics

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// ProbeEgress checks the configured endpoint over the active backend.
func ProbeEgress(ctx context.Context, m Backend, r Request) port.DiagItem {
	i := port.DiagItem{Kind: port.DiagEgress, Expected: r.ExpectedIP, Source: "kernel mixed-port / egress probe"}
	unavailable := func() port.DiagItem {
		return problem(i, port.DiagUnknown, port.ProblemEgressUnknown, "could not verify the probe response")
	}
	u, err := url.Parse(r.EgressURL)
	if err != nil || u.Hostname() == "" || u.User != nil || !strings.EqualFold(u.Hostname(), r.ProbeHost) {
		return unavailable()
	}
	host, _ := netip.ParseAddr(u.Hostname())
	loopback := host.IsLoopback() || strings.EqualFold(u.Hostname(), "localhost")
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return unavailable()
	}
	i.Source = u.Scheme + "://" + u.Host + u.EscapedPath()
	expected, err := netip.ParseAddr(r.ExpectedIP)
	if m == nil || err != nil || expected.Zone() != "" {
		return unavailable()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return unavailable()
	}
	transport := &http.Transport{}
	if address := m.MixedAddress(); address != "" {
		transport.Proxy = http.ProxyURL(&url.URL{Scheme: "http", Host: address})
	} else if _, tun := m.(tunnelDNS); !tun {
		return unavailable()
	}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return unavailable()
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return unavailable()
	}
	const limit = 4096
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	var answer struct{ IP string }
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &answer) != nil {
		return unavailable()
	}
	actual, err := netip.ParseAddr(answer.IP)
	if err != nil || actual.Zone() != "" {
		return unavailable()
	}
	i.Observed = actual.Unmap().String()
	if actual.Unmap() != expected.Unmap() {
		return problem(i, port.DiagFail, port.ProblemEgressMismatch, "")
	}
	i.Status = port.DiagPass
	return i
}
