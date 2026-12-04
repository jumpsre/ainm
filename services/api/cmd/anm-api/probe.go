package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/jumpsre/ainm/services/api/internal/config"
)

func probeHandler(proxies []string) (http.Handler, error) {
	var trusted []netip.Prefix
	for _, raw := range proxies {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			ip, e := netip.ParseAddr(raw)
			if e != nil || ip.Zone() != "" {
				return nil, errors.New("invalid ANM_TRUSTED_PROXIES")
			}
			prefix = netip.PrefixFrom(ip, ip.BitLen())
		}
		trusted = append(trusted, prefix)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != "GET" || r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		ip, err := netip.ParseAddr(host)
		if err != nil {
			http.Error(w, "invalid peer address", 400)
			return
		}
		ip = ip.WithZone("").Unmap()
		for _, prefix := range trusted {
			if prefix.Contains(ip) {
				list := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
				if forwarded, err := netip.ParseAddr(strings.TrimSpace(list[len(list)-1])); err == nil {
					ip = forwarded.WithZone("").Unmap()
				}
				break
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"ip": ip.String()})
	}), nil
}
func probe(ctx context.Context) error {
	h, err := probeHandler(config.TrustedProxies())
	if err != nil {
		return err
	}
	addr := os.Getenv("ANM_PROBE_LISTEN")
	if addr == "" {
		addr = "127.0.0.1:8081"
	}
	return runServer(ctx, &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second})
}
