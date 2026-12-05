package sysproxy

import (
	"maps"
	"testing"
)

func TestMacOSOriginallyEmptyEndpointOwnership(t *testing.T) {
	written := desired("networksetup", 21783, nil)
	for _, proto := range []string{"http", "https", "socks"} {
		original := maps.Clone(written)
		enabled, host, port := proto+".enabled", proto+".host", proto+".port"
		original[enabled] = value("off")
		original[host] = value("")
		original[port] = value("0")
		record := Record{Backend: "networksetup", Original: original, Written: written}
		for _, tc := range []struct {
			name, state, host, port string
			want                    Status
		}{
			{"foreign host", "on", "foreign.example", "21783", Changed},
			{"foreign port", "on", "127.0.0.1", "31890", Changed},
			{"enabled with original host", "on", "", "21783", Changed},
			{"enabled with original port", "on", "127.0.0.1", "0", Changed},
			{"written endpoint", "on", "127.0.0.1", "21783", Applied},
			{"disabled with leftover endpoint", "off", "127.0.0.1", "21783", Original},
		} {
			t.Run(proto+"/"+tc.name, func(t *testing.T) {
				now := maps.Clone(written)
				now[enabled], now[host], now[port] = value(tc.state), value(tc.host), value(tc.port)
				got, err := record.ownership(now)
				if err != nil || got != tc.want {
					t.Fatalf("ownership = %q, %v; want %q", got, err, tc.want)
				}
			})
		}
	}
}
