// Package mihomo generates local kernel configurations and supervises the pinned Mihomo process.
package mihomo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const Group = "PROXY"

type Config struct {
	Allocations        []Allocation
	Selected           string
	Mode               string
	IPv6               bool
	DNS                DNS
	Rules              []Rule
	APIHosts           []string
	ProbeHost          string
	MixedPort, DNSPort int
	TUN                *TUNOptions `json:"-"`
}
type Allocation struct {
	ID   string `json:"allocation_id"`
	Node Node
}
type Node struct {
	Protocol, Server string
	Port             int
	Transport        Transport
	Credential       Credential
}
type Transport struct {
	Network, Security, SNI, Flow, Fingerprint, Cipher string
	ALPN                                              []string
	WSPath                                            string `json:"ws_path"`
	WSHost                                            string `json:"ws_host"`
	GRPCServiceName                                   string `json:"grpc_service_name"`
	RealityPublicKey                                  string `json:"reality_public_key"`
	RealityShortID                                    string `json:"reality_short_id"`
	AllowInsecure                                     bool   `json:"allow_insecure"`
}
type Credential struct{ UUID, Username, Password string }
type DNS struct {
	EnhancedMode string `json:"enhanced_mode"`
	Nameservers  []string
}
type Rule struct{ Type, Value, Target string }

func node(a Allocation) (map[string]any, error) {
	n := a.Node
	t := n.Transport
	c := n.Credential
	if n.Port < 1 || n.Port > 65535 || n.Server == "" {
		return nil, errors.New("invalid node endpoint")
	}
	p := map[string]any{"name": a.ID, "type": n.Protocol, "server": n.Server, "port": n.Port}
	switch n.Protocol {
	case "vmess", "vless":
		p["uuid"] = c.UUID
		if n.Protocol == "vmess" {
			cipher := t.Cipher
			if cipher == "" {
				cipher = "auto"
			}
			p["cipher"] = cipher
			p["alterId"] = 0
		} else if t.Flow != "" {
			p["flow"] = t.Flow
		}
	case "shadowsocks":
		p["type"] = "ss"
		p["cipher"] = t.Cipher
		p["password"] = c.Password
	case "trojan":
		p["password"] = c.Password
	case "socks5", "http":
		p["username"] = c.Username
		p["password"] = c.Password
	default:
		return nil, errors.New("unsupported node protocol")
	}
	switch t.Network {
	case "", "tcp":
	case "ws":
		p["network"] = "ws"
		ws := map[string]any{"path": t.WSPath}
		if t.WSHost != "" {
			ws["headers"] = map[string]string{"Host": t.WSHost}
		}
		p["ws-opts"] = ws
	case "grpc":
		p["network"] = "grpc"
		p["grpc-opts"] = map[string]string{"grpc-service-name": t.GRPCServiceName}
	default:
		return nil, errors.New("unsupported network")
	}
	switch t.Security {
	case "", "none", "tls", "reality":
	default:
		return nil, errors.New("unsupported security")
	}
	if t.Security == "tls" || t.Security == "reality" || n.Protocol == "trojan" {
		p["tls"] = true
		p["skip-cert-verify"] = t.AllowInsecure
		key := "servername"
		if n.Protocol == "trojan" || n.Protocol == "http" || n.Protocol == "socks5" {
			key = "sni"
		}
		if t.SNI != "" {
			p[key] = t.SNI
		}
		if len(t.ALPN) > 0 {
			p["alpn"] = slices.Clone(t.ALPN)
		}
		if t.Fingerprint != "" {
			p["client-fingerprint"] = t.Fingerprint
		}
	}
	if t.Security == "reality" {
		if t.Fingerprint == "" {
			p["client-fingerprint"] = "chrome"
		}
		p["reality-opts"] = map[string]any{"public-key": t.RealityPublicKey, "short-id": t.RealityShortID, "support-x25519mlkem768": true}
	}
	return p, nil
}

func hostRule(host, target string) (string, error) {
	if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
		typ := "IP-CIDR"
		if ip.Is6() {
			typ = "IP-CIDR6"
		}
		return fmt.Sprintf("%s,%s/%d,%s,no-resolve", typ, ip, ip.BitLen(), target), nil
	}
	if host == "" || strings.ContainsAny(host, ",:/# \t\r\n") {
		return "", errors.New("invalid routing hostname")
	}
	return "DOMAIN," + host + "," + target, nil
}

var localNetworks = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "169.254.0.0/16", "fc00::/7", "fe80::/10"}

