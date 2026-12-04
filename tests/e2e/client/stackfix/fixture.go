// Package stackfix gives tests the server stack that tests/e2e/client/stack.py
// started for them: a real API, PostgreSQL and 3x-ui panels on the
// development machine, reached from the test machine through SSH tunnels on
// 127.0.0.1, plus the egress probe behind Caddy over TLS. Tests that use it
// carry the build tag `stack`; stack.py compiles them with -tags stack and
// runs them on the test machine with AINM_STACK_FIXTURE set.
//
// Each stack.py run starts a fresh stack, so a test may change what it is
// given (revoke, disable, sign out). Tests of one run share the users: a
// test that breaks a user must say so in its name or comments, and other
// tests of that run must use other users.
//
// The probe's certificate is issued by a CA of the run. Tests reach it only
// through Go's standard trust: stack.py sets SSL_CERT_FILE for the test
// processes (the CA plus the system's roots); nothing is installed on the
// machine and nothing in the client accepts extra roots.
package stackfix

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// EnvFixture names the variable that holds the fixture file's path.
const EnvFixture = "AINM_STACK_FIXTURE"

// Fixture is what stack.py wrote. Schema 1.
type Fixture struct {
	Schema int `json:"schema"`
	// APIURL is the API's base URL on the test machine: client API under
	// /client/v1, admin API under /admin/v1. Plain HTTP on 127.0.0.1.
	APIURL string `json:"api_url"`
	// ProbeURL is the server's egress_url (GET /probe/config answers the
	// same). Reachable only through a proxy: its host name resolves inside
	// the stack's network.
	ProbeURL string `json:"probe_url"`
	// ProbeHost is its host name.
	ProbeHost string `json:"probe_host"`
	// CAFile is the run's CA certificate (PEM), also part of SSL_CERT_FILE.
	CAFile string `json:"ca_file"`
	// Kernel is the pinned Mihomo binary for this machine.
	Kernel Kernel `json:"kernel"`
	// SigningKeys are the server's configuration signing keys, as
	// GET /signing-keys gives them.
	SigningKeys []SigningKey `json:"signing_keys"`
	// AccessTokenSeconds is the server's access token lifetime in this run.
	AccessTokenSeconds int `json:"access_token_seconds"`
	// Admin is a signed-in super admin.
	Admin AdminAccount `json:"admin"`
	// Users are the users prepared for the tests, u1, u2, ... in order.
	Users []User `json:"users"`
}

// Kernel is a Mihomo binary and its SHA-256 (lowercase hex).
type Kernel struct {
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	Version string `json:"version"`
}

// SigningKey is one configuration signing key.
type SigningKey struct {
	KID         string `json:"kid"`
	Alg         string `json:"alg"`
	PublicKey   string `json:"public_key"`
	Fingerprint string `json:"fingerprint"`
}

// AdminAccount is a super admin with a session: the session's cookies and
// CSRF token, and the password for reauth.
type AdminAccount struct {
	Username string            `json:"username"`
	Password string            `json:"password"`
	Cookies  map[string]string `json:"cookies"`
	CSRF     string            `json:"csrf"`
}

// User is a prepared user. The password is the initial one: the first
// sign-in must change it (must_change_password).
type User struct {
	Key         string       `json:"key"`
	ID          string       `json:"id"`
	Username    string       `json:"username"`
	Password    string       `json:"password"`
	Allocations []Allocation `json:"allocations"`
}

// Allocation is one of a user's allocations. Role is "a" (the default,
// VLESS over TCP), "b" (VMess over TCP, on another egress host) or "decoy"
// (VLESS through the same host as "a", but its IP resource has another
// address: the measured egress does not match).
type Allocation struct {
	Role           string `json:"role"`
	ID             string `json:"id"`
	IPID           string `json:"ip_id"`
	NodeID         string `json:"node_id"`
	Label          string `json:"label"`
	Protocol       string `json:"protocol"`
	ExpectedEgress string `json:"expected_egress"`
	IsDefault      bool   `json:"is_default"`
	// EgressMatches says whether traffic through it leaves from
	// ExpectedEgress (false only for the decoy).
	EgressMatches bool `json:"egress_matches"`
}

// Load reads the fixture; the test fails when there is none, because a
// stack test without its stack is an error, not a skip.
func Load(t testing.TB) *Fixture {
	t.Helper()
	f, err := Read()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// Read reads the fixture named by AINM_STACK_FIXTURE.
func Read() (*Fixture, error) {
	path := os.Getenv(EnvFixture)
	if path == "" {
		return nil, fmt.Errorf("%s is not set: stack tests run through tests/e2e/client/stack.py", EnvFixture)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f Fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Schema != 1 {
		return nil, fmt.Errorf("%s: schema %d, want 1", path, f.Schema)
	}
	return &f, nil
}

// User returns the user with the given key (u1, u2, ...).
func (f *Fixture) User(t testing.TB, key string) User {
	t.Helper()
	for _, u := range f.Users {
		if u.Key == key {
			return u
		}
	}
	t.Fatalf("the fixture has no user %q (it has %d users)", key, len(f.Users))
	return User{}
}

// Allocation returns the user's allocation with the given role.
func (u User) Allocation(t testing.TB, role string) Allocation {
	t.Helper()
	for _, a := range u.Allocations {
		if a.Role == role {
			return a
		}
	}
	t.Fatalf("user %s has no allocation %q", u.Key, role)
	return Allocation{}
}
