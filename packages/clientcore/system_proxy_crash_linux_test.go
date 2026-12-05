//go:build stack && linux

package clientcore

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"golang.org/x/sys/unix"
)

// The killed subprocess uses its own offline bundle, with no fixture user.
func TestSystemProxyCrash(t *testing.T) {
	f := proxyFixture(t)
	const marker = "AINM_PROXY_CRASH_DIRECTORY"
	if dir := os.Getenv(marker); dir != "" {
		o := proxyOptions(t, f)
		// Move the seeded database before opening the core. The parent owns
		// this directory and can recover it after SIGKILL.
		must(t, os.Rename(filepath.Join(o.DataDir, "client.sqlite"), filepath.Join(dir, "client.sqlite")))
		o.DataDir = dir
		c := openProxyCore(t, o)
		must(t, c.Connect(t.Context(), ""))
		verifyApplied(t, c)
		pid, path := activeFile(t, c)
		data, err := json.Marshal(crashRecord{PID: pid, Path: path, Proxy: *c.Snapshot().LocalProxy})
		must(t, err)
		must(t, os.WriteFile(filepath.Join(dir, "pending"), data, 0600))
		must(t, os.Rename(filepath.Join(dir, "pending"), filepath.Join(dir, "ready")))
		<-t.Context().Done()
		return
	}
	verify, _ := proxyBaseline(t)
	o := options(t)
	o.Kernel = port.Kernel{Path: f.Kernel.Path, SHA256: f.Kernel.SHA256}
	child := exec.Command(os.Args[0], "-test.run=^TestSystemProxyCrash$")
	child.Env = append(os.Environ(), marker+"="+o.DataDir)
	must(t, child.Start())
	done := make(chan struct{})
	go func() { _ = child.Wait(); close(done) }()
	t.Cleanup(func() {
		child.Process.Kill()
		<-done
		// Also clean up an interrupted child that failed before writing ready.
		c, err := New(o)
		if err != nil {
			t.Error(err)
			return
		}
		if err = c.Close(); err != nil {
			t.Error(err)
		}
	})
	var r crashRecord
	deadline := time.After(time.Minute)
	for r.PID == 0 {
		select {
		case <-deadline:
			t.Fatal("child did not connect")
		case <-done:
			t.Fatal("child exited before recording its connection")
		case <-time.After(50 * time.Millisecond):
		}
		data, err := os.ReadFile(filepath.Join(o.DataDir, "ready"))
		if os.IsNotExist(err) {
			continue
		}
		must(t, err)
		must(t, json.Unmarshal(data, &r))
	}
	fd, err := unix.PidfdOpen(r.PID, 0)
	must(t, err)
	defer unix.Close(fd)
	must(t, child.Process.Kill())
	<-done
	t.Setenv("XDG_CURRENT_DESKTOP", "xfce")
	c := openProxyCore(t, o)
	proxyStatus(t, c, port.SystemProxyOff, "")
	verify()
	assertStopped(t, &r.Proxy, r.Path)
	n, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 0)
	must(t, err)
	if n != 1 {
		t.Fatal("recorded kernel survived crash recovery")
	}
}
