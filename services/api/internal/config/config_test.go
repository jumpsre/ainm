package config

import (
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/google/uuid"
)

func TestLoadServiceConfig(t *testing.T) {
	var key [32]byte
	rand.Read(key[:])
	path := filepath.Join(t.TempDir(), "master.key")
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(key[:])+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANM_MASTER_KEY_FILE", path)
	t.Setenv("ANM_CLIENT_API_HOSTS", "api.test")
	t.Setenv("ANM_PROBE_URL", "https://probe.test/")
	t.Setenv("ANM_DATABASE_URL", "postgres://localhost/example")
	t.Setenv("ANM_TRUSTED_PROXIES", "")
	t.Setenv("ANM_LISTEN", "")
	t.Setenv("ANM_COOKIE_SECURE", "true")
	if err := os.Unsetenv("ANM_COOKIE_SECURE"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:8080" || !cfg.CookieSecure || cfg.TrustedProxies != nil || cfg.DatabaseURL != "postgres://localhost/example" {
		t.Fatal("wrong service defaults")
	}
	id := uuid.Must(uuid.NewV7())
	ciphertext := cfg.Secrets.Encrypt(id, []byte("test"))
	got, err := cfg.Secrets.Decrypt(id, ciphertext)
	if err != nil || string(got) != "test" {
		t.Fatal("loaded key is unusable")
	}
	t.Setenv("ANM_LISTEN", "127.0.0.1:18080")
	t.Setenv("ANM_COOKIE_SECURE", "false")
	t.Setenv("ANM_TRUSTED_PROXIES", "127.0.0.1, 192.0.2.0/24")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CookieSecure || cfg.Listen != "127.0.0.1:18080" || !slices.Equal(cfg.TrustedProxies, []string{"127.0.0.1", "192.0.2.0/24"}) {
		t.Fatal("configuration overrides lost")
	}
}

func TestAccessTokenLifetime(t *testing.T) {
	t.Setenv("ANM_CLIENT_API_HOSTS", "api.test")
	t.Setenv("ANM_PROBE_URL", "https://probe.test/")
	t.Setenv("ANM_DATABASE_URL", "postgres://localhost/test")
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(make([]byte, 32))), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANM_MASTER_KEY_FILE", path)
	t.Setenv("ANM_ACCESS_TOKEN_TTL_SECONDS", "")
	if err := os.Unsetenv("ANM_ACCESS_TOKEN_TTL_SECONDS"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil || cfg.AccessTokenSeconds != 600 {
		t.Fatal("incorrect default", err)
	}
	for _, n := range []int{1, 2, 599, 600} {
		t.Setenv("ANM_ACCESS_TOKEN_TTL_SECONDS", strconv.Itoa(n))
		cfg, err = Load()
		if err != nil || cfg.AccessTokenSeconds != n {
			t.Fatalf("lifetime %d: %v", n, err)
		}
	}
	for _, v := range []string{"", "-1", "0", "601", "1.5", "bad"} {
		t.Setenv("ANM_ACCESS_TOKEN_TTL_SECONDS", v)
		if _, err := Load(); err == nil {
			t.Fatalf("accepted %q", v)
		}
	}
}

func TestControlPlaneConfig(t *testing.T) {
	for _, tc := range []struct {
		hosts, probe string
		ok           bool
	}{
		{"API.Test, ::1", "https://Probe.TEST/", true}, {"api.test", "http://127.2.3.4:81", true}, {"api.test", "http://[::1]", true}, {"api.test", "http://LOCALHOST/", true},
		{"", "https://p", false}, {"api.test", "", false}, {"api.test,", "https://p", false}, {"api.test:8080", "https://probe.test", false}, {"api.test", "https://API.test", false}, {"api.test", "http://remote.test", false}, {"api.test", "ftp://localhost", false}, {"api.test", "https://user@probe.test", false}, {"api.test", "https://probe.test:65536", false}, {"api.test", "https://probe.test/path", false},
	} {
		var cfg Service
		err := cfg.controlPlane(tc.hosts, tc.probe)
		if (err == nil) != tc.ok {
			t.Errorf("%q %q: %v", tc.hosts, tc.probe, err)
		}
	}
}
