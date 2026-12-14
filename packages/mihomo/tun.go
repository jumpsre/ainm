package mihomo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const tunDevice = "ainm0"

// TUNOptions comes from the helper's registration and local account discovery.
type TUNOptions struct {
	RegisteredUID uint32
	ResolverUID   *uint32
}

type lookupNetIP func(context.Context, string, string) ([]netip.Addr, error)

// A StartCore (including a reload) takes a fresh snapshot. All uses of a name
// during that generation see the same answer, even across nodes and DNS.
type tunResolver struct {
	lookup lookupNetIP
	cache  map[string][]netip.Addr
}

var dnsLabel = regexp.MustCompile("^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$")

func validHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// Go's IsGlobalUnicast includes private and shared addresses.
var sharedIPv4 = netip.MustParsePrefix("100.64.0.0/10")

func (r tunResolver) addresses(ctx context.Context, host string, public bool) ([]netip.Addr, error) {
	if !validHost(host) {
		return nil, errors.New("invalid hostname or IP")
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip.Unmap()}
	} else {
		key := strings.ToLower(strings.TrimSuffix(host, "."))
		ips = r.cache[key]
		if ips == nil {
			answers, err := r.lookup(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			if len(answers) == 0 {
				return nil, errors.New("hostname has no addresses")
			}
			for _, ip := range answers {
				ips = append(ips, ip.Unmap())
			}
			r.cache[key] = ips
		}
	}
	for _, ip := range ips {
		if !ip.IsValid() || ip.Zone() != "" {
			return nil, errors.New("invalid resolved address")
		}
		if public && (!ip.IsGlobalUnicast() || ip.IsPrivate() || sharedIPv4.Contains(ip)) {
			return nil, errors.New("non-public address")
		}
	}
	return ips, nil
}

func (r tunResolver) pinNode(ctx context.Context, n *Node) error {
	t := &n.Transport
	if t.SNI != "" && !validHost(t.SNI) {
		return errors.New("invalid sni")
	}
	if t.WSHost != "" {
		if _, ok := authorityHost(t.WSHost); !ok || len(t.WSHost) > 253 {
			return errors.New("invalid ws_host")
		}
	}
	ips, err := r.addresses(ctx, n.Server, true)
	if err != nil {
		return fmt.Errorf("node server: %w", err)
	}
	if _, err := netip.ParseAddr(n.Server); err != nil {
		if t.SNI == "" {
			t.SNI = n.Server
		}
		if t.Network == "ws" && t.WSHost == "" {
			t.WSHost = n.Server
		}
	}
	n.Server = ips[0].String()
	return nil
}

// Verify the entire authority before using its hostname for address checks.
func authorityHost(authority string) (string, bool) {
	if validHost(authority) {
		return authority, true
	}
	var host string
	if strings.HasPrefix(authority, "[") && strings.HasSuffix(authority, "]") {
		host = authority[1 : len(authority)-1]
	} else {
		var port string
		var err error
		host, port, err = net.SplitHostPort(authority)
		number, portErr := strconv.ParseUint(port, 10, 16)
		if err != nil || portErr != nil || number == 0 || len(port) > 5 {
			return "", false
		}
	}
	if strings.HasPrefix(authority, "[") {
		ip, err := netip.ParseAddr(host)
		return host, err == nil && ip.Is6() && ip.Zone() == ""
	}
	return host, validHost(host)
}

// Parse only the helper contract's endpoint grammar. Do not pass URL
// selectors, fragments, paths or userinfo through to the kernel.
func tunNameserver(ns string) (host, endpoint string, err error) {
	invalid := errors.New("invalid TUN nameserver")
	if len(ns) > 253 {
		return "", "", invalid
	}
	scheme, authority, explicit := strings.Cut(ns, "://")
	if !explicit {
		scheme, authority = "udp", ns
	}
	switch scheme {
	case "udp", "tcp", "tls":
	case "https":
		var ok bool
		authority, ok = strings.CutSuffix(authority, "/dns-query")
		if !ok {
			return "", "", invalid
		}
	default:
		return "", "", invalid
	}
	host, ok := authorityHost(authority)
	if !ok {
		return "", "", invalid
	}
	// Mihomo interprets the bare word "system" as a special resolver.
	endpoint = ns
	if !explicit && ns == "system" {
		endpoint = "udp://" + host
	}
	if explicit && strings.Contains(host, ":") && host == authority {
		endpoint = scheme + "://[" + host + "]"
		if scheme == "https" {
			endpoint += "/dns-query"
		}
	}
	return host, endpoint, nil
}

