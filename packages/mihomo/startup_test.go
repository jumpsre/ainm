package mihomo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStartupOutput(t *testing.T) {
	var out startupOutput
	for range 50 {
		fmt.Fprintln(&out, "level=info msg=Start initial provider credential")
	}
	fmt.Fprintln(&out, strings.Repeat("secret", 10000))
	fmt.Fprintln(&out, "level=debug msg=Parse config error")
	fmt.Fprint(&out, "level=error msg=Start DNS server(T")
	fmt.Fprint(&out, "CP) error: username password UUID REALITY: address already in use")
	log, err := out.finish(context.DeadlineExceeded)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), log) ||
		log != strings.Repeat("Start initial provider\n", 31)+"Start DNS server(TCP) error / address already in use" {
		t.Fatal(err)
	}
	fmt.Fprintln(&out, "Start TUN listening error")
	if out.partial != nil || len(out.lines) != 32 || strings.Join(out.lines, "\n") != log {
		t.Fatal("output retained after startup")
	}
}

// Like the FKdg control, keep a provider outside PROXY in Inner. Observe
// the actual Manager's PUT on the wire after the old checks have passed.
func TestKernelDuringProviderInit(t *testing.T) {
	o := kernelOptions(t)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	dir := o.DataDir
	socket, extra, env, err := endpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	if extra != "" {
		defer os.RemoveAll(extra)
	}
	c := testConfig()
	c.DNS.EnhancedMode = "redir-host"
	m := &Manager{dir: dir, binary: o.Binary, digest: o.SHA256, socket: socket, ctx: ctx, cancel: cancel,
		done: make(chan struct{}), clock: wallClock{}, env: os.Environ()}
	if env != "" {
		m.env = append(m.env, env)
	}
	control := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dial(ctx, socket)
	}}
	defer control.CloseIdleConnections()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()

	sent := make(chan struct{}, 1)
	m.client = &http.Client{Transport: controllerResponse(func(r *http.Request) (*http.Response, error) {
		if r.Method == "PUT" && r.URL.Path == "/configs" {
			trace := &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
				if info.Err == nil {
					select {
					case sent <- struct{}{}:
					default:
					}
				}
			}}
			r = r.WithContext(httptrace.WithClientTrace(r.Context(), trace))
		}
		return control.RoundTrip(r)
	})}

	for _, phase := range []string{"start", "reload"} {
		loading := make(chan context.Context, 1)
		release := make(chan struct{})
		provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case loading <- r.Context():
			default:
			}
			select {
			case <-release:
				fmt.Fprintln(w, "proxies:\n  - {name: unused, type: http, server: 127.0.0.1, port: 12345}")
			case <-r.Context().Done():
			case <-ctx.Done():
			}
		}))
		defer func() {
			cancel()
			provider.Close()
		}()
		candidate, err := Generate(c)
		if err != nil {
			t.Fatal(err)
		}
		candidate.settings["proxy-providers"] = map[string]any{phase: map[string]string{"type": "http", "url": provider.URL, "proxy": "DIRECT"}}
		result := make(chan error, 1)
		if phase == "start" {
			m.cfg = candidate
			m.active, err = m.stage(ctx, candidate)
			if err != nil {
				t.Fatal(err)
			}
			m.mu.Lock()
			go func() {
				defer m.mu.Unlock()
				err := m.launch(ctx, 0)
				if err == nil {
					go m.supervise()
				} else {
					close(m.done)
				}
				result <- err
			}()
			defer stopManager(t, m)
		} else {
			go func() {
				m.mu.Lock()
				defer m.mu.Unlock()
				result <- m.replace(ctx, candidate)
			}()
		}
		var pending context.Context
		for waitLoad, waitPut := loading, sent; waitLoad != nil || waitPut != nil; {
			select {
			case pending = <-waitLoad:
				waitLoad = nil
			case <-waitPut:
				waitPut = nil
			case err := <-result:
				t.Fatalf("%s returned before provider release: %v", phase, err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		select {
		case err := <-result:
			t.Fatalf("%s returned while provider was held: %v", phase, err)
		case <-pending.Done():
			t.Fatal("provider request ended prematurely")
		default:
		}
		close(release)
		if err := next(t, result); err != nil {
			t.Fatal(err)
		}
		if phase == "start" {
			c.MixedPort, c.DNSPort = candidate.MixedPort, candidate.DNSPort
		}
		proxy := &url.URL{Scheme: "http", Host: m.MixedAddress()}
		tr := &http.Transport{Proxy: http.ProxyURL(proxy)}
		defer tr.CloseIdleConnections()
		req, err := http.NewRequestWithContext(ctx, "GET", target.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err, m.StartupLog())
		}
		res.Body.Close()
		t.Logf("%s: first mixed GET after provider release: %s", phase, res.Status)
		if res.StatusCode != http.StatusNoContent {
			t.Fatal(res.Status, m.StartupLog())
		}
	}
}

func TestRejectedConfigStartupLog(t *testing.T) {
	c := testTUN()
	c.Allocations[0].Node = Node{Protocol: "shadowsocks", Server: "9.9.9.9", Port: 12345,
		Transport: Transport{Cipher: "invalid"}, Credential: Credential{Password: "sentinel-password"}}
	g, err := Generate(c)
	if err != nil {
		t.Fatal(err)
	}
	o := kernelOptions(t)
	m := Manager{dir: o.DataDir, binary: o.Binary, digest: o.SHA256, ctx: t.Context()}
	_, err = m.stage(t.Context(), g)
	if !errors.Is(err, ErrConfigKernelReject) || !strings.Contains(err.Error(), "test failed") || strings.Contains(err.Error(), "sentinel-password") {
		t.Fatalf("unexpected validation error: %v", err)
	}
}

func TestTUNStartupWaitsForApply(t *testing.T) {
	g, err := Generate(testTUN())
	if err != nil {
		t.Fatal(err)
	}
	for _, cancelApply := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		applying, release := make(chan struct{}), make(chan struct{})
		m := Manager{cfg: g, client: &http.Client{Transport: controllerResponse(func(r *http.Request) (*http.Response, error) {
			var body string
			switch r.Method + " " + r.URL.Path {
			case "GET /version":
				body = fmt.Sprintf(`{"version":%q}`, Version)
			case "GET /configs":
				body = `{"mode":"rule","tun":{"enable":true,"device":"ainm0"}}`
			case "PUT /proxies/PROXY":
			case "PUT /configs":
				close(applying)
				select {
				case <-release:
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
			default:
				return nil, errors.New("unexpected request")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}}
		done := make(chan error, 1)
		go func() { done <- m.awaitStartup(ctx) }()
		select {
		case <-applying:
		case err := <-done:
			t.Fatal("returned before applying TUN", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if cancelApply {
			cancel()
			if err := next(t, done); !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "kernel initialization") {
				t.Fatal("expected initialization cancellation", err)
			}
		} else {
			close(release)
			if err := next(t, done); err != nil {
				t.Fatal(err)
			}
		}
	}
}
