package mihomo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDownloadReleaseToEmptyCache(t *testing.T) {
	cache := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if _, err := unpack(ctx, cache, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(cache, Version, "mihomo-linux-"+runtime.GOARCH+"-"+Version+".gz")
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		t.Fatal(err)
	}
	if got, want := hex.EncodeToString(hash.Sum(nil)), digests[runtime.GOARCH]; got != want {
		t.Fatalf("downloaded archive SHA256 = %s, want %s", got, want)
	}
}

func TestRejectCorruptRelease(t *testing.T) {
	cache, run := t.TempDir(), t.TempDir()
	dir := filepath.Join(cache, Version)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mihomo-linux-"+runtime.GOARCH+"-"+Version+".gz")
	if err := os.WriteFile(path, []byte("corrupted release"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := unpack(context.Background(), cache, run); err == nil || !strings.Contains(err.Error(), "SHA256 mismatch") {
		t.Fatalf("expected checksum rejection, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(run, "mihomo")); !os.IsNotExist(err) {
		t.Fatalf("unexpected executable after checksum rejection: %v", err)
	}
}

// The prototype config has no TCP inbounds. Correlate both kernel listener
// tables with this child's actual descriptors, excluding unrelated processes.
func assertNoTCPListener(t *testing.T, pid int) {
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
				t.Fatalf("mihomo pid %d listening on %s %s", pid, table, fields[1])
			}
		}
	}
}

func TestKernelConfigValidation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	m := &Manager{dir: t.TempDir()}
	var err error
	m.binary, err = unpack(ctx, "", m.dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Mode: "rule", Rules: []string{"MATCH,DIRECT"}}
	if _, err := m.stage(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Rules = []string{"MISSING-RULE-TYPE,foo,DIRECT"}
	if _, err := m.stage(ctx, cfg); err == nil || !strings.Contains(err.Error(), "mihomo -t:") {
		t.Fatalf("expected validation rejection, got %v", err)
	}
}

func TestKernelLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cfg := Config{Mode: "rule", Rules: []string{"MATCH,DIRECT"}}
	m, err := Start(ctx, "", cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := m.Stop(); err != nil {
			t.Error(err)
		}
	})
	assertMode := func(want string) {
		t.Helper()
		var state struct{ Mode string }
		if err := m.request(ctx, "GET", "/configs", nil, &state); err != nil {
			t.Fatal(err)
		}
		if !strings.EqualFold(state.Mode, want) {
			t.Fatalf("active mode = %q, want %q", state.Mode, want)
		}
	}
	info, err := os.Stat(filepath.Dir(m.Socket()))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0700 {
		t.Fatalf("controller directory mode %v", info.Mode())
	}
	var version struct{ Version string }
	if err := m.request(ctx, "GET", "/version", nil, &version); err != nil {
		t.Fatalf("GET /version over %s: %v", m.Socket(), err)
	}
	if strings.TrimPrefix(version.Version, "v") != strings.TrimPrefix(Version, "v") {
		t.Fatalf("GET /version over %s returned %q, want %q", m.Socket(), version.Version, Version)
	}
	pid := m.PID()
	assertNoTCPListener(t, pid)
	assertMode("rule")
	cfg.Mode = "direct"
	if err := m.Reload(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	assertMode("direct")
	// Apply a valid candidate, then require a proxy absent from that config.
	// The controller's real 404 must restore the previously observed mode.
	candidate := Config{Mode: "rule", Rules: []string{"MATCH,DIRECT"}}
	err = m.reload(ctx, candidate, func(ctx context.Context) error {
		assertMode("rule")
		return m.request(ctx, "GET", "/proxies/required-but-absent", nil, nil)
	})
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("expected failed proxy check, got %v", err)
	}
	assertMode("direct")
	invalid := Config{Mode: "global", Rules: []string{"MISSING-RULE-TYPE,foo,DIRECT"}}
	if err := m.Reload(ctx, invalid); err == nil || !strings.Contains(err.Error(), "mihomo -t:") {
		t.Fatalf("expected mihomo -t rejection, got %v", err)
	}
	assertMode("direct")
	if m.PID() != pid {
		t.Fatal("config reload replaced the process")
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	restartCtx, stopWaiting := context.WithTimeout(ctx, 8*time.Second)
	defer stopWaiting()
	var probeErr error
	var restarted int
	for {
		restarted = m.PID()
		if restarted != 0 && restarted != pid {
			probeErr = m.ready(restartCtx, cfg.Mode)
			if probeErr == nil {
				break
			}
		}
		if restartCtx.Err() != nil {
			t.Fatalf("pid %d did not recover: current pid %d, last readiness error %v", pid, restarted, probeErr)
		}
		time.Sleep(40 * time.Millisecond)
	}
	assertMode("direct")
	assertNoTCPListener(t, restarted)
	if err := m.Stop(); err != nil {
		t.Fatal(err)
	}
	for _, child := range []int{pid, restarted} {
		if err := syscall.Kill(child, 0); !errors.Is(err, syscall.ESRCH) {
			t.Fatalf("pid %d after stop: %v", child, err)
		}
	}
	if _, err := os.Lstat(m.Socket()); !os.IsNotExist(err) {
		t.Fatalf("socket after stop: %v", err)
	}
}
