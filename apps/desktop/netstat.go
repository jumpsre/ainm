package main

import (
	"errors"
	"fmt"
	"time"
)

// errCountersUnsupported reports that reading interface counters is not
// implemented for this platform. The interface then says "not supported";
// it never shows invented numbers.
var errCountersUnsupported = errors.New("interface counters are not supported on this platform")

// counters is the bytes received and sent by the machine's network
// interfaces, the loopback excluded, since boot.
type counters struct{ rx, tx uint64 }

const historyLen = 60

// throughput turns successive counter samples into rates.
type throughput struct {
	have   bool
	last   counters
	lastAt time.Time
	ready  bool      // at least two samples, so a rate exists
	down   float64   // bytes per second
	up     float64   // bytes per second
	hist   []float64 // total bytes per second, oldest first, at most historyLen
	err    error
}

// add records a sample taken at time at.
func (t *throughput) add(c counters, at time.Time) {
	t.err = nil
	if t.have {
		secs := at.Sub(t.lastAt).Seconds()
		// A counter that went backwards means the interface was reset:
		// no rate exists until the next sample, and none is shown.
		t.ready = false
		if secs > 0 && c.rx >= t.last.rx && c.tx >= t.last.tx {
			t.down = float64(c.rx-t.last.rx) / secs
			t.up = float64(c.tx-t.last.tx) / secs
			t.ready = true
			t.hist = append(t.hist, t.down+t.up)
			if len(t.hist) > historyLen {
				t.hist = t.hist[len(t.hist)-historyLen:]
			}
		}
	}
	t.have, t.last, t.lastAt = true, c, at
}

// fail records that a sample could not be taken. The next good sample
// starts over: a rate across the gap would not be a measurement.
func (t *throughput) fail(err error) { t.err, t.have, t.ready = err, false, false }

// formatRate renders bytes per second with a binary unit.
func formatRate(bps float64) string {
	units := []string{"B/s", "KB/s", "MB/s", "GB/s"}
	i := 0
	for bps >= 1024 && i < len(units)-1 {
		bps /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f %s", bps, units[i])
	}
	return fmt.Sprintf("%.1f %s", bps, units[i])
}

// formatDuration renders a duration as HH:MM:SS.
func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int(d.Seconds())
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
}
