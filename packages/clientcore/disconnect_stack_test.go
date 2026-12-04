//go:build stack

package clientcore

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// Uses an offline bundle and loopback listeners, with no stack fixture users.
func TestDisconnectAndCloseFromConnected(t *testing.T) {
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ip":"192.0.2.11"}`)
	}))
	defer probe.Close()
	tlsProbe := httptest.NewTLSServer(http.NotFoundHandler())
	defer tlsProbe.Close()
	node := localNode(t, probe, tlsProbe)
	defer node.Close()
	opts := offlineOptions(t, testKernel(t), node.URL, probe.URL)
	v, err := New(opts)
	must(t, err)
	defer v.Close()
	c := v.(*core)
	connect := func() (*port.LocalProxy, string) {
		t.Helper()
		must(t, c.Connect(t.Context(), "chosen"))
		s := c.Snapshot()
		if s.Connection.State != port.StateConnected || s.LocalProxy == nil {
			t.Fatalf("expected connected with a local proxy, got state %s, proxy %v", s.Connection.State, s.LocalProxy)
		}
		_, path := activeFile(t, c)
		return s.LocalProxy, path
	}

	proxy, path := connect()
	done := make(chan error, 1)
	func() {
		c.control.Lock()
		defer c.control.Unlock()
		go func() { done <- c.Disconnect(t.Context()) }()
		waitSnapshot(t, c, 5*time.Second, func(s port.Snapshot) bool {
			return s.Connection.State == port.StateDisconnecting
		})
	}()
	must(t, <-done)
	s := c.Snapshot()
	if s.Connection.State != port.StateDisconnected || s.Connection.Problem != nil || s.Connection.AllocationID != "" || s.LocalProxy != nil {
		t.Fatalf("unexpected snapshot after Disconnect: connection %+v, proxy %v", s.Connection, s.LocalProxy)
	}
	assertStopped(t, proxy, path)
	var rows int
	must(t, c.store.QueryRow("SELECT COUNT(*) FROM system_changes WHERE id=1").Scan(&rows))
	if rows != 0 {
		t.Fatal("Disconnect left a kernel record in system_changes")
	}

	proxy, path = connect()
	probe.Close()
	node.Close()
	delay, err := c.MeasureDelay(t.Context(), "chosen")
	must(t, err)
	recorded := c.Snapshot().Config.Allocations[0].Delay
	if delay != 0 || recorded == nil || recorded.OK || recorded.Value != 0 {
		t.Fatalf("refused delay measurement returned %v, recorded %+v", delay, recorded)
	}

	if state := c.Snapshot().Connection.State; state != port.StateConnected {
		t.Fatalf("expected connected before Close, got %s", state)
	}
	must(t, c.Close())
	assertStopped(t, proxy, path)
	entries, err := os.ReadDir(opts.DataDir)
	must(t, err)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "clientcore-run-") {
			t.Fatalf("Close left %s in DataDir", entry.Name())
		}
	}
	s = c.Snapshot()
	if s.Connection.State != port.StateDisconnected || s.LocalProxy != nil {
		t.Fatalf("unexpected snapshot after Close: state %s, proxy %v", s.Connection.State, s.LocalProxy)
	}
}