func (c Config) routing(excluded []string) ([]string, error) {
	var rules []string
	if c.TUN != nil {
		if !c.IPv6 {
			rules = append(rules, "IP-CIDR6,::/0,REJECT,no-resolve")
		}
		// Upstream DNS routed by respect-rules originates inside the kernel.
		rules = append(rules, "IN-TYPE,INNER,"+Group)
	}
	for _, host := range c.APIHosts {
		r, err := hostRule(host, "DIRECT")
		if err != nil {
			return nil, err
		}
		rules = append(rules, r)
	}
	for _, cidr := range excluded {
		typ := "IP-CIDR"
		if strings.Contains(cidr, ":") {
			typ = "IP-CIDR6"
		}
		rules = append(rules, typ+","+cidr+",DIRECT,no-resolve")
	}
	probe, err := hostRule(c.ProbeHost, Group)
	if err != nil {
		return nil, err
	}
	rules = append(rules, probe)
	for _, r := range c.Rules {
		if r.Target != "DIRECT" && r.Target != "REJECT" && r.Target != Group {
			return nil, errors.New("unsupported rule target")
		}
		if r.Value == "" || strings.ContainsAny(r.Value, ",\r\n") {
			return nil, errors.New("invalid rule value")
		}
		line := r.Type + "," + r.Value + "," + r.Target
		switch r.Type {
		case "DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD":
		case "IP-CIDR", "IP-CIDR6":
			prefix, err := netip.ParsePrefix(r.Value)
			if err != nil || prefix.Addr().Is6() != (r.Type == "IP-CIDR6") {
				return nil, errors.New("invalid policy CIDR")
			}
			line += ",no-resolve"
		default:
			return nil, fmt.Errorf("unsupported policy rule type %q", r.Type)
		}
		if c.TUN == nil || c.Mode == "rule" {
			rules = append(rules, line)
		}
	}
	target := Group
	if c.Mode == "direct" {
		target = "DIRECT"
	}
	rules = append(rules, "MATCH,"+target)
	// Mihomo skips rules for a selected TCP-only node on UDP. Preserve the
	// policy decision instead of falling through to another rule or DIRECT.
	if c.TUN != nil && slices.ContainsFunc(c.Allocations, func(a Allocation) bool { return a.Node.Protocol == "http" }) {
		var guarded []string
		for _, rule := range rules {
			guarded = append(guarded, rule)
			action := strings.TrimSuffix(rule, ",no-resolve")
			if prefix, ok := strings.CutSuffix(action, ","+Group); ok {
				guarded = append(guarded, prefix+",REJECT"+strings.TrimPrefix(rule, action))
			}
		}
		rules = guarded
	}
	return rules, nil
}

type Generated struct {
	MixedPort, DNSPort int
	settings           map[string]any
	selected, mode     string
	ids                []string
}

