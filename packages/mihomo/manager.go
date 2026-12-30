package mihomo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

var ErrConfigKernelReject = errors.New("kernel rejected configuration")

type RestartPolicy struct {
	MaxAttempts int
	Backoff     []time.Duration
	Window      time.Duration
}
type Event struct {
	Kind               string // started, config-applied, exited, restarting, restarted or exhausted
	PID                int
	Binary, ConfigPath string
	Attempt            int
	Err                error
}
type Options struct {
	DataDir        string
	Binary, SHA256 string
	Clock          port.Clock
	Restart        *RestartPolicy
	Notify         func(Event)
}
type wallClock struct{}
type wallTimer struct{ *time.Timer }

func (w wallTimer) C() <-chan time.Time               { return w.Timer.C }
func (wallClock) Now() time.Time                      { return time.Now() }
func (wallClock) NewTimer(d time.Duration) port.Timer { return wallTimer{time.NewTimer(d)} }

type Manager struct {
	mu                                         sync.Mutex
	dir, extra, socket, binary, digest, active string
	env                                        []string
	cfg                                        Generated
	cmd                                        *exec.Cmd
	startupLog                                 string
	client                                     *http.Client
	ctx                                        context.Context
	cancel                                     context.CancelFunc
	done                                       chan struct{}
	clock                                      port.Clock
	policy                                     RestartPolicy
	notify                                     func(Event)
}

func (m *Manager) event(kind string, attempt int, err error) {
	if m.notify == nil {
		return
	}
	e := Event{Kind: kind, Attempt: attempt, Err: err, Binary: m.binary, ConfigPath: m.active}
	if m.cmd != nil {
		e.PID = m.cmd.Process.Pid
	}
	m.notify(e)
}

func (m *Manager) verifyBinary() error {
	f, err := os.Open(m.binary)
	if err != nil {
		return err
	}
	defer f.Close()
	return verify(f, m.digest)
}

func (m *Manager) stage(ctx context.Context, g Generated) (string, error) {
	if err := m.verifyBinary(); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(m.dir, "config-*.json")
	if err != nil {
		return "", err
	}
	err = json.NewEncoder(f).Encode(g.document(m.socket))
	if err = errors.Join(err, f.Close()); err == nil {
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		stop := context.AfterFunc(m.ctx, cancel)
		defer stop()
		cmd := exec.CommandContext(ctx, m.binary, "-t", "-d", m.dir, "-f", f.Name())
		cmd.Env = m.env
		output := new(startupOutput)
		cmd.Stdout, cmd.Stderr = output, output
		if _, err = output.finish(cmd.Run()); err != nil {
			err = fmt.Errorf("%w: mihomo -t: %w", ErrConfigKernelReject, err)
		}
	}
	if err != nil {
		return "", errors.Join(err, os.Remove(f.Name()))
	}
	return f.Name(), nil
}

// Start uses the pinned archive. An empty cache uses AINM_MIHOMO_CACHE or the user cache.
func Start(ctx context.Context, cache string, c Config) (*Manager, error) {
	return start(ctx, Options{}, cache, c, true)
}

// StartBinary supervises the caller's executable and verifies its SHA-256 before each execution.
func StartBinary(ctx context.Context, o Options, c Config) (*Manager, error) {
	return start(ctx, o, "", c, false)
}
func start(ctx context.Context, o Options, cache string, c Config, archive bool) (*Manager, error) {
	g, err := generateContext(ctx, c)
	if err != nil {
		return nil, err
	}
	dir, err := privateDir(o.DataDir)
	if err != nil {
		return nil, err
	}
	m := &Manager{dir: dir, cfg: g, clock: o.Clock, notify: o.Notify, done: make(chan struct{})}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	ok := false
	defer func() {
		if !ok {
			m.cancel()
			os.RemoveAll(dir)
			if m.extra != "" {
				os.RemoveAll(m.extra)
			}
		}
	}()
	m.dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	var env string
	m.socket, m.extra, env, err = endpoint(m.dir)
	if err != nil {
		return nil, err
	}
	m.env = make([]string, 0)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		if !strings.HasPrefix(key, "CLASH_") && key != "LISTEN_NAMEDPIPE_SDDL" {
			m.env = append(m.env, entry)
		}
	}
	if env != "" {
		m.env = append(m.env, env)
	}
	if m.clock == nil {
		m.clock = wallClock{}
	}
	m.policy = RestartPolicy{3, []time.Duration{100 * time.Millisecond, 300 * time.Millisecond, time.Second}, time.Minute}
	if o.Restart != nil {
		m.policy = *o.Restart
		m.policy.Backoff = slices.Clone(o.Restart.Backoff)
		if m.policy.Window == 0 {
			m.policy.Window = time.Minute
		}
	}
	if m.policy.MaxAttempts < 0 || m.policy.Window <= 0 {
		return nil, errors.New("invalid restart policy")
	}
	for _, d := range m.policy.Backoff {
		if d < 0 {
			return nil, errors.New("negative restart delay")
		}
	}
	if archive {
		m.binary, err = Unpack(ctx, cache, m.dir)
		if err == nil {
			m.digest, err = fileDigest(m.binary)
		}
	} else {
		if o.Binary == "" || len(o.SHA256) != 64 {
			return nil, errors.New("missing executable path or SHA-256")
		}
		m.binary, err = filepath.Abs(o.Binary)
		m.digest = o.SHA256
	}
	if err != nil {
		return nil, err
	}
	m.client = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx, m.socket) }}}
	m.active, err = m.stage(ctx, g)
	if err != nil {
		return nil, err
	}
	if err = m.launch(ctx, 0); err != nil {
		m.client.CloseIdleConnections()
		return nil, err
	}
	ok = true
	go m.supervise()
	return m, nil
}

