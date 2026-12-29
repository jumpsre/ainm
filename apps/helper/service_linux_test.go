package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jumpsre/ainm/packages/mihomo"
)

const allocID = "00000000-0000-4000-8000-000000000001"

func testParams() object {
	return object{"allocations": []object{{"allocation_id": allocID, "node": object{"protocol": "http", "server": "8.8.4.4", "port": 1080, "transport": object{}, "credential": object{"password": "hidden"}}}}, "selected": allocID, "mode": "rule", "ipv6": false, "dns": object{"enhanced_mode": "fake-ip", "nameservers": []string{"1.1.1.1"}}, "rules": []object{}, "api_hosts": []string{"10.0.0.1"}, "probe_host": "example.org"}
}
func frame(op string, p any) []byte {
	m := object{"id": "q", "op": op}
	if p != nil {
		m["params"] = p
	}
	b, e := json.Marshal(m)
	if e != nil {
		panic(e)
	}
	return append(b, '\n')
}
func TestContractCopy(t *testing.T) {
	b, e := os.ReadFile("../../packages/contracts/helper/helper-ipc.schema.json")
	if e != nil || !bytes.Equal(b, contract) {
		t.Fatal("embedded contract differs", e)
	}
}
func TestRequestSchema(t *testing.T) {
	for _, op := range []string{"Status", "StartCore", "StopCore", "RestoreNetwork", "ApplyPolicy", "Select", "Delay", "Traffic", "Connections", "CloseConnections", "DNSSeen", "Logs"} {
		var p any
		switch op {
		case "StartCore":
			p = testParams()
		case "ApplyPolicy":
			p = object{"strict": false}
		case "Select":
			p = object{"allocation_id": allocID}
		case "Delay":
			p = object{"allocation_id": allocID, "timeout_ms": 10000}
		case "DNSSeen":
			p = object{"name": "test.invalid."}
		case "Logs":
			p = object{"after": 0}
		}
		if _, err := parseRequest(frame(op, p)); err != nil {
			t.Errorf("valid %s: %v", op, err)
		}
	}
	for _, mutate := range []func(object){
		func(p object) { delete(p, "selected") }, func(p object) { p["selected"] = "unknown" }, func(p object) { p["ipv6"] = nil }, func(p object) { p["api_hosts"] = []string{strings.Repeat("x", 254)} }, func(p object) { p["probe_port"] = 65536 }, func(p object) { p["probe_port"] = 0 }, func(p object) { p["probe_port"] = 12.5 }, func(p object) { p["DNS"] = p["dns"] }, func(p object) { p["dns"].(object)["listen"] = "127.0.0.1:53" }, func(p object) { p["allocations"].([]object)[0]["allocation_id"] = "wrong" }, func(p object) { p["dns"].(object)["nameservers"] = []string{"https://example.org/elsewhere"} }, func(p object) { p["rules"] = []object{{"type": "GEOIP", "target": "PROXY", "value": "US"}} },
	} {
		p := testParams()
		mutate(p)
		if _, e := parseRequest(frame("StartCore", p)); e == nil {
			t.Fatal("invalid StartCore accepted", p)
		}
	}
	for _, b := range [][]byte{[]byte(`{"id":"q","op":"Status","x":0}`), frame("Status", object{"x": 0}), frame("Logs", nil), frame("Select", object{"allocation_id": "bad"}), frame("Delay", object{"allocation_id": allocID, "timeout_ms": 99}), frame("CloseConnections", object{"id": "x"}), frame("Status", false), frame("Other", nil), append(frame("Status", nil), '0')} {
		if _, e := parseRequest(b); e == nil {
			t.Errorf("accepted %q", b)
		}
	}
	if defs["Connection"].Properties["start"].accepts("2026-14-01T01:01:01Z") || !defs["LogEntry"].Properties["at"].accepts("2026-12-14T12:00:00Z") {
		t.Error("date-time validation")
	}
}

type fakeNetwork struct {
	resolvedLink
	restored atomic.Int32
	dns      []uint32
	dnsErr   error
}

func (f *fakeNetwork) Ready(context.Context) error { return nil }
func (f *fakeNetwork) DNS(u []uint32) error        { f.dns = u; return f.dnsErr }
func (f *fakeNetwork) Restore() error {
	return f.restoreLink([]net.Interface{{Name: "eth0"}, {Name: "ainm0"}}, func(...string) error {
		f.restored.Add(1)
		return nil
	})
}

type fakeKernel struct {
	stopped                atomic.Int32
	exit                   func()
	url, selection, closed string
	reloadErr              error
}

