package policy

import (
	"encoding/json"
	"testing"
)

func TestPolicyInput(t *testing.T) {
	const base = `{"version":1,"mode":"rule","ipv6":false,"dns":{"enhanced_mode":"fake-ip","nameservers":["1.1.1.1"]},"rules":[{"type":"GEOIP","value":"JP","target":"DIRECT"}],"reconnect":{"max_attempts":0,"backoff_seconds":[1]},"diagnostics":{"critical":[],"ttl_seconds":60},"sync":{"poll_seconds":30,"offline_lease_hours":1}}`
	if !valid(json.RawMessage(base)) {
		t.Fatal("contract example rejected")
	}
	for name, mutate := range map[string]func(map[string]any){
		"missing":           func(m map[string]any) { delete(m, "ipv6") },
		"wrong case":        func(m map[string]any) { m["Mode"] = m["mode"]; delete(m, "mode") },
		"null boolean":      func(m map[string]any) { m["ipv6"] = nil },
		"empty nameservers": func(m map[string]any) { m["dns"].(map[string]any)["nameservers"] = []string{} },
		"rule path":         func(m map[string]any) { m["rules"].([]any)[0].(map[string]any)["path"] = "/a" },
		"nested command":    func(m map[string]any) { m["reconnect"].(map[string]any)["command"] = "x" },
		"target":            func(m map[string]any) { m["rules"].([]any)[0].(map[string]any)["target"] = "x" },
		"poll interval":     func(m map[string]any) { m["sync"].(map[string]any)["poll_seconds"] = 29 },
		"null diagnostic":   func(m map[string]any) { m["diagnostics"].(map[string]any)["critical"] = []any{nil} },
	} {
		t.Run(name, func(t *testing.T) {
			var m map[string]any
			if err := json.Unmarshal([]byte(base), &m); err != nil {
				t.Fatal(err)
			}
			mutate(m)
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			if valid(raw) {
				t.Fatal("invalid input accepted")
			}
		})
	}
}
