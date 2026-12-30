package diagnostics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/mihomo"
	"golang.org/x/net/dns/dnsmessage"
)

func startKernel(t *testing.T, ctx context.Context, c mihomo.Config) *mihomo.Manager {
	t.Helper()
	var m *mihomo.Manager
	var err error
	if path := os.Getenv("AINM_KERNEL"); path != "" {
		f, e := os.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		hash := sha256.New()
		_, err = io.Copy(hash, f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		m, err = mihomo.StartBinary(ctx, mihomo.Options{Binary: path, SHA256: hex.EncodeToString(hash.Sum(nil))}, c)
	} else {
		m, err = mihomo.Start(ctx, "", c)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopKernel(t, m) })
	return m
}

func stopKernel(t *testing.T, m *mihomo.Manager) {
	t.Helper()
	pid := m.PID()
	if err := m.Stop(); err != nil {
		t.Error(err)
	}
	if t.Failed() {
		t.Logf("Mihomo %s pid=%d mixed=%s startup:\n%s", mihomo.Version, pid, m.MixedAddress(), m.StartupLog())
	}
}

func profile(t *testing.T, c mihomo.Config) Profile {
	t.Helper()
	g, err := mihomo.Generate(c)
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewProfile(g)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Local upstream for redir-host. A records reach the held HTTP connection;
// AAAA records make the IPv6 failure observable even on IPv4-only hosts.
func resolver(t *testing.T) string {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			var q dnsmessage.Message
			if q.Unpack(buf[:n]) != nil || len(q.Questions) != 1 {
				continue
			}
			ask := q.Questions[0]
			q.Response = true
			q.RecursionAvailable = true
			record := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: ask.Name, Type: ask.Type, Class: dnsmessage.ClassINET, TTL: 1}}
			switch ask.Type {
			case dnsmessage.TypeA:
				record.Body = &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}}
			case dnsmessage.TypeAAAA:
				record.Body = &dnsmessage.AAAAResource{AAAA: [16]byte{0x20, 1, 0x0d, 0xb8, 15: 1}}
			}
			if record.Body != nil {
				q.Answers = []dnsmessage.Resource{record}
			}
			b, err := q.Pack()
			if err == nil {
				_, _ = conn.WriteTo(b, from)
			}
		}
	}()
	t.Cleanup(func() { conn.Close(); <-done })
	return conn.LocalAddr().String()
}

func localConfig(ns string) mihomo.Config {
	node := mihomo.Node{Protocol: "http", Server: "127.0.0.1", Port: 1}
	return mihomo.Config{
		Mode: "rule", Selected: "node", Allocations: []mihomo.Allocation{{ID: "node", Node: node}},
		ProbeHost: "probe.ainm.test", DNS: mihomo.DNS{EnhancedMode: "fake-ip", Nameservers: []string{ns}},
	}
}

func TestKernelDNSAndIPv6(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := localConfig(resolver(t))
	m := startKernel(t, ctx, c)
	r := Request{Profile: profile(t, c)}
	requireItem(t, dns(ctx, m, r), port.DiagPass, "")
	requireItem(t, ipv6(ctx, m, r), port.DiagPass, "")
	enabled := c
	enabled.IPv6 = true
	requireItem(t, ipv6(ctx, m, Request{Profile: profile(t, enabled)}), port.DiagFail, port.ProblemIPv6Exposed)
	r.AllowIPv6 = true
	i := ipv6(ctx, m, r)
	requireItem(t, i, port.DiagPass, "")
	if !strings.Contains(i.Observed, "enabled by policy") {
		t.Fatal(i)
	}

	c.IPv6 = true
	c.DNS.EnhancedMode = "redir-host"
	if err := m.Reload(ctx, c); err != nil {
		t.Fatal(err)
	}
	// A fake-ip policy must detect a resolver actually returning a real A.
	requireItem(t, dns(ctx, m, r), port.DiagFail, port.ProblemDNSNotProxied)
	r = Request{Profile: profile(t, c)}
	requireItem(t, dns(ctx, m, r), port.DiagUnknown, port.ProblemDiagUnavailable)
	i = ipv6(ctx, m, r)
	requireItem(t, i, port.DiagFail, port.ProblemIPv6Exposed)
	if !strings.Contains(i.Observed, "2001:db8::1") {
		t.Fatal("missing AAAA evidence", i)
	}

	c.DNS.EnhancedMode = "fake-ip"
	c.IPv6 = false
	// A disabled generated profile alone cannot establish the runtime verdict.
	r.Profile = profile(t, c)
	requireItem(t, ipv6(ctx, m, r), port.DiagFail, port.ProblemIPv6Exposed)
}

