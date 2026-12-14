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

// iproute2 installs fixed rules and flushes a single table. For deletion,
// replay each matching kernel rule, including its selectors: deleting by
// priority alone can remove a foreign rule sharing that priority.
type network interface {
	Ready(context.Context) error
	DNS([]uint32) error
	Restore() error
}
type linuxNetwork struct{}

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
func (linuxNetwork) DNS(uids []uint32) error {
	for _, family := range []string{"-4", "-6"} {
		if err := deleteRules(family, true); err != nil {
			return err
		}
		for _, uid := range uids {
			u := strconv.FormatUint(uint64(uid), 10)
			for _, proto := range []string{"udp", "tcp"} {
				if err := ip(family, "rule", "add", "pref", "9041", "uidrange", u+"-"+u, "ipproto", proto, "dport", "53", "table", "2042"); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
func ownedRule(priority, table uint32, iif, oif string, dnsOnly bool) bool {
	return priority == 9041 || (!dnsOnly && priority >= 9042 && priority <= 9052 && (table == 2042 || iif == "ainm0" || oif == "ainm0"))
}
func deleteRules(family string, dnsOnly bool) error {
	af := unix.AF_INET
	if family == "-6" {
		af = unix.AF_INET6
	}
	data, err := syscall.NetlinkRIB(unix.RTM_GETRULE, af)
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
		table := uint32(msg.Data[4])
		var iif, oif string
		// fib_rule_hdr and rtmsg have the same twelve-byte layout before attributes.
		attrsMsg := msg
		attrsMsg.Header.Type = unix.RTM_NEWROUTE
		attrs, err := syscall.ParseNetlinkRouteAttr(&attrsMsg)
		if err != nil {
			return err
		}
		for _, a := range attrs {
			switch a.Attr.Type {
			case unix.FRA_PRIORITY, unix.FRA_TABLE:
				if len(a.Value) < 4 {
					return errors.New("short rule attribute")
				}
				n := binary.NativeEndian.Uint32(a.Value)
				if a.Attr.Type == unix.FRA_PRIORITY {
					priority = n
				} else {
					table = n
				}
			case unix.FRA_IIFNAME:
				iif = unix.ByteSliceToString(a.Value)
			case unix.FRA_OIFNAME:
				oif = unix.ByteSliceToString(a.Value)
			}
		}
		if ownedRule(priority, table, iif, oif, dnsOnly) {
			errs = errors.Join(errs, deleteRule(msg.Data))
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
func (linuxNetwork) Restore() error {
	var errs error
	links, e := net.Interfaces()
	errs = errors.Join(errs, e)
	for _, l := range links {
		if l.Name == "ainm0" {
			errs = errors.Join(errs, ip("link", "del", "dev", "ainm0"))
		}
	}
	for _, fam := range []string{"-4", "-6"} {
		errs = errors.Join(errs, deleteRules(fam, false))
		// An absent table is already clean. Dump routes without a table filter
		// to distinguish that case from a real failure to enumerate or flush.
		af := unix.AF_INET
		if fam == "-6" {
			af = unix.AF_INET6
		}
		present, e := hasTable(af)
		errs = errors.Join(errs, e)
		if present {
			errs = errors.Join(errs, ip(fam, "route", "flush", "table", "2042"))
		}
	}
	return errs
}
func hasTable(family int) (bool, error) {
	data, err := syscall.NetlinkRIB(unix.RTM_GETROUTE, family)
	if err != nil {
		return false, err
	}
	msgs, err := syscall.ParseNetlinkMessage(data)
	if err != nil {
		return false, err
	}
	for _, msg := range msgs {
		if msg.Header.Flags&unix.NLM_F_DUMP_INTR != 0 {
			return false, errors.New("interrupted route dump")
		}
		if msg.Header.Type != unix.RTM_NEWROUTE {
			continue
		}
		attrs, e := syscall.ParseNetlinkRouteAttr(&msg)
		if e != nil {
			return false, e
		}
		for _, a := range attrs {
			if a.Attr.Type == unix.RTA_TABLE && len(a.Value) >= 4 && binary.NativeEndian.Uint32(a.Value) == 2042 {
				return true, nil
			}
		}
	}
	return false, nil
}
