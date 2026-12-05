//go:build desktop

// These tests start the real program, which opens a window, a tray icon
// and the credential store: they run only on the client test machine,
// through tests/e2e/client/stack.py --desktop (docs/plan/M3d-plan.md
// section 6.1), which builds the program as AINM_DESKTOP_BIN and gives the
// GNOME session's display, AINM_KERNEL and AINM_SECRET_SERVICE.

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/internal/shell"
)

func program(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("AINM_DESKTOP_BIN")
	if os.Getenv("AINM_DESKTOP_TEST") != "1" || bin == "" {
		t.Fatal("run through tests/e2e/client/stack.py --desktop: AINM_DESKTOP_TEST and AINM_DESKTOP_BIN are not set")
	}
	return bin
}

// keyringItems lists the object paths of the Secret Service's items (no
// secret is read), as stack.py does.
func keyringItems(t *testing.T) []string {
	t.Helper()
	call := func(path, iface, prop string) string {
		out, err := exec.Command("gdbus", "call", "--session", "--dest", "org.freedesktop.secrets", "--object-path", path,
			"--method", "org.freedesktop.DBus.Properties.Get", iface, prop).Output()
		if err != nil {
			t.Fatalf("gdbus %s %s: %v", path, prop, err)
		}
		return string(out)
	}
	re := regexp.MustCompile(`/org/freedesktop/secrets/collection/[^']*`)
	var items []string
	for _, c := range re.FindAllString(call("/org/freedesktop/secrets", "org.freedesktop.Secret.Service", "Collections"), -1) {
		items = append(items, re.FindAllString(call(c, "org.freedesktop.Secret.Collection", "Items"), -1)...)
	}
	sort.Strings(items)
	return items
}

type smokeRun struct {
	code   int
	out    string
	marker []byte
	home   string
}

func smoke(t *testing.T, env ...string) smokeRun {
	t.Helper()
	raw := make([]byte, 16)
	rand.Read(raw)
	token := hex.EncodeToString(raw)
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	os.Mkdir(home, 0o700)
	marker := filepath.Join(dir, "ready.json")
	cmd := exec.Command(program(t), shell.SmokeFlag)
	cmd.Env = append(os.Environ(), "DEVKIT_SMOKE_TOKEN="+token, "DEVKIT_SMOKE_READY="+marker, "HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "XDG_DATA_HOME="+filepath.Join(home, ".local", "share"),
		"XDG_CACHE_HOME="+filepath.Join(home, ".cache"))
	cmd.Env = append(cmd.Env, env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Start()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
	case <-time.After(90 * time.Second):
		cmd.Process.Kill()
		t.Fatalf("the self-check did not end\n%s", out.String())
	}
	r := smokeRun{code: cmd.ProcessState.ExitCode(), out: out.String(), home: home}
	r.marker, _ = os.ReadFile(marker)
	var m map[string]string
	if r.code == 0 && (json.Unmarshal(r.marker, &m) != nil || m["token"] != token || m["status"] != "ready") {
		t.Errorf("exit 0 with marker %q", r.marker)
	}
	return r
}

// The installed program's self-check: real core in a temporary directory,
// the pinned kernel and mihomo -t, the real window's first frame, a tray;
// it writes no user data and leaves the credential store alone.
func TestSmokeRealWindow(t *testing.T) {
	before := keyringItems(t)
	r := smoke(t)
	if r.code != 0 {
		t.Fatalf("the self-check failed (exit %d):\n%s", r.code, r.out)
	}
	for _, want := range []string{"smoke test: kernel hash and mihomo -t passed", "smoke test: core started, its database migrated", "smoke test: system tray created"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("output lacks %q:\n%s", want, r.out)
		}
	}
	var left []string
	for _, root := range []string{filepath.Join(r.home, ".config"), filepath.Join(r.home, ".local")} {
		filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				left = append(left, p)
			}
			return nil
		})
	}
	if len(left) > 0 {
		t.Errorf("the self-check wrote user data: %v", left)
	}
	if after := keyringItems(t); strings.Join(after, " ") != strings.Join(before, " ") {
		t.Errorf("the self-check changed the credential store: %v → %v", before, after)
	}
	t.Logf("self-check output:\n%s", r.out)

	// Without the runner's variables it fails and writes nothing.
	cmd := exec.Command(program(t), shell.SmokeFlag)
	cmd.Env = append(os.Environ(), "DEVKIT_SMOKE_TOKEN=", "DEVKIT_SMOKE_READY=")
	if cmd.Run() == nil {
		t.Error("exit 0 without the runner's variables")
	}
}

// A kernel that is not the pinned one fails the self-check.
func TestSmokeKernelMismatch(t *testing.T) {
	data, err := os.ReadFile(os.Getenv("AINM_KERNEL"))
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 0xFF
	bad := filepath.Join(t.TempDir(), "mihomo")
	if err := os.WriteFile(bad, data, 0o755); err != nil {
		t.Fatal(err)
	}
	r := smoke(t, "AINM_KERNEL="+bad)
	if r.code == 0 || len(r.marker) != 0 || !strings.Contains(r.out, "SHA-256") {
		t.Errorf("exit %d, marker %q:\n%s", r.code, r.marker, r.out)
	}
}

// Without a session bus there is no credential store: the program still
// starts (its self-check passes).
func TestSmokeWithoutCredentialStore(t *testing.T) {
	r := smoke(t, "DBUS_SESSION_BUS_ADDRESS=unix:path="+filepath.Join(t.TempDir(), "no-bus"))
	if r.code != 0 {
		t.Fatalf("exit %d:\n%s", r.code, r.out)
	}
}

// SIGTERM quits like the tray's 退出: the core closes (disconnecting and
// restoring the system proxy, which the end-to-end test checks while
// connected) and the program exits 0, leaving nothing running.
func TestSigtermQuits(t *testing.T) {
	data := t.TempDir()
	cmd := exec.Command(program(t))
	cmd.Env = append(os.Environ(), "AINM_DATA_DIR="+data)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(data, "core")); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the program ended early: %v\n%s", err, out.String())
		default:
		}
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			t.Fatalf("the core did not start\n%s", out.String())
		}
		time.Sleep(200 * time.Millisecond)
	}
	time.Sleep(2 * time.Second) // the window is up
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("exit after SIGTERM: %v\n%s", err, out.String())
		}
	case <-time.After(30 * time.Second):
		cmd.Process.Kill()
		t.Fatalf("the program did not quit on SIGTERM\n%s", out.String())
	}
	if out, _ := exec.Command("pgrep", "-f", data).Output(); len(bytes.TrimSpace(out)) > 0 {
		t.Errorf("left running: %s", out)
	}
}
