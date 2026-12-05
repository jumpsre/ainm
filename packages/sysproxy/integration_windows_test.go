//go:build windows && sysproxy

package sysproxy

import "testing"

func TestWinINetAutomaticConfiguration(t *testing.T) {
	serializeTest(t)
	records := baseline(t)
	first := records[0]
	const pacURL = "http://127.0.0.1:9/ainm-test.pac"
	automatic := Settings{"flags": value("13"), "pac": value(pacURL)}
	if err := (wininet{}).write(t.Context(), "", first.Original, automatic); err != nil {
		t.Fatal(err)
	}
	withPAC, err := New().Prepare(t.Context(), testPort, testHosts)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range automatic {
		if withPAC[0].Original[k] != v {
			t.Fatalf("did not establish automatic configuration at %s", k)
		}
	}
	if err := Apply(t.Context(), withPAC); err != nil {
		t.Fatal(err)
	}
	assertApplied(t, withPAC[0])
	if s, err := Restore(t.Context(), withPAC[0]); err != nil || s != Restored {
		t.Fatal(s, err)
	}
	assertOriginal(t, t.Context(), withPAC[0])
}
