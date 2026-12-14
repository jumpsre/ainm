package diagnostics

import (
	"encoding/json"
	"net/netip"
	"slices"
	"strings"

	"github.com/jumpsre/ainm/packages/mihomo"
)

// Profile retains only diagnostic settings from the configuration applied to
// the manager. It can also classify connections displayed between runs.
type Profile struct {
	mode, dnsMode string
	ipv6, dnsIPv6 bool
	routes        map[ruleKey]string
}

type ruleKey struct{ kind, payload string }

func key(kind, payload string) ruleKey {
	kind = strings.ReplaceAll(strings.ToUpper(kind), "-", "")
	switch kind {
	case "IPCIDR", "IPCIDR6":
		// Mihomo reports IPCIDR for both address families.
		kind = "IPCIDR"
		if cidr, err := netip.ParsePrefix(payload); err == nil {
			payload = cidr.Masked().String()
		}
	case "DOMAIN", "DOMAINSUFFIX", "DOMAINKEYWORD":
		payload = strings.ToLower(payload)
	}
	return ruleKey{kind, payload}
}

// NewProfile extracts checks from a document produced by the kernel configuration generator.
func NewProfile(g mihomo.Generated) (Profile, error) {
	raw, err := g.JSON()
	if err != nil {
		return Profile{}, err
	}
	var cfg struct {
		Mode  string
		IPv6  bool
		Rules []string
		DNS   struct {
			Mode string `json:"enhanced-mode"`
			IPv6 bool
		}
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Profile{}, err
	}
	p := Profile{mode: cfg.Mode, dnsMode: cfg.DNS.Mode, ipv6: cfg.IPv6, dnsIPv6: cfg.DNS.IPv6, routes: make(map[ruleKey]string)}
	for _, line := range cfg.Rules {
		fields := strings.Split(line, ",")
		// MATCH has no rule payload.
		if len(fields) < 3 {
			continue
		}
		k := key(fields[0], fields[1])
		if _, exists := p.routes[k]; !exists {
			p.routes[k] = fields[2]
		}
	}
	return p, nil
}

// Unexpected reports whether a DIRECT chain lacks an approved matching rule.
func (p Profile) Unexpected(c mihomo.Connection) bool {
	return slices.Contains(c.Chains, "DIRECT") && (p.mode != "rule" || p.routes[key(c.Rule, c.RulePayload)] != "DIRECT")
}

// NewTUNProfile classifies helper connections using the signed policy and the
// fixed TUN routing exceptions. The helper owns its generated document.
func NewTUNProfile(c mihomo.Config) Profile {
	p := Profile{mode: "rule", dnsMode: "redir-host", ipv6: c.IPv6, dnsIPv6: c.IPv6, routes: make(map[ruleKey]string)}
	if !c.IPv6 {
		p.routes[key("IP-CIDR6", "::/0")] = "REJECT"
	}
	if c.Mode == "direct" {
		p.mode = "direct"
	}
	for _, cidr := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "169.254.0.0/16", "::1/128", "fc00::/7", "fe80::/10"} {
		p.routes[key("IP-CIDR", cidr)] = "DIRECT"
	}
	hostRule := func(host string) ruleKey {
		if ip, err := netip.ParseAddr(host); err == nil {
			return key("IP-CIDR", netip.PrefixFrom(ip, ip.BitLen()).String())
		}
		return key("DOMAIN", host)
	}
	p.routes[hostRule(c.ProbeHost)] = "PROXY"
	for _, host := range c.APIHosts {
		p.routes[hostRule(host)] = "DIRECT"
	}
	if c.Mode == "rule" {
		for _, r := range c.Rules {
			k := key(r.Type, r.Value)
			if _, exists := p.routes[k]; !exists {
				p.routes[k] = r.Target
			}
		}
	}
	return p
}
