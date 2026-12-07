//go:build stack && e2e

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// run runs a tool of the test machine and returns its trimmed output.
func run(stdin, name string, args ...string) (string, error) {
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

func must(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := run("", name, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// -- GNOME proxy settings ---------------------------------------------------------

// proxyKeys reads every key of org.gnome.system.proxy and its children, as
// gsettings lists them: "schema key" -> value.
func proxyKeys(t *testing.T) map[string]string {
	t.Helper()
	keys := map[string]string{}
	for _, line := range strings.Split(must(t, "gsettings", "list-recursively", "org.gnome.system.proxy"), "\n") {
		parts := strings.SplitN(line, " ", 3)
		if len(parts) == 3 {
			keys[parts[0]+" "+parts[1]] = parts[2]
		}
	}
	if len(keys) < 10 {
		t.Fatalf("gsettings listed only %d proxy keys", len(keys))
	}
	return keys
}

// keyDifference lists the keys whose values differ, one by one.
func keyDifference(want, got map[string]string) []string {
	var out []string
	for k, v := range want {
		if got[k] != v {
			out = append(out, fmt.Sprintf("%s is %s, want %s", k, got[k], v))
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			out = append(out, fmt.Sprintf("%s appeared", k))
		}
	}
	sort.Strings(out)
	return out
}

// sentinel records the session's proxy setting, restores it when the test
// ends (and reads it back), and sets a manual proxy of sentinel values the
// program must give back key by key when it disconnects.
func sentinel(t *testing.T) map[string]string {
	t.Helper()
	if os.Getenv("AINM_SYSPROXY_TEST") != "1" {
		t.Fatal("this test changes the system proxy: it runs only through stack.py on the test machine (AINM_SYSPROXY_TEST=1)")
	}
	dump := must(t, "dconf", "dump", "/system/proxy/")
	original := proxyKeys(t)
	t.Cleanup(func() {
		_, err := run("", "dconf", "reset", "-f", "/system/proxy/")
		if err == nil {
			_, err = run(dump+"\n", "dconf", "load", "/system/proxy/")
		}
		if err != nil {
			t.Errorf("restoring the GNOME proxy settings: %v", err)
			return
		}
		if diff := keyDifference(original, proxyKeys(t)); len(diff) > 0 {
			t.Errorf("the GNOME proxy settings did not read back as before the test: %v", diff)
		}
	})
	for _, set := range [][]string{
		{"org.gnome.system.proxy", "mode", "'manual'"},
		{"org.gnome.system.proxy", "use-same-proxy", "false"},
		{"org.gnome.system.proxy", "ignore-hosts", "['sentinel.invalid', 'localhost']"},
		{"org.gnome.system.proxy.http", "host", "'sentinel-http.invalid'"},
		{"org.gnome.system.proxy.http", "port", "3101"},
		{"org.gnome.system.proxy.https", "host", "'sentinel-https.invalid'"},
		{"org.gnome.system.proxy.https", "port", "3102"},
		{"org.gnome.system.proxy.socks", "host", "'sentinel-socks.invalid'"},
		{"org.gnome.system.proxy.socks", "port", "3104"},
	} {
		must(t, "gsettings", append([]string{"set"}, set...)...)
	}
	return proxyKeys(t)
}

// expectApplied: GNOME's proxy points at the kernel's local port.
func expectApplied(t *testing.T, localPort int) {
	t.Helper()
	keys := proxyKeys(t)
	want := map[string]string{"org.gnome.system.proxy mode": "'manual'"}
	for _, kind := range []string{"http", "https", "socks"} {
		want["org.gnome.system.proxy."+kind+" host"] = "'127.0.0.1'"
		want["org.gnome.system.proxy."+kind+" port"] = strconv.Itoa(localPort)
	}
	for k, v := range want {
		if keys[k] != v {
			t.Fatalf("GNOME %s is %s, want %s", k, keys[k], v)
		}
	}
}

// expectRestored: every key holds the sentinel value again.
func expectRestored(t *testing.T, when string, want map[string]string) {
	t.Helper()
	if diff := keyDifference(want, proxyKeys(t)); len(diff) > 0 {
		t.Fatalf("%s: the GNOME proxy settings are not the sentinel values: %v", when, diff)
	}
}

// -- the probe ----------------------------------------------------------------------

// egressVia asks the egress probe through the kernel's local port.
func egressVia(t *testing.T, address, probe string) string {
	t.Helper()
	proxy, err := url.Parse("http://" + address)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	res, err := client.Get(probe)
	if err != nil {
		t.Fatalf("the probe through %s: %v", address, err)
	}
	defer res.Body.Close()
	var egress struct {
		IP string `json:"ip"`
	}
	if err := json.NewDecoder(res.Body).Decode(&egress); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("probe: %d %v", res.StatusCode, err)
	}
	return egress.IP
}

// -- the credential store -----------------------------------------------------------

// secretProbe reads the items of one Secret Service service (MyGo stores
// them with keytar's schema: attributes service and account) over a single
// D-Bus connection. gdbus cannot read a secret: the Secret Service session
// it would open ends with each gdbus process, before GetSecrets. It prints
// the accounts ("list"), or the one secret whose account ends with the
// given suffix ("secret").
const secretProbe = `
import json, sys
from gi.repository import Gio, GLib
service, mode = sys.argv[1], sys.argv[2]
bus = Gio.bus_get_sync(Gio.BusType.SESSION, None)
def call(path, iface, method, args, rtype):
    return bus.call_sync("org.freedesktop.secrets", path, iface, method, args, GLib.VariantType(rtype), Gio.DBusCallFlags.NONE, 30000, None).unpack()
unlocked, locked = call("/org/freedesktop/secrets", "org.freedesktop.Secret.Service", "SearchItems", GLib.Variant("(a{ss})", ({"service": service},)), "(aoao)")
if locked:
    sys.exit("locked items under " + service)
accounts = {}
for item in unlocked:
    attrs = call(item, "org.freedesktop.DBus.Properties", "Get", GLib.Variant("(ss)", ("org.freedesktop.Secret.Item", "Attributes")), "(v)")[0]
    accounts[item] = attrs.get("account", "")
if mode == "list":
    print(json.dumps(sorted(accounts.values())))
    sys.exit(0)
suffix = sys.argv[3]
want = [i for i, a in accounts.items() if a.endswith(suffix)]
if len(want) != 1:
    sys.exit("%d items end with %s" % (len(want), suffix))
_, session = call("/org/freedesktop/secrets", "org.freedesktop.Secret.Service", "OpenSession", GLib.Variant("(sv)", ("plain", GLib.Variant("s", ""))), "(vo)")
secrets = call("/org/freedesktop/secrets", "org.freedesktop.Secret.Service", "GetSecrets", GLib.Variant("(aoo)", (want, session)), "(a{o(oayays)})")[0]
print(json.dumps({"account": accounts[want[0]], "secret": bytes(secrets[want[0]][2]).decode()}))
`

func secretService(t *testing.T) string {
	t.Helper()
	s := os.Getenv("AINM_SECRET_SERVICE")
	if !strings.HasPrefix(s, "ainm-test-") {
		t.Fatalf("AINM_SECRET_SERVICE %q is not a test service of stack.py", s)
	}
	return s
}

// secretAccounts lists the accounts of the run's service (no secret is read).
func secretAccounts(t *testing.T) []string {
	t.Helper()
	var accounts []string
	if err := json.Unmarshal([]byte(must(t, "python3", "-I", "-c", secretProbe, secretService(t), "list")), &accounts); err != nil {
		t.Fatal(err)
	}
	return accounts
}

// secretEnding reads the secret whose account ends with suffix.
func secretEnding(t *testing.T, suffix string) (account, secret string) {
	t.Helper()
	var got struct{ Account, Secret string }
	if err := json.Unmarshal([]byte(must(t, "python3", "-I", "-c", secretProbe, secretService(t), "secret", suffix)), &got); err != nil {
		t.Fatal(err)
	}
	if got.Secret == "" {
		t.Fatalf("the %s secret is empty", suffix)
	}
	return got.Account, got.Secret
}

// -- the kernel's configuration -----------------------------------------------------

// nodeSecrets are what a kernel configuration says about its nodes: the
// strings an export must not hold, and the nodes' ports.
type nodeSecrets struct {
	strings map[string]string // value -> what it is
	ports   map[int]bool
}

// readKernelConfigs reads the configurations the running kernel was given
// (config-*.json under the data directory) while connected.
func readKernelConfigs(t *testing.T, data string, into *nodeSecrets) {
	t.Helper()
	if into.strings == nil {
		into.strings, into.ports = map[string]string{}, map[int]bool{}
	}
	found := 0
	filepath.WalkDir(data, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "config-") || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		var cfg struct {
			Proxies []map[string]any `json:"proxies"`
		}
		if json.Unmarshal(raw, &cfg) != nil {
			t.Fatalf("%s is not the JSON configuration expected", path)
		}
		for _, p := range cfg.Proxies {
			found++
			for _, field := range []string{"uuid", "password"} {
				if v, ok := p[field].(string); ok && v != "" {
					into.strings[v] = "node " + field
				}
			}
			if v, ok := p["port"].(float64); ok && v > 0 {
				into.ports[int(v)] = true
			}
		}
		return nil
	})
	if found == 0 {
		t.Fatalf("no node in a kernel configuration under %s", data)
	}
	n := 0
	for _, what := range into.strings {
		if what == "node uuid" {
			n++
		}
	}
	if n == 0 || len(into.ports) == 0 {
		t.Fatalf("the kernel configuration gave %d node UUIDs and %d ports", n, len(into.ports))
	}
}

