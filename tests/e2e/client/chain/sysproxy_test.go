//go:build stack

// The system proxy's chain (docs/plan/M3c-plan.md sections 3.3 and 7.3), on
// the test machine's real GNOME session, through port.Core only, with
// ManageSystemProxy true as the desktop application sets it:
//
//   - TestSystemProxy (u4): connected, GNOME's proxy points at the kernel's
//     local port; a GLib program that follows GNOME's proxy (python3 and
//     PyGObject, see glibProbe) reaches the probe through it with the
//     expected egress while the API's host stays direct; turning the
//     preference off and on restores and sets it at once; Disconnect
//     restores it as it was;
//   - TestSystemProxyAfterKill (u5): a client in a child process is killed
//     while connected; the next start restores the setting;
//   - TestSystemProxyPreferenceOff (u6): with the preference off, connecting
//     changes nothing; turning it on without gsettings fails without
//     touching the connection; turning it on again sets it.
//
// These tests change the GNOME proxy settings of the session they run in.
// They refuse to run without AINM_SYSPROXY_TEST=1, which stack.py sets on
// the test machine only (the development machine never changes the system
// proxy). Each first records org.gnome.system.proxy (dconf dump and the
// gsettings listing), sets a known starting point, and restores and reads
// back the recording when it ends, whatever happened; stack.py restores and
// checks the whole setting once more after the run.
package chain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore"
	"github.com/jumpsre/ainm/tests/e2e/client/stackfix"
)

// The child process of TestSystemProxyAfterKill: its directory and user.
const (
	envChild     = "AINM_CHAIN_CHILD"
	envChildUser = "AINM_CHAIN_CHILD_USER"
)

func TestMain(m *testing.M) {
	if dir := os.Getenv(envChild); dir != "" {
		// connectedChild returns only when something went wrong; on success it waits to be killed.
		fmt.Fprintln(os.Stderr, "child:", connectedChild(dir, os.Getenv(envChildUser)))
		os.Exit(2)
	}
	os.Exit(m.Run())
}

func TestSystemProxy(t *testing.T) {
	f := stackfix.Load(t)
	u := f.User(t, "u4")
	a := u.Allocation(t, "a")
	g := newGNOME(t)
	before := g.takeOver(t)
	g.expectDirect(t, g.glib(t, f, false))
	ctx := context.Background()

	core := newManagedCore(t, f, t.TempDir())
	if s := core.Snapshot().SystemProxy; !s.Enabled || s.Status != port.SystemProxyOff {
		t.Fatalf("at start: %+v", s)
	}
	signIn(t, core, u)
	g.expectState(t, "signed in, not connected", before)

	// Connect returns once the system proxy is set.
	must(t, core.Connect(ctx, ""))
	s := core.Snapshot()
	connected(t, s, a)
	local := s.LocalProxy
	applied(t, s)
	g.expectApplied(t, f, local.Port)
	g.expectThrough(t, f, g.glib(t, f, true), local.Port, a.ExpectedEgress)
	t.Logf("GNOME proxy at 127.0.0.1:%d; a GLib program's egress %s", local.Port, a.ExpectedEgress)

	// Off while connected restores at once; the connection carries on. On again sets it at once.
	must(t, core.SetSystemProxyEnabled(ctx, false))
	s = core.Snapshot()
	if p := s.SystemProxy; p.Enabled || p.Status != port.SystemProxyOff || p.Address != "" {
		t.Fatalf("turned off while connected: %+v", p)
	}
	connected(t, s, a)
	g.expectState(t, "turned off while connected", before)
	must(t, core.SetSystemProxyEnabled(ctx, true))
	s = core.Snapshot()
	applied(t, s)
	if *s.LocalProxy != *local {
		t.Fatalf("local port %v after turning on again, before %v", s.LocalProxy, local)
	}
	g.expectApplied(t, f, local.Port)

	// Disconnect returns once the setting is as it was.
	must(t, core.Disconnect(ctx))
	if p := core.Snapshot().SystemProxy; !p.Enabled || p.Status != port.SystemProxyOff || p.Address != "" {
		t.Fatalf("after Disconnect: %+v", p)
	}
	g.expectState(t, "after Disconnect", before)
	g.expectDirect(t, g.glib(t, f, false))
	closed(t, local)
}