type tunConfig struct {
	settings map[string]any
	hosts    map[string][]string
	excluded []string
}

func prepareTUN(ctx context.Context, c *Config, lookup lookupNetIP) (tunConfig, error) {
	var tun tunConfig
	opts := c.TUN
	uids := []uint32{opts.RegisteredUID}
	if opts.RegisteredUID == 0 || (opts.ResolverUID != nil && *opts.ResolverUID == 0) {
		return tun, errors.New("root cannot be included in TUN")
	}
	if opts.ResolverUID != nil && *opts.ResolverUID != opts.RegisteredUID {
		uids = append(uids, *opts.ResolverUID)
	}
	if !validHost(c.ProbeHost) {
		return tun, errors.New("invalid probe host")
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r := tunResolver{lookup: lookup, cache: make(map[string][]netip.Addr)}
	c.Allocations = slices.Clone(c.Allocations)
	for i := range c.Allocations {
		if err := r.pinNode(ctx, &c.Allocations[i].Node); err != nil {
			return tun, err
		}
	}

	c.DNS.Nameservers = slices.Clone(c.DNS.Nameservers)
	tun.hosts = make(map[string][]string)
	for i, ns := range c.DNS.Nameservers {
		host, endpoint, err := tunNameserver(ns)
		if err != nil {
			return tun, err
		}
		ips, err := r.addresses(ctx, host, true)
		if err != nil {
			return tun, fmt.Errorf("nameserver: %w", err)
		}
		// Keep the authority for DoT/DoH certificate authentication. Mihomo
		// consults its static hosts when resolving the resolver itself.
		if _, err := netip.ParseAddr(host); err != nil {
			addrs := make([]string, len(ips))
			for j, ip := range ips {
				addrs[j] = ip.String()
			}
			tun.hosts[strings.ToLower(strings.TrimSuffix(host, "."))] = addrs
		}
		c.DNS.Nameservers[i] = endpoint
	}

	tun.excluded = append(slices.Clone(localNetworks), "::1/128")
	for _, host := range c.APIHosts {
		ips, err := r.addresses(ctx, host, false)
		if err != nil {
			return tun, fmt.Errorf("management API: %w", err)
		}
		for _, ip := range ips {
			cidr := netip.PrefixFrom(ip, ip.BitLen()).String()
			if !slices.Contains(tun.excluded, cidr) {
				tun.excluded = append(tun.excluded, cidr)
			}
		}
	}
	tun.settings = map[string]any{
		"enable": true, "device": tunDevice, "stack": "mixed",
		"auto-route": true, "auto-detect-interface": true, "strict-route": true,
		"iproute2-table-index": 2042, "iproute2-rule-index": 9042, "auto-redirect": false,
		// The helper routes DNS by UID. Leave the system resolver configuration alone.
		"dns-mode": "disabled", "dns-hijack": []string{"any:53"},
		"include-uid": uids, "route-exclude-address": tun.excluded,
		"disable-icmp-forwarding": !c.IPv6,
	}
	return tun, nil
}

func (tun tunConfig) apply(g *Generated, dns map[string]any, ipv6 bool) {
	// Native global and direct modes bypass rules, including the IPv6 guard.
	// routing implements these modes with their respective MATCH targets.
	g.mode = "rule"
	g.settings["mode"] = g.mode
	g.settings["ipv6"] = true
	g.settings["tun"] = tun.settings
	g.settings["find-process-mode"] = "off"
	g.settings["log-level"] = "info"
	g.settings["sniffer"] = map[string]any{
		"enable": true, "override-destination": false,
		"sniff": map[string]any{
			"HTTP": map[string]any{"ports": []string{"1-65535"}},
			"TLS":  map[string]any{"ports": []string{"1-65535"}},
		},
	}
	if len(tun.hosts) > 0 {
		g.settings["hosts"] = tun.hosts
	}
	dns["enhanced-mode"] = "redir-host"
	dns["respect-rules"] = true
	// The hosts middleware would otherwise answer AAAA before dns.ipv6
	// is checked. Internal upstream resolution still uses the static hosts.
	dns["use-hosts"] = ipv6
}
