package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jumpsre/ainm/packages/mihomo"
)

type peer struct{ conn net.Conn }
type session struct {
	k          kernel
	owner      *peer
	config     mihomo.Config
	probe      string
	t          *telemetry
	cancel     context.CancelFunc
	generation *int
}
type service struct {
	uid      uint32
	launch   launchFunc
	network  network
	resolver func(uint32) *uint32
	// life serializes mutations and disconnect/exit cleanup. Reads of Status
	// never wait for DNS lookups, controller calls or kernel startup.
	life    sync.Mutex
	active  sync.RWMutex
	current *session
	status  atomic.Value
	owner   atomic.Pointer[peer]
	rateMu  sync.Mutex
	recent  map[string][]time.Time
}

var tun = object{"interface": "ainm0"}

func newService(uid uint32, n network, l launchFunc) *service {
	s := &service{uid: uid, network: n, launch: l, resolver: resolverUID, recent: make(map[string][]time.Time)}
	s.setStatus("idle", "")
	return s
}
func (s *service) setStatus(state, msg string) {
	m := object{"state": state, "protocol": protocol, "version": version}
	if state == "running" {
		m["tun"] = tun
	}
	if msg != "" {
		m["last_error"] = msg
	}
	s.status.Store(m)
}

var limits = map[string]int{"StartCore": 10, "Delay": 60, "Connections": 120, "Logs": 120}

