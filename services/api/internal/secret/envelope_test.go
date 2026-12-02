package secret

import (
	"bytes"
	"crypto/rand"
	"testing"

	"github.com/google/uuid"
)

func TestEnvelopeAuthenticatesRowAndContents(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	e, err := New(key)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.Must(uuid.NewV7())
	plaintext := []byte("secret sentinel")
	ct := e.Encrypt(id, plaintext)
	got, err := e.Decrypt(id, ct)
	if err != nil || !bytes.Equal(got, plaintext) {
		t.Fatal("round trip failed")
	}
	if bytes.Contains(ct, plaintext) || bytes.Equal(ct, e.Encrypt(id, plaintext)) {
		t.Fatal("encryption did not conceal or randomize payload")
	}
	if _, err := e.Decrypt(uuid.Must(uuid.NewV7()), ct); err == nil {
		t.Fatal("row substitution accepted")
	}
	for i := range ct {
		damaged := bytes.Clone(ct)
		damaged[i] ^= 1
		if _, err := e.Decrypt(id, damaged); err == nil {
			t.Fatalf("accepted modification at %d", i)
		}
		if _, err := e.Decrypt(id, ct[:i]); err == nil {
			t.Fatalf("accepted truncation at %d", i)
		}
	}
}
