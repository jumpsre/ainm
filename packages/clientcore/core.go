package clientcore

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore/internal/client"
	"github.com/jumpsre/ainm/packages/diagnostics"
	"github.com/jumpsre/ainm/packages/mihomo"
)

type core struct {
	modeMu         sync.Mutex // serializes helper administration, mode changes and Connect admission
	helper         *helperIPC
	runningProbe   string     // protected by control
	proxyMu        sync.Mutex // serializes platform operations and the connected transition
	proxy          proxyJournal
	cleanup        kernelBackend // protected by control
	running        mihomo.Config // protected by control
	lastInvalid    *port.Problem
	generation     uint64
	disconnects    uint64     // explicit Disconnect calls, including while already idle
	mu             sync.Mutex // snapshot, subscriptions, live connection and operation lifetime
	reconcileMu    sync.Mutex
	control        sync.Mutex // serializes changes to the running manager
	wg             sync.WaitGroup
	closed         bool
	closeDone      chan struct{}
	closeErr       error
	ctx            context.Context
	cancel         context.CancelFunc
	opts           port.Options
	dir            string
	lock           *sql.DB
	store          *client.Store
	api            *client.Client
	clock          port.Clock
	s              port.Snapshot
	bundle         *client.Bundle
	subs           map[chan struct{}]bool
	wake           chan struct{}
	sessionID      string
	syncCancel     context.CancelFunc
	manager        kernelBackend
	active         *attempt
	probe          client.ProbeConfig
	profile        diagnostics.Profile
	diagDone       chan struct{}
	diagManager    kernelBackend
	diagBundle     *client.Bundle
	diagAllocation string
	revokedIDs     map[string]bool
}
type attempt struct {
	id         string
	mode       port.ConnectionMode // used only by start and its subsequent monitor
	invalid    *port.Problem       // protected by core.mu
	cleanupErr error               // read after done closes

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	exited chan struct{}
}

func fail(code port.ErrorCode) error { return &port.Error{Code: code} }
func public(err error) error {
	var p *port.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.As(err, &p):
		return p
	}
	return fail(port.ErrInternal)
}

