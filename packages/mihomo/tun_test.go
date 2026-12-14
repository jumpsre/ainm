package mihomo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func testTUN() Config {
	c := testConfig()
	c.TUN = &TUNOptions{RegisteredUID: 1001}
	for i := range c.Allocations {
		c.Allocations[i].Node = Node{Protocol: "socks5", Server: "9.9.9.9", Port: 1080}
	}
	c.APIHosts = []string{"192.168.1.42"}
	c.DNS.Nameservers = []string{"1.1.1.1", "https://[2606:4700:4700::1111]/dns-query"}
	return c
}

func TestTUNForm(t *testing.T) {
	for _, includeResolver := range []bool{false, true} {
		c := testTUN()
		c.MixedPort, c.DNSPort = 49001, 49002
		wantUIDs := []uint32{1001}
		if includeResolver {
			uid := uint32(992)
			c.TUN.ResolverUID = &uid
			wantUIDs = append(wantUIDs, uid)
		}
		g, err := Generate(c)
		if err != nil {
			t.Fatal(err)
		}
		if g.MixedPort != 0 || g.DNSPort != 0 {
			t.Fatal("ports allocated for TUN")
		}
		cfg := g.document("")
		for _, key := range []string{"mixed-port", "port", "socks-port", "redir-port", "tproxy-port", "listeners", "external-controller", "external-controller-tls"} {
			if _, ok := cfg[key]; ok {
				t.Errorf("unexpected %s", key)
			}
		}
		if cfg["ipv6"] != true || cfg["find-process-mode"] != "off" || cfg["log-level"] != "info" {
			t.Error("unexpected general configuration")
		}
		tun := cfg["tun"].(map[string]any)
		want := map[string]any{
			"enable": true, "device": "ainm0", "stack": "mixed",
			"auto-route": true, "auto-detect-interface": true, "strict-route": true, "auto-redirect": false,
			"iproute2-table-index": 2042, "iproute2-rule-index": 9042,
			"include-uid": wantUIDs, "dns-hijack": []string{"any:53"},
		}
		for key, value := range want {
			if !reflect.DeepEqual(tun[key], value) {
				t.Errorf("%s = %v, want %v", key, tun[key], value)
			}
		}
		for _, prefix := range []string{"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "::1/128", "fc00::/7", "fe80::/10", "192.168.1.42/32"} {
			if !slices.Contains(tun["route-exclude-address"].([]string), prefix) {
				t.Errorf("missing route exclusion %s", prefix)
			}
		}
		dns := cfg["dns"].(map[string]any)
		if _, ok := dns["listen"]; ok || dns["enable"] != true || dns["enhanced-mode"] != "redir-host" || dns["respect-rules"] != true ||
			!reflect.DeepEqual(dns["nameserver"], c.DNS.Nameservers) || !reflect.DeepEqual(dns["proxy-server-nameserver"], c.DNS.Nameservers) {
			t.Errorf("unexpected DNS configuration %v", dns)
		}
		sniffer := cfg["sniffer"].(map[string]any)
		protocols := sniffer["sniff"].(map[string]any)
		if sniffer["enable"] != true || sniffer["override-destination"] != false || len(protocols) != 2 || protocols["HTTP"] == nil || protocols["TLS"] == nil {
			t.Errorf("unexpected sniffer %v", sniffer)
		}
	}
}

func TestTUNModesAndIPv6(t *testing.T) {
	for _, mode := range []string{"direct", "global", "rule"} {
		for _, ipv6 := range []bool{false, true} {
			c := testTUN()
			c.Mode, c.IPv6 = mode, ipv6
			c.Rules = []Rule{{"DOMAIN", "policy.test", "DIRECT"}}
			g, err := Generate(c)
			if err != nil {
				t.Fatal(err)
			}
			cfg := g.document("")
			rules := cfg["rules"].([]string)
			dns := cfg["dns"].(map[string]any)
			const reject = "IP-CIDR6,::/0,REJECT,no-resolve"
			if cfg["mode"] != "rule" || cfg["ipv6"] != true || dns["ipv6"] != ipv6 || (!ipv6 && rules[0] != reject) || (ipv6 && slices.Contains(rules, reject)) {
				t.Fatalf("mode %s ipv6 %v: rules %v DNS %v", mode, ipv6, rules, dns)
			}
			match := "MATCH,PROXY"
			if mode == "direct" {
				match = "MATCH,DIRECT"
			}
			if rules[len(rules)-1] != match || slices.Contains(rules, "DOMAIN,policy.test,DIRECT") != (mode == "rule") ||
				!slices.Contains(rules, "IN-TYPE,INNER,PROXY") || !slices.Contains(rules, "DOMAIN,probe.test,PROXY") {
				t.Fatalf("mode %s: %v", mode, rules)
			}
		}
	}
}

