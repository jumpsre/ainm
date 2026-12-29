package main

import (
	"encoding/binary"
	"reflect"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRemoveRules(t *testing.T) {
	order := binary.NativeEndian
	attr := func(kind uint16, values ...uint32) []byte {
		b := order.AppendUint16(nil, uint16(4+4*len(values)))
		b = order.AppendUint16(b, kind)
		for _, v := range values {
			b = order.AppendUint32(b, v)
		}
		return b
	}
	for family, af := range map[string]int{"-4": unix.AF_INET, "-6": unix.AF_INET6} {
		t.Run(family, func(t *testing.T) {
			var data []byte
			add := func(pref uint32, action, table byte, flags uint32, attrs ...[]byte) []byte {
				r := make([]byte, 12)
				r[0], r[4], r[7] = byte(af), table, action
				order.PutUint32(r[8:], flags)
				for _, a := range attrs {
					r = append(r, a...)
				}
				r = append(r, attr(unix.FRA_PRIORITY, pref)...)
				header := make([]byte, unix.NLMSG_HDRLEN)
				order.PutUint32(header, uint32(len(header)+len(r)))
				order.PutUint16(header[4:], unix.RTM_NEWRULE)
				data = append(data, header...)
				data = append(data, r...)
				return r
			}
			add(9040, unix.FR_ACT_TO_TBL, 0, 0, attr(unix.FRA_TABLE, 2042))
			dns := add(9041, unix.FR_ACT_TO_TBL, 0, 0, attr(unix.FRA_TABLE, 2042))
			want := [][]byte{dns}
			if af == unix.AF_INET {
				want = append(want,
					add(9042, unix.FR_ACT_GOTO, 0, 0, attr(unix.FRA_UID_RANGE, 0, 991), attr(unix.FRA_GOTO, 9052)),
					add(9044, unix.FR_ACT_TO_TBL, unix.RT_TABLE_MAIN, unix.FIB_RULE_INVERT,
						attr(unix.FRA_DPORT_RANGE, 53<<16|53), attr(unix.FRA_SUPPRESS_PREFIXLEN, 0)))
			} else {
				want = append(want, add(9042, unix.FR_ACT_UNREACHABLE, 0, 0))
			}
			want = append(want, add(9042, unix.FR_ACT_TO_TBL, 0, 0, attr(unix.FRA_TABLE, 2042)),
				add(9052, unix.FR_ACT_NOP, 0, 0))
			add(9053, unix.FR_ACT_NOP, 0, 0)
			dump := func(op, family int) ([]byte, error) {
				if op != unix.RTM_GETRULE || family != af {
					t.Fatalf("unexpected netlink request %d, %d", op, family)
				}
				return data, nil
			}
			for _, dnsOnly := range []bool{false, true} {
				var got [][]byte
				err := removeRules(family, dnsOnly, dump, func(r []byte) error {
					got = append(got, r)
					return nil
				})
				if dnsOnly {
					want = [][]byte{dns}
				}
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("dnsOnly=%t: removed %x, want %x, err=%v", dnsOnly, got, want, err)
				}
			}
		})
	}
}