// New opens the private installation directory and starts the management
// workers for a restored session. The caller releases ownership with Close.
func New(o port.Options) (port.Core, error) {
	d := o.Device
	_, e := hex.DecodeString(o.Kernel.SHA256)
	if o.DataDir == "" || o.Kernel.Path == "" || len(o.Kernel.SHA256) != 64 || strings.ToLower(o.Kernel.SHA256) != o.Kernel.SHA256 || e != nil || utf8.RuneCountInString(d.Name) < 1 || utf8.RuneCountInString(d.Name) > 100 || utf8.RuneCountInString(d.ClientVersion) > 64 || (d.OS != "linux" && d.OS != "darwin" && d.OS != "windows") || (d.Arch != "amd64" && d.Arch != "arm64") {
		return nil, fail(port.ErrValidationFailed)
	}
	o.Server.Keys = slices.Clone(o.Server.Keys)
	if err := client.ValidateServer(o.Server); err != nil {
		return nil, err
	}
	o.Kernel.Path, e = filepath.Abs(o.Kernel.Path)
	if e != nil {
		return nil, public(e)
	}
	if path, err := filepath.EvalSymlinks(o.Kernel.Path); err == nil {
		o.Kernel.Path = path
	}
	dir, e := filepath.Abs(o.DataDir)
	if e != nil {
		return nil, public(e)
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return nil, public(e)
	}
	dir, e = filepath.EvalSymlinks(dir)
	if e != nil {
		return nil, public(e)
	}
	if e = protectDirectory(dir); e != nil {
		return nil, public(e)
	}
	lock, e := directoryLock(dir)
	if e != nil {
		return nil, public(e)
	}
	ok := false
	defer func() {
		if !ok {
			lock.Close()
		}
	}()
	store, e := client.OpenStore(dir)
	if e != nil {
		return nil, public(e)
	}
	defer func() {
		if !ok {
			store.Close()
		}
	}()
	proxy := newProxyJournal(store, o.ManageSystemProxy)
	enabled, e := store.SystemProxyEnabled()
	if e != nil {
		return nil, public(e)
	}
	if e = recoverKernel(store, dir); e != nil {
		return nil, public(e)
	}
	work, e := createWorkDir(store, dir)
	if e != nil {
		return nil, public(e)
	}
	defer func() {
		if !ok {
			os.RemoveAll(work)
		}
	}()
	api, e := client.New(store, o)
	if e != nil {
		if errors.Is(e, port.ErrServerUntrusted) {
			return nil, fail(port.ErrValidationFailed)
		}
		return nil, public(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &core{ctx: ctx, cancel: cancel, opts: o, dir: work, lock: lock, store: store, api: api, clock: api.Clock, subs: make(map[chan struct{}]bool), wake: make(chan struct{}, 1), closeDone: make(chan struct{})}
	c.proxy = proxy
	c.s.SystemProxy = c.proxy.state(enabled)
	c.s.ConnectionMode, e = store.ConnectionMode()
	if e != nil {
		cancel()
		return nil, public(e)
	}
	if runtime.GOOS == "linux" && o.Helper.Path != "" && o.Helper.Version != "" && o.Helper.SHA256 != "" {
		c.helper = newHelperIPC(o.Helper.Socket)
	}
	c.s.Helper, _ = c.helper.status(ctx, o.Helper.Version)
	c.s.Connection = port.ConnectionStatus{State: port.StateDisconnected, Since: c.clock.Now()}
	c.s.Diagnostics = initialDiagnostics()
	c.reconcile()
	c.wg.Go(c.watch)
	if c.proxy.supported() {
		c.wg.Go(c.watchProxy)
	}
	ok = true
	return c, nil
}

func initialDiagnostics() port.DiagnosticsState {
	s := port.DiagnosticsState{Verdict: port.VerdictUnknown}
	for _, kind := range []port.DiagKind{port.DiagEgress, port.DiagDNS, port.DiagIPv6, port.DiagDirect, port.DiagWebRTC, port.DiagTimezone} {
		status := port.DiagUnknown
		if kind == port.DiagWebRTC || kind == port.DiagTimezone {
			status = port.DiagComingSoon
		}
		s.Items = append(s.Items, port.DiagItem{Kind: kind, Status: status})
	}
	return s
}

func (c *core) changed() {
	c.s.Seq++
	for ch := range c.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	select {
	case c.wake <- struct{}{}:
	default:
	}
}
func (c *core) Snapshot() port.Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		at := later(c.s.At, c.clock.Now())
		expiredDiag := !c.s.Diagnostics.CheckedAt.IsZero() && c.s.At.Before(c.s.Diagnostics.ExpiresAt) && !at.Before(c.s.Diagnostics.ExpiresAt)
		c.s.At = at
		if expiredDiag {
			c.s.Diagnostics = diagnostics.At(c.s.Diagnostics, at)
			c.changed()
		}
		if cfg := &c.s.Config; cfg.Valid && !at.Before(cfg.LeaseExpiresAt) {
			cfg.Valid = false
			cfg.Invalid = reason(port.ProblemLeaseExpired)
			c.changed()
		}
	}
	return c.s
}
func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
func (c *core) Subscribe() (<-chan struct{}, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan struct{}, 1)
	if c.closed {
		close(ch)
	} else {
		c.subs[ch] = true
	}
	return ch, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.subs[ch] {
			delete(c.subs, ch)
			close(ch)
		}
	}
}
func (c *core) begin(ctx context.Context) (context.Context, func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, nil, fail(port.ErrClosed)
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(c.ctx, cancel)
	c.wg.Add(1)
	return ctx, func() { stop(); cancel(); c.wg.Done() }, nil
}
func (c *core) call(ctx context.Context, fn func(context.Context) error) error {
	ctx, end, e := c.begin(ctx)
	if e != nil {
		return e
	}
	defer end()
	e = fn(ctx)
	c.reconcile()
	return public(e)
}
func (c *core) SetServer(ctx context.Context, u string) error {
	return c.call(ctx, func(ctx context.Context) error { return c.api.SetServer(ctx, u) })
}
func (c *core) ConfirmServer(ctx context.Context, keys []string) error {
	return c.call(ctx, func(ctx context.Context) error { return c.api.ConfirmServer(ctx, keys) })
}
func (c *core) Login(ctx context.Context, r port.LoginRequest) error {
	return c.call(ctx, func(ctx context.Context) error { return c.api.Login(ctx, r) })
}
func (c *core) ChangePassword(ctx context.Context, old, next string) error {
	return c.call(ctx, func(ctx context.Context) error { return c.api.ChangePassword(ctx, old, next) })
}
func (c *core) Logout(ctx context.Context) error {
	return c.call(ctx, func(ctx context.Context) error {
		if e := c.Disconnect(ctx); e != nil {
			return e
		}
		return c.api.Logout(ctx)
	})
}
func (c *core) RefreshConfig(ctx context.Context) error {
	return c.call(ctx, func(ctx context.Context) error { return c.api.Fetch(ctx, false, c.apply) })
}
func (c *core) Logs(ctx context.Context, q port.LogQuery) ([]port.LogEntry, error) {
	ctx, end, e := c.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer end()
	c.mu.Lock()
	tun, _ := c.manager.(*tunKernel)
	c.mu.Unlock()
	if tun != nil && (q.Kind == "" || q.Kind == port.LogConnection) {
		// Previously stored pages remain readable during an IPC outage.
		_ = tun.readLogs(ctx, c.store)
	}
	v, e := c.store.Logs(ctx, q)
	return v, public(e)
}
func (c *core) Preference(key string) (string, bool) {
	_, end, e := c.begin(context.Background())
	if e != nil {
		return "", false
	}
	defer end()
	return c.store.Preference(key)
}
func (c *core) SetPreference(key, value string) error {
	_, end, e := c.begin(context.Background())
	if e != nil {
		return e
	}
	defer end()
	return public(c.store.SetPreference(key, value))
}