func (s *service) allow(op string, now time.Time) bool {
	limit := limits[op]
	if limit == 0 {
		return true
	}
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	h := s.recent[op]
	for len(h) > 0 && !h[0].Add(time.Minute).After(now) {
		h = h[1:]
	}
	if len(h) >= limit {
		return false
	}
	s.recent[op] = append(h, now)
	return true
}
func uids(c mihomo.Config) []uint32 {
	t := c.TUN
	u := []uint32{t.RegisteredUID}
	if t.ResolverUID != nil && *t.ResolverUID != t.RegisteredUID {
		u = append(u, *t.ResolverUID)
	}
	return u
}
func probeURL(p params) string {
	host := p.ProbeHost
	if p.ProbePort != 0 && p.ProbePort != 443 {
		host = net.JoinHostPort(host, strconv.Itoa(p.ProbePort))
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return (&url.URL{Scheme: "https", Host: host, Path: "/"}).String()
}
func (s *service) setupNetwork(ctx context.Context, c mihomo.Config) error {
	if err := s.network.Ready(ctx); err != nil {
		return err
	}
	if err := s.network.DNS(uids(c)); err != nil {
		return err
	}
	return s.network.LinkDNS(ctx, c.TUN.ResolverUID)
}

func (s *service) start(ctx context.Context, client *peer, p params) (any, *fault) {
	c := mihomo.Config{Allocations: p.Allocations, Selected: p.Selected, Mode: p.Mode, IPv6: p.IPv6, DNS: p.DNS, Rules: p.Rules, APIHosts: p.APIHosts, ProbeHost: p.ProbeHost, TUN: &mihomo.TUNOptions{RegisteredUID: s.uid, ResolverUID: s.resolver(s.uid)}}
	previous := s.current
	var k kernel
	var err error
	generation := new(int)
	if previous == nil {
		k, err = s.launch(ctx, c, func() { s.exited(generation) })
	} else {
		generation = previous.generation
		k = previous.k
		// A rejected reload can still produce kernel log messages before rollback.
		previous.t.mu.Lock()
		previous.t.secrets = redactor(append(slices.Clone(previous.config.Allocations), c.Allocations...))
		previous.t.mu.Unlock()
		err = k.Reload(ctx, c)
	}
	if err != nil {
		if errors.Is(err, errNoKernel) {
			return nil, unavailable
		}
		if errors.Is(err, mihomo.ErrConfigGenerate) {
			return nil, bad
		}
		if previous == nil {
			if e := s.stop(); e != nil {
				return nil, internal
			}
		} else if previous.config.TUN.ResolverUID != nil {
			// Mihomo may have recreated ainm0 while rolling back a failed
			// controller request. The previous link's DNS would be gone.
			if s.setupNetwork(context.WithoutCancel(ctx), previous.config) != nil {
				_ = s.stop()
				s.setStatus("failed", "TUN network recovery failed.")
			}
		}
		return nil, coreFailed
	}
	a := previous
	if a == nil {
		// Subscribe as soon as the launcher returns the ready controller.
		// Keep both streams for the lifetime of this kernel process.
		streamCtx, cancel := context.WithCancel(context.Background())
		a = &session{k: k, generation: generation, cancel: cancel, t: &telemetry{secrets: redactor(c.Allocations)}}
		a.t.subscribe(streamCtx, k)
	}
	if err = s.setupNetwork(ctx, c); err != nil {
		if previous != nil {
			if k.Reload(ctx, previous.config) == nil && s.setupNetwork(ctx, previous.config) == nil {
				return nil, coreFailed
			}
			_ = s.stop()
		} else {
			a.cancel()
			_ = k.Stop()
			_ = s.stop()
		}
		s.setStatus("failed", "TUN network setup failed.")
		return nil, coreFailed
	}
	if previous != nil {
		// DNSSeen starts at the last successful StartCore. Logs and their
		// cursor belong to the process, including messages during reload.
		a.t.mu.Lock()
		a.t.names = nil
		a.t.mu.Unlock()
	}
	if c.DNS.EnhancedMode != "redir-host" {
		a.t.record(mihomo.Log{Level: "info", Message: "TUN DNS enhanced-mode overridden to redir-host."})
	}
	a.owner, a.config, a.probe = client, c, probeURL(p)
	s.current = a
	s.owner.Store(client)
	s.setStatus("running", "")
	return object{"tun": tun, "resolver_in_tunnel": c.TUN.ResolverUID != nil}, nil
}

// life and active write locks are held.
func (s *service) stop() error {
	var err error
	if a := s.current; a != nil {
		a.cancel()
		err = a.k.Stop()
		s.current = nil
	}
	s.owner.Store(nil)
	err = errors.Join(err, s.network.Restore())
	if err != nil {
		s.setStatus("failed", "Network restoration failed.")
	} else {
		s.setStatus("idle", "")
	}
	return err
}
func (s *service) disconnect(p *peer) {
	s.life.Lock()
	defer s.life.Unlock()
	if s.owner.Load() != p {
		return
	}
	s.active.Lock()
	defer s.active.Unlock()
	_ = s.stop()
}
func (s *service) exited(g *int) {
	s.life.Lock()
	defer s.life.Unlock()
	s.active.Lock()
	defer s.active.Unlock()
	if s.current == nil || s.current.generation != g {
		return
	}
	if s.stop() == nil {
		s.setStatus("failed", "Kernel exited unexpectedly.")
	}
}
func (s *service) call(ctx context.Context, client *peer, r request) (any, *fault) {
	if r.op == "Status" {
		return s.status.Load(), nil
	}
	if !s.allow(r.op, time.Now()) {
		return nil, busy
	}
	switch r.op {
	case "StartCore", "StopCore", "RestoreNetwork", "ApplyPolicy":
		if !s.life.TryLock() {
			return nil, busy
		}
		defer s.life.Unlock()
		if r.op == "ApplyPolicy" {
			return nil, unavailable
		}
		s.active.Lock()
		defer s.active.Unlock()
		if r.op == "StartCore" {
			return s.start(ctx, client, r.p)
		}
		if s.stop() != nil {
			return nil, internal
		}
		return object{}, nil
	}
	s.active.RLock()
	defer s.active.RUnlock()
	a := s.current
	if a == nil {
		return nil, unavailable
	}
	p := r.p
	if p.Allocation != "" {
		found := false
		for _, n := range a.config.Allocations {
			if n.ID == p.Allocation {
				found = true
				break
			}
		}
		if !found {
			return nil, bad
		}
	}
	switch r.op {
	case "Select":
		if a.k.Select(ctx, p.Allocation) == nil {
			return object{}, nil
		}
	case "Delay":
		d, e := a.k.Delay(ctx, p.Allocation, a.probe, time.Duration(p.Timeout)*time.Millisecond)
		if e == nil && d >= 0 {
			return object{"delay_ms": d.Milliseconds()}, nil
		}
	case "Traffic":
		return a.t.rates(), nil
	case "Logs":
		return a.t.readLogs(p.After), nil
	case "DNSSeen":
		return object{"seen": a.t.seen(p.Name)}, nil
	case "CloseConnections":
		if a.k.CloseConnection(ctx, p.ID) == nil {
			return object{}, nil
		}
	case "Connections":
		entries, e := a.k.Connections(ctx)
		if e == nil {
			return projectConnections(entries), nil
		}
	}
	return nil, internal
}
func projectConnections(entries []mihomo.Connection) object {
	rows := make([]object, 0, min(len(entries), 1000))
	for _, e := range entries {
		port, err := strconv.ParseUint(e.Metadata.DestinationPort, 10, 16)
		if err != nil || !uuid.MatchString(e.ID) || (e.Metadata.Network != "tcp" && e.Metadata.Network != "udp") || e.Start.IsZero() || e.Upload < 0 || e.Download < 0 {
			continue
		}
		chain := make([]string, min(8, len(e.Chains)))
		for i := range chain {
			chain[i] = clip(e.Chains[i], 128)
		}
		row := object{"id": e.ID, "network": e.Metadata.Network, "port": port, "chain": chain, "rule": clip(e.Rule, 64), "upload": e.Upload, "download": e.Download, "start": e.Start.UTC().Format(time.RFC3339Nano)}
		for k, v := range map[string]string{"host": clip(e.Metadata.Host, 253), "destination": clip(e.Metadata.DestinationIP, 45), "rule_payload": clip(e.RulePayload, 300)} {
			if v != "" {
				row[k] = v
			}
		}
		rows = append(rows, row)
		if len(rows) == 1000 {
			break
		}
	}
	return object{"connections": rows}
}

const maxFrame = 1 << 20

func encode(r response) []byte {
	marshal := func() []byte { b, _ := json.Marshal(r); return append(b, '\n') }
	b := marshal()
	if len(b) <= maxFrame {
		return b
	}
	// Truncate by the actual serialized length (including escaping and envelope).
	m, ok := r.Result.(object)
	if ok {
		var count int
		var prefix func(int)
		switch a := m["connections"].(type) {
		case []object:
			count = len(a)
			prefix = func(n int) { m["connections"] = a[:n] }
		}
		if a, ok := m["entries"].([]logEntry); ok {
			count = len(a)
			prefix = func(n int) {
				m["entries"] = a[:n]
				if n > 0 {
					m["next"] = a[n-1].Seq
				}
			}
		}
		if prefix != nil {
			lo, hi := 0, count
			for lo < hi {
				mid := (lo + hi + 1) / 2
				prefix(mid)
				if len(marshal()) <= maxFrame {
					lo = mid
				} else {
					hi = mid - 1
				}
			}
			prefix(lo)
			return marshal()
		}
	}
	r.OK = false
	r.Result = nil
	r.Error = internal
	return marshal()
}
