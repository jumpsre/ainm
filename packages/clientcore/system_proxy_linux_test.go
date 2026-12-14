//go:build stack && linux

package clientcore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/tests/e2e/client/stackfix"
	"golang.org/x/sys/unix"
)

// u1–u8 retain their exclusive M3b assignments. These serial tests use an
// offline remembered session or create a separate user and allocations.
func proxyFixture(t *testing.T) *stackfix.Fixture {
	t.Helper()
	f := stackfix.Load(t)
	if os.Getenv("AINM_SYSPROXY_TEST") != "1" || !slices.Contains(strings.Split(strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP")), ":"), "gnome") {
		t.Fatal("system proxy integration requires the stack test machine's GNOME session")
	}
	return f
}

func desktopOutput(t *testing.T, input []byte, name string, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.Output()
	must(t, err)
	return out
}

func proxyBaseline(t *testing.T) (verify func(), restore func()) {
	t.Helper()
	const root = "/system/proxy/"
	dump := func() []byte { return desktopOutput(t, nil, "dconf", "dump", root) }
	effective := func() []byte { return desktopOutput(t, nil, "gsettings", "list-recursively", "org.gnome.system.proxy") }
	before, values := dump(), effective()
	verify = func() {
		t.Helper()
		if !bytes.Equal(before, dump()) || !bytes.Equal(values, effective()) {
			t.Fatal("GNOME settings differ from their original values")
		}
	}
	restore = func() {
		if !bytes.Equal(before, dump()) {
			desktopOutput(t, nil, "dconf", "reset", "-f", root)
			desktopOutput(t, before, "dconf", "load", root)
		}
		verify()
	}
	t.Cleanup(restore)
	return
}

func proxyOptions(t *testing.T, f *stackfix.Fixture) port.Options {
	t.Helper()
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"ip":"192.0.2.11"}`) }))
	t.Cleanup(probe.Close)
	tlsProbe := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(tlsProbe.Close)
	node := localNode(t, probe, tlsProbe)
	t.Cleanup(node.Close)
	o := offlineOptions(t, port.Kernel{Path: f.Kernel.Path, SHA256: f.Kernel.SHA256}, node.URL, probe.URL)
	o.ManageSystemProxy = true
	return o
}

func openProxyCore(t *testing.T, o port.Options) *core {
	t.Helper()
	c, err := New(o)
	must(t, err)
	t.Cleanup(func() { must(t, c.Close()) })
	return c.(*core)
}

func proxyStatus(t *testing.T, c port.Core, status port.SystemProxyStatus, problem port.ProblemCode) {
	t.Helper()
	s := c.Snapshot().SystemProxy
	if s.Status != status || problem != "" && (s.Problem == nil || s.Problem.Code != problem) || problem == "" && s.Problem != nil {
		t.Fatalf("system proxy status %s, problem %v (expected %s, %s)", s.Status, s.Problem, status, problem)
	}
}

func verifyApplied(t *testing.T, c *core) {
	t.Helper()
	s := c.Snapshot()
	proxyStatus(t, c, port.SystemProxyApplied, "")
	if s.LocalProxy == nil || s.SystemProxy.Address != fmt.Sprintf("127.0.0.1:%d", s.LocalProxy.Port) || !s.SystemProxy.Enabled {
		t.Fatal("wrong system proxy address or preference")
	}
	check := func(schema, key, want string) {
		t.Helper()
		got := strings.TrimSpace(string(desktopOutput(t, nil, "gsettings", "get", "org.gnome.system.proxy"+schema, key)))
		if got != want {
			t.Errorf("unexpected GNOME value for %s/%s", schema, key)
		}
	}
	check("", "mode", "'manual'")
	check("", "use-same-proxy", "false")
	for _, proto := range []string{".http", ".https", ".socks"} {
		check(proto, "host", "'127.0.0.1'")
		check(proto, "port", strconv.Itoa(s.LocalProxy.Port))
	}
	hosts := []string{"localhost", "127.0.0.0/8", "::1", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "fc00::/7", "fe80::/10", "*.local"}
	c.mu.Lock()
	for _, h := range c.bundle.ControlPlane.APIHosts {
		if !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	c.mu.Unlock()
	check("", "ignore-hosts", "['"+strings.Join(hosts, "', '")+"']")
}

func TestSystemProxyLifecycle(t *testing.T) {
	f := proxyFixture(t)
	verify, _ := proxyBaseline(t)
	o := proxyOptions(t, f)
	c := openProxyCore(t, o)
	ctx := t.Context()
	must(t, c.Connect(ctx, ""))
	verifyApplied(t, c)
	must(t, c.SetSystemProxyEnabled(ctx, false))
	verify()
	must(t, c.Close())
	c = openProxyCore(t, o)
	must(t, c.Connect(ctx, ""))
	if c.Snapshot().SystemProxy.Enabled {
		t.Fatal("disabled preference lost on restart")
	}
	proxyStatus(t, c, port.SystemProxyOff, "")
	verify()
	must(t, c.SetSystemProxyEnabled(ctx, true))
	verifyApplied(t, c)
	must(t, c.Close())
	verify()
	c = openProxyCore(t, o)
	must(t, c.Connect(ctx, ""))
	verifyApplied(t, c)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := c.Disconnect(cancelled); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	verify()
	must(t, c.Connect(ctx, ""))
	verifyApplied(t, c)
	o.Clock.(*testClock).advance(time.Hour + time.Second)
	waitSnapshot(t, c, time.Minute, func(s port.Snapshot) bool { return s.Connection.State == port.StateConfigInvalid })
	verify()
}

func TestSystemProxyJournal(t *testing.T) {
	f := proxyFixture(t)
	verify, restore := proxyBaseline(t)
	o := proxyOptions(t, f)
	c := openProxyCore(t, o)
	ctx := t.Context()
	t.Run("set failure", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		must(t, c.Connect(ctx, ""))
		if c.Snapshot().Connection.State != port.StateConnected {
			t.Fatal("set failure interrupted connection")
		}
		proxyStatus(t, c, port.SystemProxyFailed, port.ProblemSystemProxySet)
	})
	must(t, c.SetSystemProxyEnabled(ctx, true))
	verifyApplied(t, c)
	rows := func(want int) {
		t.Helper()
		var n int
		must(t, c.store.QueryRow("SELECT count(*) FROM system_changes WHERE kind='proxy'").Scan(&n))
		if n != want {
			t.Fatalf("%d proxy records, want %d", n, want)
		}
	}
	failRestore := func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		must(t, c.SetSystemProxyEnabled(ctx, false))
		proxyStatus(t, c, port.SystemProxyFailed, port.ProblemSystemProxyRestore)
		rows(1)
	}
	t.Run("retain original", failRestore)
	must(t, c.SetSystemProxyEnabled(ctx, true))
	verifyApplied(t, c)
	must(t, c.SetSystemProxyEnabled(ctx, false))
	rows(0)
	verify()
	must(t, c.SetSystemProxyEnabled(ctx, true))
	t.Run("retain until next set", failRestore)
	foreign := func() {
		desktopOutput(t, nil, "gsettings", "set", "org.gnome.system.proxy.http", "host", "foreign.invalid")
	}
	dump := func() []byte { return desktopOutput(t, nil, "dconf", "dump", "/system/proxy/") }
	foreign()
	changed := dump()
	must(t, c.SetSystemProxyEnabled(ctx, true))
	verifyApplied(t, c)
	must(t, c.Disconnect(ctx))
	if !bytes.Equal(changed, dump()) {
		t.Fatal("new set lost externally modified baseline")
	}
	restore()
	must(t, c.Connect(ctx, ""))
	foreign()
	changed = dump()
	waitSnapshot(t, c, 40*time.Second, func(s port.Snapshot) bool { return s.SystemProxy.Status == port.SystemProxyChanged })
	proxyStatus(t, c, port.SystemProxyChanged, port.ProblemSystemProxyChanged)
	rows(0)
	must(t, c.Disconnect(ctx))
	if !bytes.Equal(changed, dump()) {
		t.Fatal("Disconnect overwrote external settings")
	}
	restore()
	must(t, c.Connect(ctx, ""))
	t.Run("retain through close", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		must(t, c.Close())
		proxyStatus(t, c, port.SystemProxyFailed, port.ProblemSystemProxyRestore)
	})
	o.ManageSystemProxy = false
	t.Run("recovery failure survives unmanaged close", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		c = openProxyCore(t, o)
		proxyStatus(t, c, port.SystemProxyFailed, port.ProblemSystemProxyRestore)
		rows(1)
	})
	c = openProxyCore(t, o)
	proxyStatus(t, c, port.SystemProxyOff, "")
	verify()
}

func TestSystemProxyUnmanagedAndUnsupported(t *testing.T) {
	f := proxyFixture(t)
	verify, _ := proxyBaseline(t)
	for _, manage := range []bool{false, true} {
		t.Run(fmt.Sprintf("manage=%t", manage), func(t *testing.T) {
			o := proxyOptions(t, f)
			o.ManageSystemProxy = manage
			if manage {
				t.Setenv("XDG_CURRENT_DESKTOP", "xfce")
			}
			// Detect even an attempted read by watching executable opens.
			dir := t.TempDir()
			tool := filepath.Join(dir, "gsettings")
			raw, err := os.ReadFile("/bin/false")
			must(t, err)
			must(t, os.WriteFile(tool, raw, 0700))
			must(t, os.Link(tool, filepath.Join(dir, "dconf")))
			fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
			must(t, err)
			defer unix.Close(fd)
			_, err = unix.InotifyAddWatch(fd, tool, unix.IN_OPEN)
			must(t, err)
			t.Setenv("PATH", dir)
			c := openProxyCore(t, o)
			must(t, c.Connect(t.Context(), ""))
			must(t, c.SetSystemProxyEnabled(t.Context(), true))
			if manage {
				proxyStatus(t, c, port.SystemProxyUnsupported, port.ProblemSystemProxyUnsupported)
			} else {
				proxyStatus(t, c, port.SystemProxyOff, "")
			}
			must(t, c.Close())
			var buf [4096]byte
			if _, err := unix.Read(fd, buf[:]); !errors.Is(err, unix.EAGAIN) {
				t.Fatal("unmanaged or unsupported core invoked desktop tools")
			}
		})
		verify()
	}
}

// A disposable account with two dedicated HTTP allocations exercises actual
// signed bundles, switching, logout and the server's account.disabled event.
// Its node accepts only the fixture's probe and tunnels to a loopback TLS peer.
func TestSystemProxyStackSession(t *testing.T) {
	f := proxyFixture(t)
	verify, _ := proxyBaseline(t)
	ctx := t.Context()
	admin := f.AdminClient()
	var user struct {
		User            struct{ ID, Username string }
		InitialPassword string `json:"initial_password"`
	}
	admin.Must(t, "POST", "/users", map[string]any{"username": "proxy-" + uuid.NewString()[:12], "device_limit": 5}, &user, 201)

	tlsProbe := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(tlsProbe.Close)
	relay := localNode(t, tlsProbe, tlsProbe)
	t.Cleanup(relay.Close)
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != net.JoinHostPort(f.ProbeHost, "443") {
			http.Error(w, "refused", 403)
			return
		}
		r.Host = "127.0.0.1:443"
		relay.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(node.Close)
	post := func(path string, input map[string]any) string {
		t.Helper()
		var out struct{ ID string }
		admin.Must(t, "POST", path, input, &out, 201)
		return out.ID
	}
	nodeID := post("/nodes", map[string]any{"name": "proxy-session", "protocol": "http", "server_address": "127.0.0.1", "server_port": node.Listener.Addr().(*net.TCPAddr).Port})
	var allocations []string
	for i := range 2 {
		ip := post("/ips", map[string]any{"node_id": nodeID, "address": fmt.Sprintf("192.0.2.%d", 190+i), "country": "JP", "ip_type": "datacenter"})
		admin.Must(t, "POST", "/ips/"+ip+"/status", map[string]string{"status": "available"}, nil, 200)
		credential := post("/credentials", map[string]any{"node_id": nodeID, "username": "proxy", "secret": uuid.NewString()})
		allocations = append(allocations, post("/allocations", map[string]any{"user_id": user.User.ID, "ip_id": ip, "credential_id": credential, "is_default": i == 0}))
	}
	o := options(t)
	o.ManageSystemProxy = true
	o.Server = port.ServerDefaults{BaseURL: f.APIURL}
	for _, key := range f.SigningKeys {
		o.Server.Keys = append(o.Server.Keys, port.ServerKey{KID: key.KID, PublicKey: key.PublicKey, Fingerprint: key.Fingerprint})
	}
	o.Kernel = port.Kernel{Path: f.Kernel.Path, SHA256: f.Kernel.SHA256}
	c := openProxyCore(t, o)
	password := "Proxy-" + uuid.NewString()
	login := func(pass string) {
		t.Helper()
		for {
			err := c.Login(ctx, port.LoginRequest{Login: user.User.Username, Password: pass})
			var p *port.Error
			if !errors.As(err, &p) || p.Code != port.ErrRateLimited || p.RetryAfter <= 0 {
				must(t, err)
				return
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(p.RetryAfter):
			}
		}
	}
	connect := func() {
		t.Helper()
		waitSnapshot(t, c, time.Minute, func(s port.Snapshot) bool { return s.Config.Valid && len(s.Config.Allocations) == 2 })
		must(t, c.Connect(ctx, allocations[0]))
		verifyApplied(t, c)
	}
	login(user.InitialPassword)
	must(t, c.ChangePassword(ctx, user.InitialPassword, password))
	connect()
	before := c.Snapshot().SystemProxy.Address
	must(t, c.SelectAllocation(ctx, allocations[1]))
	verifyApplied(t, c)
	if before != c.Snapshot().SystemProxy.Address {
		t.Fatal("switch changed the proxy address")
	}
	must(t, c.Logout(ctx))
	verify()
	login(password)
	connect()
	admin.DisableUser(t, user.User.ID, "proxy integration")
	deadline := time.Now().Add(time.Minute)
	for c.Snapshot().Session.Status == port.SessionSignedIn && time.Now().Before(deadline) {
		_ = c.RefreshConfig(ctx)
		time.Sleep(100 * time.Millisecond)
	}
	waitSnapshot(t, c, 5*time.Second, func(s port.Snapshot) bool {
		return s.Session.Status == port.SessionBlocked && s.Connection.State == port.StateDisconnected
	})
	verify()
}

func TestSystemProxyCancelledSet(t *testing.T) {
	f := proxyFixture(t)
	verify, _ := proxyBaseline(t)
	o := proxyOptions(t, f)
	c := openProxyCore(t, o)
	real, err := exec.LookPath("gsettings")
	must(t, err)
	t.Setenv("AINM_REAL_GSETTINGS", real)
	for _, disconnect := range []bool{false, true} {
		t.Run(fmt.Sprintf("disconnect=%t", disconnect), func(t *testing.T) {
			dir := t.TempDir()
			marker := filepath.Join(dir, "written")
			t.Setenv("AINM_WRITE_MARKER", marker)
			// Forward the first real write, then hold the command open until
			// Connect's context or Disconnect cancels it. Rollback uses dconf.
			const script = `#!/bin/sh
if [ "$1" = set ] && [ ! -e "$AINM_WRITE_MARKER" ]; then
  "$AINM_REAL_GSETTINGS" "$@" || exit 1
  : > "$AINM_WRITE_MARKER"
  exec /bin/sleep 60
fi
exec "$AINM_REAL_GSETTINGS" "$@"
`
			must(t, os.WriteFile(filepath.Join(dir, "gsettings"), []byte(script), 0700))
			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- c.Connect(ctx, "") }()
			deadline := time.After(time.Minute)
			for {
				if _, err := os.Stat(marker); err == nil {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("Connect ended before first write: %v", err)
				case <-deadline:
					t.Fatal("no proxy write")
				case <-time.After(10 * time.Millisecond):
				}
			}
			snap := make(chan port.Snapshot, 1)
			go func() { snap <- c.Snapshot() }()
			select {
			case s := <-snap:
				if s.Connection.State != port.StateConnecting {
					t.Fatal("premature connected snapshot")
				}
			case <-time.After(time.Second):
				t.Fatal("platform command blocked Snapshot")
			}
			if disconnect {
				must(t, c.Disconnect(t.Context()))
			} else {
				cancel()
			}
			if err := <-done; err == nil {
				t.Fatal("cancelled Connect succeeded")
			}
			verify()
			proxyStatus(t, c, port.SystemProxyOff, "")
		})
	}
}

func TestSystemProxyReconnect(t *testing.T) {
	f := proxyFixture(t)
	verify, _ := proxyBaseline(t)
	o := proxyOptions(t, f)
	// A private executable lets this test force the final restart to fail
	// without touching the stack's shared kernel.
	binary, err := os.ReadFile(f.Kernel.Path)
	must(t, err)
	o.Kernel.Path = filepath.Join(t.TempDir(), "mihomo")
	must(t, os.WriteFile(o.Kernel.Path, binary, 0700))
	c := openProxyCore(t, o)
	ctx := t.Context()
	must(t, c.Connect(ctx, ""))
	address := c.Snapshot().SystemProxy.Address
	kill := func() {
		t.Helper()
		pid, _ := activeFile(t, c)
		process, err := os.FindProcess(pid)
		must(t, err)
		must(t, process.Kill())
	}
	reconnecting := func(n int) {
		t.Helper()
		waitSnapshot(t, c, time.Minute, func(s port.Snapshot) bool {
			return s.Connection.State == port.StateReconnecting && s.Connection.Attempt == n
		})
		verifyApplied(t, c)
		if c.Snapshot().SystemProxy.Address != address {
			t.Fatal("reconnect changed proxy port")
		}
	}
	clock := o.Clock.(*testClock)
	kill()
	reconnecting(1)
	must(t, c.SetSystemProxyEnabled(ctx, false))
	verify()
	must(t, c.SetSystemProxyEnabled(ctx, true))
	verifyApplied(t, c)
	clock.advance(time.Second)
	waitSnapshot(t, c, time.Minute, func(s port.Snapshot) bool { return s.Connection.State == port.StateConnected })
	verifyApplied(t, c)
	kill()
	reconnecting(1)
	must(t, os.Remove(o.Kernel.Path))
	clock.advance(time.Second)
	reconnecting(2)
	clock.advance(2 * time.Second)
	waitSnapshot(t, c, time.Minute, func(s port.Snapshot) bool { return s.Connection.State == port.StateFailed })
	proxyStatus(t, c, port.SystemProxyOff, "")
	verify()
}

func TestSystemProxyRestoredForTUN(t *testing.T) {
	proxyFixture(t)
	verify, _ := proxyBaseline(t)
	h := newFakeHelper(t)
	h.serve(t)
	o, _ := tunnelOptions(t, h)
	o.ManageSystemProxy = true
	c := openProxyCore(t, o)
	ctx := t.Context()
	must(t, c.Connect(ctx, ""))
	verifyApplied(t, c)
	must(t, c.SetConnectionMode(ctx, port.ModeTUN))
	if s := c.Snapshot(); s.ActiveMode != port.ModeTUN || s.LocalProxy != nil {
		t.Fatal("TUN did not replace the mixed listener")
	}
	verify()
	must(t, c.SetSystemProxyEnabled(ctx, true))
	proxyStatus(t, c, port.SystemProxyOff, "")
	verify()
	must(t, c.SetConnectionMode(ctx, port.ModeSystemProxy))
	verifyApplied(t, c)
	must(t, c.Close())
	verify()
}
