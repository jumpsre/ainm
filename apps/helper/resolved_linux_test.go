package main

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
)

var resolvedCalls = []string{
	"/usr/bin/busctl --system call org.freedesktop.DBus /org/freedesktop/DBus org.freedesktop.DBus NameHasOwner s org.freedesktop.resolve1",
	"/usr/sbin/ip -j -4 route get 198.18.0.2 uid 992 ipproto udp dport 53",
	"/usr/sbin/ip -j -4 route get 198.18.0.2 uid 992 ipproto tcp dport 53",
	"/usr/bin/resolvectl dns ainm0 198.18.0.2",
	"/usr/bin/resolvectl domain ainm0 ~.",
	"/usr/bin/resolvectl default-route ainm0 yes",
}

func recordResolved(t *testing.T, n *fakeNetwork, fail string) *[]string {
	t.Helper()
	var calls []string
	n.run = func(ctx context.Context, path string, args ...string) (string, error) {
		if _, ok := ctx.Deadline(); !ok || len(n.dns) == 0 {
			t.Fatal("unbounded command or missing DNS rules")
		}
		cmd := path + " " + strings.Join(args, " ")
		calls = append(calls, cmd)
		if cmd == fail {
			return "", errors.New("command failed")
		}
		switch path {
		case "/usr/bin/busctl":
			return "b true", nil
		case "/usr/sbin/ip":
			return `[{"dev":"ainm0","prefsrc":"198.18.0.1"}]`, nil
		}
		return "", nil
	}
	return &calls
}

func TestResolvedLifecycle(t *testing.T) {
	for _, op := range []string{"StopCore", "disconnect", "exit", "RestoreNetwork", "restore"} {
		t.Run(op, func(t *testing.T) {
			s, n, k := fixture()
			calls := recordResolved(t, n, "")
			owner := new(peer)
			if _, f := invoke(t, s, owner, "StartCore", testParams()); f != nil || !n.configured || !slices.Equal(*calls, resolvedCalls) {
				t.Fatal(f, *calls)
			}
			switch op {
			case "disconnect":
				s.disconnect(owner)
			case "exit":
				k.exit()
			case "restore":
				// Model a dead service with a surviving link. Offline recovery
				// must work independently of the service session.
				s.current.cancel()
				inst, _ := tempInstall(t)
				inst.recovery = func() error { return recoverState(inst.path("var/lib/ainm"), n) }
				if err := inst.offline(false); err != nil {
					t.Fatal(err)
				}
			default:
				if _, f := invoke(t, s, owner, op, nil); f != nil {
					t.Fatal(f)
				}
			}
			if n.configured || n.restored.Load() != 1 {
				t.Fatal("link state survived cleanup")
			}
		})
	}
}

func TestResolvedFailures(t *testing.T) {
	for _, fail := range resolvedCalls {
		t.Run(fail, func(t *testing.T) {
			s, n, k := fixture()
			recordResolved(t, n, fail)
			if _, f := invoke(t, s, new(peer), "StartCore", testParams()); f != coreFailed || n.configured || n.restored.Load() != 1 || k.stopped.Load() != 1 || s.current != nil || s.status.Load().(object)["state"] != "failed" {
				t.Fatal("incomplete rollback", f)
			}
		})
	}
	for _, route := range []string{`[{"dev":"ainm0","prefsrc":"198.18.0.2"}]`, `[{"dev":"eth0"}]`, `[{"dev":"lo","type":"local"}]`, `[{"dev":"ainm0","type":"local"}]`, `[]`, `invalid`} {
		s, n, _ := fixture()
		n.run = func(_ context.Context, path string, _ ...string) (string, error) {
			if path == "/usr/bin/busctl" {
				return "b true", nil
			}
			if path != "/usr/sbin/ip" {
				t.Fatal(path)
			}
			return route, nil
		}
		if _, f := invoke(t, s, new(peer), "StartCore", testParams()); f != coreFailed {
			t.Fatal(route, f)
		}
	}
}

func TestResolvedReload(t *testing.T) {
	s, n, k := fixture()
	owner := new(peer)
	defer s.disconnect(owner)
	single := s.resolver
	s.resolver = func(uint32) *uint32 { return nil }
	calls := recordResolved(t, n, "")
	start := func(want bool) {
		t.Helper()
		r, f := invoke(t, s, owner, "StartCore", testParams())
		if f != nil || r.(object)["resolver_in_tunnel"] != want {
			t.Fatal(r, f)
		}
	}
	start(false)
	if len(*calls) != 0 || !slices.Equal(n.dns, []uint32{1001}) {
		t.Fatal(*calls, n.dns)
	}
	// A rejected reload can recreate the link even without a resolver UID.
	n.dns = nil
	k.reloadErr = errors.New("controller rolled back")
	if _, f := invoke(t, s, owner, "StartCore", testParams()); f != coreFailed {
		t.Fatal(f)
	}
	k.reloadErr = nil
	if len(*calls) != 0 || !slices.Equal(n.dns, []uint32{1001}) {
		t.Fatal(*calls, n.dns)
	}
	s.resolver = single
	calls = recordResolved(t, n, resolvedCalls[4])
	if _, f := invoke(t, s, owner, "StartCore", testParams()); f != coreFailed || n.configured || s.current == nil || (*calls)[len(*calls)-1] != "/usr/bin/resolvectl revert ainm0" {
		t.Fatal(f, *calls)
	}
	calls = recordResolved(t, n, "")
	start(true)
	s.resolver = func(uint32) *uint32 { return nil }
	start(false)
	if n.configured || !slices.Equal(*calls, append(slices.Clone(resolvedCalls), resolvedCalls[0], "/usr/bin/resolvectl revert ainm0")) {
		t.Fatal(*calls)
	}
	s.resolver = single
	n.run = func(_ context.Context, path string, _ ...string) (string, error) {
		if path != "/usr/bin/busctl" {
			t.Fatal(path)
		}
		return "b false", nil
	}
	start(true)
	if n.configured || !slices.Equal(n.dns, []uint32{1001, 992}) {
		t.Fatal(n.dns)
	}
}

func TestResolvedKernelRollback(t *testing.T) {
	s, n, k := fixture()
	owner := new(peer)
	recordResolved(t, n, "")
	if _, f := invoke(t, s, owner, "StartCore", testParams()); f != nil {
		t.Fatal(f)
	}
	k.reloadErr = errors.New("controller rolled back")
	calls := recordResolved(t, n, "")
	if _, f := invoke(t, s, owner, "StartCore", testParams()); f != coreFailed || !slices.Equal(*calls, resolvedCalls) || s.current == nil {
		t.Fatal(f, *calls)
	}
	recordResolved(t, n, resolvedCalls[3])
	if _, f := invoke(t, s, owner, "StartCore", testParams()); f != coreFailed || s.current != nil || n.configured || k.stopped.Load() != 1 {
		t.Fatal(f)
	}
}

func TestOrphanLinkRevertOnDeleteFailure(t *testing.T) {
	n := new(fakeNetwork)
	n.dns = []uint32{1001, 992}
	calls := recordResolved(t, n, "")
	failed := errors.New("link deletion failed")
	err := n.restoreLink([]net.Interface{{Name: "eth0"}, {Name: "ainm0"}}, func(args ...string) error {
		if strings.Join(args, " ") != "link del dev ainm0" {
			t.Fatal(args)
		}
		return failed
	})
	if !errors.Is(err, failed) || !slices.Equal(*calls, []string{resolvedCalls[0], "/usr/bin/resolvectl revert ainm0"}) {
		t.Fatal(err, *calls)
	}
}