func (m *Manager) launch(ctx context.Context, attempt int) error {
	if err := m.verifyBinary(); err != nil {
		return err
	}
	cmd := exec.Command(m.binary, "-d", m.dir, "-f", m.active)
	cmd.Env = m.env
	output := new(startupOutput)
	cmd.Stdout, cmd.Stderr = output, output
	if err := cmd.Start(); err != nil {
		return err
	}
	m.cmd = cmd
	m.event("started", attempt, nil)
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	err := m.awaitStartup(ctx)
	if err != nil {
		// Shutdown can interrupt startup before supervise owns Wait.
		done := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(done)
		}()
		_ = stopProcess(cmd.Process, done, m.gracefulStop())
		<-done
		m.cmd = nil
	}
	m.startupLog, err = output.finish(err)
	return err
}

// StartupLog returns the sanitized startup output of the latest launch.
func (m *Manager) StartupLog() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.startupLog
}

func (m *Manager) awaitStartup(ctx context.Context) error {
	// First establish that the initial ApplyConfig has reached the
	// listeners. The controller alone may start even before ApplyConfig.
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		err := m.ready(ctx, m.cfg)
		if err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), err)
		case <-tick.C:
		}
	}
	return m.applyAndCheck(ctx, m.active, m.cfg)
}

func (m *Manager) supervise() {
	defer close(m.done)
	var history []time.Time
	for {
		err := m.cmd.Wait()
		m.mu.Lock()
		if m.ctx.Err() != nil {
			m.cmd = nil
			m.mu.Unlock()
			return
		}
		m.event("exited", 0, err)
		m.cmd = nil
		for {
			now := m.clock.Now()
			history = slices.DeleteFunc(history, func(t time.Time) bool { return !t.Add(m.policy.Window).After(now) })
			if len(history) >= m.policy.MaxAttempts {
				m.event("exhausted", len(history), err)
				m.mu.Unlock()
				return
			}
			attempt := len(history) + 1
			delay := time.Duration(0)
			if len(m.policy.Backoff) > 0 {
				delay = m.policy.Backoff[min(attempt, len(m.policy.Backoff))-1]
			}
			m.event("restarting", attempt, err)
			timer := m.clock.NewTimer(delay)
			m.mu.Unlock()
			select {
			case <-m.ctx.Done():
				timer.Stop()
				return
			case <-timer.C():
			}
			m.mu.Lock()
			if m.ctx.Err() != nil {
				m.mu.Unlock()
				return
			}
			history = append(history, m.clock.Now())
			if err = m.launch(m.ctx, attempt); err == nil {
				m.event("restarted", attempt, nil)
				break
			}
			if m.ctx.Err() != nil {
				m.mu.Unlock()
				return
			}
		}
		m.mu.Unlock()
	}
}

func (m *Manager) PID() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd == nil {
		return 0
	}
	return m.cmd.Process.Pid
}
func (m *Manager) Socket() string { return m.socket }
func (m *Manager) MixedAddress() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return loopback(m.cfg.MixedPort)
}
func (m *Manager) DNSAddress() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return loopback(m.cfg.DNSPort)
}

func (m *Manager) request(ctx context.Context, method, path string, body []byte, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("kernel controller %s: %s", method, res.Status)
	}
	if out != nil {
		return json.NewDecoder(res.Body).Decode(out)
	}
	return nil
}

