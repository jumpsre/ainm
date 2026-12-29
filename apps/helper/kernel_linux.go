package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jumpsre/ainm/packages/mihomo"
	"golang.org/x/sys/unix"
)

var errNoKernel = errors.New("no packaged kernel")

type kernel interface {
	Reload(context.Context, mihomo.Config) error
	Stop() error
	Select(context.Context, string) error
	Delay(context.Context, string, string, time.Duration) (time.Duration, error)
	Connections(context.Context) ([]mihomo.Connection, error)
	CloseConnection(context.Context, string) error
	StreamTraffic(context.Context, func(mihomo.Traffic) error) error
	StreamLogs(context.Context, func(mihomo.Log) error) error
}
type managed struct{ *mihomo.Manager }

func (m managed) CloseConnection(ctx context.Context, id string) error {
	if id != "" {
		return m.Manager.CloseConnection(ctx, id)
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", m.Socket())
	}}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, "http://localhost/connections", nil)
	if err != nil {
		return err
	}
	res, err := tr.RoundTrip(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return errors.New("close connections failed")
	}
	return nil
}

type launchFunc func(context.Context, mihomo.Config, func()) (kernel, error)

func launcher(dir string, binary func(string) (string, string, error)) launchFunc {
	return func(ctx context.Context, c mihomo.Config, exited func()) (kernel, error) {
		path, hash, err := binary(dir)
		if err != nil {
			return nil, err
		}
		m, err := mihomo.StartBinary(ctx, mihomo.Options{DataDir: dir, Binary: path, SHA256: hash, Restart: &mihomo.RestartPolicy{}, Notify: func(e mihomo.Event) {
			if e.Kind == "exhausted" {
				go exited()
			}
		}}, c)
		if err != nil {
			return nil, err
		}
		return managed{m}, nil
	}
}
func soleUser(r io.Reader, registered uint32) bool {
	users := make(map[uint32]bool)
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, ":")
		if len(f) != 7 {
			return false
		}
		n, e := strconv.ParseUint(f[2], 10, 32)
		if e != nil {
			return false
		}
		if n < 1000 || n > 59999 || slices.Contains([]string{"nologin", "false", "true", "sync", "shutdown", "halt"}, filepath.Base(f[6])) {
			continue
		}
		users[uint32(n)] = true
	}
	return sc.Err() == nil && len(users) == 1 && users[registered]
}
func resolverUID(uid uint32) *uint32 {
	// Use NSS so directory-service login accounts participate in the count.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := passwdEntries(ctx)
	if err != nil || !soleUser(strings.NewReader(out), uid) {
		return nil
	}
	u, err := user.Lookup("systemd-resolve")
	if err != nil {
		return nil
	}
	n, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil || n == 0 {
		return nil
	}
	id := uint32(n)
	return &id
}
func stopOrphans(dir string) error {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		pid, e := strconv.Atoi(entry.Name())
		if e != nil {
			continue
		}
		exe := filepath.Join("/proc", entry.Name(), "exe")
		path, _ := os.Readlink(exe)
		if !isStateKernel(dir, path) {
			continue
		}
		// Bind the signal to this process, then recheck its executable to guard PID reuse.
		fd, e := unix.PidfdOpen(pid, 0)
		if errors.Is(e, unix.ESRCH) {
			continue
		}
		if e != nil {
			return e
		}
		path, _ = os.Readlink(exe)
		if isStateKernel(dir, path) {
			e = stopOrphan(fd)
		}
		unix.Close(fd)
		if e != nil && !errors.Is(e, unix.ESRCH) {
			return e
		}
	}
	return nil
}

func stopOrphan(fd int) error {
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for _, sig := range []unix.Signal{unix.SIGTERM, unix.SIGKILL} {
		if err := unix.PidfdSendSignal(fd, sig, nil, 0); err != nil {
			return err
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				break
			}
			timeout := unix.NsecToTimespec(remaining.Nanoseconds())
			n, err := unix.Ppoll(fds, &timeout, nil)
			if err == unix.EINTR {
				continue
			}
			if err != nil {
				return err
			}
			if n == 0 {
				break
			}
			if fds[0].Revents&unix.POLLIN == 0 {
				return errors.New("unexpected orphan pidfd event")
			}
			return nil
		}
	}
	return errors.New("orphan kernel did not stop")
}

func isStateKernel(dir, path string) bool {
	path = strings.TrimSuffix(path, " (deleted)")
	name := filepath.Base(path)
	return filepath.Dir(path) == dir && strings.HasPrefix(name, "kernel-") && len(name) == len("kernel-")+64
}
func recoverState(dir string, n network) error {
	if err := stopOrphans(dir); err != nil {
		return fmt.Errorf("stop orphan: %w", err)
	}
	if err := n.Restore(); err != nil {
		return fmt.Errorf("restore network: %w", err)
	}
	dirs, err := filepath.Glob(filepath.Join(dir, "ainm-mh-*"))
	if err != nil {
		return err
	}
	for _, p := range dirs {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}
func passwdEntries(ctx context.Context) (string, error) {
	b, e := exec.CommandContext(ctx, "/usr/bin/getent", "passwd").Output()
	return string(b), e
}
