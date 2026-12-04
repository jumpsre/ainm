package auth

import "testing"

func TestWeakConfigValidator(t *testing.T) {
	for _, tc := range []struct {
		h     []string
		match bool
	}{
		{nil, false}, {[]string{"*"}, true}, {[]string{`"7"`}, true}, {[]string{`W/"7"`}, true},
		{[]string{`"8", "comma,here"`, `W/"7"`}, true}, {[]string{`w/"7"`}, false}, {[]string{`"007"`}, false},
		{[]string{`"7",broken`}, false}, {[]string{`*, "7"`}, false}, {[]string{`"7" "8"`}, false},
	} {
		if matchesVersion(tc.h, "7") != tc.match {
			t.Errorf("If-None-Match %q", tc.h)
		}
	}
}
func TestEventCursors(t *testing.T) {
	for _, s := range []string{"", "0", "01", "+1", "-1", " 1", "1,2", "１２", "9223372036854775808"} {
		if resumeID([]string{s}) != 0 {
			t.Fatal(s)
		}
	}
	if resumeID([]string{"1", "2"}) != 0 || resumeID([]string{"9223372036854775807"}) != 9223372036854775807 {
		t.Fatal("cursor boundary")
	}
}
