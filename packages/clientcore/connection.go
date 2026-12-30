package clientcore

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore/internal/client"
	"github.com/jumpsre/ainm/packages/diagnostics"
	"github.com/jumpsre/ainm/packages/mihomo"
	"golang.org/x/net/proxy"
)

func reason(code port.ProblemCode) *port.Problem { return &port.Problem{Code: code} }
func kernelConfig(b *client.Bundle, id string) mihomo.Config {
	cfg := mihomo.Config{Selected: id, Mode: b.Policy.Mode, IPv6: b.Policy.IPv6, DNS: b.Policy.DNS, Rules: b.Policy.Rules, APIHosts: b.ControlPlane.APIHosts, ProbeHost: b.ControlPlane.ProbeHost}
	for _, a := range b.Allocations {
		cfg.Allocations = append(cfg.Allocations, mihomo.Allocation{ID: a.ID, Node: a.Node.Node})
	}
	return cfg
}
func choose(b *client.Bundle, id string) string {
	if id != "" {
		return id
	}
	for _, a := range b.Allocations {
		if a.IsDefault {
			return a.ID
		}
	}
	if len(b.Allocations) > 0 {
		return b.Allocations[0].ID
	}
	return ""
}
func (c *core) validate(ctx context.Context, cfg mihomo.Config) (mihomo.Generated, *port.Problem) {
	var p mihomo.Generated
	g, e := mihomo.Generate(cfg)
	if e != nil {
		return p, reason(port.ProblemConfigGenerate)
	}
	file, e := os.Open(c.opts.Kernel.Path)
	if e != nil {
		return p, reason(port.ProblemKernelStart)
	}
	h := sha256.New()
	_, e = io.Copy(h, file)
	file.Close()
	if e != nil || hex.EncodeToString(h.Sum(nil)) != c.opts.Kernel.SHA256 {
		return p, reason(port.ProblemKernelIntegrity)
	}
	dir, e := os.MkdirTemp(c.dir, "validate-")
	if e != nil {
		return p, reason(port.ProblemConfigGenerate)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "config.json")
	raw, e := g.JSON()
	if e != nil || os.WriteFile(path, raw, 0600) != nil {
		return p, reason(port.ProblemConfigGenerate)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.opts.Kernel.Path, "-t", "-d", dir, "-f", path)
	cmd.Env = []string{}
	for _, s := range os.Environ() {
		k, _, _ := strings.Cut(strings.ToUpper(s), "=")
		if !strings.HasPrefix(k, "CLASH_") && k != "LISTEN_NAMEDPIPE_SDDL" {
			cmd.Env = append(cmd.Env, s)
		}
	}
	if _, e = c.store.Exec("INSERT OR REPLACE INTO system_changes(id,pid,executable,config_path) VALUES(2,0,?,?)", c.opts.Kernel.Path, path); e != nil {
		return p, reason(port.ProblemConfigGenerate)
	}
	defer c.store.Exec("DELETE FROM system_changes WHERE kind='kernel' AND id=2")
	if e = cmd.Start(); e != nil {
		return p, reason(port.ProblemConfigKernelReject)
	}
	if _, e = c.store.Exec("UPDATE system_changes SET pid=? WHERE kind='kernel' AND id=2", cmd.Process.Pid); e != nil {
		cancel()
		cmd.Wait()
		return p, reason(port.ProblemConfigGenerate)
	}
	if cmd.Wait() != nil {
		return p, reason(port.ProblemConfigKernelReject)
	}
	return g, nil
}
func (c *core) apply(ctx context.Context, b *client.Bundle) *port.Problem {
	c.control.Lock()
	defer c.control.Unlock()
	c.mu.Lock()
	id := c.s.Config.Selected
	active := c.s.Connection.AllocationID
	c.mu.Unlock()
	if active != "" {
		id = active
	}
	if allocation(b, id) == nil {
		id = ""
	}
	if len(b.Allocations) == 0 {
		return nil
	}
	cfg := kernelConfig(b, choose(b, id))
	c.mu.Lock()
	m, probeURL := c.manager, c.probe.EgressURL
	c.mu.Unlock()
	if m != nil && id != "" {
		cfg.MixedPort = c.running.MixedPort
		cfg.DNSPort = c.running.DNSPort
		_, tun := m.(*tunKernel)
		if reflect.DeepEqual(cfg, c.running) && (!tun || c.runningProbe == probeURL) {
			return nil
		}
		var profile diagnostics.Profile
		if tun {
			profile = diagnostics.NewTUNProfile(cfg)
		} else {
			g, err := mihomo.Generate(cfg)
			if err != nil {
				return reason(port.ProblemConfigGenerate)
			}
			profile, err = diagnostics.NewProfile(g)
			if err != nil {
				return reason(port.ProblemConfigGenerate)
			}
		}
		if err := m.reload(ctx, cfg, probeURL); err != nil {
			return reason(port.ProblemConfigKernelReject)
		}
		c.runningProbe = probeURL
		c.running = cfg
		c.mu.Lock()
		c.profile = profile
		c.mu.Unlock()
		return nil
	}
	g, p := c.validate(ctx, cfg)
	if p == nil {
		if _, err := diagnostics.NewProfile(g); err != nil {
			return reason(port.ProblemConfigGenerate)
		}
	}
	// A missing or damaged local executable is a connection failure. It does
	// not make an otherwise valid signed bundle unusable after kernel repair.
	if p != nil && (p.Code == port.ProblemKernelIntegrity || p.Code == port.ProblemKernelStart) {
		return nil
	}
	return p
}
func (c *core) revoked(id string) {
	c.mu.Lock()
	if id != "" {
		if c.revokedIDs == nil {
			c.revokedIDs = make(map[string]bool)
		}
		c.revokedIDs[id] = true
		if c.s.Session.Remembered {
			c.store.SaveRevoked(c.revokedIDs)
		}
	}
	if id == "" || (c.s.Config.Selected != id && c.s.Connection.AllocationID != id) {
		c.mu.Unlock()
		return
	}
	if c.bundle != nil {
		c.store.SetSelection(c.bundle.UserID, "")
	}
	c.s.Config.Selected = ""
	c.haltLocked(reason(port.ProblemAllocationRevoked))
	c.mu.Unlock()
}