// scanExport checks that the report holds none of the secrets and no node
// port, as ":port" or as a JSON number.
func scanExport(t *testing.T, path string, secrets map[string]string, ports map[int]bool) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the exported report: %v", err)
	}
	text := string(raw)
	for value, what := range secrets {
		if strings.Contains(text, value) {
			t.Errorf("the exported report contains the %s", what)
		}
	}
	for p := range ports {
		if strings.Contains(text, ":"+strconv.Itoa(p)) {
			t.Errorf("the exported report contains a node port as \":%d\"", p)
		}
	}
	var doc any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("the exported report is not JSON: %v", err)
	}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case json.Number:
			if n, err := strconv.Atoi(v.String()); err == nil && ports[n] {
				t.Errorf("the exported report contains a node port as the number %d", n)
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(doc)
}

// -- processes and directories ------------------------------------------------------

// processesUnder lists the processes whose command line names dir (the
// kernel runs with -d in the data directory).
func processesUnder(dir string) string {
	out, _ := exec.Command("pgrep", "-af", "--", dir).Output()
	return strings.TrimSpace(string(out))
}

// related are the directories of ~/.config, ~/.cache and ~/.config/mihomo
// that are this program's (by its name, identifier or the kernel's), but
// not stack.py's own ~/.cache/ainm-test.
func related(t *testing.T) map[string]string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"ai network manager", "ai-network-manager", "com.ainm", "ainm", "mihomo"}
	files := map[string]string{}
	for _, base := range []string{filepath.Join(home, ".config"), filepath.Join(home, ".cache"), filepath.Join(home, ".config", "mihomo")} {
		entries, _ := os.ReadDir(base)
		for _, e := range entries {
			lower := strings.ToLower(e.Name())
			if lower == "ainm-test" {
				continue
			}
			match := filepath.Base(base) == "mihomo"
			for _, n := range names {
				match = match || strings.Contains(lower, n)
			}
			if !match {
				continue
			}
			filepath.WalkDir(filepath.Join(base, e.Name()), func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					files[path] = "unreadable"
					return nil
				}
				info, err := d.Info()
				if err == nil {
					files[path] = fmt.Sprintf("%v %d %d", info.Mode(), info.Size(), info.ModTime().UnixNano())
				}
				return nil
			})
		}
	}
	return files
}
