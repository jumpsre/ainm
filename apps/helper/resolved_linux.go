package main

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// A synthetic destination for Mihomo's any:53 hijack, never an upstream.
// Check the actual route after installing 9041, including on reload.
const tunnelDNS = "198.18.0.2"

type resolvedLink struct {
	run        func(context.Context, string, ...string) (string, error)
	configured bool
}

func runDNSCommand(ctx context.Context, path string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, path, args...).Output()
	return strings.TrimSpace(string(out)), err
}

func (l *resolvedLink) LinkDNS(ctx context.Context, uid *uint32) error {
	if uid == nil && !l.configured {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// NameHasOwner does not activate a stopped resolver. A failed probe
	// cannot establish absence and must not silently downgrade protection.
	owner, err := l.run(ctx, "/usr/bin/busctl", "--system", "call", "org.freedesktop.DBus",
		"/org/freedesktop/DBus", "org.freedesktop.DBus", "NameHasOwner", "s", "org.freedesktop.resolve1")
	if err != nil {
		return err
	}
	switch owner {
	case "b false":
		l.configured = false
		return nil
	case "b true":
	default:
		return errors.New("unknown resolver state")
	}
	ctl := func(args ...string) error {
		_, err := l.run(ctx, "/usr/bin/resolvectl", args...)
		return err
	}
	if uid == nil {
		// A reload can retain the link while switching to multi-user mode.
		if err := ctl("revert", "ainm0"); err != nil {
			return err
		}
		l.configured = false
		return nil
	}
	for _, proto := range []string{"udp", "tcp"} {
		out, err := l.run(ctx, "/usr/sbin/ip", "-j", "-4", "route", "get", tunnelDNS,
			"uid", strconv.FormatUint(uint64(*uid), 10), "ipproto", proto, "dport", "53")
		if err != nil {
			return err
		}
		var routes []struct{ Dev, Type, PrefSrc string }
		if json.Unmarshal([]byte(out), &routes) != nil || len(routes) != 1 || routes[0].Dev != "ainm0" ||
			routes[0].PrefSrc == tunnelDNS ||
			(routes[0].Type != "" && routes[0].Type != "unicast") {
			return errors.New("DNS destination is not routed through ainm0")
		}
	}
	// Even a timed-out first call may have changed link state. Rollback to
	// a previous multi-user session must revert any partial configuration.
	l.configured = true
	if err := ctl("dns", "ainm0", tunnelDNS); err != nil {
		return err
	}
	if err := ctl("domain", "ainm0", "~."); err != nil {
		return err
	}
	return ctl("default-route", "ainm0", "yes")
}