func TestSystemProxyAfterKill(t *testing.T) {
	f := stackfix.Load(t)
	f.User(t, "u5")
	g := newGNOME(t)
	before := g.takeOver(t)

	// A client in another process signs in and connects, then is killed (SIGKILL: no clean-up of its own).
	dir := t.TempDir()
	var output bytes.Buffer
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), envChild+"="+dir, envChildUser+"=u5")
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = cmd.Process.Kill()
			<-exited
		}
	})
	var child struct {
		Port    int    `json:"port"`
		Address string `json:"address"`
	}
	marker := filepath.Join(dir, "connected.json")
	deadline := time.After(3 * time.Minute)
	for {
		if raw, err := os.ReadFile(marker); err == nil {
			if err := json.Unmarshal(raw, &child); err != nil {
				t.Fatal(err)
			}
			break
		}
		select {
		case err := <-exited:
			waited = true
			t.Fatalf("the client exited before it was connected (%v):\n%s", err, output.String())
		case <-deadline:
			_ = cmd.Process.Kill()
			<-exited
			waited = true
			t.Fatalf("the client did not connect within 3 minutes:\n%s", output.String())
		case <-time.After(200 * time.Millisecond):
		}
	}
	if child.Address != fmt.Sprintf("127.0.0.1:%d", child.Port) {
		t.Fatalf("the client reported %+v", child)
	}
	g.expectApplied(t, f, child.Port)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	err := <-exited
	waited = true
	var died *exec.ExitError
	if !errors.As(err, &died) || died.Exited() {
		t.Fatalf("the client was not killed: %v\n%s", err, output.String())
	}
	// Nothing ran after the kill: the setting still points at the dead client's port.
	g.expectApplied(t, f, child.Port)

	// The next start restores it before New returns (and stops the kernel the dead client left).
	core := newManagedCore(t, f, filepath.Join(dir, "data"))
	g.expectState(t, "the next start after the kill", before)
	if p := core.Snapshot().SystemProxy; !p.Enabled || p.Status != port.SystemProxyOff || p.Problem != nil {
		t.Fatalf("after the next start: %+v", p)
	}
	g.expectDirect(t, g.glib(t, f, false))
	closed(t, &port.LocalProxy{Host: "127.0.0.1", Port: child.Port})
}

func TestSystemProxyPreferenceOff(t *testing.T) {
	f := stackfix.Load(t)
	u := f.User(t, "u6")
	a := u.Allocation(t, "a")
	g := newGNOME(t)
	before := g.takeOver(t)
	ctx := context.Background()

	core := newManagedCore(t, f, t.TempDir())
	must(t, core.SetSystemProxyEnabled(ctx, false))
	signIn(t, core, u)
	must(t, core.Connect(ctx, ""))
	s := core.Snapshot()
	connected(t, s, a)
	local := s.LocalProxy
	if p := s.SystemProxy; p.Enabled || p.Status != port.SystemProxyOff || p.Address != "" {
		t.Fatalf("connected with the preference off: %+v", p)
	}
	g.expectState(t, "connected with the preference off", before)
	g.expectDirect(t, g.glib(t, f, false))

	// Without gsettings, turning it on fails: reported, nothing changed, the connection carries on.
	path := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	must(t, core.SetSystemProxyEnabled(ctx, true))
	t.Setenv("PATH", path)
	s = core.Snapshot()
	if p := s.SystemProxy; !p.Enabled || p.Status != port.SystemProxyFailed || p.Problem == nil || p.Problem.Code != port.ProblemSystemProxySet || p.Address != "" {
		t.Fatalf("turned on without gsettings: %+v", p)
	}
	connected(t, s, a)
	if *s.LocalProxy != *local {
		t.Fatalf("local port %v after the failure, before %v", s.LocalProxy, local)
	}
	g.expectState(t, "a failed set", before)

	// The user's next explicit choice tries again.
	must(t, core.SetSystemProxyEnabled(ctx, true))
	s = core.Snapshot()
	applied(t, s)
	g.expectApplied(t, f, local.Port)
	must(t, core.Disconnect(ctx))
	g.expectState(t, "after Disconnect", before)
}

