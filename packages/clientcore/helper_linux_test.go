package clientcore

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore/internal/client"
	"github.com/jumpsre/ainm/packages/mihomo"
)

const firstID = "00000000-0000-4000-8000-000000000001"
const secondID = "00000000-0000-4000-8000-000000000002"

type fakeHelper struct {
	sync.Mutex
	socket                             string
	version, protocol, state, selected string
	owner                              net.Conn
	starts                             []map[string]any
	ops                                []string
	refuse                             bool
	failStart                          bool
	onStart                            func()
	closed                             chan struct{}
}

func newFakeHelper(t *testing.T) *fakeHelper {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ainm-cc-")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	h := &fakeHelper{version: "test", protocol: helperProtocol, state: "idle", socket: filepath.Join(dir, "helper.sock"), closed: make(chan struct{}, 4)}
	return h
}
func (h *fakeHelper) serve(t *testing.T) {
	t.Helper()
	l, err := net.Listen("unix", h.socket)
	must(t, err)
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			wg.Go(func() { h.handle(t, c) })
		}
	})
	t.Cleanup(func() { l.Close(); wg.Wait() })
}
func (h *fakeHelper) handle(t *testing.T, c net.Conn) {
	owned := false
	defer func() {
		c.Close()
		h.Lock()
		if h.owner == c {
			h.owner = nil
			h.state = "idle"
		}
		h.Unlock()
		if owned {
			h.closed <- struct{}{}
		}
	}()
	sc := bufio.NewScanner(c)
	for sc.Scan() {
		var req struct {
			ID, Op string
			Params map[string]any
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			t.Error(err)
			return
		}
		h.Lock()
		h.ops = append(h.ops, req.Op)
		reply := map[string]any{"id": req.ID, "ok": true}
		result := map[string]any{}
		switch req.Op {
		case "Status":
			if h.refuse {
				h.Unlock()
				return
			}
			result = map[string]any{"state": h.state, "protocol": h.protocol, "version": h.version}
		case "StartCore":
			if h.onStart != nil {
				h.onStart()
			}
			if h.owner != nil && h.owner != c {
				t.Error("StartCore changed owner before stopping the old kernel")
			}
			h.starts = append(h.starts, req.Params)
			if h.failStart {
				reply["ok"] = false
				reply["error"] = map[string]string{"code": "core_failed", "message": "test failure"}
				break
			}
			h.owner = c
			owned = true
			h.state = "running"
			h.selected, _ = req.Params["selected"].(string)
			result = map[string]any{"tun": map[string]string{"interface": "ainm0"}, "resolver_in_tunnel": true}
		case "StopCore":
			if h.owner != c {
				t.Error("StopCore was not sent by the owner")
			}
			h.owner = nil
			h.state = "idle"
		case "Delay":
			if req.Params["timeout_ms"] != float64(5000) || req.Params["allocation_id"] == nil {
				t.Error("bad delay params")
			}
			result["delay_ms"] = 17
		case "Select":
			h.selected, _ = req.Params["allocation_id"].(string)
		case "Traffic":
			result = map[string]any{"upload": 35, "download": 71}
		case "Connections":
			result["connections"] = []map[string]any{{"id": firstID, "network": "udp", "port": 53, "chain": []string{"DIRECT"}, "rule": "IPCIDR", "rule_payload": "127.0.0.0/8", "start": time.Now(), "upload": 1, "download": 2, "destination": "127.0.0.1"}}
		case "CloseConnections":
			if len(req.Params) != 0 {
				t.Error("expected close all")
			}
		case "DNSSeen":
			result["seen"] = true
		case "Logs":
			result["next"] = 1
			if req.Params["after"] == float64(0) {
				result["entries"] = []map[string]any{{"seq": 1, "level": "info", "message": "helper test log", "at": time.Now()}}
			} else {
				result["entries"] = []any{}
			}
		default:
			t.Errorf("unexpected op %q", req.Op)
		}
		if reply["ok"] == true {
			reply["result"] = result
		}
		h.Unlock()
		if json.NewEncoder(c).Encode(reply) != nil {
			return
		}
	}
}

