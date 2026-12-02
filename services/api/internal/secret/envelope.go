// Package secret encrypts each value with its own random data key.
package secret

import (
	"bytes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"

	"github.com/google/uuid"
	"golang.org/x/crypto/chacha20poly1305"
)

type Envelope struct{ wrapping cipher.AEAD }

func Load(path string) (*Envelope, error) {
	encoded, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("cannot read ANM_MASTER_KEY_FILE")
	}
	defer clear(encoded)
	key, err := base64.StdEncoding.Strict().DecodeString(string(bytes.TrimSpace(encoded)))
	defer clear(key)
	if err != nil {
		return nil, errors.New("invalid base64 master key")
	}
	return New(key)
}

func New(key []byte) (*Envelope, error) {
	wrapping, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, errors.New("master key must contain 32 bytes")
	}
	return &Envelope{wrapping}, nil
}

// Format v1: version, wrap nonce, wrapped key, payload nonce, sealed payload.
const version byte = 1
const wrappedSize = chacha20poly1305.NonceSizeX + chacha20poly1305.KeySize + chacha20poly1305.Overhead

func seal(aead cipher.AEAD, id uuid.UUID, data []byte) []byte {
	nonce := make([]byte, aead.NonceSize())
	rand.Read(nonce)
	return aead.Seal(nonce, nonce, data, id[:])
}

func (e *Envelope) Encrypt(id uuid.UUID, plaintext []byte) []byte {
	var key [chacha20poly1305.KeySize]byte
	rand.Read(key[:])
	defer clear(key[:])
	dataCipher, _ := chacha20poly1305.NewX(key[:])
	out := append([]byte{version}, seal(e.wrapping, id, key[:])...)
	return append(out, seal(dataCipher, id, plaintext)...)
}

func (e *Envelope) Decrypt(id uuid.UUID, ciphertext []byte) ([]byte, error) {
	invalid := errors.New("invalid encrypted value")
	if len(ciphertext) < 1+wrappedSize+chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead || ciphertext[0] != version {
		return nil, invalid
	}
	wrapped := ciphertext[1 : 1+wrappedSize]
	n := e.wrapping.NonceSize()
	key, err := e.wrapping.Open(nil, wrapped[:n], wrapped[n:], id[:])
	if err != nil {
		return nil, invalid
	}
	defer clear(key)
	dataCipher, _ := chacha20poly1305.NewX(key)
	data := ciphertext[1+wrappedSize:]
	return dataCipher.Open(nil, data[:n], data[n:], id[:])
}