// haltLocked cancels a running attempt and waits until its kernel and files
// have been removed. Connect serializes admission with reconciliation.
func (c *core) haltLocked(p *port.Problem) {
	if a := c.active; a != nil {
		a.invalid = p
		a.cancel()
		c.mu.Unlock()
		<-a.done
		c.mu.Lock()
	}
	if p != nil {
		if c.s.Connection.State != port.StateConfigInvalid || c.s.Connection.Problem == nil || c.s.Connection.Problem.Code != p.Code {
			c.setState(port.StateConfigInvalid, "", p)
		}
	} else if c.s.Connection.State != port.StateDisconnected {
		c.setState(port.StateDisconnected, "", nil)
	}
}
func (c *core) Disconnect(ctx context.Context) error {
	_, end, e := c.begin(context.WithoutCancel(ctx))
	if e != nil {
		return e
	}
	defer end()
	c.mu.Lock()
	c.disconnects++
	a := c.active
	if a != nil {
		if c.s.Connection.State == port.StateConnected || c.s.Connection.State == port.StateReconnecting {
			c.setState(port.StateDisconnecting, "", nil)
		}
		a.cancel()
	} else if c.s.Connection.State != port.StateDisconnected {
		c.setState(port.StateDisconnected, "", nil)
	}
	c.mu.Unlock()
	if a != nil {
		<-a.done
		if a.cleanupErr != nil {
			return public(a.cleanupErr)
		}
	} else {
		c.restoreIdleProxy()
	}
	return ctx.Err()
}
func (c *core) Connect(ctx context.Context, id string) error {
	ctx, end, e := c.begin(ctx)
	if e != nil {
		return e
	}
	defer end()
	c.modeMu.Lock()
	if err := ctx.Err(); err != nil {
		c.modeMu.Unlock()
		return err
	}
	a, b, err := c.admit(id)
	c.modeMu.Unlock()
	if err != nil || a == nil {
		return err
	}
	return c.runConnect(ctx, a, b)
}

