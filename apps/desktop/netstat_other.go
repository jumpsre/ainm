//go:build !linux

package main

// readCounters is not implemented off Linux in the feasibility build.
func readCounters() (counters, error) { return counters{}, errCountersUnsupported }