func (f *fakeKernel) Stop() error                                 { f.stopped.Add(1); return nil }
func (f *fakeKernel) Reload(context.Context, mihomo.Config) error { return f.reloadErr }
func (f *fakeKernel) Select(_ context.Context, id string) error   { f.selection = id; return nil }
func (f *fakeKernel) Delay(_ context.Context, _ string, u string, _ time.Duration) (time.Duration, error) {
	f.url = u
	return time.Millisecond, nil
}
func (f *fakeKernel) Connections(context.Context) ([]mihomo.Connection, error) {
	return []mihomo.Connection{}, nil
}
func (f *fakeKernel) CloseConnection(_ context.Context, id string) error { f.closed = id; return nil }
func (f *fakeKernel) StreamTraffic(ctx context.Context, cb func(mihomo.Traffic) error) error {
	cb(mihomo.Traffic{Up: 13, Down: 42})
	<-ctx.Done()
	return ctx.Err()
}
func (f *fakeKernel) StreamLogs(ctx context.Context, cb func(mihomo.Log) error) error {
	cb(mihomo.Log{Level: "debug", Message: "[DNS] answer.example --> [1.1.1.1] from udp://1.1.1.1"})
	<-ctx.Done()
	return ctx.Err()
}

func fixture() (*service, *fakeNetwork, *fakeKernel) {
	n := new(fakeNetwork)
	n.run = func(context.Context, string, ...string) (string, error) { return "b false", nil }
	k := new(fakeKernel)
	s := newService(1001, n, func(_ context.Context, _ mihomo.Config, exited func()) (kernel, error) {
		k.exit = exited
		return k, nil
	})
	s.resolver = func(uint32) *uint32 { r := uint32(992); return &r }
	return s, n, k
}
func invoke(t *testing.T, s *service, client *peer, op string, p any) (any, *fault) {
	t.Helper()
	r, e := parseRequest(frame(op, p))
	if e != nil {
		t.Fatal(e)
	}
	return s.call(context.Background(), client, r)
}

// Expose the subscribed receiver so the test controls when a kernel message arrives.
type logKernel struct {
	fakeKernel
	subscribed chan func(mihomo.Log) error
}

