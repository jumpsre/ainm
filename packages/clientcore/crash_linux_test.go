//go:build stack && linux

package clientcore

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/tests/e2e/client/stackfix"
	"golang.org/x/sys/unix"
)

type markerDigest struct {
	Size   int
	Digest [32]byte
}
type crashRecord struct {
	Markers []markerDigest
	PID     int
	Path    string
	Proxy   port.LocalProxy
}

func TestStackCrashRecovery(t *testing.T) {
	if dir := os.Getenv("CC2_CRASH_DIR"); dir != "" {
		s := stackStart(t, "u8")
		must(t, s.c.Connect(t.Context(), ""))
		pid, path := activeFile(t, s.c)
		record := crashRecord{PID: pid, Path: path, Proxy: *s.c.Snapshot().LocalProxy}
		for _, marker := range s.secretMarkers() {
			if marker != "" {
				record.Markers = append(record.Markers, markerDigest{len(marker), sha256.Sum256([]byte(marker))})
			}
		}
		raw, e := json.Marshal(record)
		must(t, e)
		marker := filepath.Join(dir, "started")
		must(t, os.WriteFile(marker+".tmp", raw, 0600))
		must(t, os.Rename(marker+".tmp", marker))
		<-t.Context().Done()
		return
	}
	// The subprocess owns u8 and is killed only after a live journal entry
	// and a usable connection have been observed.
	f := stackfix.Load(t)
	o := options(t)
	o.Kernel = port.Kernel{Path: f.Kernel.Path, SHA256: f.Kernel.SHA256}
	child := exec.Command(os.Args[0], "-test.v", "-test.run=^TestStackCrashRecovery$")
	child.Env = append(os.Environ(), "CC2_CRASH_DIR="+o.DataDir)
	var output bytes.Buffer
	child.Stdout = &output
	child.Stderr = &output
	must(t, child.Start())
	done := make(chan error, 1)
	go func() { done <- child.Wait(); close(done) }()
	defer func() { child.Process.Kill(); <-done }()
	var record crashRecord
	deadline := time.After(2 * time.Minute)
	for record.PID == 0 {
		select {
		case <-done:
			t.Fatal("subprocess exited before it connected")
		case <-deadline:
			t.Fatal("subprocess never connected")
		case <-time.After(50 * time.Millisecond):
		}
		raw, e := os.ReadFile(filepath.Join(o.DataDir, "started"))
		if os.IsNotExist(e) {
			continue
		}
		must(t, e)
		must(t, json.Unmarshal(raw, &record))
	}
	_, e := New(o)
	if !errors.Is(e, port.ErrInvalidState) {
		t.Fatal("second process acquired directory")
	}
	fd, e := unix.PidfdOpen(record.PID, 0)
	must(t, e)
	defer unix.Close(fd)
	must(t, child.Process.Kill())
	<-done
	// Only digests cross the process boundary. Never print captured output
	// or a matching password, token, device key or proxy credential.
	for _, m := range record.Markers {
		raw := output.Bytes()
		for i := 0; i+m.Size <= len(raw); i++ {
			if sha256.Sum256(raw[i:i+m.Size]) == m.Digest {
				t.Fatal("secret sentinel in test process output")
			}
		}
	}
	// Recover as the first action in the new process using this data directory.
	c, e := New(o)
	must(t, e)
	defer c.Close()
	assertStopped(t, &record.Proxy, record.Path)
	n, e := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 0)
	must(t, e)
	if n != 1 {
		t.Fatal("recorded kernel process survived recovery")
	}
}