func (c *core) admit(id string) (*attempt, *client.Bundle, error) {
	c.reconcile()
	c.mu.Lock()
	if c.s.Session.Status != port.SessionSignedIn {
		c.mu.Unlock()
		return nil, nil, fail(port.ErrNotSignedIn)
	}
	b := c.bundle
	if b == nil || !c.s.Config.Valid {
		c.mu.Unlock()
		return nil, nil, fail(port.ErrConfigUnavailable)
	}
	switch c.s.Connection.State {
	case port.StateConnected:
		same := id == "" || id == c.s.Connection.AllocationID
		c.mu.Unlock()
		if same {
			return nil, nil, nil
		}
		return nil, nil, fail(port.ErrInvalidState)
	case port.StateDisconnected, port.StateFailed, port.StateConfigInvalid:
	default:
		c.mu.Unlock()
		return nil, nil, fail(port.ErrInvalidState)
	}
	if len(b.Allocations) == 0 {
		c.mu.Unlock()
		return nil, nil, &port.Error{Code: port.ErrConnectFailed, Problem: reason(port.ProblemNoAllocations)}
	}
	if id == "" {
		id = c.s.Config.Selected
	}
	id = choose(b, id)
	if allocation(b, id) == nil || c.revokedIDs[id] {
		c.mu.Unlock()
		return nil, nil, fail(port.ErrAllocationNotFound)
	}
	if e := c.store.SetSelection(b.UserID, id); e != nil {
		c.mu.Unlock()
		return nil, nil, public(e)
	}
	c.s.Config.Selected = id
	life, cancel := context.WithCancel(c.ctx)
	a := &attempt{id: id, mode: c.s.ConnectionMode, ctx: life, cancel: cancel, done: make(chan struct{}), exited: make(chan struct{}, 1)}
	c.active = a
	c.setState(port.StateConnecting, id, nil)
	c.s.Connection.Step = port.StepValidateConfig
	c.mu.Unlock()
	return a, b, nil
}
func (c *core) runConnect(ctx context.Context, a *attempt, b *client.Bundle) error {
	cancel, id := a.cancel, a.id
	stop := context.AfterFunc(ctx, cancel)
	cfg := kernelConfig(b, id)
	result, p := c.start(a, b, &cfg)
	c.proxyMu.Lock()
	if p == nil && a.ctx.Err() == nil && a.mode == port.ModeSystemProxy && c.proxy.supported() && c.Snapshot().SystemProxy.Enabled {
		c.proxy.set(a.ctx, cfg.MixedPort, cfg.APIHosts)
	}
	c.mu.Lock()
	if !stop() || ctx.Err() != nil {
		cancel()
	}
	if a.ctx.Err() != nil || p != nil {
		if a.ctx.Err() != nil {
			p = a.invalid
		}
		step := c.s.Connection.Step
		if p != nil && p.Code == port.ProblemKernelIntegrity {
			step = port.StepStartKernel
		}
		message := string(step) + ": cancelled"
		if p != nil {
			message = string(step) + ": " + string(p.Code)
			if p.Detail != "" {
				message += ": " + p.Detail
			}
		}
		err := &port.Error{Code: port.ErrConnectFailed, Message: message, Problem: p}
		c.mu.Unlock()
		c.proxyMu.Unlock()
		c.finish(a, p)
		if ctx.Err() != nil {
			return ctx.Err()
		}

		return err
	}
	c.publishProxyLocked(c.s.SystemProxy.Enabled)
	c.connected(a, id, result, b.Version)
	c.wg.Go(func() { c.monitor(a, cfg) })
	c.mu.Unlock()
	c.proxyMu.Unlock()
	return nil
}
func (c *core) finish(a *attempt, p *port.Problem) {
	c.proxyMu.Lock()
	defer c.proxyMu.Unlock()
	c.restoreProxy()
	a.cleanupErr = errors.Join(a.cleanupErr, c.stopManager(false))
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.invalid != nil {
		c.setState(port.StateConfigInvalid, "", a.invalid)
	} else if a.ctx.Err() != nil || p == nil {
		c.setState(port.StateDisconnected, "", nil)
	} else if p.Code == port.ProblemLeaseExpired {
		c.setState(port.StateConfigInvalid, "", p)
	} else {
		c.setState(port.StateFailed, "", p)
		if p.Code == port.ProblemKernelIntegrity {
			c.s.Connection.Step = port.StepStartKernel
		}
	}
	a.cancel()
	c.active = nil
	close(a.done)
}
func (c *core) stopManager(reconnecting bool) error {
	c.control.Lock()
	defer c.control.Unlock()
	c.mu.Lock()
	if c.manager != nil {
		c.cleanup = c.manager
	}
	c.manager = nil
	c.running = mihomo.Config{}
	c.runningProbe = ""
	if !reconnecting && c.s.LocalProxy != nil {
		c.s.LocalProxy = nil
		c.changed()
	}
	c.mu.Unlock()
	return c.cleanStopped()
}

