//go:build sysproxy

package sysproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var systemLock sync.Mutex

const testPort = 21783

func TestMain(m *testing.M) {
	if os.Getenv("AINM_SYSPROXY_TEST") != "1" {
		fmt.Fprintln(os.Stderr, "sysproxy tests require an authorized test machine with AINM_SYSPROXY_TEST=1")
		os.Exit(2)
	}
	if action := os.Getenv("AINM_PROXY_CHILD"); action != "" {
		if err := proxyChild(action, os.Getenv("AINM_PROXY_JOURNAL")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return
	}
	os.Exit(m.Run())
}
func serializeTest(t *testing.T) {
	systemLock.Lock()
	t.Cleanup(systemLock.Unlock)
	// The headless Linux CI session provides dconf but may have no desktop
	// marker. KDE tests override this and use their own configuration directory.
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
}
func baseline(t *testing.T) []Record {
	t.Helper()
	records, err := New().Prepare(t.Context(), testPort, testHosts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Test cases deliberately create foreign values. Restore the initial
		// fixture even on a failed assertion, then independently check every key.
		ctx := context.Background()
		for _, r := range records {
			d, err := backendFor(r.Backend)
			if err != nil {
				t.Error(err)
				continue
			}
			now, err := d.read(ctx, r.Target)
			if err == nil {
				err = writeVerified(ctx, d, r, now, r.Original, true)
			}
			if err != nil {
				t.Error("fixture cleanup:", err)
				continue
			}
			assertOriginal(t, ctx, r)
		}
	})
	return records
}
func assertOriginal(t *testing.T, ctx context.Context, r Record) {
	t.Helper()
	d, err := backendFor(r.Backend)
	if err != nil {
		t.Fatal(err)
	}
	now, err := d.read(ctx, r.Target)
	if err != nil {
		t.Error(err)
		return
	}
	for key := range r.Original {
		if !r.matchesOriginal(now, key) {
			t.Errorf("%s original mismatch at %s", r.Backend, key)
		}
	}
}
func assertApplied(t *testing.T, r Record) {
	t.Helper()
	d, err := backendFor(r.Backend)
	if err != nil {
		t.Fatal(err)
	}
	now, err := d.read(t.Context(), r.Target)
	if err != nil {
		t.Fatal(err)
	}
	p := strconv.Itoa(testPort)
	var expect map[string]string
	switch r.Backend {
	case "gnome":
		expect = map[string]string{"ignore-hosts": "['" + strings.ReplaceAll(standardBypass, ",", "', '") + "']", "mode": "'manual'", "use-same-proxy": "false"}
		for _, kind := range protocols {
			expect[kind+".host"] = "'127.0.0.1'"
			expect[kind+".port"] = p
		}
	case "kde":
		expect = map[string]string{"NoProxyFor": standardBypass, "ProxyType": "1", "ReversedException": "false", "httpProxy": "http://127.0.0.1 " + p, "httpsProxy": "http://127.0.0.1 " + p, "socksProxy": "socks://127.0.0.1 " + p}
	case "wininet":
		expect = map[string]string{"flags": "3", "server": "http=127.0.0.1:" + p + ";https=127.0.0.1:" + p + ";socks=127.0.0.1:" + p, "bypass": windowsBypass}
		if v := now["pac"]; v.Text != "" {
			t.Fatal("WinINet PAC still configured")
		}
	case "networksetup":
		expect = map[string]string{"bypass": strings.ReplaceAll(standardBypass, ",", "\n"), "pac": "off", "discovery": "off"}
		for _, kind := range protocols {
			expect[kind+".enabled"] = "on"
			expect[kind+".host"] = "127.0.0.1"
			expect[kind+".port"] = p
		}
	default:
		t.Fatal("unknown backend")
	}
	for key, text := range expect {
		if now[key] != value(text) {
			t.Errorf("%s applied mismatch at %s", r.Backend, key)
		}
	}
}
func bypassKey(backend string) string {
	switch backend {
	case "gnome":
		return "ignore-hosts"
	case "kde":
		return "NoProxyFor"
	default:
		return "bypass"
	}
}
func TestSystemRoundTrip(t *testing.T) {
	serializeTest(t)
	records := baseline(t)
	if err := Apply(t.Context(), records); err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		assertApplied(t, r)
		if _, err := Restore(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		assertOriginal(t, t.Context(), r)
		if s, err := Restore(t.Context(), r); s != Original || err != nil {
			t.Fatal("second restore", s, err)
		}
	}
}
func TestExternalChange(t *testing.T) {
	serializeTest(t)
	records := baseline(t)
	if err := Apply(t.Context(), records); err != nil {
		t.Fatal(err)
	}
	r := records[0]
	d, _ := backendFor(r.Backend)
	key := bypassKey(r.Backend)
	foreign := "foreign.example"
	if r.Backend == "gnome" {
		foreign = "['foreign.example']"
	}
	if r.Original[key] == value(foreign) {
		t.Fatal("fixture already contains foreign test value")
	}
	if err := d.write(t.Context(), r.Target, r.Written, Settings{key: value(foreign)}); err != nil {
		t.Fatal(err)
	}
	before, err := d.read(t.Context(), r.Target)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := Restore(t.Context(), r); s != Changed || err != nil {
		t.Fatal(s, err)
	}
	after, err := d.read(t.Context(), r.Target)
	if err != nil || !maps.Equal(before, after) {
		t.Fatal("foreign record overwritten", err)
	}
}

