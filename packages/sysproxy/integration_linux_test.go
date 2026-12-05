//go:build linux && sysproxy

package sysproxy

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGNOMECLI(t *testing.T) {
	serializeTest(t)
	t.Setenv("XDG_CURRENT_DESKTOP", "ubuntu:kDe:GnOmE")
	records := baseline(t)
	if len(records) != 1 || records[0].Backend != "gnome" {
		t.Fatal("expected GNOME precedence")
	}
	// Explicitly start with an absent user value, even on a configured desktop.
	if _, err := command(t.Context(), "gsettings", "reset", "org.gnome.system.proxy.http", "host"); err != nil {
		t.Fatal(err)
	}
	records, err := New().Prepare(t.Context(), testPort, testHosts)
	if err != nil {
		t.Fatal(err)
	}
	r := records[0]
	if r.Original["http.host"].Set {
		t.Fatal("reset value captured as explicitly set")
	}
	if err := Apply(t.Context(), records); err != nil {
		t.Fatal(err)
	}
	assertApplied(t, r)
	for _, k := range gnomeKeys() {
		schema := "org.gnome.system.proxy"
		proto, name, ok := strings.Cut(k, ".")
		if ok {
			schema += "." + proto
		} else {
			name = k
		}
		out, err := command(t.Context(), "gsettings", "get", schema, name)
		if err != nil || out != r.Written[k].Text {
			t.Errorf("gsettings read-back at %s: %v", k, err)
		}
	}
	t.Setenv("XDG_CURRENT_DESKTOP", "XFCE")
	if s, err := Restore(t.Context(), r); s != Restored || err != nil {
		t.Fatal(s, err)
	}
	assertOriginal(t, t.Context(), r)
}