// -- the client ----------------------------------------------------------------

// newManagedCore is a core that manages the system proxy, as the desktop
// application's, trusting the fixture's API.
func newManagedCore(t *testing.T, f *stackfix.Fixture, dataDir string) port.Core {
	t.Helper()
	o := coreOptions(f, f.APIURL, dataDir)
	o.ManageSystemProxy = true
	core, err := clientcore.New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })
	return core
}

func applied(t *testing.T, s port.Snapshot) {
	t.Helper()
	p := s.SystemProxy
	if s.LocalProxy == nil || !p.Enabled || p.Status != port.SystemProxyApplied || p.Problem != nil || p.Address != fmt.Sprintf("127.0.0.1:%d", s.LocalProxy.Port) {
		t.Fatalf("system proxy %+v, local proxy %v", p, s.LocalProxy)
	}
}

// connectedChild is the client TestSystemProxyAfterKill kills: it signs the
// user in, connects, writes connected.json in dir, and waits.
func connectedChild(dir, key string) error {
	f, err := stackfix.Read()
	if err != nil {
		return err
	}
	var u *stackfix.User
	for i := range f.Users {
		if f.Users[i].Key == key {
			u = &f.Users[i]
		}
	}
	if u == nil {
		return fmt.Errorf("no user %q", key)
	}
	o := coreOptions(f, f.APIURL, filepath.Join(dir, "data"))
	o.ManageSystemProxy = true
	core, err := clientcore.New(o)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := core.Login(ctx, port.LoginRequest{Login: u.Username, Password: u.Password}); err != nil {
		return err
	}
	if err := core.ChangePassword(ctx, u.Password, "Chain-"+u.Key+"-"+fmt.Sprint(time.Now().UnixNano())); err != nil {
		return err
	}
	for !core.Snapshot().Config.Valid {
		if ctx.Err() != nil {
			return errors.New("no valid configuration")
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err := core.Connect(ctx, ""); err != nil {
		return err
	}
	s := core.Snapshot()
	if s.SystemProxy.Status != port.SystemProxyApplied || s.LocalProxy == nil {
		return fmt.Errorf("connected, system proxy %+v", s.SystemProxy)
	}
	raw, _ := json.Marshal(map[string]any{"port": s.LocalProxy.Port, "address": s.SystemProxy.Address})
	partial := filepath.Join(dir, "connected.part")
	if err := os.WriteFile(partial, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(partial, filepath.Join(dir, "connected.json")); err != nil {
		return err
	}
	time.Sleep(10 * time.Minute)
	return errors.New("not killed within 10 minutes")
}

// -- GNOME -----------------------------------------------------------------------

// gnome reads and writes the session's GNOME proxy settings with the tools
// found when the test started (a test may take gsettings off PATH).
type gnome struct {
	gsettings, dconf, python string
}

// gnomeState is the whole org.gnome.system.proxy setting: what dconf holds
// (keys left at their defaults are absent) and what gsettings lists.
type gnomeState struct {
	dump, listing string
}

// The exceptions written before the configuration's API hosts (docs/plan/M3c-plan.md section 2).
var fixedExceptions = []string{"localhost", "127.0.0.0/8", "::1", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "fc00::/7", "fe80::/10", "*.local"}

func newGNOME(t *testing.T) *gnome {
	t.Helper()
	desktop := os.Getenv("XDG_CURRENT_DESKTOP")
	gnomeDesktop := false
	for _, d := range strings.Split(desktop, ":") {
		gnomeDesktop = gnomeDesktop || strings.EqualFold(d, "GNOME")
	}
	if !gnomeDesktop || os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Fatalf("not in a GNOME session (XDG_CURRENT_DESKTOP %q, session bus set: %v): run through stack.py", desktop, os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "")
	}
	g := &gnome{}
	for _, tool := range []struct {
		name string
		to   *string
	}{{"gsettings", &g.gsettings}, {"dconf", &g.dconf}, {"python3", &g.python}} {
		path, err := exec.LookPath(tool.name)
		if err != nil {
			t.Fatal(err)
		}
		*tool.to = path
	}
	return g
}

func (g *gnome) run(stdin, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %v: %s", filepath.Base(name), strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func (g *gnome) must(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := g.run("", name, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (g *gnome) read() (gnomeState, error) {
	dump, err := g.run("", g.dconf, "dump", "/system/proxy/")
	if err != nil {
		return gnomeState{}, err
	}
	listing, err := g.run("", g.gsettings, "list-recursively", "org.gnome.system.proxy")
	if err != nil {
		return gnomeState{}, err
	}
	lines := strings.Split(listing, "\n")
	sort.Strings(lines)
	return gnomeState{dump: dump, listing: strings.Join(lines, "\n")}, nil
}

func (g *gnome) state(t *testing.T) gnomeState {
	t.Helper()
	s, err := g.read()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// takeOver requires AINM_SYSPROXY_TEST=1, records the setting, restores it
// when the test ends (and reads it back), and sets the starting point: no
// proxy, with values of its own in some keys (http, ignore-hosts) and others
// left at their defaults (https, socks, use-same-proxy), so that restoring
// must bring back both kinds.
func (g *gnome) takeOver(t *testing.T) gnomeState {
	t.Helper()
	if os.Getenv("AINM_SYSPROXY_TEST") != "1" {
		t.Fatal("this test changes the system proxy: it runs only through stack.py on the test machine (AINM_SYSPROXY_TEST=1)")
	}
	original := g.state(t)
	t.Cleanup(func() {
		_, err := g.run("", g.dconf, "reset", "-f", "/system/proxy/")
		if err == nil {
			_, err = g.run(original.dump+"\n", g.dconf, "load", "/system/proxy/")
		}
		if err != nil {
			t.Errorf("restoring the GNOME proxy settings: %v", err)
			return
		}
		if now, err := g.read(); err != nil || now != original {
			t.Errorf("the GNOME proxy settings did not read back as they were before the test (%v): %s", err, difference(original, now))
		}
	})
	for _, set := range [][]string{
		{"set", "org.gnome.system.proxy", "mode", "none"},
		{"set", "org.gnome.system.proxy", "ignore-hosts", "['before.invalid', 'localhost']"},
		{"set", "org.gnome.system.proxy.http", "host", "'before.invalid'"},
		{"set", "org.gnome.system.proxy.http", "port", "3128"},
		{"reset", "org.gnome.system.proxy", "use-same-proxy"},
		{"reset", "org.gnome.system.proxy.https", "host"},
		{"reset", "org.gnome.system.proxy.https", "port"},
		{"reset", "org.gnome.system.proxy.socks", "host"},
		{"reset", "org.gnome.system.proxy.socks", "port"},
	} {
		g.must(t, g.gsettings, set...)
	}
	return g.state(t)
}

func (g *gnome) expectState(t *testing.T, when string, want gnomeState) {
	t.Helper()
	if now := g.state(t); now != want {
		t.Fatalf("%s: the GNOME proxy settings are not as before: %s", when, difference(want, now))
	}
}

// expectApplied: every key the core writes holds the value it writes.
func (g *gnome) expectApplied(t *testing.T, f *stackfix.Fixture, localPort int) {
	t.Helper()
	exceptions := append([]string(nil), fixedExceptions...)
	if host := apiURL(t, f).Hostname(); !contains(exceptions, host) {
		exceptions = append(exceptions, host)
	}
	want := map[[2]string]string{
		{"org.gnome.system.proxy", "mode"}:           "'manual'",
		{"org.gnome.system.proxy", "use-same-proxy"}: "false",
		{"org.gnome.system.proxy", "ignore-hosts"}:   "['" + strings.Join(exceptions, "', '") + "']",
	}
	for _, kind := range []string{"http", "https", "socks"} {
		want[[2]string{"org.gnome.system.proxy." + kind, "host"}] = "'127.0.0.1'"
		want[[2]string{"org.gnome.system.proxy." + kind, "port"}] = strconv.Itoa(localPort)
	}
	for key, value := range want {
		if got := g.must(t, g.gsettings, "get", key[0], key[1]); got != value {
			t.Fatalf("GNOME %s %s is %s, want %s", key[0], key[1], got, value)
		}
	}
}

// difference lists the lines that differ, without values of authentication keys.
func difference(want, got gnomeState) string {
	var out []string
	for _, pair := range [][2]string{{want.dump, got.dump}, {want.listing, got.listing}} {
		was, now := strings.Split(pair[0], "\n"), strings.Split(pair[1], "\n")
		for _, line := range was {
			if !contains(now, line) && !strings.Contains(line, "password") {
				out = append(out, "- "+line)
			}
		}
		for _, line := range now {
			if !contains(was, line) && !strings.Contains(line, "password") {
				out = append(out, "+ "+line)
			}
		}
	}
	return strings.Join(out, "; ")
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func apiURL(t *testing.T, f *stackfix.Fixture) *url.URL {
	t.Helper()
	u, err := url.Parse(f.APIURL)
	if err != nil || u.Hostname() == "" || u.Port() == "" {
		t.Fatalf("API URL %q: %v", f.APIURL, err)
	}
	return u
}

// -- a program that follows GNOME's proxy ----------------------------------------

// glibProbe runs on the test machine's python3 with PyGObject (the test
// binary is built without cgo). It asks GLib's default proxy resolver, the
// one GNOME applications use, which proxies it would use for the probe and
// for the API, and with "fetch" requests both with Gio.SocketClient, proxy
// enabled: the probe over TLS checked against the run's CA
// (Gio.TlsFileDatabase), the API's /healthz in plain HTTP. It prints JSON.
const glibProbe = `
import http.client, io, json, sys
import gi
gi.require_version("Gio", "2.0")
from gi.repository import Gio, GLib, GObject

probe, ca, api, mode = sys.argv[1:5]
resolver = Gio.ProxyResolver.get_default()
out = {"resolver": resolver.__gtype__.name, "probe_proxies": resolver.lookup(probe, None), "api_proxies": resolver.lookup(api, None)}

def fetch(uri, port, tls):
    target = GLib.Uri.parse(uri, GLib.UriFlags.NONE)
    client = Gio.SocketClient.new()
    client.set_enable_proxy(True)
    client.set_timeout(15)
    events = []
    database = Gio.TlsFileDatabase.new(ca) if tls else None
    def event(_client, kind, _connectable, connection):
        events.append(kind.value_nick)
        if kind == Gio.SocketClientEvent.TLS_HANDSHAKING:
            connection.set_database(database)
    # Gio.SocketClient.connect (to a host) hides GObject's signal connect.
    GObject.Object.connect(client, "event", event)
    client.set_tls(tls)
    connection = client.connect_to_uri(uri, port, None)
    remote = connection.get_remote_address()
    host = target.get_host() + ("" if target.get_port() < 0 else ":%d" % target.get_port())
    request = "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\nUser-Agent: ainm-chain-glib\r\n\r\n" % (target.get_path() or "/", host)
    connection.get_output_stream().write_all(request.encode(), None)
    stream, data = connection.get_input_stream(), b""
    while True:
        try:
            chunk = stream.read_bytes(65536, None).get_data()
        except GLib.Error:
            if data:
                break  # the peer ended TLS without close_notify after answering
            raise
        if not chunk:
            break
        data += chunk
    connection.close(None)
    class Raw:
        def makefile(self, *_args, **_kwargs):
            return io.BytesIO(data)
    response = http.client.HTTPResponse(Raw())
    response.begin()
    return {"remote": "%s:%d" % (remote.get_address().to_string(), remote.get_port()), "events": events, "status": response.status, "body": response.read().decode()}

if mode == "fetch":
    out["probe"] = fetch(probe, 443, True)
    out["api"] = fetch(api, 80, False)
print(json.dumps(out))
`

type glibAnswer struct {
	Resolver     string     `json:"resolver"`
	ProbeProxies []string   `json:"probe_proxies"`
	APIProxies   []string   `json:"api_proxies"`
	Probe        *glibFetch `json:"probe"`
	API          *glibFetch `json:"api"`
}

type glibFetch struct {
	Remote string   `json:"remote"`
	Events []string `json:"events"`
	Status int      `json:"status"`
	Body   string   `json:"body"`
}

// glib runs glibProbe; fetch also makes the requests.
func (g *gnome) glib(t *testing.T, f *stackfix.Fixture, fetch bool) glibAnswer {
	t.Helper()
	action := "resolve"
	if fetch {
		action = "fetch"
	}
	health := strings.TrimRight(f.APIURL, "/") + "/healthz"
	out, err := g.run("", g.python, "-I", "-c", glibProbe, f.ProbeURL, f.CAFile, health, action)
	if err != nil {
		t.Fatalf("the GLib program: %v", err)
	}
	var answer glibAnswer
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatalf("the GLib program printed %q: %v", out, err)
	}
	// GNOME's resolver (glib-networking), not the environment's or a portal's.
	if answer.Resolver != "GProxyResolverGnome" {
		t.Fatalf("GLib's default proxy resolver is %s, not GProxyResolverGnome", answer.Resolver)
	}
	return answer
}

// expectDirect: GNOME's proxy is not in use; GLib goes direct to the probe and the API.
func (g *gnome) expectDirect(t *testing.T, answer glibAnswer) {
	t.Helper()
	if !direct(answer.ProbeProxies) || !direct(answer.APIProxies) {
		t.Fatalf("GLib's proxies: probe %v, API %v; want direct", answer.ProbeProxies, answer.APIProxies)
	}
}

// expectThrough: GLib reaches the probe through the kernel's port, with the
// expected egress, and the API directly.
func (g *gnome) expectThrough(t *testing.T, f *stackfix.Fixture, answer glibAnswer, localPort int, egress string) {
	t.Helper()
	local := fmt.Sprintf("127.0.0.1:%d", localPort)
	if len(answer.ProbeProxies) == 0 {
		t.Fatal("GLib has no proxy for the probe")
	}
	for _, p := range answer.ProbeProxies {
		if !strings.HasSuffix(p, "://"+local) {
			t.Fatalf("GLib's proxies for the probe %v, want %s", answer.ProbeProxies, local)
		}
	}
	if !direct(answer.APIProxies) {
		t.Fatalf("GLib's proxies for the API %v, want direct", answer.APIProxies)
	}
	probe := answer.Probe
	if probe == nil || probe.Remote != local || !contains(probe.Events, "proxy-negotiated") || !contains(probe.Events, "tls-handshaked") || probe.Status != 200 {
		t.Fatalf("GLib's request to the probe: %+v", probe)
	}
	var seen struct {
		IP string `json:"ip"`
	}
	if err := json.Unmarshal([]byte(probe.Body), &seen); err != nil || seen.IP != egress {
		t.Fatalf("GLib's egress %q (%v), expected %s", probe.Body, err, egress)
	}
	api := answer.API
	if want := apiURL(t, f).Host; api == nil || api.Remote != want || contains(api.Events, "proxy-negotiating") || api.Status != 200 {
		t.Fatalf("GLib's request to the API: %+v, want direct to %s", api, want)
	}
}

func direct(proxies []string) bool {
	return len(proxies) == 1 && proxies[0] == "direct://"
}