func (m *Manager) ready(ctx context.Context, g Generated) error {
	var v struct{ Version string }
	if err := m.request(ctx, "GET", "/version", nil, &v); err != nil {
		return err
	}
	if strings.TrimPrefix(v.Version, "v") != strings.TrimPrefix(Version, "v") {
		return errors.New("unexpected kernel version")
	}
	var state struct {
		Mode      string
		MixedPort int `json:"mixed-port"`
		Tun       struct {
			Enable bool
			Device string
		}
	}
	if err := m.request(ctx, "GET", "/configs", nil, &state); err != nil {
		return err
	}
	if !strings.EqualFold(state.Mode, g.mode) || state.MixedPort != g.MixedPort {
		return errors.New("kernel configuration pending")
	}
	if g.DNSPort != 0 {
		dns, err := (&net.Dialer{}).DialContext(ctx, "tcp4", loopback(g.DNSPort))
		if err != nil {
			return err
		}
		dns.Close()
	} else if !state.Tun.Enable || state.Tun.Device != tunDevice {
		return errors.New("kernel TUN configuration pending")
	}
	if g.mode == "global" {
		// Read back both selectors exactly as the kernel initialized them.
		for _, selection := range []struct{ group, want string }{{"GLOBAL", Group}, {Group, g.selected}} {
			var state struct{ Now string }
			if err := m.request(ctx, "GET", "/proxies/"+selection.group, nil, &state); err != nil {
				return err
			}
			if state.Now != selection.want {
				return fmt.Errorf("unexpected initial selection for %s", selection.group)
			}
		}
		return nil
	}
	return m.selectAllocation(ctx, g.selected)
}

// In v1.19.34 hub/route/configs.go waits for executor.ApplyConfig.
// Its mutex serializes applications through tunnel.OnRunning, including
// provider initialization. Issue one synchronous PUT, then verify the
// resulting listeners and selectors for both system proxy and TUN.
func (m *Manager) applyAndCheck(ctx context.Context, path string, g Generated) error {
	body, _ := json.Marshal(map[string]string{"path": path})
	if err := m.request(ctx, "PUT", "/configs?force=true", body, nil); err != nil {
		return fmt.Errorf("waiting for kernel initialization: %w", err)
	}
	return m.ready(ctx, g)
}
func (m *Manager) Reload(ctx context.Context, c Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil || m.cmd == nil {
		return errors.New("kernel stopped")
	}
	if (m.cfg.MixedPort == 0) != (c.TUN != nil) {
		return fmt.Errorf("%w: changing the connection mode requires a new kernel", ErrConfigGenerate)
	}
	if c.Selected == "" {
		c.Selected = m.cfg.selected
	}
	c.MixedPort = m.cfg.MixedPort
	c.DNSPort = m.cfg.DNSPort
	g, err := generateContext(ctx, c)
	if err != nil {
		return err
	}
	return m.replace(ctx, g)
}

func (m *Manager) replace(ctx context.Context, g Generated) error {
	path, err := m.stage(ctx, g)
	if err != nil {
		return err
	}
	if err = m.applyAndCheck(ctx, path, g); err != nil {
		return m.rollback(path, errors.Join(ErrConfigKernelReject, err))
	}
	return m.commitConfig(path, g)
}

// A failed or cancelled controller request may already have applied.
func (m *Manager) rollback(path string, cause error) error {
	ctx, cancel := context.WithTimeout(m.ctx, 4*time.Second)
	defer cancel()
	revert := m.applyAndCheck(ctx, m.active, m.cfg)
	if revert != nil {
		_ = m.cmd.Process.Kill()
	}
	return errors.Join(cause, revert, os.Remove(path))
}

func (m *Manager) commitConfig(path string, g Generated) error {
	if err := os.Remove(m.active); err != nil && !os.IsNotExist(err) {
		return m.rollback(path, err)
	}
	m.active = path
	m.cfg = g
	m.event("config-applied", 0, nil)
	return nil
}

// Only Linux TUN owns routing rules. System proxy keeps its immediate stop.
func (m *Manager) gracefulStop() bool {
	return runtime.GOOS == "linux" && m.cfg.MixedPort == 0
}

func stopProcess(p *os.Process, done <-chan struct{}, graceful bool) error {
	if graceful {
		if err := p.Signal(syscall.SIGTERM); err != nil {
			return err
		}
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-done:
			return nil
		case <-timer.C:
		}
	}
	return p.Kill()
}

func (m *Manager) Stop() error {
	m.cancel()
	m.mu.Lock()
	cmd, graceful := m.cmd, m.gracefulStop()
	m.mu.Unlock()

	// supervise owns Wait and needs m.mu to finish.
	if cmd != nil {
		if err := stopProcess(cmd.Process, m.done, graceful); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return err
		}
	}
	<-m.done
	var err error
	m.client.CloseIdleConnections()
	if m.extra != "" {
		err = errors.Join(err, os.RemoveAll(m.extra))
	}
	return errors.Join(err, os.RemoveAll(m.dir))
}
