package stackfix

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// Admin calls the admin API (admin-v1.yaml) as the fixture's super admin, the
// way the console does: session cookies, the CSRF token on writes, an
// Idempotency-Key on every POST, and a reauth with the password when an
// operation answers 403 REAUTH_REQUIRED.
type Admin struct {
	base    string
	account AdminAccount
	client  *http.Client
	mu      sync.Mutex
	cookies map[string]string
}

// AdminClient returns the super admin's client.
func (f *Fixture) AdminClient() *Admin {
	cookies := make(map[string]string, len(f.Admin.Cookies))
	for k, v := range f.Admin.Cookies {
		cookies[k] = v
	}
	return &Admin{base: strings.TrimRight(f.APIURL, "/") + "/admin/v1", account: f.Admin, client: &http.Client{Timeout: 30 * time.Second}, cookies: cookies}
}

// Call sends one request. path is relative to /admin/v1 (for example
// "/allocations/<id>/revoke"); body is sent as JSON unless nil; out, unless
// nil, receives a JSON answer. It returns the status; an error only when no
// answer came or the answer could not be read.
func (a *Admin) Call(ctx context.Context, method, path string, body, out any) (int, error) {
	status, raw, err := a.send(ctx, method, path, body)
	if err == nil && status == http.StatusForbidden && errorCode(raw) == "REAUTH_REQUIRED" {
		if s, r, e := a.send(ctx, http.MethodPost, "/auth/reauth", map[string]string{"password": a.account.Password}); e != nil || s != http.StatusNoContent {
			return s, fmt.Errorf("reauth: %d %s %v", s, r, e)
		}
		status, raw, err = a.send(ctx, method, path, body)
	}
	if err != nil {
		return 0, err
	}
	if out != nil && len(raw) > 0 && status < 300 {
		if err := json.Unmarshal(raw, out); err != nil {
			return status, fmt.Errorf("%s %s: %w", method, path, err)
		}
	}
	return status, nil
}

// Must is Call that fails the test unless the status is want.
func (a *Admin) Must(t testing.TB, method, path string, body, out any, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	status, raw, err := a.send(ctx, method, path, body)
	if err == nil && status == http.StatusForbidden && errorCode(raw) == "REAUTH_REQUIRED" {
		if _, err := a.Call(ctx, http.MethodPost, "/auth/reauth", map[string]string{"password": a.account.Password}, nil); err != nil {
			t.Fatal(err)
		}
		status, raw, err = a.send(ctx, method, path, body)
	}
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	if status != want {
		t.Fatalf("%s %s: %d, want %d: %s", method, path, status, want, raw)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}
}

// RevokeAllocation reclaims an allocation (admin revokeAllocation).
func (a *Admin) RevokeAllocation(t testing.TB, allocationID string) {
	t.Helper()
	a.Must(t, http.MethodPost, "/allocations/"+allocationID+"/revoke", map[string]string{"reason": "client stack test"}, nil, http.StatusOK)
}

// DisableUser disables a user (admin disableUser) with a reason the client shows.
func (a *Admin) DisableUser(t testing.TB, userID, reason string) {
	t.Helper()
	a.Must(t, http.MethodPost, "/users/"+userID+"/disable", map[string]string{"reason": reason}, nil, http.StatusOK)
}

// ForceLogout ends all of a user's sessions (admin forceLogoutUser).
func (a *Admin) ForceLogout(t testing.TB, userID string) {
	t.Helper()
	a.Must(t, http.MethodPost, "/users/"+userID+"/force-logout", nil, nil, http.StatusNoContent)
}

func (a *Admin) send(ctx context.Context, method, path string, body any) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("X-CSRF-Token", a.account.CSRF)
	}
	if method == http.MethodPost {
		var key [16]byte
		_, _ = rand.Read(key[:])
		req.Header.Set("Idempotency-Key", formatUUID(key))
	}
	a.mu.Lock()
	for k, v := range a.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	a.mu.Unlock()
	res, err := a.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	a.mu.Lock()
	for _, c := range res.Cookies() {
		if c.MaxAge < 0 || c.Value == "" {
			delete(a.cookies, c.Name)
		} else {
			a.cookies[c.Name] = c.Value
		}
	}
	a.mu.Unlock()
	return res.StatusCode, raw, err
}

func errorCode(raw []byte) string {
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	return e.Error.Code
}

func formatUUID(b [16]byte) string {
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}