// Keep ownership of a stopped manager until its files are removed. A later
// attempt may retry cleanup, and crash recovery still has the journal entry.
func (c *core) cleanStopped() error {
	if c.cleanup == nil {
		return nil
	}
	if err := c.cleanup.Stop(); err != nil {
		return err
	}
	if _, err := c.store.Exec("DELETE FROM system_changes WHERE kind='kernel' AND id=1"); err != nil {
		return err
	}
	c.cleanup = nil
	return nil
}
func (c *core) step(a *attempt, step port.ConnectStep) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.ctx.Err() != nil {
		return false
	}
	if c.s.Connection.State == port.StateConnecting {
		c.s.Connection.Step = step
		c.changed()
	}
	return true
}

type stage struct {
	step port.ConnectStep
	run  func() *port.Problem
}

func (c *core) runSteps(a *attempt, stages ...stage) *port.Problem {
	for _, stage := range stages {
		if !c.step(a, stage.step) {
			return nil
		}
		problem := stage.run()
		if a.ctx.Err() != nil {
			return nil
		}
		if problem != nil {
			return problem
		}
	}
	return nil
}

func (c *core) start(a *attempt, b *client.Bundle, cfg *mihomo.Config) (*port.Egress, *port.Problem) {
	c.control.Lock()
	defer c.control.Unlock()
	if c.cleanStopped() != nil {
		return nil, &port.Problem{Code: port.ProblemKernelStart, Detail: "previous kernel cleanup failed"}
	}
	var owner net.Conn
	if a.mode == port.ModeTUN {
		var state port.HelperState
		state, _, owner = c.helper.openStatus(a.ctx, c.opts.Helper.Version)
		if state.State != port.HelperReady {
			if a.ctx.Err() != nil {
				return nil, nil
			}
			state.Problem = reason(port.ProblemHelperUnavailable)
			a.mode = port.ModeSystemProxy
		}
		c.mu.Lock()
		c.s.Helper = state
		c.changed()
		c.mu.Unlock()
	}
	// Until launch transfers ownership, cancellation or failed validation
	// still has to release the checked socket.
	defer func() {
		if owner != nil {
			owner.Close()
		}
	}()
	var profile diagnostics.Profile
	var observed *port.Egress
	problem := c.runSteps(a,
		stage{port.StepValidateConfig, func() *port.Problem {
			if !c.Snapshot().At.Before(b.LeaseExpiresAt) {
				return reason(port.ProblemLeaseExpired)
			}
			if owner != nil {
				profile = diagnostics.NewTUNProfile(*cfg)
				return nil
			}
			g, problem := c.validate(a.ctx, *cfg)
			if problem != nil {
				return problem
			}
			var err error
			profile, err = diagnostics.NewProfile(g)
			if err != nil {
				return reason(port.ProblemConfigGenerate)
			}
			return nil
		}},
		stage{port.StepStartKernel, func() *port.Problem {
			if owner == nil {
				return c.launch(a, cfg, profile, runtime.GOOS)
			}
			p := c.launchTUN(a, owner, *cfg, profile)
			if p == nil {
				owner = nil
			}
			return p
		}},
		stage{port.StepEstablish, func() *port.Problem {
			return c.manager.checkReachability(a.ctx, cfg.Selected, b.ControlPlane.ProbeHost)
		}},
		stage{port.StepVerifyEgress, func() *port.Problem {
			c.mu.Lock()
			probe := c.probe
			c.mu.Unlock()
			observed = verify(a.ctx, c.clock, c.manager, diagRequest(b, cfg.Selected, probe, profile))
			return nil
		}})
	return observed, problem
}