func TestTUNTCPOnlySelection(t *testing.T) {
	c := testTUN()
	c.Allocations[1].Node.Protocol = "http"
	c.Rules = []Rule{{"IP-CIDR", "8.8.8.0/24", Group}}
	g, err := Generate(c)
	if err != nil {
		t.Fatal(err)
	}
	rules := g.document("")["rules"].([]string)
	for _, pair := range [][2]string{
		{"IN-TYPE,INNER,PROXY", "IN-TYPE,INNER,REJECT"},
		{"IP-CIDR,8.8.8.0/24,PROXY,no-resolve", "IP-CIDR,8.8.8.0/24,REJECT,no-resolve"},
		{"MATCH,PROXY", "MATCH,REJECT"},
	} {
		i := slices.Index(rules, pair[0])
		if i < 0 || i+1 == len(rules) || rules[i+1] != pair[1] {
			t.Errorf("missing UDP fallback after %s", pair[0])
		}
	}
}

func TestTUNResolutionSnapshot(t *testing.T) {
	c := testTUN()
	c.DNS.Nameservers = []string{"https://edge.test/dns-query"}
	c.APIHosts = []string{"edge.test"}
	transport := Transport{Network: "ws", Security: "tls"}
	for i := range c.Allocations {
		c.Allocations[i].Node = Node{Protocol: "vmess", Server: "edge.test", Port: 443, Transport: transport}
	}
	c.Allocations[1].Node.Transport.SNI = "tls.test"
	c.Allocations[1].Node.Transport.WSHost = "ws.test"
	calls := 0
	lookup := func(_ context.Context, network, host string) ([]netip.Addr, error) {
		calls++
		if network != "ip" || host != "edge.test" {
			t.Fatalf("unexpected lookup %s %s", network, host)
		}
		return []netip.Addr{netip.MustParseAddr("9.9.9.9"), netip.MustParseAddr("2606:4700:4700::1111")}, nil
	}
	g, err := generate(t.Context(), c, lookup)
	if err != nil || calls != 1 {
		t.Fatalf("%d lookups, %v", calls, err)
	}
	cfg := g.document("")
	for i, p := range cfg["proxies"].([]map[string]any) {
		sni, ws := "edge.test", "edge.test"
		if i == 1 {
			sni, ws = "tls.test", "ws.test"
		}
		if p["server"] != "9.9.9.9" || p["servername"] != sni || p["ws-opts"].(map[string]any)["headers"].(map[string]string)["Host"] != ws {
			t.Errorf("node %d lost its address or transport identity", i)
		}
	}
	if c.Allocations[0].Node.Server != "edge.test" || c.Allocations[0].Node.Transport.SNI != "" {
		t.Fatal("caller's allocation was modified")
	}
	if !slices.Equal(cfg["hosts"].(map[string][]string)["edge.test"], []string{"9.9.9.9", "2606:4700:4700::1111"}) {
		t.Error("missing nameserver address pins")
	}
	excluded := cfg["tun"].(map[string]any)["route-exclude-address"].([]string)
	rules := cfg["rules"].([]string)
	for _, cidr := range []string{"9.9.9.9/32", "2606:4700:4700::1111/128"} {
		if !slices.Contains(excluded, cidr) {
			t.Errorf("missing API route %s", cidr)
		}
	}
	for _, rule := range []string{"DOMAIN,edge.test,DIRECT", "IP-CIDR,9.9.9.9/32,DIRECT,no-resolve", "IP-CIDR6,2606:4700:4700::1111/128,DIRECT,no-resolve"} {
		if !slices.Contains(rules, rule) {
			t.Errorf("missing %s", rule)
		}
	}
}

func TestTUNUnresolvableAPI(t *testing.T) {
	c := testTUN()
	c.APIHosts = []string{"unresolved.test"}
	errLookup := errors.New("lookup failed")
	_, err := generate(t.Context(), c, func(context.Context, string, string) ([]netip.Addr, error) { return nil, errLookup })
	if !errors.Is(err, errLookup) {
		t.Fatalf("management API lookup: %v", err)
	}
}

func TestTUNNonPublicEndpoints(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1", "10.0.3.4", "172.20.1.1", "192.168.1.1", "fd00::5", "169.254.3.4", "fe80::5", "224.0.0.1", "ff02::1", "0.0.0.0", "::", "169.254.169.254", "100.64.0.1", "::ffff:127.0.0.1", "::ffff:100.127.255.255"} {
		for _, asDNS := range []bool{false, true} {
			c := testTUN()
			if asDNS {
				c.DNS.Nameservers = append(c.DNS.Nameservers, host)
			} else {
				c.Allocations[1].Node.Server = host
			}
			if _, err := Generate(c); !errors.Is(err, ErrConfigGenerate) {
				t.Errorf("host %s (nameserver %v): %v", host, asDNS, err)
			}
		}
	}
	for _, asDNS := range []bool{false, true} {
		for _, ips := range [][]netip.Addr{nil, {netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("::ffff:169.254.169.254")}} {
			c := testTUN()
			if asDNS {
				c.DNS.Nameservers = []string{"tls://mixed.test"}
			} else {
				c.Allocations[1].Node.Server = "mixed.test"
			}
			if _, err := generate(t.Context(), c, func(context.Context, string, string) ([]netip.Addr, error) { return ips, nil }); err == nil {
				t.Errorf("accepted DNS answers %v (nameserver %v)", ips, asDNS)
			}
		}
	}
}

