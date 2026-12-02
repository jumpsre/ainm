package config

import (
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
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
