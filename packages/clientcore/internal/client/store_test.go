package client

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

type testSecrets map[string][]byte

func (s testSecrets) Get(k string) ([]byte, error) {
	v, ok := s[k]
	if !ok {
		return nil, port.ErrSecretNotFound
	}
	return bytes.Clone(v), nil
}
func (s testSecrets) Set(k string, v []byte) error { s[k] = bytes.Clone(v); return nil }
func (s testSecrets) Delete(k string) error        { delete(s, k); return nil }

type manualClock struct {
	mu     sync.Mutex
	at     time.Time
	timers map[*alarm]time.Time
}
type alarm struct {
	clock *manualClock
	ch    chan time.Time
}

func (a *alarm) C() <-chan time.Time { return a.ch }
func (a *alarm) Stop() bool {
	c := a.clock
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.timers[a]
	delete(c.timers, a)
	return ok
}
func (c *manualClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.at }
func (c *manualClock) NewTimer(d time.Duration) port.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := &alarm{c, make(chan time.Time, 1)}
	if c.timers == nil {
		c.timers = map[*alarm]time.Time{}
	}
	c.timers[a] = c.at.Add(d)
	return a
}
func (c *manualClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = t
	for a, at := range c.timers {
		if !at.After(t) {
			a.ch <- t
			delete(c.timers, a)
		}
	}
}

func check(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func scanFiles(t *testing.T, dir string, secrets ...[]byte) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*"))
	check(t, err)
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		check(t, err)
		for i, s := range secrets {
			if len(s) > 0 && bytes.Contains(raw, s) {
				t.Fatalf("%s contains secret sentinel %d", path, i)
			}
		}
	}
}
func TestMigrationAndLogRetention(t *testing.T) {
	dir := t.TempDir()
	s, e := OpenStore(dir)
	check(t, e)
	id := s.InstallID
	check(t, s.SetPreference("theme", "dark"))
	if err := s.SetPreference("pref/key", "invalid"); !errors.Is(err, port.ErrValidationFailed) {
		t.Fatal(err)
	}
	now := time.Now()
	for k := range logs {
		check(t, s.Record(now.AddDate(0, 0, -15), k, "info", "logout", nil))
		check(t, s.Record(now, k, "warning", "ack_failed", map[string]int64{"secret-value-sentinel": 73, "version": 3}))
	}
	check(t, s.Close())
	s, e = OpenStore(dir)
	check(t, e)
	defer s.Close()
	if v, ok := s.Preference("theme"); !ok || v != "dark" {
		t.Fatal("lost preference")
	}
	if s.InstallID != id {
		t.Fatal("installation identity changed")
	}
	entries, e := s.Logs(t.Context(), port.LogQuery{})
	check(t, e)
	if len(entries) != 3 {
		t.Fatalf("retained %d entries", len(entries))
	}
	for _, entry := range entries {
		if entry.Message != "ack_failed version=3" {
			t.Fatal(entry)
		}
	}
	_, e = s.Exec("INSERT INTO logs_app VALUES(?, 'info', zeroblob(1048576))", now.UnixNano())
	check(t, e)
	check(t, s.Record(now.Add(time.Second), port.LogApp, "info", "refresh", nil))
	entries, e = s.Logs(t.Context(), port.LogQuery{Kind: port.LogApp})
	check(t, e)
	if len(entries) != 1 {
		t.Fatal("size budget not enforced")
	}
	if _, e = s.Logs(t.Context(), port.LogQuery{Limit: 1001}); !errors.Is(e, port.ErrValidationFailed) {
		t.Fatal(e)
	}
	scanFiles(t, dir, []byte("secret-value-sentinel"))
}

func TestServerNormalization(t *testing.T) {
	for in, want := range map[string]string{"HTTPS://EXAMPLE.COM:443/": "https://example.com", "http://127.8.2.1:80": "http://127.8.2.1", "http://[::1]:8080/": "http://[::1]:8080", "HTTP://LOCALHOST/": "http://localhost"} {
		got, e := baseURL(in)
		if e != nil || got != want {
			t.Errorf("%s: %q %v", in, got, e)
		}
	}
	for _, in := range []string{"http://example.org", "https://user@localhost", "https://host/?", "https://host/#", "https://host/%2f", "https://host:65536", "https://host:", "https://host/path", "file:///a"} {
		if _, e := baseURL(in); !errors.Is(e, port.ErrInvalidURL) {
			t.Errorf("accepted %q", in)
		}
	}
}
func TestRetryAfter(t *testing.T) {
	r := &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": []string{"37"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"RATE_LIMITED","request_id":"r","message":"limited"}}`))}
	var e *port.Error
	if !errors.As(decodeError(r), &e) || e.Code != port.ErrRateLimited || e.RetryAfter != 37*time.Second {
		t.Fatal(e)
	}
}