func (c *core) watch() {
	for c.ctx.Err() == nil {
		c.reconcile()
		c.mu.Lock()
		now := c.clock.Now()
		deadline := now.Add(time.Minute)
		if cfg := c.s.Config; cfg.Valid && cfg.LeaseExpiresAt.Before(deadline) {
			deadline = cfg.LeaseExpiresAt
		}
		if diag := c.s.Diagnostics; !diag.CheckedAt.IsZero() && c.s.At.Before(diag.ExpiresAt) && diag.ExpiresAt.Before(deadline) {
			deadline = diag.ExpiresAt
		}
		timer := c.clock.NewTimer(deadline.Sub(now))
		c.mu.Unlock()
		if !c.clock.Now().Before(deadline) {
			timer.Stop()
			continue
		}
		select {
		case <-c.ctx.Done():
		case <-c.api.Changes():
		case <-c.wake:
		case <-timer.C():
		}
		timer.Stop()
	}
}

func (c *core) reconcile() {
	c.reconcileMu.Lock()
	defer c.reconcileMu.Unlock()
	st := c.api.State()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	previous := c.s
	previousBundle := c.bundle
	at := later(later(c.s.At, c.clock.Now()), st.At)
	session := ""
	if st.Session.Status == port.SessionSignedIn {
		session = st.Server.BaseURL + "/" + st.Session.User.ID + "/" + st.Session.DeviceID
	}
	sessionChanged := session != c.sessionID || session != "" && c.generation != st.Generation
	b := st.Bundle
	cfg := c.s.Config
	if b != c.bundle || sessionChanged {
		selected := ""
		if b != nil {
			selected = c.store.Selection(b.UserID)
		}
		next := bundleView(b, selected)
		if !sessionChanged && b != nil && c.bundle != nil {
			old := make(map[string]*port.Delay, len(cfg.Allocations))
			for _, a := range cfg.Allocations {
				if a.Delay != nil {
					old[a.ID] = a.Delay
				}
			}
			for i, a := range next.Allocations {
				if d := old[a.ID]; d != nil && reflect.DeepEqual(allocation(c.bundle, a.ID), allocation(b, a.ID)) {
					next.Allocations[i].Delay = d
				}
			}
		}
		cfg = next
	}
	cfg.Rejected = st.Rejected
	cfg.Valid = b != nil && at.Before(b.LeaseExpiresAt)
	cfg.Invalid = nil
	var invalid *port.Problem
	switch {
	case b != nil && !cfg.Valid:
		cfg.Invalid = reason(port.ProblemLeaseExpired)
	case b == nil && st.Rejected != nil:
		cfg.Invalid = &st.Rejected.Problem
	case b != nil && cfg.Selected != "" && allocation(b, cfg.Selected) == nil:
		invalid = reason(port.ProblemAllocationRevoked)
	}
	if cfg.Invalid != nil && (!reflect.DeepEqual(cfg.Invalid, c.lastInvalid) || c.active != nil) {
		invalid = cfg.Invalid
	}
	c.lastInvalid = cfg.Invalid
	if invalid != nil || sessionChanged && previous.Connection.State != port.StateDisconnected {
		if b != nil && cfg.Selected != "" {
			c.store.SetSelection(b.UserID, "")
		}
		cfg.Selected = ""
		c.haltLocked(invalid)
	} else if cfg.Valid && previous.Config.Invalid != nil && c.s.Connection.State == port.StateConfigInvalid {
		c.setState(port.StateDisconnected, "", nil)
	}
	c.s.At = at
	c.s.Session = st.Session
	c.s.Server = st.Server
	c.s.Sync = st.Sync
	c.s.RememberAvailable = st.RememberAvailable
	c.bundle = b
	if sessionChanged {
		c.revokedIDs = nil
		if session != "" && st.Session.Remembered {
			c.revokedIDs = c.store.Revoked()
		}
	}
	if b != previousBundle && b != nil {
		removed := false
		for id := range c.revokedIDs {
			if allocation(b, id) == nil {
				delete(c.revokedIDs, id)
				removed = true
			}
		}
		if removed && st.Session.Remembered {
			c.store.SaveRevoked(c.revokedIDs)
		}
	}
	c.s.Config = cfg
	c.probe = st.Probe
	if !sessionChanged && b != nil && previousBundle != b && c.manager != nil && c.s.Connection.State == port.StateConnected {
		id := c.s.Connection.AllocationID
		if selected := allocation(b, id); selected != nil {
			eg := c.s.Connection.Egress
			if previousBundle != nil && previousBundle.Version == b.Version && reflect.DeepEqual(previousBundle.ControlPlane, b.ControlPlane) && eg != nil {
				lifetime := c.active.ctx
				c.wg.Go(func() { c.api.AckEgress(lifetime, b.Version, eg.IP) })
			} else {
				// A bundle can remove another allocation while this one stays
				// connected. Keep its measurement visible during verification.
				old := allocation(previousBundle, id)
				if old == nil || old.IP.Address != selected.IP.Address || !reflect.DeepEqual(old.Node.Node, selected.Node.Node) {
					c.s.Connection.Egress = nil
				}
				m, a := c.manager, c.active
				c.wg.Go(func() { c.checkApplied(a, m, b, id) })
			}
		}
	}
	if sessionChanged {
		// A blocked worker has stopped its requests and owns the remaining
		// lifetime of its event stream, including the closing-event deadline.
		if c.syncCancel != nil && st.Session.Status != port.SessionBlocked {
			c.syncCancel()
			c.syncCancel = nil
		}
		c.generation = st.Generation
		c.s.Diagnostics = initialDiagnostics()
		if session != "" && st.Session.Remembered {
			if saved, err := c.store.LoadDiagnostics(); err == nil && len(saved.Items) != 0 {
				c.s.Diagnostics = saved
			}
		}
		c.sessionID = session
		if session != "" {
			c.startSync()
		}
	}
	c.s.Diagnostics = diagnostics.At(c.s.Diagnostics, c.s.At)
	previous.At = c.s.At
	if !reflect.DeepEqual(previous, c.s) {
		c.changed()
	}
	c.mu.Unlock()
}

