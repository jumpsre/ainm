//go:build !helper

package main

import (
	"context"
	"errors"
	"testing"
)

// Ordinary tests fail closed even if a future fixture accidentally constructs
// the production installation. Privileged test binaries use the real adapters.
func init() {
	hostNetwork = func() network { panic("real netlink in a nonprivileged test") }
	hostSystemctl = func(...string) error { panic("real systemctl in a nonprivileged test") }
}
func TestHostAdaptersDisabled(t *testing.T) {
	for name, fn := range map[string]func(){"netlink": func() { systemInstallation().recovery() }, "systemd": func() { systemInstallation().systemctl("daemon-reload") }} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("host adapter enabled")
				}
			}()
			fn()
		})
	}
}
func TestDevKernel(t *testing.T) {
	s, n, _ := fixture()
	s.launch = launcher(t.TempDir(), packagedKernel)
	if _, _, e := packagedKernel(t.TempDir()); !errors.Is(e, errNoKernel) {
		t.Fatal(e)
	}
	r, e := parseRequest(frame("StartCore", testParams()))
	if e != nil {
		t.Fatal(e)
	}
	if _, f := s.call(context.Background(), new(peer), r); f != unavailable || n.restored.Load() != 0 {
		t.Fatal(f)
	}
}
