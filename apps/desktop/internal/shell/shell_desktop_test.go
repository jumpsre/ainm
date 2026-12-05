//go:build desktop

// These tests use the real credential store: they run only on the client
// test machine (stack.py --desktop gives AINM_SECRET_SERVICE, a service of
// that run only, whose items it deletes afterwards).

package shell

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// helper runs one credential store operation in another process.
func helper(t *testing.T, op string, env ...string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSecretHelper$", "-test.v")
	cmd.Env = append(os.Environ(), append(env, "AINM_SECRET_OP="+op)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", op, err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if r, ok := strings.CutPrefix(strings.TrimSpace(line), "RESULT "); ok {
			return r
		}
	}
	t.Fatalf("%s: no result\n%s", op, out)
	return ""
}

// TestSecretHelper is the other process's side; it does nothing unless
// AINM_SECRET_OP is set.
func TestSecretHelper(t *testing.T) {
	op := os.Getenv("AINM_SECRET_OP")
	if op == "" {
		return
	}
	s := openSecrets()
	result := "unavailable"
	if s != nil {
		switch op {
		case "set":
			if err := s.Set("roundtrip", []byte("value-from-the-first-process")); err != nil {
				t.Fatal(err)
			}
			result = "set"
		case "get":
			v, err := s.Get("roundtrip")
			switch {
			case errors.Is(err, port.ErrSecretNotFound):
				result = "not-found"
			case err != nil:
				t.Fatal(err)
			default:
				result = "got " + string(v)
			}
		case "delete":
			if err := s.Delete("roundtrip"); err != nil {
				t.Fatal(err)
			}
			result = "deleted"
		case "probe":
			result = "available"
		}
	}
	os.Stdout.WriteString("RESULT " + result + "\n")
}

// The adapter writes, reads and deletes across processes, under the run's
// service.
func TestSecretRoundTrip(t *testing.T) {
	if !strings.HasPrefix(os.Getenv("AINM_SECRET_SERVICE"), "ainm-test-") {
		t.Fatal("AINM_SECRET_SERVICE is not a test service")
	}
	if got := helper(t, "set"); got != "set" {
		t.Fatalf("set: %s", got)
	}
	if got := helper(t, "get"); got != "got value-from-the-first-process" {
		t.Errorf("get: %s", got)
	}
	if got := helper(t, "delete"); got != "deleted" {
		t.Errorf("delete: %s", got)
	}
	if got := helper(t, "get"); got != "not-found" {
		t.Errorf("get after delete: %s", got)
	}
}

// Without a session bus the store is reported unavailable (nil), so the
// core remembers no session.
func TestNoSecretService(t *testing.T) {
	if got := helper(t, "probe"); got != "available" {
		t.Fatalf("with the session's bus: %s", got)
	}
	bus := "DBUS_SESSION_BUS_ADDRESS=unix:path=" + filepath.Join(t.TempDir(), "no-bus")
	if got := helper(t, "probe", bus); got != "unavailable" {
		t.Errorf("without a session bus: %s", got)
	}
}
