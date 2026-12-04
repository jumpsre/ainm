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
