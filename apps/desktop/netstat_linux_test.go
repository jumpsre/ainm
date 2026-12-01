package main

import (
	"strings"
	"testing"
)

const procNetDev = `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 9000000   50000    0    0    0     0          0         0  9000000   50000    0    0    0     0       0          0
  eth0: 1234567    9000    0    0    0     0          0         0   765432    8000    0    0    0     0       0          0
wlp2s0:     100       1    0    0    0     0          0         0      200       2    0    0    0     0       0          0
`

func TestParseProcNetDev(t *testing.T) {
	c, err := parseProcNetDev(strings.NewReader(procNetDev))
	if err != nil {
		t.Fatal(err)
	}
	if c.rx != 1234667 || c.tx != 765632 {
		t.Errorf("rx %d tx %d, want 1234667 765632 (loopback excluded)", c.rx, c.tx)
	}
	for name, in := range map[string]string{
		"empty":        "",
		"headers":      "Inter-| Receive | Transmit\n face |bytes |bytes\n",
		"short line":   "eth0: 1 2 3\n",
		"not a number": "eth0: x 0 0 0 0 0 0 0 1 0 0 0 0 0 0 0\n",
	} {
		if _, err := parseProcNetDev(strings.NewReader(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// The real file of the machine the test runs on parses, and the counters
// do not go backwards between two reads.
func TestReadCountersReal(t *testing.T) {
	a, err := readCounters()
	if err != nil {
		t.Fatal(err)
	}
	b, err := readCounters()
	if err != nil {
		t.Fatal(err)
	}
	if b.rx < a.rx || b.tx < a.tx {
		t.Errorf("counters went backwards: %+v then %+v", a, b)
	}
}
