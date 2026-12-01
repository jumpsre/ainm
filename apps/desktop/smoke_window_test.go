package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestSmokeRealWindow builds the program and runs its startup self-check
// for real: the marker appears only after the real main window has drawn
// its first frame. Where the machine has no display to open a window on,
// the test says so and is skipped; the CI runners run the same check on
// the installed program.
func TestSmokeRealWindow(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: not building the program")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "desktop-smoke")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	token := hex.EncodeToString(raw)
	marker := filepath.Join(dir, "ready.json")
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(bin, smokeFlag)
	cmd.Env = append(os.Environ(),
		"DEVKIT_SMOKE_TOKEN="+token,
		"DEVKIT_SMOKE_READY="+marker,
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"XDG_DATA_HOME="+filepath.Join(home, ".local", "share"),
	)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var runErr error
	select {
	case runErr = <-done:
	case <-time.After(smokeTimeout + 30*time.Second):
		cmd.Process.Kill()
		t.Fatalf("the self-check did not exit\n%s", out.String())
	}

	if runErr != nil && strings.Contains(out.String(), "cannot open display") {
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("a marker was written although no window could open")
		}
		t.Skip("no display on this machine: the real-window self-check runs on the CI runners")
	}
	if runErr != nil {
		t.Fatalf("the self-check failed: %v\n%s", runErr, out.String())
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("exit code 0 but no marker: %v\n%s", err, out.String())
	}
	var got map[string]string
	if err := json.Unmarshal(data, &got); err != nil || got["token"] != token || got["status"] != "ready" {
		t.Fatalf("marker %s (token %s): %v", data, token, err)
	}
	// The program says which way the tray check went; either is a pass.
	if !strings.Contains(out.String(), "smoke test: system tray created") && !strings.Contains(out.String(), "smoke test: no system tray on this machine") && !strings.Contains(out.String(), "smoke test: system tray could not be created") {
		t.Errorf("the self-check did not report the tray check\n%s", out.String())
	}
	t.Logf("real window drew its first frame; marker carries the token; output:\n%s", out.String())

	// The self-check saves no settings or data of its own. Caches that the
	// graphics driver keeps under ~/.cache are not the program's.
	var left []string
	for _, root := range []string{filepath.Join(home, ".config"), filepath.Join(home, ".local")} {
		filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				left = append(left, p)
			}
			return nil
		})
	}
	if len(left) > 0 {
		t.Errorf("the self-check left files behind: %v", left)
	}

	// Without the runner's variables it fails and writes nothing.
	os.Remove(marker)
	bad := exec.Command(bin, smokeFlag)
	bad.Env = append(os.Environ(), "DEVKIT_SMOKE_TOKEN=", "DEVKIT_SMOKE_READY=", "HOME="+home)
	if err := bad.Run(); err == nil {
		t.Error("exit code 0 without the runner's variables")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a marker was written without a token")
	}
}