func loopback(port int) string {
	if port == 0 {
		return ""
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

// ErrConfigGenerate identifies errors the core reports as ProblemConfigGenerate.
var ErrConfigGenerate = errors.New("cannot generate kernel configuration")

func Generate(c Config) (Generated, error) {
	return generateContext(context.Background(), c)
}

func generateContext(ctx context.Context, c Config) (Generated, error) {
	g, err := generate(ctx, c, net.DefaultResolver.LookupNetIP)
	if err != nil {
		return Generated{}, fmt.Errorf("%w: %w", ErrConfigGenerate, err)
	}
	return g, nil
}

func (g Generated) document(socket string) map[string]any {
	settings := maps.Clone(g.settings)
	names := []string{g.selected}
	for _, id := range g.ids {
		if id != g.selected {
			names = append(names, id)
		}
	}
	groups := []map[string]any{{"name": Group, "type": "select", "proxies": names}}
	if g.mode == "global" {
		// Override Mihomo’s implicit GLOBAL selector before it opens the mixed listener.
		groups = append(groups, map[string]any{"name": "GLOBAL", "type": "select", "proxies": []string{Group}})
	}
	settings["proxy-groups"] = groups
	if socket != "" {
		settings[controllerKey] = socket
	}
	return settings
}

// JSON returns the generated configuration, including credentials. The manager
// adds its private controller when it stages this document for validation.
func (g Generated) JSON() ([]byte, error) {
	if g.settings == nil {
		return nil, ErrConfigGenerate
	}
	return json.Marshal(g.document(""))
}

func generate(ctx context.Context, c Config, lookup lookupNetIP) (Generated, error) {
	var g Generated
	if c.Mode != "direct" && c.Mode != "rule" && c.Mode != "global" {
		return g, errors.New("unsupported mode")
	}
	excluded := localNetworks
	var tun tunConfig
	if c.TUN != nil {
		var err error
		tun, err = prepareTUN(ctx, &c, lookup)
		if err != nil {
			return g, err
		}
		excluded = tun.excluded
	}
	rules, err := c.routing(excluded)
	if err != nil {
		return g, err
	}
	if c.DNS.EnhancedMode != "fake-ip" && c.DNS.EnhancedMode != "redir-host" {
		return g, errors.New("unsupported DNS mode")
	}
	if len(c.DNS.Nameservers) == 0 {
		return g, errors.New("missing nameservers")
	}
	for _, ns := range c.DNS.Nameservers {
		if !validNameserver(ns) {
			return g, errors.New("invalid nameserver address")
		}
	}
	seen := map[string]bool{"": true, "GLOBAL": true, "DIRECT": true, Group: true, "REJECT": true, "PASS": true, "COMPATIBLE": true, "REJECT-DROP": true}
	var proxies []map[string]any
	ids := []string{c.Selected}
	selected := false
	for _, a := range c.Allocations {
		if seen[a.ID] || strings.ContainsAny(a.ID, "/,\r\n") {
			return g, errors.New("invalid or duplicate allocation ID")
		}
		seen[a.ID] = true
		p, err := node(a)
		if err != nil {
			return g, err
		}
		if c.TUN != nil && a.Node.Protocol != "http" {
			p["udp"] = true
		}
		proxies = append(proxies, p)
		if a.ID == c.Selected {
			selected = true
		} else {
			ids = append(ids, a.ID)
		}
	}
	if !selected {
		return g, errors.New("selected allocation missing")
	}
	nameservers := slices.Clone(c.DNS.Nameservers)
	dns := map[string]any{
		"enable":                  true,
		"ipv6":                    c.IPv6,
		"enhanced-mode":           c.DNS.EnhancedMode,
		"nameserver":              nameservers,
		"proxy-server-nameserver": nameservers,
		"respect-rules":           c.DNS.EnhancedMode == "fake-ip",
	}
	settings := map[string]any{
		"allow-lan": false,
		"mode":      c.Mode,
		"ipv6":      c.IPv6,
		"dns":       dns,
		"rules":     rules,
		"proxies":   proxies,
		"profile":   map[string]bool{"store-selected": false, "store-fake-ip": false},
	}
	g = Generated{settings: settings, selected: c.Selected, mode: c.Mode, ids: ids}
	if c.TUN != nil {
		tun.apply(&g, dns, c.IPv6)
	} else {
		ports, err := listenerPorts(c)
		if err != nil {
			return Generated{}, err
		}
		g.MixedPort, g.DNSPort = ports[0], ports[1]
		settings["mixed-port"] = g.MixedPort
		settings["bind-address"] = "127.0.0.1"
		dns["listen"] = loopback(g.DNSPort)
	}
	return g, nil
}

func listenerPorts(c Config) ([2]int, error) {
	ports := [2]int{c.MixedPort, c.DNSPort}
	var err error
	if c.MixedPort < 0 || c.MixedPort > 65535 || c.DNSPort < 0 || c.DNSPort > 65535 {
		return ports, errors.New("invalid listener port")
	}
	for i, p := range ports {
		if p == 0 {
			ports[i], err = availablePort(ports[1-i])
			if err != nil {
				return ports, err
			}
		}
	}
	if ports[0] == ports[1] {
		return ports, errors.New("listener ports overlap")
	}
	return ports, nil
}

func availablePort(exclude int) (int, error) {
	for range 32 {
		listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			return 0, err
		}
		port := listener.Addr().(*net.TCPAddr).Port
		if port != exclude {
			udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
			if err == nil {
				udp.Close()
				listener.Close()
				return port, nil
			}
		}
		listener.Close()
	}
	return 0, errors.New("could not find a free TCP and UDP port")
}

// Only resolver transports are accepted. In particular, a nameserver cannot
// introduce local files, proxy-group selectors, or configuration directives.
func validNameserver(ns string) bool {
	if ns == "" || strings.ContainsAny(ns, "#, \t\r\n") {
		return false
	}
	if ip, err := netip.ParseAddr(ns); err == nil {
		return ip.Zone() == ""
	}
	if endpoint, err := netip.ParseAddrPort(ns); err == nil {
		return endpoint.Port() != 0 && endpoint.Addr().Zone() == ""
	}
	if !strings.Contains(ns, "://") {
		ns = "udp://" + ns
	}
	u, err := url.Parse(ns)
	if err != nil || u.User != nil || u.Hostname() == "" || strings.ContainsAny(u.Hostname(), "%/") {
		return false
	}
	if p := u.Port(); p != "" {
		port, err := strconv.ParseUint(p, 10, 16)
		if err != nil || port == 0 {
			return false
		}
	}
	switch u.Scheme {
	case "udp", "tcp", "tls", "quic":
		return u.Path == "" && u.RawQuery == ""
	case "https":
		return true
	default:
		return false
	}
}
