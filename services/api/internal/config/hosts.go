package config

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var dnsLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func hostName(value string) (string, bool) {
	value = strings.ToLower(value)
	if ip, err := netip.ParseAddr(value); err == nil && ip.Zone() == "" {
		return ip.String(), true
	}
	if len(value) > 253 {
		return "", false
	}
	for _, part := range strings.Split(value, ".") {
		if !dnsLabel.MatchString(part) {
			return "", false
		}
	}
	return value, true
}

func (c *Service) controlPlane(hosts, probe string) error {
	for _, v := range strings.Split(hosts, ",") {
		h, ok := hostName(strings.TrimSpace(v))
		if !ok {
			return errors.New("invalid ANM_CLIENT_API_HOSTS")
		}
		c.APIHosts = append(c.APIHosts, h)
	}
	u, err := url.Parse(probe)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(probe, "#") || (u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return errors.New("invalid ANM_PROBE_URL")
	}
	host, ok := hostName(u.Hostname())
	if !ok || strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return errors.New("invalid ANM_PROBE_URL host")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return errors.New("invalid ANM_PROBE_URL port")
		}
	}
	ip, _ := netip.ParseAddr(host)
	if strings.HasPrefix(u.Host, "[") != ip.Is6() {
		return errors.New("invalid ANM_PROBE_URL address")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "localhost" || (ip.Is4() && ip.IsLoopback() || ip == netip.IPv6Loopback()))) {
		return errors.New("invalid ANM_PROBE_URL scheme")
	}
	for _, h := range c.APIHosts {
		if h == host {
			return errors.New("probe host matches API host")
		}
	}
	c.ProbeURL, c.ProbeHost = probe, host
	return nil
}