// An application reading a different GSettings backend can see defaults
// even when all of our dconf values are present.
func TestGNOMEEffectiveReadBack(t *testing.T) {
	serializeTest(t)
	r := baseline(t)
	if err := Apply(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GSETTINGS_BACKEND", "memory")
	if _, err := Check(t.Context(), r[0]); err == nil {
		t.Fatal("persisted values concealed an effective-value mismatch")
	}
}

func TestGNOMEInheritedSiteDefault(t *testing.T) {
	serializeTest(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	source := filepath.Join(dir, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "00-proxy"), []byte("[system/proxy/http]\nhost='site.example'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "site.db")
	if _, err := command(t.Context(), "dconf", "compile", db, source); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(dir, "profile")
	if err := os.WriteFile(profile, []byte("user-db:user\nfile-db:"+db+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DCONF_PROFILE", profile)
	r, err := New().Prepare(t.Context(), testPort, testHosts)
	if err != nil {
		t.Fatal(err)
	}
	if r[0].Original["http.host"] != (Value{Set: false, Text: "'site.example'"}) {
		t.Fatal("inherited site default recorded as a user value")
	}
}

func TestGNOMEMissingTool(t *testing.T) {
	serializeTest(t)
	t.Setenv("XDG_CURRENT_DESKTOP", "gnome")
	records := baseline(t)
	t.Run("without-gsettings", func(t *testing.T) {
		dir := t.TempDir()
		dconf, err := exec.LookPath("dconf")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Symlink(dconf, filepath.Join(dir, "dconf")); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir)
		if err := Apply(t.Context(), records); err == nil {
			t.Fatal("applied without gsettings")
		}
	})
	assertOriginal(t, t.Context(), records[0])
}
func TestGNOMEInterruptedApply(t *testing.T) {
	serializeTest(t)
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	records := baseline(t)
	// Guarantee that the wrapper actually forwards a mutation before failing.
	for _, k := range []string{"mode", "use-same-proxy", "ignore-hosts"} {
		if _, err := command(t.Context(), "gsettings", "reset", "org.gnome.system.proxy", k); err != nil {
			t.Fatal(err)
		}
	}
	records, err := New().Prepare(t.Context(), testPort, testHosts)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()

	real, err := exec.LookPath("gsettings")
	if err != nil {
		t.Fatal(err)
	}
	const wrapper = `#!/bin/sh
n=0
if [ -f "$PROXY_CALLS" ]; then read -r n < "$PROXY_CALLS"; fi
if [ "$1" = get ]; then
    if [ "$PROXY_FAILURE" = all ] && [ "$n" -ge 2 ]; then exit 47; fi
    exec "$PROXY_REAL_GSETTINGS" "$@"
fi
n=$((n+1))
echo "$n" > "$PROXY_CALLS"
if [ "$n" -ge 2 ]; then exit 47; fi
exec "$PROXY_REAL_GSETTINGS" "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "gsettings"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PROXY_REAL_GSETTINGS", real)
	for _, failureMode := range []string{"writes", "all"} {
		t.Run(failureMode, func(t *testing.T) {
			counter := filepath.Join(t.TempDir(), "calls")
			t.Setenv("PROXY_CALLS", counter)
			t.Setenv("PROXY_FAILURE", failureMode)
			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			var failure *ApplyError
			if err := Apply(t.Context(), records); !errors.As(err, &failure) {
				t.Fatalf("expected apply failure: %v", err)
			}
			// A permanently broken reader prevents verification, but dconf
			// must have restored the keys before the error is reported.
			if (failure.Rollback != nil) != (failureMode == "all") {
				t.Fatal("unexpected rollback verification result", failure)
			}
			calls, err := os.ReadFile(counter)
			if err != nil || string(calls) != "2\n" {
				t.Fatal("expected the second write to fail", err)
			}
		})
		assertOriginal(t, t.Context(), records[0])
	}
}

func TestUnsupportedDesktop(t *testing.T) {
	serializeTest(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_CURRENT_DESKTOP", "ubuntu:X-GNOME:KDE-like")
	t.Setenv("PATH", "")
	m := New()
	if m.Supported() {
		t.Fatal("unexpected support")
	}
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	if _, err := m.Prepare(t.Context(), testPort, testHosts); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("unexpected configuration write", err)
	}
}
func TestKDEFile(t *testing.T) {
	serializeTest(t)
	dir := t.TempDir()
	t.Setenv("XDG_CURRENT_DESKTOP", "Plasma:kDe")
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_CONFIG_DIRS", t.TempDir())
	path := filepath.Join(dir, "kioslaverc")
	const fixture = "[other]\nKeep=elsewhere\n[Proxy Settings]\nOther=untouched\nhttpProxy=http://old\\s3128\n# keep this comment\n"
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	records := baseline(t)
	r := records[0]
	if r.Backend != "kde" || r.Original["httpProxy"] != value("http://old 3128") || r.Original["ProxyType"].Set {
		t.Fatal("KConfig original values")
	}
	if err := Apply(t.Context(), records); err != nil {
		t.Fatal(err)
	}
	assertApplied(t, r)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"NoProxyFor=" + standardBypass, "httpProxy=http://127.0.0.1 21783", "httpsProxy=http://127.0.0.1 21783", "socksProxy=socks://127.0.0.1 21783", "ReversedException=false", "ProxyType=1", "Other=untouched", "Keep=elsewhere", "# keep this comment"} {
		if !strings.Contains("\n"+string(data)+"\n", "\n"+line+"\n") {
			t.Fatal("kioslaverc line missing")
		}
	}
	t.Setenv("XDG_CURRENT_DESKTOP", "unused")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if s, err := Restore(t.Context(), r); s != Restored || err != nil {
		t.Fatal(s, err)
	}
	assertOriginal(t, t.Context(), r)
	// Simulate another proxy writer by editing the real config file.
	if err := Apply(t.Context(), records); err != nil {
		t.Fatal(err)
	}
	d := kde{}
	if err := d.write(t.Context(), path, r.Written, Settings{"ProxyType": value("4")}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := Restore(t.Context(), r); s != Changed || err != nil {
		t.Fatal(s, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatal("changed KDE record was overwritten")
	}
}
func TestKDELocked(t *testing.T) {
	serializeTest(t)
	t.Setenv("XDG_CURRENT_DESKTOP", "KDE")
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_CONFIG_DIRS", t.TempDir())
	path := filepath.Join(dir, "kioslaverc")
	for _, config := range []string{"[$i]\n", "[Proxy Settings][$i]\n", "[Proxy Settings]\nProxyType[$i]=0\n", "[Proxy Settings]\nProxyType[$i]\n"} {
		if err := os.WriteFile(path, []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := New().Prepare(t.Context(), testPort, testHosts); !errors.Is(err, errLocked) {
			t.Fatal("expected lock", err)
		}
		after, err := os.ReadFile(path)
		if err != nil || string(after) != config {
			t.Fatal("locked file changed")
		}
	}
}

// Defaults inherited from system policy and explicitly stored values differ.
func TestKDEAbsentKeys(t *testing.T) {
	serializeTest(t)
	dir := t.TempDir()
	t.Setenv("XDG_CURRENT_DESKTOP", "KDE")
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_CONFIG_DIRS", t.TempDir())
	r := baseline(t)[0]
	if _, err := os.Stat(r.Target); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("prepare created kioslaverc")
	}
	if err := Apply(t.Context(), []Record{r}); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	got, err := (kde{}).read(context.Background(), r.Target)
	if err != nil || !maps.Equal(got, r.Original) {
		t.Fatal("absent keys not restored", err)
	}
}