func TestTUNNameserverSyntax(t *testing.T) {
	for _, ns := range []string{"1.1.1.1", "8.8.8.8:54", "udp://9.9.9.9", "tcp://8.8.8.8:53", "tls://dns.test:853", "https://dns.test:443/dns-query", "2606:4700:4700::1111", "[2606:4700:4700::1111]:53"} {
		c := testTUN()
		c.DNS.Nameservers = []string{ns}
		if _, err := generate(t.Context(), c, func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
		}); err != nil {
			t.Errorf("%s: %v", ns, err)
		}
	}
	for _, ns := range []string{"https://1.1.1.1", "https://1.1.1.1/other", "https://1.1.1.1/%64ns-query", "https://1.1.1.1/dns-query?", "https://1.1.1.1/dns-query?a=b", "https://1.1.1.1/dns-query#", "https://user@1.1.1.1/dns-query", "quic://1.1.1.1", "tcp://1.1.1.1/path", "udp://1.1.1.1#DIRECT", "tls://[bad.test]", "tls://1.1.1.1:0", "1.1.1.1:65536", "[fe80::1%lo]:53", "1.1.1.1:", "file:///etc/hosts"} {
		c := testTUN()
		c.DNS.Nameservers = []string{ns}
		if _, err := Generate(c); !errors.Is(err, ErrConfigGenerate) {
			t.Errorf("accepted %q", ns)
		}
	}
}

func TestTUNRejectsInvalidInputs(t *testing.T) {
	for _, field := range []string{"sni", "ws_host"} {
		for _, host := range []string{"ok.test\r\nX: value", "bad..test", "-bad.test", "a/b", "x,y", strings.Repeat("a", 64) + ".test"} {
			c := testTUN()
			if field == "sni" {
				c.Allocations[0].Node.Transport.SNI = host
			} else {
				c.Allocations[0].Node.Transport.WSHost = host
			}
			if _, err := Generate(c); !errors.Is(err, ErrConfigGenerate) {
				t.Errorf("accepted %s %q", field, host)
			}
		}
	}
	for _, mode := range []string{"rule", "direct", "global"} {
		c := testTUN()
		c.Mode = mode
		c.Rules = []Rule{{"GEOIP", "CN", "DIRECT"}}
		if _, err := Generate(c); !errors.Is(err, ErrConfigGenerate) {
			t.Errorf("accepted GEOIP in %s", mode)
		}
	}
	root := uint32(0)
	for _, options := range []*TUNOptions{{}, {RegisteredUID: 1001, ResolverUID: &root}} {
		c := testTUN()
		c.TUN = options
		if _, err := Generate(c); !errors.Is(err, ErrConfigGenerate) {
			t.Error("accepted root UID")
		}
	}
}

type controllerResponse func(*http.Request) (*http.Response, error)

func (f controllerResponse) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTUNControllerReadiness(t *testing.T) {
	g, err := Generate(testTUN())
	if err != nil {
		t.Fatal(err)
	}
	for _, device := range []string{"", "ainm0"} {
		m := Manager{cfg: g, client: &http.Client{Transport: controllerResponse(func(r *http.Request) (*http.Response, error) {
			var result any
			switch r.URL.Path {
			case "/version":
				result = map[string]string{"version": Version}
			case "/configs":
				result = map[string]any{"mode": "rule", "mixed-port": 0, "tun": map[string]any{"enable": device != "", "device": device}}
			case "/proxies/PROXY":
				result = struct{}{}
			default:
				return nil, errors.New("unexpected controller request")
			}
			body, err := json.Marshal(result)
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body)))}, err
		})}}
		if m.MixedAddress() != "" || m.DNSAddress() != "" {
			t.Fatal("TUN reported a local listener")
		}
		if err := m.ready(t.Context(), g); (err == nil) != (device == "ainm0") {
			t.Fatalf("device %q: %v", device, err)
		}
	}
}

func TestTUNKernelConfig(t *testing.T) {
	g, err := Generate(testTUN())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "tun.json")
	b, err := g.JSON()
	if err != nil || !json.Valid(b) {
		t.Fatal("invalid generated JSON", err)
	}
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	// Configuration validation only. Opening a TUN belongs to privileged CI.
	cmd := exec.CommandContext(t.Context(), kernelOptions(t).Binary, "-t", "-d", dir, "-f", path)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mihomo -t: %v: %s", err, output)
	}
}
