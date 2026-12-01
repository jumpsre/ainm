package xui

import (
	"errors"
	"strings"
	"testing"
)

func TestInboundEnvelope(t *testing.T) {
	var rows []Inbound
	err := decode(200, strings.NewReader(`{"success":true,"msg":"","obj":[{"id":3,"settings":"{\"decryption\":\"none\"}","streamSettings":"{\"network\":\"tcp\"}","sniffing":"{\"enabled\":false}"}]}`), &rows)
	if err != nil || len(rows) != 1 {
		t.Fatalf("inbounds: %v, %v", rows, err)
	}
	r := rows[0]
	if r.ID != 3 || string(r.Settings["decryption"]) != `"none"` || string(r.StreamSettings["network"]) != `"tcp"` || string(r.Sniffing["enabled"]) != "false" {
		t.Fatalf("wrong settings: %+v", r)
	}
}
func TestDecodeErrors(t *testing.T) {
	for _, c := range []struct {
		code int
		body string
		want error
	}{
		{401, "", ErrAuth}, {403, "", ErrForbidden}, {404, "", ErrPanel}, {503, "", ErrPanel},
		{200, `{"success":false,"msg":"Fetch (record not found)"}`, ErrMissing},
		{200, `{"success":false,"msg":"invalid request"}`, ErrPanel},
		{200, `{}`, ErrResponse}, {200, `{"success":true,"obj":null}`, ErrResponse}, {200, `{"success":true,"obj":{"settings":"{"}}`, ErrResponse},
	} {
		var v Inbound
		if err := decode(c.code, strings.NewReader(c.body), &v); !errors.Is(err, c.want) {
			t.Errorf("%d %q: got %v, want %v", c.code, c.body, err, c.want)
		}
	}
}

func TestNativeInboundSettings(t *testing.T) {
	var r Inbound
	err := decode(200, strings.NewReader(`{"success":true,"obj":{"settings":{"clients":[]},"streamSettings":null,"sniffing":{"enabled":true}}}`), &r)
	if err != nil || string(r.Settings["clients"]) != "[]" || r.StreamSettings != nil || string(r.Sniffing["enabled"]) != "true" {
		t.Fatalf("native settings: %+v, %v", r, err)
	}
}