func (k *logKernel) StreamLogs(ctx context.Context, receive func(mihomo.Log) error) error {
	select {
	case k.subscribed <- receive:
	case <-ctx.Done():
		return ctx.Err()
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestReloadPreservesLogCursor(t *testing.T) {
	s, _, _ := fixture()
	k := &logKernel{subscribed: make(chan func(mihomo.Log) error, 1)}
	s.launch = func(context.Context, mihomo.Config, func()) (kernel, error) { return k, nil }
	client := new(peer)
	defer s.disconnect(client)
	call := func(op string, params object) object {
		t.Helper()
		result, fault := invoke(t, s, client, op, params)
		if fault != nil {
			t.Fatalf("%s: %v", op, fault)
		}
		return result.(object)
	}
	p := testParams()
	p["dns"].(object)["enhanced_mode"] = "redir-host"
	call("StartCore", p)
	var record func(mihomo.Log) error
	select {
	case record = <-k.subscribed:
	case <-time.After(time.Second):
		t.Fatal("kernel log stream was not subscribed")
	}
	record(mihomo.Log{Level: "info", Message: "before hidden"})
	record(mihomo.Log{Level: "debug", Message: "[DNS] old.example --> [1.1.1.1]"})
	before := call("Logs", object{"after": 0})
	first := before["entries"].([]logEntry)
	if len(first) != 1 || first[0].Message != "before ***" {
		t.Fatal(before)
	}
	dns := object{"name": "old.example"}
	k.reloadErr = errors.New("rejected")
	if _, fault := invoke(t, s, client, "StartCore", p); fault != coreFailed || call("DNSSeen", dns)["seen"] != true {
		t.Fatal("rejected reload lost DNS history", fault)
	}
	k.reloadErr = nil
	p["allocations"].([]object)[0]["node"].(object)["credential"] = object{"password": "rotated"}
	call("StartCore", p)
	if call("DNSSeen", dns)["seen"] != false {
		t.Fatal("successful reload retained old DNS history")
	}
	record(mihomo.Log{Level: "info", Message: "after rotated"})
	page := call("Logs", object{"after": before["next"]})
	after := page["entries"].([]logEntry)
	if len(after) != 1 || after[0].Seq != first[0].Seq+1 || after[0].Message != "after ***" {
		t.Fatalf("reading from pre-reload cursor %v: %v", before["next"], page)
	}
	all := call("Logs", object{"after": 0})["entries"].([]logEntry)
	if !slices.Equal(all, []logEntry{first[0], after[0]}) {
		t.Fatalf("incomplete kernel history: %v", all)
	}
}

func TestOperationsAndOwnerTransfer(t *testing.T) {
	s, n, k := fixture()
	a, b := new(peer), new(peer)
	if _, f := invoke(t, s, a, "Traffic", nil); f != unavailable {
		t.Fatal(f)
	}
	for _, port := range []int{0, 443, 8443} {
		p := testParams()
		if port != 0 {
			p["probe_port"] = port
		}
		result, f := invoke(t, s, a, "StartCore", p)
		if f != nil || !result.(object)["resolver_in_tunnel"].(bool) || !slices.Equal(n.dns, []uint32{1001, 992}) {
			t.Fatal(result, f, n.dns)
		}
		if _, f := invoke(t, s, b, "Delay", object{"allocation_id": allocID, "timeout_ms": 500}); f != nil {
			t.Fatal(f)
		}
		want := "https://example.org/"
		if port == 8443 {
			want = "https://example.org:8443/"
		}
		if k.url != want {
			t.Fatal(k.url)
		}
	}
	if _, f := invoke(t, s, b, "Select", object{"allocation_id": allocID}); f != nil || k.selection != allocID {
		t.Fatal(f)
	}
	if _, f := invoke(t, s, b, "Select", object{"allocation_id": "00000000-0000-4000-8000-000000000099"}); f != bad {
		t.Fatal(f)
	}
	for _, op := range []string{"Connections", "Traffic", "CloseConnections"} {
		if _, f := invoke(t, s, b, op, nil); f != nil {
			t.Fatal(op, f)
		}
	}
	if _, f := invoke(t, s, b, "CloseConnections", object{"id": allocID}); f != nil || k.closed != allocID {
		t.Fatal(f)
	}
	if _, f := invoke(t, s, b, "ApplyPolicy", object{"strict": true}); f != unavailable {
		t.Fatal(f)
	}
	k.reloadErr = errors.New("bad config")
	if _, f := invoke(t, s, b, "StartCore", testParams()); f != coreFailed || s.owner.Load() != a {
		t.Fatal(f)
	}
	k.reloadErr = nil
	if _, f := invoke(t, s, b, "StartCore", testParams()); f != nil {
		t.Fatal(f)
	}
	s.disconnect(a)
	if k.stopped.Load() != 0 {
		t.Fatal("previous owner stopped new session")
	}
	k.exit()
	if k.stopped.Load() != 1 || n.restored.Load() == 0 || s.status.Load().(object)["state"] != "failed" {
		t.Fatal("exit cleanup")
	}
	if _, f := invoke(t, s, b, "RestoreNetwork", nil); f != nil || s.status.Load().(object)["state"] != "idle" {
		t.Fatal(f)
	}
}

type pipeListener struct {
	ch   chan net.Conn
	done chan struct{}
	once sync.Once
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l *pipeListener) Close() error   { l.once.Do(func() { close(l.done) }); return nil }
func (l *pipeListener) Addr() net.Addr { return nil }
func (l *pipeListener) dial(t *testing.T) net.Conn {
	t.Helper()
	a, b := net.Pipe()
	b.SetDeadline(time.Now().Add(3 * time.Second))
	l.ch <- a
	t.Cleanup(func() { b.Close() })
	return b
}
func exchange(t *testing.T, c net.Conn, data []byte) response {
	t.Helper()
	if _, e := c.Write(data); e != nil {
		t.Fatal(e)
	}
	var r response
	if e := json.NewDecoder(c).Decode(&r); e != nil {
		t.Fatal(e)
	}
	return r
}
func TestAcceptFramingLifetime(t *testing.T) {
	s, n, k := fixture()
	l := &pipeListener{ch: make(chan net.Conn), done: make(chan struct{})}
	var uid atomic.Uint32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- (server{s, func(net.Conn) (uint32, error) { return uid.Load(), nil }, 80 * time.Millisecond, time.Second}).serve(ctx, l)
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	closed := func(c net.Conn) {
		t.Helper()
		if _, err := c.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("expected close at accept, got %v", err)
		}
	}
	for _, id := range []uint32{0, 1002} {
		uid.Store(id)
		closed(l.dial(t))
	}
	uid.Store(1001)
	var clients []net.Conn
	for range 4 {
		c := l.dial(t)
		clients = append(clients, c)
		if r := exchange(t, c, frame("Status", nil)); !r.OK {
			t.Fatal(r)
		}
	}
	closed(l.dial(t))
	r := exchange(t, clients[0], frame("StartCore", testParams()))
	if !r.OK {
		t.Fatal(r)
	}
	clients[0].Close()
	deadline := time.Now().Add(time.Second)
	for n.restored.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if k.stopped.Load() != 1 || n.restored.Load() != 1 {
		t.Fatal("owner EOF did not clean up")
	}
	if r := exchange(t, clients[1], []byte(`{"id":"slow","op":`)); r.ID != "slow" || r.Error.Code != "bad_request" {
		t.Fatal(r)
	}
	closed(clients[1])
	over := append([]byte(`{"id":"huge","x":"`), bytes.Repeat([]byte("a"), maxFrame)...)
	go func() { _, _ = clients[2].Write(over) }()
	var resp response
	if e := json.NewDecoder(clients[2]).Decode(&resp); e != nil || resp.ID != "huge" || resp.Error.Code != "bad_request" {
		t.Fatal(resp, e)
	}
	closed(clients[2])
	if r := exchange(t, clients[3], frame("Status", object{"unknown": true})); r.Error.Code != "bad_request" {
		t.Fatal(r)
	}
	closed(clients[3])
}
func TestRateAndMutationGate(t *testing.T) {
	s, _, _ := fixture()
	now := time.Now()
	for op, max := range limits {
		for range max {
			if !s.allow(op, now) {
				t.Fatal(op)
			}
		}
		if s.allow(op, now.Add(59*time.Second)) || !s.allow(op, now.Add(time.Minute)) {
			t.Fatal(op)
		}
	}
	s.life.Lock()
	defer s.life.Unlock()
	for _, op := range []string{"StartCore", "RestoreNetwork", "StopCore", "ApplyPolicy"} {
		if _, f := s.call(context.Background(), new(peer), request{op: op}); f != busy {
			t.Fatal(op, f)
		}
	}
	if _, f := s.call(context.Background(), nil, request{op: "Status"}); f != nil {
		t.Fatal(f)
	}
}
func TestTelemetryBoundsAndRedaction(t *testing.T) {
	a := mihomo.Allocation{Node: mihomo.Node{Credential: mihomo.Credential{UUID: "credential-uuid", Username: "user", Password: "user-password"}, Transport: mihomo.Transport{RealityPublicKey: "pubkey", RealityShortID: "shortid"}}}
	logs := telemetry{secrets: redactor([]mihomo.Allocation{a})}
	for i := range 257 {
		logs.record(mihomo.Log{Level: "debug", Message: fmt.Sprintf("[DNS] cache hit Name%d.Example. --> [1.1.1.1], expire at now", i)})
	}
	logs.record(mihomo.Log{Level: "debug", Message: "[DNS] resolve missing.example A from udp://1.1.1.1"})
	if logs.seen("name0.example") || !logs.seen("NAME256.EXAMPLE.") || logs.seen("missing.example") || len(logs.logs) != 0 {
		t.Fatal("DNS history")
	}
	for range 2010 {
		logs.record(mihomo.Log{Level: "warning", Message: "user-password user pubkey credential-uuid shortid " + strings.Repeat("界", 1002)})
	}
	m := logs.readLogs("0")
	aLogs := m["entries"].([]logEntry)
	if len(logs.logs) != 2000 || len(aLogs) != 200 || aLogs[0].Seq != 11 || aLogs[199].Seq != 210 || len([]rune(aLogs[0].Message)) != 1000 || !strings.HasPrefix(aLogs[0].Message, "*** *** *** *** *** ") {
		t.Fatal("log history or redaction")
	}
	empty := logs.readLogs("1000000")
	if len(empty["entries"].([]logEntry)) != 0 || empty["next"] != json.Number("1000000") {
		t.Fatal(empty)
	}
}
func TestResponseLimit(t *testing.T) {
	var rows []object
	for range 1000 {
		rows = append(rows, object{"rule_payload": strings.Repeat("\x01", 300)})
	}
	b := encode(response{ID: "q", OK: true, Result: object{"connections": rows}})
	if len(b) > maxFrame || !json.Valid(b) {
		t.Fatal(len(b))
	}
	var result struct {
		Result struct{ Connections []object }
	}
	_ = json.Unmarshal(b, &result)
	if len(result.Result.Connections) == 0 || len(result.Result.Connections) == 1000 {
		t.Fatal("lost connection page")
	}
}
func TestRuleOwnership(t *testing.T) {
	for p := uint32(9040); p <= 9053; p++ {
		if ownedRule(p, false) != (p >= 9041 && p <= 9052) || ownedRule(p, true) != (p == 9041) {
			t.Fatalf("unexpected ownership for priority %d", p)
		}
	}
}
func TestResolverDecision(t *testing.T) {
	base := "root:x:0:0::/root:/bin/bash\naccount:x:1001:1001::/home/account:/bin/bash\nservice:x:1002:1002::/:/usr/sbin/nologin\n"
	if !soleUser(strings.NewReader(base), 1001) || soleUser(strings.NewReader(base+"other:x:59999:0::/:/bin/sh\n"), 1001) || soleUser(strings.NewReader(base), 1002) {
		t.Fatal("resolver included for wrong users")
	}
}
