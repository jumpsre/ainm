package auth

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDevicePublicKeyValidation(t *testing.T) {
	for range 16 {
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil || !validDeviceKey(pub) {
			t.Fatal("rejected generated public key")
		}
	}
	identity := make([]byte, 32)
	identity[0] = 1
	for _, pub := range [][]byte{nil, make([]byte, 31), make([]byte, 32), identity, bytes.Repeat([]byte{255}, 32)} {
		if validDeviceKey(pub) {
			t.Fatal("accepted invalid public key")
		}
	}
}

func TestClientJWTBoundaries(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 1, 1, 0, 0, 0, 989123000, time.UTC)
	for _, ttl := range []time.Duration{time.Second, 10 * time.Minute} {
		s := ClientService{access: signingKey{uuid.New(), key}, ttl: ttl}
		user, device, session := uuid.New(), uuid.New(), uuid.New()
		out := s.pair(user, device, session, "opaque", now)
		token := out["access_token"].(string)
		deadline := out["access_expires_at"].(time.Time)
		if !deadline.Equal(now.Add(ttl)) {
			t.Fatal("response lost part of the configured lifetime")
		}
		claims, err := s.verify("Bearer "+token, deadline.Add(-time.Nanosecond))
		if err != nil || claims.User != user || claims.Device != device || claims.Session != session {
			t.Fatal("valid JWT rejected or bound to wrong identity")
		}
		if _, err = s.verify("Bearer "+token, deadline); err != (problem{401, "TOKEN_EXPIRED"}) {
			t.Fatal("accepted expired token")
		}
		parts := strings.Split(token, ".")
		msg := parts[0] + "." + parts[1]
		sig, err := url64.DecodeString(parts[2])
		if err != nil || !ed25519.Verify(pub, []byte(msg), sig) {
			t.Fatal("incorrect access signature")
		}
		claims.Audience = "admin"
		wrongAudience := parts[0] + "." + jsonSegment(claims)
		for _, v := range []string{"", token, "Bearer " + parts[0] + ".e30." + parts[2], "Bearer " + msg + "." + url64.EncodeToString(ed25519.Sign(other, []byte(msg))), "Bearer " + wrongAudience + "." + url64.EncodeToString(ed25519.Sign(key, []byte(wrongAudience)))} {
			if _, err = s.verify(v, deadline); err != unauthorized {
				t.Fatal("malformed, wrong-key or wrong-audience token must fail before expiry")
			}
		}
	}
}

func TestClientDeviceSchema(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	valid := map[string]any{"name": "device", "os": "darwin", "arch": "arm64", "install_id": uuid.NewString(), "client_version": "", "public_key": url64.EncodeToString(pub)}
	raw, _ := json.Marshal(valid)
	if _, ok := parseDevice(raw); !ok {
		t.Fatal("valid device rejected")
	}
	for k, v := range map[string]any{"name": "", "os": "other", "arch": nil, "public_key": "***", "install_id": uuid.NewString()[1:], "client_version": strings.Repeat("a", 65), "extra": true} {
		var input map[string]any
		if err = json.Unmarshal(raw, &input); err != nil {
			t.Fatal(err)
		}
		input[k] = v
		encoded, _ := json.Marshal(input)
		if _, ok := parseDevice(encoded); ok {
			t.Errorf("invalid %s accepted", k)
		}
	}
}
