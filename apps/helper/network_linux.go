package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"net"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

type network interface {
	Ready(context.Context) error
	DNS([]uint32) error
	LinkDNS(context.Context, *uint32) error
	Restore() error
}
type linuxNetwork struct{ resolvedLink }

func ip(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, e := exec.CommandContext(ctx, "/usr/sbin/ip", args...).CombinedOutput()
	if e != nil {
		return fmt.Errorf("ip %v: %w (%s)", args, e, bytes.TrimSpace(out))
	}
	return nil
}
func (linuxNetwork) Ready(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		link, err := net.InterfaceByName("ainm0")
		if err == nil && link.Flags&net.FlagUp != 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

const dnsTable = 2041

func (linuxNetwork) DNS(uids []uint32) error {
	return configureDNS(uids, deleteRules, ip)
}

func configureDNS(uids []uint32, clearRules func(string, bool) error, run func(...string) error) error {
	// Mihomo excludes private resolvers from 2042. Replace in place on
	// reload, since ainm0 may have been recreated or may still be live.
	table := strconv.Itoa(dnsTable)
	for _, family := range []string{"-4", "-6"} {
		if err := run(family, "route", "replace", "default", "dev", "ainm0", "table", table); err != nil {
			return err
		}
	}
	for _, family := range []string{"-4", "-6"} {
		if err := clearRules(family, true); err != nil {
			return err
		}
		for _, uid := range uids {
			u := strconv.FormatUint(uint64(uid), 10)
			for _, proto := range []string{"udp", "tcp"} {
				if err := run(family, "rule", "add", "pref", "9041", "uidrange", u+"-"+u, "ipproto", proto, "dport", "53", "table", table); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// The whole range is reserved for TUN. DNS refresh must leave the
// running kernel's rules at 9042 through 9052 alone.
func ownedRule(priority uint32, dnsOnly bool) bool {
	return priority == 9041 || (!dnsOnly && priority >= 9042 && priority <= 9052)
}

func deleteRules(family string, dnsOnly bool) error {
	return removeRules(family, dnsOnly, syscall.NetlinkRIB, deleteRule)
}

func removeRules(family string, dnsOnly bool, dump func(int, int) ([]byte, error), remove func([]byte) error) error {
	af := unix.AF_INET
	if family == "-6" {
		af = unix.AF_INET6
	}
	data, err := dump(unix.RTM_GETRULE, af)
	if err != nil {
		return err
	}
	msgs, err := syscall.ParseNetlinkMessage(data)
	if err != nil {
		return err
	}
	var errs error
	for _, msg := range msgs {
		if msg.Header.Flags&unix.NLM_F_DUMP_INTR != 0 {
			return errors.New("interrupted rule dump")
		}
		if msg.Header.Type != unix.RTM_NEWRULE {
			continue
		}
		if len(msg.Data) < 12 || int(msg.Data[0]) != af {
			continue
		}
		var priority uint32
		// fib_rule_hdr and rtmsg have the same twelve-byte layout before attributes.
		attrsMsg := msg
		attrsMsg.Header.Type = unix.RTM_NEWROUTE
		attrs, err := syscall.ParseNetlinkRouteAttr(&attrsMsg)
		if err != nil {
			return err
		}
		for _, a := range attrs {
			if a.Attr.Type == unix.FRA_PRIORITY {
				if len(a.Value) < 4 {
					return errors.New("short rule attribute")
				}
				priority = binary.NativeEndian.Uint32(a.Value)
			}
		}
		if ownedRule(priority, dnsOnly) {
			// Replay every matching rule, including duplicates at the same priority.
			errs = errors.Join(errs, remove(msg.Data))
		}
	}
	return errs
}
func deleteRule(payload []byte) error {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 3}); err != nil {
		return err
	}
	buf := make([]byte, unix.NLMSG_HDRLEN)
	buf = append(buf, payload...)
	binary.NativeEndian.PutUint32(buf, uint32(len(buf)))
	binary.NativeEndian.PutUint16(buf[4:], unix.RTM_DELRULE)
	binary.NativeEndian.PutUint16(buf[6:], unix.NLM_F_REQUEST|unix.NLM_F_ACK)
	binary.NativeEndian.PutUint32(buf[8:], 1)
	if err := unix.Sendto(fd, buf, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	var ack [4096]byte
	n, from, err := unix.Recvfrom(fd, ack[:], 0)
	if err != nil {
		return err
	}
	sa, ok := from.(*unix.SockaddrNetlink)
	if !ok || sa.Pid != 0 || n < 20 || binary.NativeEndian.Uint16(ack[4:]) != unix.NLMSG_ERROR || binary.NativeEndian.Uint32(ack[8:]) != 1 {
		return errors.New("invalid rule acknowledgement")
	}
	code := int32(binary.NativeEndian.Uint32(ack[16:]))
	if code != 0 && syscall.Errno(-code) != unix.ENOENT {
		return syscall.Errno(-code)
	}
	return nil
}

// resolved drops per-link state on RTM_DELLINK. After a crash we may
// have no in-memory state, so also attempt revert if deletion fails.
func (n *resolvedLink) restoreLink(links []net.Interface, remove func(...string) error) error {
	for _, link := range links {
		if link.Name == "ainm0" {
			if err := remove("link", "del", "dev", "ainm0"); err != nil {
				n.configured = true
				return errors.Join(err, n.LinkDNS(context.Background(), nil))
			}
		}
	}
	n.configured = false
	return nil
}

func (n *linuxNetwork) Restore() error {
	links, errs := net.Interfaces()
	if errs == nil {
		errs = n.restoreLink(links, ip)
	}
	for _, fam := range []string{"-4", "-6"} {
		errs = errors.Join(errs, deleteRules(fam, false))
		errs = errors.Join(errs, flushRoutes(fam, syscall.NetlinkRIB, ip))
	}
	return errs
}

// Dump all routes once per family. A missing table is already clean.
func flushRoutes(family string, dump func(int, int) ([]byte, error), run func(...string) error) error {
	af := unix.AF_INET
	if family == "-6" {
		af = unix.AF_INET6
	}
	data, err := dump(unix.RTM_GETROUTE, af)
	if err != nil {
		return err
	}
	present := make(map[uint32]bool)
	msgs, err := syscall.ParseNetlinkMessage(data)
	if err != nil {
		return err
	}
	for _, msg := range msgs {
		if msg.Header.Flags&unix.NLM_F_DUMP_INTR != 0 {
			return errors.New("interrupted route dump")
		}
		if msg.Header.Type != unix.RTM_NEWROUTE {
			continue
		}
		attrs, e := syscall.ParseNetlinkRouteAttr(&msg)
		if e != nil {
			return e
		}
		for _, a := range attrs {
			if a.Attr.Type == unix.RTA_TABLE && len(a.Value) >= 4 {
				present[binary.NativeEndian.Uint32(a.Value)] = true
			}
		}
	}
	for _, table := range []uint32{dnsTable, 2042} {
		if present[table] {
			err = errors.Join(err, run(family, "route", "flush", "table", strconv.Itoa(int(table))))
		}
	}
	return err
}