func (h *fakeHelper) options() port.Helper {
	return port.Helper{Path: "/packaged/ainm-helper", SHA256: strings.Repeat("a", 64), Version: "test", Socket: h.socket,
		Elevate: func(context.Context, []string) error { return errors.New("unexpected elevation") }}
}
func tunnelOptions(t *testing.T, h *fakeHelper) (port.Options, int) {
	t.Helper()
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"ip":"192.0.2.11"}`) }))
	t.Cleanup(probe.Close)
	tlsProbe := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(tlsProbe.Close)
	node := localNode(t, probe, tlsProbe)
	t.Cleanup(node.Close)
	o := offlineOptions(t, testKernel(t), node.URL, probe.URL, func(b *client.Bundle) {
		b.Allocations[0].ID = firstID
		second := b.Allocations[0]
		second.ID = secondID
		b.Allocations = append(b.Allocations, second)
		b.Policy.IPv6 = true
	})
	o.Helper = h.options()
	u, _ := url.Parse(probe.URL)
	n, _ := strconv.Atoi(u.Port())
	return o, n
}

func TestTUNSwitchTelemetryReconnect(t *testing.T) {
	ctx := t.Context()
	h := newFakeHelper(t)
	h.serve(t)
	o, probePort := tunnelOptions(t, h)
	v, err := New(o)
	must(t, err)
	c := v.(*core)
	defer c.Close()
	must(t, c.Connect(ctx, firstID))
	s := c.Snapshot()
	if s.ActiveMode != port.ModeSystemProxy || s.LocalProxy == nil || s.Helper.State != port.HelperReady {
		t.Fatal("initial connection", s.ActiveMode, s.Helper)
	}
	oldAddress := net.JoinHostPort(s.LocalProxy.Host, strconv.Itoa(s.LocalProxy.Port))
	h.Lock()
	h.onStart = func() {
		conn, e := net.DialTimeout("tcp", oldAddress, 200*time.Millisecond)
		if e == nil {
			conn.Close()
			t.Error("old mixed listener still open at StartCore")
		}
	}
	h.Unlock()
	must(t, c.SetConnectionMode(ctx, port.ModeTUN))
	s = c.Snapshot()
	if s.Connection.State != port.StateConnected || s.ActiveMode != port.ModeTUN || s.LocalProxy != nil || s.SystemProxy.Address != "" || s.Connection.AllocationID != firstID || s.Connection.Egress == nil || !s.Connection.Egress.Matches {
		t.Fatalf("TUN connection: %+v mode %s", s.Connection, s.ActiveMode)
	}
	h.Lock()
	params := h.starts[0]
	h.Unlock()
	if params["probe_port"] != float64(probePort) || params["probe_host"] != "127.0.0.1" || params["selected"] != firstID {
		t.Fatal("wrong probe or allocation")
	}
	must(t, c.SelectAllocation(ctx, secondID))
	d, err := c.MeasureDelay(ctx, secondID)
	must(t, err)
	if d != 17*time.Millisecond || c.Snapshot().Connection.AllocationID != secondID {
		t.Fatal("wrong delay or selection")
	}
	sub, cancel := context.WithCancel(ctx)
	stream, err := c.Traffic(sub)
	must(t, err)
	select {
	case sample := <-stream:
		if sample.Upload != 35 || sample.Download != 71 {
			t.Fatal(sample)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("no traffic sample")
	}
	cancel()
	conns, err := c.Connections(ctx)
	must(t, err)
	if len(conns) != 1 || conns[0].Destination != "127.0.0.1" || conns[0].RulePayload != "127.0.0.0/8" || conns[0].Port != 53 || conns[0].Unexpected {
		t.Fatal(conns)
	}
	must(t, c.CloseConnections(ctx))
	logs, err := c.Logs(ctx, port.LogQuery{Kind: port.LogConnection})
	must(t, err)
	if !slices.ContainsFunc(logs, func(l port.LogEntry) bool { return l.Message == "helper test log" }) {
		t.Fatal("helper logs missing")
	}
	h.Lock()
	if h.selected != secondID || !slices.Contains(h.ops, "CloseConnections") {
		t.Error("helper did not receive selection or close")
	}
	h.state = "failed"
	h.Unlock()
	clock := o.Clock.(*testClock)
	deadline := time.Now().Add(5 * time.Second)
	for {
		clock.mu.Lock()
		armed := false
		for timer := range clock.timers {
			if timer.duration == 30*time.Second {
				armed = true
				break
			}
		}
		clock.mu.Unlock()
		if armed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("health monitor did not arm")
		}
		time.Sleep(time.Millisecond)
	}
	clock.advance(31 * time.Second)
	waitSnapshot(t, c, 5*time.Second, func(s port.Snapshot) bool {
		return s.Connection.State == port.StateReconnecting && s.Connection.Attempt == 1
	})
	clock.advance(2 * time.Second)
	waitSnapshot(t, c, 5*time.Second, func(s port.Snapshot) bool {
		return s.Connection.State == port.StateConnected && s.ActiveMode == port.ModeTUN && s.Connection.AllocationID == secondID
	})
	h.Lock()
	if len(h.starts) != 2 || h.starts[1]["selected"] != secondID {
		t.Error("wrong restart selection")
	}
	h.Unlock()
	must(t, c.SetConnectionMode(ctx, port.ModeSystemProxy))
	s = c.Snapshot()
	if s.ActiveMode != port.ModeSystemProxy || s.Connection.AllocationID != secondID || s.LocalProxy == nil {
		t.Fatal("switch back", s.Connection, s.ActiveMode)
	}
	h.Lock()
	if h.owner != nil || h.state != "idle" {
		t.Error("TUN remained active after switch")
	}
	h.Unlock()
	for range 2 {
		select {
		case <-h.closed:
		case <-time.After(time.Second):
			t.Fatal("owner socket still open")
		}
	}
}

func TestHelperFallbackAndStartFailure(t *testing.T) {
	h := newFakeHelper(t)
	o, _ := tunnelOptions(t, h)
	c, err := New(o)
	must(t, err)
	defer c.Close()
	ctx := t.Context()
	must(t, c.SetConnectionMode(ctx, port.ModeTUN))
	must(t, c.Connect(ctx, firstID))
	checkFallback := func(status port.HelperStatus) {
		s := c.Snapshot()
		if s.ConnectionMode != port.ModeTUN || s.ActiveMode != port.ModeSystemProxy || s.LocalProxy == nil || s.Helper.State != status || s.Helper.Problem == nil || s.Helper.Problem.Code != port.ProblemHelperUnavailable {
			t.Fatalf("fallback: %+v %s", s.Helper, s.ActiveMode)
		}
		must(t, c.Disconnect(ctx))
	}
	checkFallback(port.HelperNotInstalled)
	h.protocol = "old"
	h.serve(t)
	must(t, c.Connect(ctx, ""))
	checkFallback(port.HelperOutdated)
	h.Lock()
	h.refuse = true
	h.Unlock()
	must(t, c.Connect(ctx, ""))
	checkFallback(port.HelperUnavailable)
	h.Lock()
	h.refuse = false
	h.protocol = helperProtocol
	h.failStart = true
	h.Unlock()
	err = c.Connect(ctx, "")
	s := c.Snapshot()
	if !errors.Is(err, port.ErrConnectFailed) || s.Connection.State != port.StateFailed || s.Connection.Problem == nil || s.Connection.Problem.Code != port.ProblemTUNFailed || s.Helper.Problem == nil || s.Helper.Problem.Code != port.ProblemTUNFailed || s.ActiveMode != "" || s.LocalProxy != nil {
		t.Fatalf("failed start: %v %+v %+v", err, s.Connection, s.Helper)
	}
	// Failure is visible through the snapshot when a live mode switch starts it.
	must(t, c.SetConnectionMode(ctx, port.ModeSystemProxy))
	must(t, c.Connect(ctx, ""))
	must(t, c.SetConnectionMode(ctx, port.ModeTUN))
	if c.Snapshot().Connection.State != port.StateFailed {
		t.Fatal("failed switch not published")
	}
	must(t, c.Close())
	again, err := New(o)
	must(t, err)
	defer again.Close()
	if s := again.Snapshot(); s.ConnectionMode != port.ModeTUN || s.ActiveMode != "" {
		t.Fatal("mode preference was lost")
	}
}

func TestHelperAdministration(t *testing.T) {
	ctx := t.Context()
	h := newFakeHelper(t)
	o := options(t)
	o.Helper = h.options()
	var command []string
	var effect func() error
	o.Helper.Elevate = func(ctx context.Context, argv []string) error { command = slices.Clone(argv); return effect() }
	c, err := New(o)
	must(t, err)
	defer c.Close()
	effect = func() error { return port.ErrHelperCancelled }
	for _, op := range []func(context.Context) error{c.InstallHelper, c.UninstallHelper} {
		before := c.Snapshot().Helper
		if err := op(ctx); !errors.Is(err, port.ErrHelperCancelled) || !reflect.DeepEqual(before, c.Snapshot().Helper) {
			t.Fatal("cancelled approval", err)
		}
	}
	effect = func() error { return errors.New("test failure") }
	if !errors.Is(c.InstallHelper(ctx), port.ErrHelperFailed) || c.Snapshot().Helper.Problem.Code != port.ProblemHelperInstall {
		t.Fatal("install failure")
	}
	effect = func() error { h.serve(t); return nil }
	must(t, c.InstallHelper(ctx))
	if !slices.Equal(command, []string{o.Helper.Path, "install", "--user", strconv.Itoa(os.Getuid()), "--sha256", o.Helper.SHA256}) || c.Snapshot().Helper.State != port.HelperReady || c.Snapshot().Helper.Problem != nil {
		t.Fatal("install did not verify ready")
	}
	effect = func() error { return errors.New("restore failed") }
	if !errors.Is(c.UninstallHelper(ctx), port.ErrHelperFailed) || c.Snapshot().Helper.Problem.Code != port.ProblemHelperUninstall {
		t.Fatal("uninstall failure")
	}
	effect = func() error { return os.Remove(h.socket) }
	must(t, c.UninstallHelper(ctx))
	if !slices.Equal(command, []string{installedHelper, "uninstall"}) || c.Snapshot().Helper.State != port.HelperNotInstalled {
		t.Fatal("uninstall did not verify removal")
	}
	must(t, c.Close())
	if !errors.Is(c.SetConnectionMode(ctx, port.ModeSystemProxy), port.ErrClosed) || !errors.Is(c.InstallHelper(ctx), port.ErrClosed) || !errors.Is(c.UninstallHelper(ctx), port.ErrClosed) {
		t.Fatal("closed core accepted helper action")
	}
}

func TestStartCoreWireFields(t *testing.T) {
	cfg := mihomo.Config{Selected: firstID, Mode: "rule", APIHosts: []string{"api.example"}, ProbeHost: "probe.example", DNS: mihomo.DNS{EnhancedMode: "fake-ip", Nameservers: []string{"1.1.1.1"}},
		Rules: []mihomo.Rule{{Type: "DOMAIN", Value: "example.org", Target: "PROXY"}}, Allocations: []mihomo.Allocation{{ID: firstID, Node: mihomo.Node{Protocol: "vless", Port: 443, Server: "node.example", Credential: mihomo.Credential{UUID: firstID}, Transport: mihomo.Transport{Security: "reality", SNI: "sni.example", RealityPublicKey: "test"}}}}}
	p, err := startParams(cfg, "https://probe.example/egress")
	must(t, err)
	b, err := json.Marshal(p)
	must(t, err)
	var got, want any
	must(t, json.Unmarshal(b, &got))
	must(t, json.Unmarshal([]byte(`{"selected":"00000000-0000-4000-8000-000000000001","mode":"rule","api_hosts":["api.example"],"probe_host":"probe.example","ipv6":false,"dns":{"enhanced_mode":"fake-ip","nameservers":["1.1.1.1"]},"rules":[{"type":"DOMAIN","value":"example.org","target":"PROXY"}],"allocations":[{"allocation_id":"00000000-0000-4000-8000-000000000001","node":{"protocol":"vless","port":443,"server":"node.example","credential":{"uuid":"00000000-0000-4000-8000-000000000001"},"transport":{"security":"reality","sni":"sni.example","reality_public_key":"test","allow_insecure":false}}}]}`), &want))
	if !reflect.DeepEqual(got, want) {
		t.Fatal("StartCore did not project the expected wire fields")
	}
}

func TestHelperResponseFrames(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply func(string) string
	}{
		{"wrong_id", func(string) string { return "{\"id\":\"wrong\",\"ok\":true,\"result\":{}}\n" }},
		{"missing_result", func(id string) string { return fmt.Sprintf("{\"id\":%q,\"ok\":true}\n", id) }},
		{"unknown_field", func(id string) string {
			return fmt.Sprintf("{\"id\":%q,\"ok\":true,\"result\":{\"extra\":true}}\n", id)
		}},
		{"over_limit", func(string) string { return strings.Repeat(" ", helperFrameLimit) + "\n" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, peer := net.Pipe()
			defer local.Close()
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer peer.Close()
				var req struct{ ID string }
				if json.NewDecoder(peer).Decode(&req) == nil {
					fmt.Fprint(peer, tc.reply(req.ID))
				}
			}()
			if err := exchange(t.Context(), local, "StopCore", nil, nil); err == nil {
				t.Fatal("accepted invalid response")
			}
			local.Close()
			<-done
		})
	}
}

func TestUninstallActiveTUN(t *testing.T) {
	h := newFakeHelper(t)
	h.serve(t)
	o, _ := tunnelOptions(t, h)
	// TUN uses the helper's kernel even when the user's binary is absent.
	o.Kernel.Path = filepath.Join(o.DataDir, "missing-kernel")
	cancelApproval := true
	o.Helper.Elevate = func(_ context.Context, argv []string) error {
		h.Lock()
		defer h.Unlock()
		if h.owner != nil || h.state != "idle" || !slices.Contains(h.ops, "StopCore") {
			t.Error("elevation began with TUN still active")
		}
		if cancelApproval {
			return port.ErrHelperCancelled
		}
		return os.Remove(h.socket)
	}
	c, err := New(o)
	must(t, err)
	defer c.Close()
	ctx := t.Context()
	must(t, c.SetConnectionMode(ctx, port.ModeTUN))
	must(t, c.Connect(ctx, secondID))
	if err := c.UninstallHelper(ctx); !errors.Is(err, port.ErrHelperCancelled) {
		t.Fatal(err)
	}
	if s := c.Snapshot(); s.ActiveMode != port.ModeTUN || s.Connection.AllocationID != secondID || s.Helper.Problem != nil {
		t.Fatal("dismissed approval lost original connection")
	}
	cancelApproval = false
	must(t, c.UninstallHelper(ctx))
	if s := c.Snapshot(); s.Connection.State != port.StateDisconnected || s.Helper.State != port.HelperNotInstalled || s.ActiveMode != "" {
		t.Fatal("removed helper still active")
	}
}