func (c *core) launch(a *attempt, cfg *mihomo.Config, profile diagnostics.Profile, goos string) *port.Problem {
	var journalFailed atomic.Bool
	notify := func(e mihomo.Event) {
		switch e.Kind {
		case "started", "config-applied":
			_, err := c.store.Exec("INSERT OR REPLACE INTO system_changes(id,pid,executable,config_path) VALUES(1,?,?,?)", e.PID, e.Binary, e.ConfigPath)
			if err != nil {
				journalFailed.Store(true)
				a.cancel()
			}
		case "exited":
			select {
			case a.exited <- struct{}{}:
			default:
			}
		}
	}
	// Never reuse the temporary ports from validation. StartBinary
	// chooses the launch ports on systems without the Windows pool split.
	if goos == "windows" && !windowsListenerPorts(cfg, loopbackPortFree) {
		return &port.Problem{Code: port.ProblemKernelStart, Detail: "no free TCP/UDP listener pair outside the default dynamic range"}
	}
	m, e := mihomo.StartBinary(a.ctx, mihomo.Options{DataDir: c.dir, Binary: c.opts.Kernel.Path, SHA256: c.opts.Kernel.SHA256, Clock: c.clock, Restart: &mihomo.RestartPolicy{}, Notify: notify}, *cfg)
	if e != nil {
		c.store.Exec("DELETE FROM system_changes WHERE kind='kernel' AND id=1")
		if errors.Is(e, mihomo.ErrIntegrity) {
			return reason(port.ProblemKernelIntegrity)
		}
		if a.ctx.Err() != nil {
			return nil
		}
		problem := reason(port.ProblemKernelStart)
		switch {
		case errors.Is(e, context.DeadlineExceeded):
			problem.Detail = "kernel readiness deadline exceeded"
		case errors.Is(e, mihomo.ErrConfigKernelReject):
			problem.Detail = "staged configuration rejected"
		case errors.Is(e, mihomo.ErrConfigGenerate):
			problem.Detail = "could not generate launch configuration"
		}
		return problem
	}
	cfg.MixedPort = int(netip.MustParseAddrPort(m.MixedAddress()).Port())
	cfg.DNSPort = int(netip.MustParseAddrPort(m.DNSAddress()).Port())
	c.mu.Lock()
	c.manager = &systemKernel{m}
	c.running = *cfg
	c.profile = profile
	c.s.LocalProxy = &port.LocalProxy{Host: "127.0.0.1", Port: cfg.MixedPort}
	c.changed()
	c.mu.Unlock()
	if journalFailed.Load() {
		return reason(port.ProblemKernelStart)
	}
	return nil
}
func establish(ctx context.Context, mixedAddress, host string) *port.Problem {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	d, e := proxy.SOCKS5("tcp", mixedAddress, nil, &net.Dialer{})
	if e != nil {
		return &port.Problem{Code: port.ProblemNodeUnreachable, Detail: "SOCKS dialer initialization failed"}
	}
	conn, e := d.(proxy.ContextDialer).DialContext(ctx, "tcp", net.JoinHostPort(host, "443"))
	if e != nil {
		return &port.Problem{Code: port.ProblemNodeUnreachable, Detail: "mixed listener or SOCKS negotiation failed"}
	}
	defer conn.Close()
	// The mixed listener can accept the tunnel before dialing the node.
	// A negotiated version means the peer sent ServerHello, even if
	// certificate verification or the rest of the handshake fails.
	peer := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	_ = peer.HandshakeContext(ctx)
	if peer.ConnectionState().Version == 0 {
		return &port.Problem{Code: port.ProblemNodeUnreachable, Detail: "probe did not send TLS ServerHello"}
	}
	return nil
}