func proxyChild(action, path string) error {
	ctx := context.Background()
	if action == "recover" {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var records []Record
		if err = json.Unmarshal(data, &records); err != nil {
			return err
		}
		for _, r := range records {
			s, err := Restore(ctx, r)
			if err != nil {
				return err
			}
			if s != Original && s != Restored {
				return fmt.Errorf("child restore: %s", s)
			}
		}
		return nil
	}
	records, err := New().Prepare(ctx, testPort, testHosts)
	if err != nil {
		return err
	}
	data, err := json.Marshal(records)
	if err != nil {
		return err
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		return err
	}
	switch action {
	case "full":
		err = Apply(ctx, records)
	case "partial":
		r := records[0]
		key := bypassKey(r.Backend)
		d, _ := backendFor(r.Backend)
		err = d.write(ctx, r.Target, r.Original, Settings{key: r.Written[key]})
	default:
		return errors.New("invalid child operation")
	}
	if err != nil {
		return err
	}
	// No defers or graceful shutdown between the mutation and process death.
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		return err
	}
	if err := self.Kill(); err != nil {
		return err
	}
	// Signal delivery can lag behind Kill returning on macOS. A pending
	// timer keeps the runtime from reporting a deadlock while we wait.
	for {
		time.Sleep(time.Hour)
	}
}
func child(t *testing.T, action, path string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "AINM_PROXY_CHILD="+action, "AINM_PROXY_JOURNAL="+path)
	out, err := cmd.CombinedOutput()
	if len(out) > 0 {
		t.Logf("child %s: %s", action, out)
	}
	if ctx.Err() != nil {
		t.Fatal(ctx.Err())
	}
	return err
}
func TestKilledWriter(t *testing.T) {
	serializeTest(t)
	for _, action := range []string{"partial", "full"} {
		t.Run(action, func(t *testing.T) {
			records := baseline(t)
			path := filepath.Join(t.TempDir(), "journal.json")
			var died *exec.ExitError
			if err := child(t, action, path); !errors.As(err, &died) || died.ExitCode() == 2 {
				t.Fatalf("writer did not die at kill point: %v", err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var journal []Record
			if json.Unmarshal(data, &journal) != nil || len(journal) != len(records) {
				t.Fatal("incomplete persisted journal")
			}
			for i, r := range journal {
				if !maps.Equal(r.Original, records[i].Original) {
					t.Fatal("journal did not preserve original")
				}
				if action == "full" {
					assertApplied(t, r)
				} else if i == 0 {
					if s, err := Check(t.Context(), r); err != nil || s != Mixed {
						t.Fatal("expected partial write", s, err)
					}
				}
			}
			// Recovery on Linux must not dispatch by the new process's desktop.
			t.Setenv("XDG_CURRENT_DESKTOP", "unsupported")
			if err := child(t, "recover", path); err != nil {
				t.Fatal(err)
			}
			for _, r := range records {
				assertOriginal(t, t.Context(), r)
			}
		})
	}
}
