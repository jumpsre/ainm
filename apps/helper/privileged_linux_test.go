//go:build helper

package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"github.com/jumpsre/ainm/packages/mihomo"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// This binary doubles as the directly executed helper in a private netns,
// and as the installable executable in the separate systemd test. None of
// the fixture paths/arguments exist in the shipped helper.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "serve", "install", "uninstall", "restore":
			main()
			return
		case "netns-helper":
			if len(os.Args) != 5 || !hosted() {
				os.Exit(2)
			}
			i := systemInstallation()
			i.root = os.Args[2]
			if os.Getenv("HP_FAKE_RESOLVED") == "1" {
				hostNetwork = func() network {
					return &linuxNetwork{resolvedLink{run: fixtureDNSCommand(i.root)}}
				}
			}
			err := serveKernel(i, func(dir string) (string, string, error) {
				return filepath.Join(dir, "kernel-"+os.Args[4]), os.Args[4], nil
			})
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
	}
	os.Exit(m.Run())
}

// Only used on runners without systemd-resolved. The separate resolver
// process consumes the recorded settings and binds real upstream sockets.
func fixtureDNSCommand(root string) func(context.Context, string, ...string) (string, error) {
	return func(ctx context.Context, path string, args ...string) (string, error) {
		switch path {
		case "/usr/bin/busctl":
			return "b true", nil
		case "/usr/bin/resolvectl":
			return "", os.WriteFile(filepath.Join(root, "link-"+args[0]), []byte(strings.Join(args[1:], " ")), 0644)
		}
		return runDNSCommand(ctx, path, args...)
	}
}

func hosted() bool {
	return os.Geteuid() == 0 && os.Getenv("GITHUB_ACTIONS") == "true" && os.Getenv("RUNNER_ENVIRONMENT") == "github-hosted"
}

//go:embed testdata/privileged.py
var integration []byte

func privileged(t *testing.T, scenario string) {
	t.Helper()
	if !hosted() {
		t.Fatal("requires root on a disposable GitHub-hosted Linux runner")
	}
	dir, e := os.MkdirTemp("/tmp", "ainm-hp-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	if e = os.Chmod(dir, 0755); e != nil {
		t.Fatal(e)
	}
	script := filepath.Join(dir, "privileged.py")
	if e = os.WriteFile(script, integration, 0644); e != nil {
		t.Fatal(e)
	}
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	args := []string{script, scenario, dir, exe}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if scenario == "netns" {
		cache := os.Getenv("AINM_MIHOMO_CACHE")
		if cache == "" {
			if runner, e := user.Lookup(os.Getenv("SUDO_USER")); e == nil {
				p := filepath.Join(runner.HomeDir, ".cache", "ainm-test", "mihomo")
				if _, e = os.Stat(filepath.Join(p, mihomo.Version)); e == nil {
					cache = p
				}
			}
		}
		// Unpack always checks the release archive against the repository's pinned hash.
		bin, e := mihomo.Unpack(ctx, cache, dir)
		if e != nil {
			t.Fatal(e)
		}
		f, e := os.Open(bin)
		if e != nil {
			t.Fatal(e)
		}
		h := sha256.New()
		_, e = io.Copy(h, f)
		if e = errors.Join(e, f.Close()); e != nil {
			t.Fatal(e)
		}
		args = append(args, bin, fmt.Sprintf("%x", h.Sum(nil)))
	}
	command := append([]string{"python3"}, args...)
	if scenario == "netns" {
		command = append([]string{"unshare", "--mount", "--propagation", "private"}, command...)
	}
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}
func TestPrivilegedNetworkNamespace(t *testing.T)    { privileged(t, "netns") }
func TestPrivilegedSystemdInstallation(t *testing.T) { privileged(t, "systemd") }
