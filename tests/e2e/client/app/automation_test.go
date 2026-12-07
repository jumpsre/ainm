//go:build stack && e2e

package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// program is the desktop program (AINM_DESKTOP_BIN, built by stack.py with
// -tags stack,e2e) running with this test's data directory, driven through
// MyGo's automation plugin (docs/plugins/automation.md of MyGo: JSON
// requests, one per line, on a Unix socket).
type program struct {
	t      *testing.T
	cmd    *exec.Cmd
	done   chan struct{}
	err    error
	log    string
	conn   net.Conn
	reader *bufio.Reader
	id     int
	once   sync.Once
}

// start runs the program with its data directory, export path and a fresh
// automation socket, and connects to the socket.
func start(t *testing.T, data, export string) *program {
	t.Helper()
	bin := os.Getenv("AINM_DESKTOP_BIN")
	if os.Getenv("AINM_DESKTOP_TEST") != "1" || bin == "" {
		t.Fatal("run through tests/e2e/client/stack.py --desktop: AINM_DESKTOP_TEST and AINM_DESKTOP_BIN are not set")
	}
	// A Unix socket's path is at most 108 bytes: a short name in TMPDIR.
	dir, err := os.MkdirTemp(os.Getenv("TMPDIR"), "s")
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "a")
	if len(socket) > 100 {
		t.Fatalf("automation socket path %q is %d bytes, over the limit of Unix sockets", socket, len(socket))
	}
	log := filepath.Join(t.TempDir(), "program.log")
	out, err := os.Create(log)
	if err != nil {
		t.Fatal(err)
	}
	p := &program{t: t, log: log, done: make(chan struct{})}
	p.cmd = exec.Command(bin)
	p.cmd.Env = append(os.Environ(), "MYGO_AUTOMATION="+socket, "AINM_DATA_DIR="+data, "AINM_EXPORT_PATH="+export)
	p.cmd.Stdout, p.cmd.Stderr = out, out
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		p.err = p.cmd.Wait()
		out.Close()
		close(p.done)
	}()
	// Whatever happens, the program does not outlive the test.
	t.Cleanup(func() {
		if p.running() {
			p.cmd.Process.Kill()
			<-p.done
		}
		os.RemoveAll(dir)
	})
	deadline := time.Now().Add(60 * time.Second)
	for {
		conn, err := net.Dial("unix", socket)
		if err == nil {
			p.conn, p.reader = conn, bufio.NewReader(conn)
			t.Cleanup(func() { conn.Close() })
			break
		}
		if !p.running() {
			t.Fatalf("the program ended before it listened: %v\n%s", p.err, p.output())
		}
		if time.Now().After(deadline) {
			t.Fatalf("the program did not listen on its automation socket: %v\n%s", err, p.output())
		}
		time.Sleep(200 * time.Millisecond)
	}
	return p
}

func (p *program) running() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

// output is the end of the program's log.
func (p *program) output() string {
	raw, _ := os.ReadFile(p.log)
	if len(raw) > 6000 {
		raw = raw[len(raw)-6000:]
	}
	return string(raw)
}

// terminate sends SIGTERM, as the session does at logout, and waits.
func (p *program) terminate() error {
	p.t.Helper()
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		p.t.Fatal(err)
	}
	select {
	case <-p.done:
		return p.err
	case <-time.After(45 * time.Second):
		p.cmd.Process.Kill()
		p.t.Fatalf("the program did not quit within 45 s of SIGTERM\n%s", p.output())
	}
	return nil
}

