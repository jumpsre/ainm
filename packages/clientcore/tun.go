package clientcore

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore/internal/client"
	"github.com/jumpsre/ainm/packages/diagnostics"
	"github.com/jumpsre/ainm/packages/mihomo"
)

type tunKernel struct {
	ipc         *helperIPC
	owner       net.Conn // only accessed under core.control
	version     string
	stopErr     error
	checkStatus func(context.Context)
	life        context.Context
	cancel      context.CancelFunc
	logMu       sync.Mutex
	cursor      uint64
}

func (c *core) launchTUN(a *attempt, owner net.Conn, cfg mihomo.Config, profile diagnostics.Profile) *port.Problem {
	life, cancel := context.WithCancel(a.ctx)
	m := &tunKernel{owner: owner, ipc: c.helper, life: life, cancel: cancel, version: c.opts.Helper.Version}
	m.checkStatus = func(ctx context.Context) {
		if c.tunRunning(ctx, m) {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.manager == m && c.s.Connection.State == port.StateConnected && ctx.Err() == nil {
			select {
			case a.exited <- struct{}{}:
			default:
			}
		}
	}
	c.mu.Lock()
	probeURL := c.probe.EgressURL
	c.mu.Unlock()
	if err := m.reload(a.ctx, cfg, probeURL); err != nil {
		cancel()
		p := reason(port.ProblemTUNFailed)
		if a.ctx.Err() == nil {
			state, _ := c.helper.status(a.ctx, c.opts.Helper.Version)
			c.mu.Lock()
			state.Problem = p
			c.s.Helper = state
			c.changed()
			c.mu.Unlock()
		}
		return p
	}
	c.mu.Lock()
	c.manager = m
	c.running = cfg
	c.runningProbe = probeURL
	c.profile = profile
	c.s.LocalProxy = nil
	c.mu.Unlock()
	c.wg.Go(func() { m.pollLogs(c.store) })
	return nil
}

// Refresh the service snapshot on a lost RPC as well as at the regular
// health check. A response from an old backend cannot replace current state.
func (c *core) tunRunning(ctx context.Context, m *tunKernel) bool {
	state, status := c.helper.status(ctx, c.opts.Helper.Version)
	if state.State == port.HelperReady && status.State == "running" && m.life.Err() == nil {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.manager == m && ctx.Err() == nil {
		c.s.Helper = state
		c.changed()
	}
	return false
}

func startParams(cfg mihomo.Config, egress string) (map[string]any, error) {
	allocs := make([]map[string]any, 0, len(cfg.Allocations))
	for _, a := range cfg.Allocations {
		n := a.Node
		t := n.Transport
		transport := map[string]any{"allow_insecure": t.AllowInsecure}
		for k, v := range map[string]string{
			"network": t.Network, "security": t.Security, "sni": t.SNI, "flow": t.Flow,
			"fingerprint": t.Fingerprint, "cipher": t.Cipher, "ws_path": t.WSPath, "ws_host": t.WSHost,
			"grpc_service_name": t.GRPCServiceName, "reality_public_key": t.RealityPublicKey, "reality_short_id": t.RealityShortID,
		} {
			if v != "" {
				transport[k] = v
			}
		}
		if len(t.ALPN) > 0 {
			transport["alpn"] = t.ALPN
		}
		cred := map[string]string{}
		for k, v := range map[string]string{"uuid": n.Credential.UUID, "username": n.Credential.Username, "password": n.Credential.Password} {
			if v != "" {
				cred[k] = v
			}
		}
		allocs = append(allocs, map[string]any{"allocation_id": a.ID, "node": map[string]any{
			"protocol": n.Protocol, "server": n.Server, "port": n.Port, "credential": cred, "transport": transport,
		}})
	}
	rules := make([]map[string]string, 0, len(cfg.Rules))
	for _, r := range cfg.Rules {
		rules = append(rules, map[string]string{"type": r.Type, "value": r.Value, "target": r.Target})
	}
	params := map[string]any{
		"allocations": allocs, "selected": cfg.Selected, "mode": cfg.Mode, "ipv6": cfg.IPv6,
		"dns":   map[string]any{"enhanced_mode": cfg.DNS.EnhancedMode, "nameservers": cfg.DNS.Nameservers},
		"rules": rules, "api_hosts": cfg.APIHosts, "probe_host": cfg.ProbeHost,
	}
	if egress != "" {
		u, err := url.Parse(egress)
		if err != nil {
			return nil, errors.New("invalid egress URL")
		}
		if strings.EqualFold(u.Hostname(), cfg.ProbeHost) && u.Port() != "" {
			portNum, err := strconv.ParseUint(u.Port(), 10, 16)
			if err != nil || portNum == 0 {
				return nil, errors.New("invalid probe port")
			}
			params["probe_port"] = int(portNum)
		}
	}
	return params, nil
}

func (t *tunKernel) reload(ctx context.Context, cfg mihomo.Config, egress string) error {
	p, err := startParams(cfg, egress)
	if err != nil {
		return err
	}
	var result struct {
		Tun      struct{ Interface string }
		Resolver *bool `json:"resolver_in_tunnel"`
	}
	err = exchange(ctx, t.owner, "StartCore", p, &result)
	if err == nil && (result.Tun.Interface != "ainm0" || result.Resolver == nil) {
		err = errors.New("invalid StartCore result")
	}
	var fault *helperFault
	if err != nil && !errors.As(err, &fault) {
		// The reply may have been lost after the helper applied the config.
		// Closing the owner releases that kernel and prevents stream reuse.
		t.owner.Close()
		t.cancel()
	}
	return err
}

func (t *tunKernel) Stop() error {
	t.cancel()
	if t.owner != nil {
		t.stopErr = exchange(context.Background(), t.owner, "StopCore", nil, nil)
		t.owner.Close()
		t.owner = nil
		// A broken owner socket also releases the kernel. This includes
		// losing the helper process itself, which recovers on restart.
		for _, closed := range []error{io.EOF, net.ErrClosed, syscall.EPIPE, syscall.ECONNRESET} {
			if errors.Is(t.stopErr, closed) {
				t.stopErr = nil
				break
			}
		}
		return t.stopErr
	}
	if t.stopErr == nil {
		return nil
	}
	// An explicit StopCore failure stays pending until restoration is
	// confirmed. Do not terminate a running kernel now owned by another peer.
	_, status, conn := t.ipc.openStatus(context.Background(), t.version)
	if conn != nil {
		defer conn.Close()
		switch status.State {
		case "idle":
			t.stopErr = nil
		case "failed":
			t.stopErr = exchange(context.Background(), conn, "RestoreNetwork", nil, nil)
		}
	}
	return t.stopErr
}

func (t *tunKernel) call(ctx context.Context, op string, p, result any) error {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(t.life, cancel)
	defer func() { stop(); cancel() }()
	if err := t.life.Err(); err != nil {
		return err
	}
	err := t.ipc.call(ctx, op, p, result)
	var fault *helperFault
	if err != nil && ctx.Err() == nil && (!errors.As(err, &fault) || fault.Code == "not_available") {
		t.checkStatus(ctx)
	}
	return err
}

func (*tunKernel) MixedAddress() string { return "" }

func (*tunKernel) QueryDNS(ctx context.Context, name, typ string) ([]netip.Addr, error) {
	network := "ip6"
	if typ == "A" {
		network = "ip4"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, network, strings.TrimSuffix(name, ".")+".")
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return nil, nil
	}
	return ips, err
}

func (t *tunKernel) DNSSeen(ctx context.Context, name string) (bool, error) {
	var r struct{ Seen *bool }
	err := t.call(ctx, "DNSSeen", map[string]string{"name": name}, &r)
	if err != nil {
		return false, err
	}
	if r.Seen == nil {
		return false, errors.New("missing DNS evidence")
	}
	return *r.Seen, nil
}

func (t *tunKernel) Select(ctx context.Context, id string) error {
	return t.call(ctx, "Select", map[string]string{"allocation_id": id}, nil)
}
func (t *tunKernel) Delay(ctx context.Context, id, _ string, timeout time.Duration) (time.Duration, error) {
	var r struct {
		Delay *int64 `json:"delay_ms"`
	}
	err := t.call(ctx, "Delay", map[string]any{"allocation_id": id, "timeout_ms": timeout.Milliseconds()}, &r)
	if err != nil {
		return 0, err
	}
	if r.Delay == nil || *r.Delay < 0 {
		return 0, errors.New("invalid delay")
	}
	return time.Duration(*r.Delay) * time.Millisecond, nil
}
func (t *tunKernel) checkReachability(ctx context.Context, id, _ string) *port.Problem {
	if _, err := t.Delay(ctx, id, "", 5*time.Second); err != nil {
		return reason(port.ProblemNodeUnreachable)
	}
	return nil
}
func (t *tunKernel) StreamTraffic(ctx context.Context, consume func(mihomo.Traffic) error) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		var r struct{ Upload, Download *int64 }
		if err := t.call(ctx, "Traffic", nil, &r); err != nil {
			return err
		}
		if r.Upload == nil || r.Download == nil || *r.Upload < 0 || *r.Download < 0 {
			return errors.New("invalid traffic sample")
		}
		if err := consume(mihomo.Traffic{Up: *r.Upload, Down: *r.Download}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.life.Done():
			return t.life.Err()
		case <-tick.C:
		}
	}
}
func (t *tunKernel) Connections(ctx context.Context) ([]mihomo.Connection, error) {
	var r struct {
		Connections []struct {
			ID, Network, Host, Destination, Rule string
			RulePayload                          string `json:"rule_payload"`
			Port                                 int
			Chain                                []string
			Upload, Download                     int64
			Start                                time.Time
		}
	}
	if err := t.call(ctx, "Connections", nil, &r); err != nil {
		return nil, err
	}
	if r.Connections == nil {
		return nil, errors.New("missing connections")
	}
	rows := make([]mihomo.Connection, 0, len(r.Connections))
	for _, v := range r.Connections {
		c := mihomo.Connection{ID: v.ID, Chains: v.Chain, Rule: v.Rule, RulePayload: v.RulePayload, Upload: v.Upload, Download: v.Download, Start: v.Start}
		c.Metadata.Network, c.Metadata.Host = v.Network, v.Host
		c.Metadata.DestinationIP, c.Metadata.DestinationPort = v.Destination, strconv.Itoa(v.Port)
		rows = append(rows, c)
	}
	return rows, nil
}
func (t *tunKernel) closeConnections(ctx context.Context) error {
	return t.call(ctx, "CloseConnections", nil, nil)
}

