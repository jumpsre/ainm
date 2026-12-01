// Package mihomo supervises the pinned standalone Linux kernel via its Unix controller.
package mihomo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Config contains the routing settings exercised by the feasibility prototype.
type Config struct {
	Mode  string
	Rules []string
}

type Manager struct {
	mu                  sync.Mutex
	dir, binary, active string
	cmd                 *exec.Cmd
	client              *http.Client
	stopping            bool
	done                chan struct{}
}

func (m *Manager) stage(ctx context.Context, cfg Config) (string, error) {
	f, err := os.CreateTemp(m.dir, "config-*.json")
	if err != nil {
		return "", err
	}
	settings := struct {
		Mode       string   `json:"mode"`
		Rules      []string `json:"rules"`
		Controller string   `json:"external-controller-unix"`
	}{cfg.Mode, cfg.Rules, m.Socket()}
	err = json.NewEncoder(f).Encode(settings)
	closeErr := f.Close()
	if err = errors.Join(err, closeErr); err == nil {
		var output []byte
		output, err = exec.CommandContext(ctx, m.binary, "-t", "-d", m.dir, "-f", f.Name()).CombinedOutput()
		if err != nil {
			err = fmt.Errorf("mihomo -t: %w: %s", err, output)
		}
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// Start uses the versioned archives under cache (empty selects the user test cache).
// The caller must Stop the returned manager.
func Start(ctx context.Context, cache string, cfg Config) (*Manager, error) {
	dir, err := os.MkdirTemp("", "ainm-mh-")
	if err != nil {
		return nil, err
	}
	m := &Manager{dir: dir, done: make(chan struct{})}
	m.client = &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", m.Socket())
		},
	}}
	m.binary, err = unpack(ctx, cache, dir)
	if err == nil {
		m.active, err = m.stage(ctx, cfg)
	}
	if err == nil {
		err = m.launch()
	}
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	go m.supervise()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	var lastErr error
	for {
		if lastErr = m.ready(ctx, cfg.Mode); lastErr == nil {
			return m, nil
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), lastErr, m.Stop())
		case <-m.done:
			return nil, errors.Join(fmt.Errorf("mihomo exited before readiness: %w", lastErr), m.Stop())
		case <-tick.C:
		}
	}
}

func (m *Manager) Socket() string { return filepath.Join(m.dir, "control.sock") }

func (m *Manager) launch() error {
	if err := os.Remove(m.Socket()); err != nil && !os.IsNotExist(err) {
		return err
	}
	cmd := exec.Command(m.binary, "-d", m.dir, "-f", m.active)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	m.cmd = cmd
	return nil
}

// Only the supervisor waits on children. Stop waits for the supervisor before cleanup.
func (m *Manager) supervise() {
	defer close(m.done)
	for attempts := 0; ; attempts++ {
		m.cmd.Wait()
		m.mu.Lock()
		m.cmd = nil
		stop := m.stopping
		m.mu.Unlock()
		if stop || attempts >= 3 {
			return
		}
		time.Sleep(time.Duration(attempts+1) * 100 * time.Millisecond)
		m.mu.Lock()
		if m.stopping || m.launch() != nil {
			m.mu.Unlock()
			return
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

func (m *Manager) request(ctx context.Context, method, path string, body []byte, out any) error {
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
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return fmt.Errorf("%s %s: %s: %s", method, path, res.Status, msg)
	}
	if out != nil {
		return json.NewDecoder(res.Body).Decode(out)
	}
	return nil
}

func (m *Manager) ready(ctx context.Context, wantMode string) error {
	var v struct{ Version string }
	if err := m.request(ctx, "GET", "/version", nil, &v); err != nil {
		return err
	}
	if strings.TrimPrefix(v.Version, "v") != strings.TrimPrefix(Version, "v") {
		return fmt.Errorf("unexpected Mihomo version %q", v.Version)
	}
	// Mihomo starts its controller before it applies the routing configuration.
	var state struct{ Mode string }
	if err := m.request(ctx, "GET", "/configs", nil, &state); err != nil {
		return err
	}
	if !strings.EqualFold(state.Mode, wantMode) {
		return fmt.Errorf("active mode = %q, want %q", state.Mode, wantMode)
	}
	return nil
}

func (m *Manager) apply(ctx context.Context, path string) error {
	body, err := json.Marshal(map[string]string{"path": path})
	if err != nil {
		return err
	}
	return m.request(ctx, "PUT", "/configs?force=true", body, nil)
}

// Reload keeps the last accepted file as the restart target until the new
// configuration has loaded and the controller has answered a readiness probe.
func (m *Manager) Reload(ctx context.Context, cfg Config) error {
	return m.reload(ctx, cfg, func(ctx context.Context) error {
		return m.ready(ctx, cfg.Mode)
	})
}

func (m *Manager) reload(ctx context.Context, cfg Config, check func(context.Context) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping || m.cmd == nil {
		return errors.New("mihomo is stopped")
	}
	path, err := m.stage(ctx, cfg)
	if err != nil {
		return err
	}
	if err = m.apply(ctx, path); err == nil {
		err = check(ctx)
	}
	if err != nil {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		revertErr := m.apply(rollbackCtx, m.active)
		if revertErr != nil {
			// The API outcome is uncertain. Restart from the committed file.
			_ = m.cmd.Process.Kill()
		}
		return errors.Join(err, revertErr, os.Remove(path))
	}
	old := m.active
	m.active = path
	return os.Remove(old)
}

func (m *Manager) Stop() error {
	m.mu.Lock()
	m.stopping = true
	var err error
	if m.cmd != nil {
		err = m.cmd.Process.Kill()
		if errors.Is(err, os.ErrProcessDone) {
			err = nil
		}
	}
	m.mu.Unlock()
	<-m.done
	m.client.CloseIdleConnections()
	return errors.Join(err, os.RemoveAll(m.dir))
}
