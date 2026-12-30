package clientcore

import (
	"math/rand/v2"
	"net"

	"github.com/jumpsre/ainm/packages/mihomo"
)

// Windows uses 49152..65535 by default for automatic TCP and UDP binds.
// StartBinary runs a config check and hashes the executable between choosing
// ports and binding them. Keep both listeners out of that pool throughout
// staging. Explicit binds by unrelated processes still require IPC support
// for socket handoff to exclude completely.
func windowsListenerPorts(cfg *mihomo.Config, available func(int) bool) bool {
	const low, high = 32768, 49152
	start := rand.IntN(high - low)
	// An odd stride visits distinct candidates in this power-of-two range
	// without getting stuck inside a contiguous Windows exclusion.
	stride := 2*rand.IntN((high-low)/2) + 1
	mixed, dns := cfg.MixedPort, cfg.DNSPort
	// Search for two free numbers before starting any process. Never change
	// an existing proxy address on reconnect.
	for i := 0; i < 64 && (mixed == 0 || dns == 0); i++ {
		port := low + (start+i*stride)%(high-low)
		if port == mixed || port == dns || !available(port) {
			continue
		}
		if mixed == 0 {
			mixed = port
		} else {
			dns = port
		}
	}
	if mixed == 0 || dns == 0 {
		return false
	}
	cfg.MixedPort, cfg.DNSPort = mixed, dns
	return true
}

func loopbackPortFree(port int) bool {
	ip := net.IPv4(127, 0, 0, 1)
	tcp, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: ip, Port: port})
	if err != nil {
		return false
	}
	defer tcp.Close()
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip, Port: port})
	if err != nil {
		return false
	}
	defer udp.Close()
	return true
}
