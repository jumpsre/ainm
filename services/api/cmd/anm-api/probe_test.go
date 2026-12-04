package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestProbePeer(t *testing.T) {
	h, err := probeHandler([]string{"192.0.2.1", "2001:db8::/64"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ peer, forward, ip string }{
		{"192.0.2.1:10", "198.51.100.1, ::ffff:203.0.113.1", "203.0.113.1"},
		{"[2001:db8::1]:13", "2001:db8::CAFE", "2001:db8::cafe"},
		{"[::ffff:192.0.2.2]:10", "198.51.100.1", "192.0.2.2"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.peer
		r.Header.Add("X-Forwarded-For", "203.0.113.11")
		r.Header.Add("X-Forwarded-For", tc.forward)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var reply map[string]string
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Type") != "application/json" || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply["ip"] != tc.ip {
			t.Fatalf("peer %s: %s", tc.peer, w.Body.String())
		}
	}
	for _, tc := range [][2]string{{"POST", "/"}, {"GET", "/healthz"}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc[0], tc[1], nil))
		if w.Code != 404 {
			t.Fatalf("%v: %d", tc, w.Code)
		}
	}
}