func (c *core) connected(a *attempt, id string, eg *port.Egress, version int64) {
	c.s.ActiveMode = a.mode
	c.setState(port.StateConnected, id, nil)
	c.s.Connection.Egress = eg
	c.wg.Go(func() {
		if eg != nil {
			c.api.AckEgress(a.ctx, version, eg.IP)
		}
		c.RunDiagnostics(a.ctx)
	})
}
func (c *core) monitor(a *attempt, cfg mihomo.Config) {
	var failure *port.Problem
	defer func() { c.finish(a, failure) }()
	misses := 0
	for a.ctx.Err() == nil {
		t := c.clock.NewTimer(30 * time.Second)
		select {
		case <-a.ctx.Done():
			t.Stop()
			return
		case <-a.exited:
			failure = reason(port.ProblemKernelExited)
		case <-t.C():
			c.mu.Lock()
			m, b, id := c.manager, c.bundle, c.s.Connection.AllocationID
			c.mu.Unlock()
			if m == nil || b == nil {
				return
			}
			if tun, ok := m.(*tunKernel); ok && !c.tunRunning(a.ctx, tun) {
				failure = reason(port.ProblemKernelExited)
				break
			}
			if m.checkReachability(a.ctx, id, b.ControlPlane.ProbeHost) == nil {
				misses = 0
				continue
			}
			misses++
			if misses < 2 {
				continue
			}
			failure = reason(port.ProblemNodeUnreachable)
		}
		t.Stop()
		c.mu.Lock()
		b := c.bundle
		id := c.s.Connection.AllocationID
		if b == nil || allocation(b, id) == nil || a.ctx.Err() != nil {
			c.mu.Unlock()
			return
		}
		cfg = kernelConfigKeepingPorts(b, id, cfg)
		policy := b.Policy.Reconnect
		c.setState(port.StateReconnecting, id, failure)
		c.s.Connection.MaxAttempts = policy.MaxAttempts
		c.mu.Unlock()
		if policy.MaxAttempts == 0 {
			return
		}
		if err := c.stopManager(true); err != nil {
			a.cleanupErr = err
			failure = reason(port.ProblemKernelStart)
			return
		}
		previousMode := a.mode
		for n := 1; ; n++ {
			if a.ctx.Err() != nil || n > policy.MaxAttempts {
				return
			}
			c.mu.Lock()
			c.s.Connection.Attempt = n
			delay := time.Duration(policy.BackoffSeconds[min(n, len(policy.BackoffSeconds))-1]) * time.Second
			t = c.clock.NewTimer(delay)
			c.changed()
			c.mu.Unlock()
			select {
			case <-a.ctx.Done():
				t.Stop()
				return
			case <-t.C():
			}
			c.mu.Lock()
			b = c.bundle
			c.mu.Unlock()
			if allocation(b, id) == nil {
				return
			}
			cfg = kernelConfigKeepingPorts(b, id, cfg)
			select {
			case <-a.exited:
			default:
			}
			eg, p := c.start(a, b, &cfg)
			if a.ctx.Err() != nil {
				return
			}
			if p != nil {
				failure = p
				if n == policy.MaxAttempts || p.Code == port.ProblemTUNFailed {
					return
				}
				if err := c.stopManager(true); err != nil {
					a.cleanupErr = err
					return
				}
				continue
			}
			c.proxyMu.Lock()
			if previousMode == port.ModeTUN && a.mode == port.ModeSystemProxy && c.proxy.supported() && c.Snapshot().SystemProxy.Enabled {
				c.proxy.set(a.ctx, cfg.MixedPort, cfg.APIHosts)
			}
			c.mu.Lock()
			if a.ctx.Err() == nil {
				c.publishProxyLocked(c.s.SystemProxy.Enabled)
				c.connected(a, id, eg, b.Version)
			}
			c.mu.Unlock()
			c.proxyMu.Unlock()
			failure = nil
			misses = 0
			break
		}
	}
}
func kernelConfigKeepingPorts(b *client.Bundle, id string, old mihomo.Config) mihomo.Config {
	cfg := kernelConfig(b, id)
	cfg.MixedPort = old.MixedPort
	cfg.DNSPort = old.DNSPort
	return cfg
}
