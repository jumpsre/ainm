package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// readCounters reads the kernel's per-interface byte counters.
func readCounters() (counters, error) {
	f, err := os.Open("/proc/net/dev")
	if err != nil {
		return counters{}, err
	}
	defer f.Close()
	return parseProcNetDev(f)
}

// parseProcNetDev sums the receive and transmit byte columns of
// /proc/net/dev over every interface but the loopback.
func parseProcNetDev(r io.Reader) (counters, error) {
	var c counters
	found := false
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue // the two header lines
		}
		name = strings.TrimSpace(name)
		fields := strings.Fields(rest)
		if len(fields) < 16 {
			return counters{}, fmt.Errorf("/proc/net/dev: %q has %d fields, want 16", name, len(fields))
		}
		rx, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return counters{}, fmt.Errorf("/proc/net/dev: %q: %w", name, err)
		}
		tx, err := strconv.ParseUint(fields[8], 10, 64)
		if err != nil {
			return counters{}, fmt.Errorf("/proc/net/dev: %q: %w", name, err)
		}
		found = true
		if name == "lo" {
			continue
		}
		c.rx += rx
		c.tx += tx
	}
	if err := sc.Err(); err != nil {
		return counters{}, err
	}
	if !found {
		return counters{}, fmt.Errorf("/proc/net/dev: no interfaces")
	}
	return c, nil
}
