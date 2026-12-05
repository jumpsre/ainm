package sysproxy

import (
	"fmt"
	"log"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var dnsLabel = regexp.MustCompile("^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$")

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
func exceptions(backend string, hosts []string) []string {
	list := []string{"localhost", "127.0.0.0/8", "::1", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "fc00::/7", "fe80::/10", "*.local"}
	if backend == "wininet" {
		list = []string{"localhost", "127.*", "10.*"}
		for i := 16; i <= 31; i++ {
			list = append(list, fmt.Sprintf("172.%d.*", i))
		}
		list = append(list, "192.168.*", "169.254.*", "[::1]", "*.local", "<local>")
	}
	invalid := 0
	for _, h := range hosts {
		if !validHost(h) {
			invalid++
			continue
		}
		if backend == "wininet" && strings.Contains(h, ":") {
			h = "[" + h + "]"
		}
		if !slices.Contains(list, h) {
			list = append(list, h)
		}
	}
	if invalid > 0 {
		log.Printf("sysproxy: skipped %d management hosts with invalid hostname or IP syntax", invalid)
	}
	return list
}

var protocols = []string{"http", "https", "socks"}

func desired(backend string, port int, hosts []string) Settings {
	ex := exceptions(backend, hosts)
	p := strconv.Itoa(port)
	const host = "127.0.0.1"
	s := Settings{}
	switch backend {
	case "gnome":
		s["mode"] = value("'manual'")
		s["use-same-proxy"] = value("false")
		s["ignore-hosts"] = value("['" + strings.Join(ex, "', '") + "']")
		for _, proto := range protocols {
			s[proto+".host"] = value("'" + host + "'")
			s[proto+".port"] = value(p)
		}
	case "kde":
		s["ProxyType"] = value("1")
		s["ReversedException"] = value("false")
		s["NoProxyFor"] = value(strings.Join(ex, ","))
		for _, proto := range protocols {
			scheme := "http"
			if proto == "socks" {
				scheme = "socks"
			}
			s[proto+"Proxy"] = value(scheme + "://" + host + " " + p)
		}
	case "wininet":
		s["flags"] = value("3")
		var servers []string
		for _, proto := range protocols {
			servers = append(servers, proto+"="+host+":"+p)
		}
		s["server"] = value(strings.Join(servers, ";"))
		s["bypass"] = value(strings.Join(ex, ";"))
		s["pac"] = Value{}
	case "networksetup":
		s["bypass"] = value(strings.Join(ex, "\n"))
		s["pac"] = value("off")
		s["discovery"] = value("off")
		for _, proto := range protocols {
			s[proto+".enabled"] = value("on")
			s[proto+".host"] = value(host)
			s[proto+".port"] = value(p)
		}
	}
	return s
}
