package clientcore

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore/internal/client"
	"github.com/jumpsre/ainm/packages/diagnostics"
	"github.com/jumpsre/ainm/packages/mihomo"
)

func diagRequest(b *client.Bundle, id string, p client.ProbeConfig, profile diagnostics.Profile) diagnostics.Request {
	r := diagnostics.Request{Profile: profile, EgressURL: p.EgressURL, ProbeHost: p.ProbeHost}
	if b != nil {
		r.ProbeHost = b.ControlPlane.ProbeHost
		r.AllowIPv6 = b.Policy.IPv6
		r.Critical = b.Policy.Diagnostics.Critical
		r.TTL = time.Duration(b.Policy.Diagnostics.TTLSeconds) * time.Second
		if a := allocation(b, id); a != nil {
			r.ExpectedIP = a.IP.Address
		}
	}
	return r
}
func verify(ctx context.Context, clock port.Clock, m *mihomo.Manager, r diagnostics.Request) *port.Egress {
	u, err := url.Parse(r.EgressURL)
	if err != nil || u.User != nil || u.Hostname() == "" || !strings.EqualFold(u.Hostname(), r.ProbeHost) {
		return nil
	}
	host, _ := netip.ParseAddr(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && (host.IsLoopback() || strings.EqualFold(u.Hostname(), "localhost"))) {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil
	}
	proxy := url.URL{Scheme: "http", Host: m.MixedAddress()}
	tr := &http.Transport{Proxy: http.ProxyURL(&proxy)}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4097))
	var answer struct{ IP string }
	if err != nil || len(raw) > 4096 || json.Unmarshal(raw, &answer) != nil {
		return nil
	}
	ip, err := netip.ParseAddr(answer.IP)
	expected, e := netip.ParseAddr(r.ExpectedIP)
	if err != nil || e != nil || ip.Zone() != "" || expected.Zone() != "" {
		return nil
	}
	return &port.Egress{IP: ip.Unmap().String(), Expected: r.ExpectedIP, Matches: ip.Unmap() == expected.Unmap(), At: clock.Now()}

}

