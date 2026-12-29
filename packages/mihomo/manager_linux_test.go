package mihomo

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Correlate both kernel listener tables with the child’s actual descriptors.
func assertOnlyDataListeners(t *testing.T, pid int, allowed map[string]bool) {
	t.Helper()
	root := filepath.Join("/proc", strconv.Itoa(pid))
	fds, err := os.ReadDir(filepath.Join(root, "fd"))
	if err != nil {
		t.Fatal(err)
	}
	sockets := make(map[string]bool)
	for _, fd := range fds {
		dest, err := os.Readlink(filepath.Join(root, "fd", fd.Name()))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		sockets[dest] = true
	}
	seen := map[string]bool{}
	for _, table := range []string{"tcp", "tcp6"} {
		buf, err := os.ReadFile(filepath.Join(root, "net", table))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(buf)), "\n")[1:] {
			fields := strings.Fields(line)
			if len(fields) < 10 {
				t.Fatalf("unexpected proc row: %s", line)
			}
			if fields[3] == "0A" && sockets["socket:["+fields[9]+"]"] {
				seen[fields[1]] = true
				if !allowed[fields[1]] {
					t.Fatalf("mihomo pid %d listening on %s %s", pid, table, fields[1])
				}
			}
		}
	}
	for addr := range allowed {
		if !seen[addr] {
			t.Fatalf("expected data listener %s", addr)
		}
	}
}

func TestPrivateController(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Setenv("CLASH_OVERRIDE_EXTERNAL_CONTROLLER", "127.0.0.1:9090")
	o := kernelOptions(t)
	o.DataDir = filepath.Join(t.TempDir(), strings.Repeat("x", 100))
	if err := os.Mkdir(o.DataDir, 0700); err != nil {
		t.Fatal(err)
	}
	m, err := StartBinary(ctx, o, testConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := m.Stop(); err != nil {
			t.Error(err)
		}
	})
	info, err := os.Stat(filepath.Dir(m.Socket()))
	if err != nil || info.Mode().Perm() != 0700 || len(m.Socket()) >= 108 {
		t.Fatalf("socket directory mode or length: %v %v", info, err)
	}
	pid := m.PID()
	assertOnlyDataListeners(t, pid, map[string]bool{fmt.Sprintf("0100007F:%04X", m.cfg.MixedPort): true, fmt.Sprintf("0100007F:%04X", m.cfg.DNSPort): true})
	if err := m.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid))); !os.IsNotExist(err) {
		t.Fatal("child remains after stop", err)
	}
	if _, err := os.Stat(filepath.Dir(m.Socket())); !os.IsNotExist(err) {
		t.Fatal("socket directory remains")
	}
}

func TestManagerStopSignals(t *testing.T) {
	if mode := os.Getenv("AINM_TEST_TERM"); mode != "" {
		signals := make(chan os.Signal, 1)
		if mode == "ignore" {
			signal.Ignore(syscall.SIGTERM)
		} else {
			signal.Notify(signals, syscall.SIGTERM)
		}
		fmt.Println("ready")
		select {
		case <-signals:
			os.Exit(0)
		case <-time.After(15 * time.Second):
			os.Exit(2)
		}
	}
	for _, mode := range []string{"handle", "ignore", "system-proxy"} {
		t.Run(mode, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestManagerStopSignals$")
			cmd.Env = append(os.Environ(), "AINM_TEST_TERM="+mode)
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err = cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Process.Kill()
			var ready string
			if _, err = fmt.Fscanln(out, &ready); err != nil || ready != "ready" {
				cmd.Process.Kill()
				cmd.Wait()
				t.Fatalf("child readiness: %q, %v", ready, err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m := &Manager{cmd: cmd, ctx: ctx, cancel: cancel, done: make(chan struct{}),
				dir: t.TempDir(), client: &http.Client{}, clock: wallClock{}}
			if mode == "system-proxy" {
				m.cfg.MixedPort = 7890
			}
			go m.supervise()
			start := time.Now()
			if err = m.Stop(); err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(start)
			sig := cmd.ProcessState.Sys().(syscall.WaitStatus).Signal()
			if mode == "system-proxy" {
				if sig != syscall.SIGKILL || elapsed >= 5*time.Second {
					t.Fatalf("expected immediate kill, got %v in %s", cmd.ProcessState, elapsed)
				}
			} else if mode == "ignore" {
				if sig != syscall.SIGKILL || elapsed < 5*time.Second || elapsed > 8*time.Second {
					t.Fatalf("expected forced stop after grace period, got %v in %s", cmd.ProcessState, elapsed)
				}
			} else if !cmd.ProcessState.Success() || elapsed >= 5*time.Second {
				t.Fatalf("expected graceful stop, got %v in %s", cmd.ProcessState, elapsed)
			}
		})
	}
}