type autoError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// call sends one request and reads its answer.
func (p *program) call(method string, params map[string]any) (json.RawMessage, *autoError) {
	p.t.Helper()
	p.id++
	line, err := json.Marshal(map[string]any{"id": p.id, "method": method, "params": params})
	if err != nil {
		p.t.Fatal(err)
	}
	p.conn.SetDeadline(time.Now().Add(60 * time.Second))
	if _, err := p.conn.Write(append(line, '\n')); err != nil {
		p.t.Fatalf("automation %s: %v\n%s", method, err, p.output())
	}
	raw, err := p.reader.ReadBytes('\n')
	if err != nil {
		p.t.Fatalf("automation %s: %v\n%s", method, err, p.output())
	}
	var answer struct {
		ID     int             `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *autoError      `json:"error"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil || answer.ID != p.id {
		p.t.Fatalf("automation %s: bad answer %q: %v", method, raw, err)
	}
	return answer.Result, answer.Error
}

func (p *program) must(method string, params map[string]any) json.RawMessage {
	p.t.Helper()
	res, e := p.call(method, params)
	if e != nil {
		p.t.Fatalf("automation %s %v: %s: %s\n%s", method, params, e.Code, e.Message, dump(p.nodes()))
	}
	return res
}

// node is an element of the window's last frame, as assistive technology reads it.
type node struct {
	ID     string   `json:"id"`
	Parent string   `json:"parent"`
	Role   string   `json:"role"`
	Key    any      `json:"key"`
	Label  string   `json:"label"`
	Value  string   `json:"value"`
	States []string `json:"states"`
}

func (n node) key() string {
	if s, ok := n.Key.(string); ok {
		return s
	}
	return ""
}

func (n node) has(state string) bool {
	for _, s := range n.States {
		if s == state {
			return true
		}
	}
	return false
}

// nodes reads the window's elements; none while the window does not exist yet.
func (p *program) nodes() []node {
	p.t.Helper()
	res, e := p.call("tree", nil)
	if e != nil && e.Code == "no_window" {
		// A program just started has not made its window yet: no elements.
		return nil
	}
	if e != nil {
		p.t.Fatalf("automation tree: %s: %s\n%s", e.Code, e.Message, p.output())
	}
	var tree struct {
		Nodes []node `json:"nodes"`
	}
	if err := json.Unmarshal(res, &tree); err != nil {
		p.t.Fatal(err)
	}
	return tree.Nodes
}

func find(nodes []node, key string) (node, bool) {
	for _, n := range nodes {
		if n.key() == key {
			return n, true
		}
	}
	return node{}, false
}

// texts are the labels of every element, for finding what an untagged
// element says.
func texts(nodes []node) []string {
	var out []string
	for _, n := range nodes {
		if n.Label != "" {
			out = append(out, n.Label)
		}
	}
	return out
}

func anyLabel(nodes []node, want string) bool {
	for _, s := range texts(nodes) {
		if strings.Contains(s, want) {
			return true
		}
	}
	return false
}

// dump lists the elements for a failure message: role, key and label;
// text fields' values are left out (they may hold passwords).
func dump(nodes []node) string {
	var b strings.Builder
	for _, n := range nodes {
		fmt.Fprintf(&b, "  %s key=%q %q %v\n", n.Role, n.key(), n.Label, n.States)
	}
	return b.String()
}

// waitFor polls the tree until ok holds.
func (p *program) waitFor(what string, limit time.Duration, ok func([]node) bool) []node {
	p.t.Helper()
	deadline := time.Now().Add(limit)
	for {
		nodes := p.nodes()
		if ok(nodes) {
			return nodes
		}
		if !p.running() {
			p.t.Fatalf("waiting for %s: the program ended: %v\n%s", what, p.err, p.output())
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("waiting for %s: not within %s; the window shows:\n%s", what, limit, dump(nodes))
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// waitKey waits for an element with the key to be shown and enabled.
func (p *program) waitKey(key string, limit time.Duration) node {
	p.t.Helper()
	nodes := p.waitFor(key, limit, func(ns []node) bool {
		n, ok := find(ns, key)
		return ok && !n.has("disabled")
	})
	n, _ := find(nodes, key)
	return n
}

// settle waits for the window to draw what the last action changed.
// Content that keeps moving (a spinner) never settles: that is not an error.
func (p *program) settle() {
	p.t.Helper()
	if _, e := p.call("idle", map[string]any{"timeout": 3000}); e != nil && e.Code != "timeout" {
		p.t.Fatalf("automation idle: %s: %s", e.Code, e.Message)
	}
}

func (p *program) press(key string) {
	p.t.Helper()
	p.waitKey(key, 30*time.Second)
	p.must("act", map[string]any{"key": key, "action": "press"})
	p.settle()
}

func (p *program) pressNode(n node) {
	p.t.Helper()
	p.must("act", map[string]any{"id": n.ID, "action": "press"})
	p.settle()
}

func (p *program) fill(key, text string) {
	p.t.Helper()
	p.waitKey(key, 30*time.Second)
	p.must("act", map[string]any{"key": key, "action": "setValue", "text": text})
	p.settle()
}