// checkApplied verifies the published bundle after a successful live reload.
// A later switch, reload, disconnect or session end supersedes this work.
func (c *core) checkApplied(a *attempt, m *mihomo.Manager, b *client.Bundle, id string) {
	c.control.Lock()
	c.mu.Lock()
	if a.ctx.Err() != nil || c.active != a || c.manager != m || c.bundle != b || c.s.Connection.AllocationID != id {
		c.mu.Unlock()
		c.control.Unlock()
		return
	}
	r := diagRequest(b, id, c.probe, c.profile)
	c.mu.Unlock()
	eg := verify(a.ctx, c.clock, m, r)
	c.mu.Lock()
	current := a.ctx.Err() == nil && c.active == a && c.manager == m && c.bundle == b && c.s.Connection.AllocationID == id
	if current {
		c.s.Connection.Egress = eg
		c.changed()
	}
	c.mu.Unlock()
	c.control.Unlock()
	if current {
		if eg != nil {
			c.api.AckEgress(a.ctx, b.Version, eg.IP)
		}
		c.RunDiagnostics(a.ctx)
	}
}
func (c *core) RunDiagnostics(ctx context.Context) error {
	ctx, end, e := c.begin(ctx)
	if e != nil {
		return e
	}
	defer end()
	c.mu.Lock()
	for c.diagDone != nil {
		done := c.diagDone
		same := c.bundle == c.diagBundle && c.manager == c.diagManager && c.diagAllocation == c.s.Connection.AllocationID
		c.mu.Unlock()
		select {
		case <-done:
			if same {
				return ctx.Err()
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		c.mu.Lock()
	}
	c.diagDone = make(chan struct{})
	m := c.manager
	id := c.s.Connection.AllocationID
	c.diagManager = m
	c.diagAllocation = id
	bundle := c.bundle
	c.diagBundle = bundle
	r := diagRequest(bundle, id, c.probe, c.profile)
	c.s.Diagnostics.Running = true
	c.changed()
	c.mu.Unlock()
	result := diagnostics.Run(ctx, c.clock, m, r)
	if m == nil {
		for n, i := range result.Items {
			if i.Status != port.DiagComingSoon {
				result.Items[n].Status = port.DiagUnknown
				result.Items[n].Problem = reason(port.ProblemDiagUnavailable)
			}
		}
		result = diagnostics.At(result, result.CheckedAt)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.manager == m && c.bundle == bundle && id == c.s.Connection.AllocationID && ctx.Err() == nil {
		c.s.Diagnostics = result
		if m != nil && c.s.Connection.State == port.StateConnected {
			old := c.s.Connection.Egress
			item := result.Items[0]
			c.s.Connection.Egress = nil
			if item.Kind == port.DiagEgress && item.Observed != "" {
				c.s.Connection.Egress = &port.Egress{IP: item.Observed, Expected: item.Expected, Matches: item.Status == port.DiagPass, At: item.CheckedAt}
				if old == nil || old.IP != item.Observed {
					life := c.active.ctx
					c.wg.Go(func() { c.api.AckEgress(life, bundle.Version, item.Observed) })
				}
			}
		}
		if c.s.Session.Remembered {
			e = c.store.SaveDiagnostics(result)
		}
		c.store.Record(result.CheckedAt, port.LogDiagnostic, "info", "diagnostic", map[string]int64{"count": int64(len(result.Items))})
	}
	c.s.Diagnostics.Running = false
	c.changed()
	close(c.diagDone)
	c.diagDone = nil
	c.diagManager = nil
	c.diagBundle = nil
	c.diagAllocation = ""
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return public(e)
}
func (c *core) SelectAllocation(ctx context.Context, id string) error {
	ctx, end, e := c.begin(ctx)
	if e != nil {
		return e
	}
	defer end()
	c.mu.Lock()
	busy := c.active != nil && c.s.Connection.State != port.StateConnected
	c.mu.Unlock()
	if busy {
		return fail(port.ErrInvalidState)
	}
	c.control.Lock()
	defer c.control.Unlock()
	c.mu.Lock()
	b := c.bundle
	if c.s.Session.Status != port.SessionSignedIn {
		c.mu.Unlock()
		return fail(port.ErrNotSignedIn)
	}
	switch c.s.Connection.State {
	case port.StateConnecting, port.StateReconnecting, port.StateDisconnecting:
		c.mu.Unlock()
		return fail(port.ErrInvalidState)
	}
	if b == nil || !c.s.Config.Valid || !c.clock.Now().Before(b.LeaseExpiresAt) {
		c.mu.Unlock()
		return fail(port.ErrConfigUnavailable)
	}
	if allocation(b, id) == nil || c.revokedIDs[id] {
		c.mu.Unlock()
		return fail(port.ErrAllocationNotFound)
	}
	m := c.manager
	r := diagRequest(b, id, c.probe, c.profile)
	var lifetime context.Context
	if m != nil {
		lifetime = c.active.ctx
	}
	c.mu.Unlock()
	if lifetime != nil {
		scoped, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(lifetime, cancel)
		defer func() { stop(); cancel() }()
		ctx = scoped
	}
	if m != nil {
		if e = m.Select(ctx, id); e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return &port.Error{Code: port.ErrConnectFailed, Problem: reason(port.ProblemConfigKernelReject)}
		}
	}
	c.mu.Lock()
	if e = c.store.SetSelection(b.UserID, id); e != nil {
		old, active := c.s.Config.Selected, c.active
		c.mu.Unlock()
		if m != nil && m.Select(lifetime, old) != nil {
			active.cancel()
		}
		return public(e)
	}
	c.s.Config.Selected = id
	if m != nil {
		c.running.Selected = id
		c.s.Connection.AllocationID = id
		c.s.Connection.Egress = nil
	} else if c.s.Connection.State == port.StateConfigInvalid {
		c.setState(port.StateDisconnected, "", nil)
	}
	c.changed()
	c.mu.Unlock()
	if m != nil {
		eg := verify(ctx, c.clock, m, r)
		c.mu.Lock()
		if c.s.Connection.State == port.StateConnected {
			c.s.Connection.Egress = eg
			c.changed()
		}
		c.mu.Unlock()
		c.wg.Go(func() {
			if eg != nil {
				c.api.AckEgress(lifetime, b.Version, eg.IP)
			}
			c.RunDiagnostics(lifetime)
		})
	}
	return ctx.Err()
}
func (c *core) Traffic(ctx context.Context) (<-chan port.TrafficSample, error) {
	ctx, end, e := c.begin(ctx)
	if e != nil {
		return nil, e
	}
	c.mu.Lock()
	m := c.manager
	c.mu.Unlock()
	if m == nil {
		end()
		return nil, fail(port.ErrNotConnected)
	}
	ch := make(chan port.TrafficSample)
	go func() {
		defer end()
		defer close(ch)
		m.StreamTraffic(ctx, func(v mihomo.Traffic) error {
			select {
			case ch <- port.TrafficSample{At: c.clock.Now(), Upload: v.Up, Download: v.Down}:
			default:
			}
			return ctx.Err()
		})
	}()
	return ch, nil
}
func (c *core) Connections(ctx context.Context) ([]port.Connection, error) {
	ctx, end, e := c.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer end()
	c.mu.Lock()
	m, p := c.manager, c.profile
	c.mu.Unlock()
	if m == nil {
		return nil, fail(port.ErrNotConnected)
	}
	list, e := m.Connections(ctx)
	if e != nil {
		return nil, public(e)
	}
	out := make([]port.Connection, 0, len(list))
	for _, v := range list {
		n, _ := strconv.Atoi(v.Metadata.DestinationPort)
		out = append(out, port.Connection{ID: v.ID, Network: v.Metadata.Network, Host: v.Metadata.Host, Destination: v.Metadata.DestinationIP, Port: n, Chain: v.Chains, Rule: v.Rule, RulePayload: v.RulePayload, Upload: v.Upload, Download: v.Download, Start: v.Start, Unexpected: p.Unexpected(v)})
	}
	return out, nil
}
func (c *core) CloseConnections(ctx context.Context) error {
	ctx, end, e := c.begin(ctx)
	if e != nil {
		return e
	}
	defer end()
	c.mu.Lock()
	m := c.manager
	c.mu.Unlock()
	if m == nil {
		return fail(port.ErrNotConnected)
	}
	list, e := m.Connections(ctx)
	if e != nil {
		return public(e)
	}
	for _, v := range list {
		if e = m.CloseConnection(ctx, v.ID); e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// A connection can finish normally between listing it and DELETE.
			remaining, err := m.Connections(ctx)
			if err != nil {
				return public(err)
			}
			if slices.ContainsFunc(remaining, func(candidate mihomo.Connection) bool { return candidate.ID == v.ID }) {
				return public(e)
			}
		}
	}
	return nil
}
func (c *core) MeasureDelay(ctx context.Context, id string) (time.Duration, error) {
	ctx, end, e := c.begin(ctx)
	if e != nil {
		return 0, e
	}
	defer end()
	c.mu.Lock()
	m, b, p := c.manager, c.bundle, c.probe
	c.mu.Unlock()
	if m == nil {
		return 0, fail(port.ErrNotConnected)
	}
	if allocation(b, id) == nil {
		return 0, fail(port.ErrAllocationNotFound)
	}
	d, e := m.Delay(ctx, id, p.EgressURL, 5*time.Second)
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if e != nil {
		d = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if b == c.bundle {
		list := slices.Clone(c.s.Config.Allocations)
		for n, a := range list {
			if a.ID == id {
				list[n].Delay = &port.Delay{Value: d, OK: e == nil, At: c.clock.Now()}
			}
		}
		c.s.Config.Allocations = list
		c.changed()
	}
	return d, nil
}