func TestKernelDirect(t *testing.T) {
	ns := resolver(t)
	for _, tc := range []struct {
		name, mode, host, rule, payload string
		unexpected                      bool
	}{
		{"management", "rule", "127.0.0.1", "IPCIDR", "127.0.0.1/32", false},
		{"LAN", "rule", "127.0.0.1", "IPCIDR", "127.0.0.0/8", false},
		{"policy", "rule", "service.ainm.test", "Domain", "service.ainm.test", false},
		{"direct", "direct", "127.0.0.1", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			c := localConfig(ns)
			c.Mode = tc.mode
			c.DNS.EnhancedMode = "redir-host"
			if tc.name == "management" {
				c.APIHosts = []string{tc.host}
			}
			if tc.name == "policy" {
				c.Rules = []mihomo.Rule{{Type: "DOMAIN", Value: tc.host, Target: "DIRECT"}}
			}
			m := startKernel(t, ctx, c)
			p := profile(t, c)
			arrived, release := make(chan struct{}, 1), make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { arrived <- struct{}{}; <-release }))
			defer server.Close()
			portNo := server.Listener.Addr().(*net.TCPAddr).Port
			proxy := url.URL{Scheme: "http", Host: m.MixedAddress()}
			tr := &http.Transport{Proxy: http.ProxyURL(&proxy)}
			defer tr.CloseIdleConnections()
			defer close(release)
			req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://%s:%d/", tc.host, portNo), nil)
			if err != nil {
				t.Fatal(err)
			}
			client := http.Client{Transport: tr}
			result := make(chan error, 1)
			go func() {
				res, err := client.Do(req)
				if err == nil {
					res.Body.Close()
					if res.StatusCode != 200 {
						err = fmt.Errorf("HTTP %d", res.StatusCode)
					}
				}
				result <- err
			}()
			select {
			case <-arrived:
			case err := <-result:
				t.Fatalf("service not reached: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			conns, err := m.Connections(ctx)
			if err != nil {
				t.Fatal(err)
			}
			n := slices.IndexFunc(conns, func(v mihomo.Connection) bool {
				return v.Metadata.DestinationPort == fmt.Sprint(portNo) && slices.Contains(v.Chains, "DIRECT")
			})
			if n < 0 {
				t.Fatal("missing real DIRECT connection")
			}
			conn := conns[n]
			if tc.rule != "" && (!strings.EqualFold(conn.Rule, tc.rule) || conn.RulePayload != tc.payload) {
				t.Fatalf("matched %q %q", conn.Rule, conn.RulePayload)
			}
			if p.Unexpected(conn) != tc.unexpected {
				t.Fatal("wrong connection classification", conn.Rule, conn.RulePayload)
			}
			if tc.unexpected {
				requireItem(t, direct(ctx, m, p), port.DiagFail, port.ProblemUnexpectedDirect)
			} else {
				requireItem(t, direct(ctx, m, p), port.DiagPass, "")
			}
			if tc.name == "policy" {
				// Compare the same held connection against a profile with no such grant.
				c.Rules = nil
				requireItem(t, direct(ctx, m, profile(t, c)), port.DiagFail, port.ProblemUnexpectedDirect)
			}
		})
	}
}