// startSync is called under mu after the session snapshot is installed.
func (c *core) startSync() {
	ctx, cancel := context.WithCancel(c.ctx)
	c.syncCancel = cancel
	c.wg.Go(func() {
		c.api.RunSync(ctx, client.Hooks{LoadProbe: true, Apply: c.apply, Connection: func() port.ConnectionStatus { return c.Snapshot().Connection }, AllocationRevoked: c.revoked})
	})
}
func bundleView(b *client.Bundle, selected string) port.ConfigState {
	if b == nil {
		return port.ConfigState{}
	}
	cfg := port.ConfigState{Version: b.Version, IssuedAt: b.IssuedAt, LeaseExpiresAt: b.LeaseExpiresAt, Mode: b.Policy.Mode, IPv6: b.Policy.IPv6, Selected: selected}
	for _, a := range b.Allocations {
		cfg.Allocations = append(cfg.Allocations, port.Allocation{ID: a.ID, Label: a.Label, IsDefault: a.IsDefault, ExpiresAt: a.ExpiresAt, IP: a.IP, Node: port.NodeInfo{ID: a.Node.ID, Name: a.Node.Name, Protocol: a.Node.Protocol, Network: a.Node.Transport.Network, Security: a.Node.Transport.Security}})
	}
	return cfg
}
func allocation(b *client.Bundle, id string) *client.Allocation {
	if b != nil {
		for i := range b.Allocations {
			if b.Allocations[i].ID == id {
				return &b.Allocations[i]
			}
		}
	}
	return nil
}
func (c *core) setState(state port.ConnectionState, id string, p *port.Problem) {
	c.store.Record(c.clock.Now(), port.LogConnection, "info", string(state), nil)
	if state == port.StateDisconnected && c.s.Helper.Problem != nil {
		switch c.s.Helper.Problem.Code {
		case port.ProblemTUNFailed, port.ProblemHelperUnavailable:
			c.s.Helper.Problem = nil
		}
	}
	if state != port.StateConnected && state != port.StateReconnecting {
		c.s.ActiveMode = ""
	}
	c.s.Connection = port.ConnectionStatus{State: state, AllocationID: id, Since: later(c.clock.Now(), c.s.At), Problem: p}
	c.changed()
}
func (c *core) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		<-c.closeDone
		return c.closeErr
	}
	hadAttempt := c.active != nil
	c.closed = true
	c.cancel()
	for ch := range c.subs {
		close(ch)
		delete(c.subs, ch)
	}
	c.mu.Unlock()
	c.wg.Wait()
	c.mu.Lock()
	c.haltLocked(nil)
	c.mu.Unlock()
	if !hadAttempt {
		c.restoreIdleProxy()
	}
	c.closeErr = public(errors.Join(c.api.Flush(), recoverKernel(c.store, filepath.Dir(c.dir)), c.store.Close(), c.lock.Close()))
	c.mu.Lock()
	c.bundle = nil
	c.api = nil
	c.opts.Secrets = nil
	c.mu.Unlock()
	close(c.closeDone)
	return c.closeErr
}