// The helper has already redacted kernel messages. Commit each page before
// advancing its cursor, including when a foreground read overlaps polling.
func (t *tunKernel) readLogs(ctx context.Context, store *client.Store) error {
	t.logMu.Lock()
	defer t.logMu.Unlock()
	for range 10 { // the helper retains at most 2000 messages
		var page struct {
			Entries []struct {
				Seq            uint64
				At             time.Time
				Level, Message string
			}
			Next uint64
		}
		if err := t.call(ctx, "Logs", map[string]uint64{"after": t.cursor}, &page); err != nil {
			return err
		}
		if len(page.Entries) == 0 {
			return nil
		}
		cursor := t.cursor
		var entries []port.LogEntry
		for _, v := range page.Entries {
			if v.Seq <= cursor || v.At.IsZero() || (v.Level != "info" && v.Level != "warning" && v.Level != "error") {
				return errors.New("invalid helper log entry")
			}
			cursor = v.Seq
			entries = append(entries, port.LogEntry{At: v.At, Kind: port.LogConnection, Level: v.Level, Message: v.Message})
		}
		if cursor != page.Next {
			return errors.New("invalid helper log cursor")
		}
		if err := store.RecordHelperLogs(ctx, entries); err != nil {
			return err
		}
		t.cursor = cursor
		if len(page.Entries) < 200 {
			return nil
		}
	}
	return nil
}
func (t *tunKernel) pollLogs(store *client.Store) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		_ = t.readLogs(t.life, store)
		select {
		case <-t.life.Done():
			return
		case <-tick.C:
		}
	}
}
