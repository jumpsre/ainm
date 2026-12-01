package backend_test

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const matrixServerName = "matrix.test"

// Install a fresh certificate for either Xray (Trojan) or its local REALITY target.
func installCertificate(t *testing.T, f *fixture) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(t, err)
	template := x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{matrixServerName},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	cert, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	check(t, err)
	keyDER, err := x509.MarshalECPrivateKey(key)
	check(t, err)
	dir := t.TempDir()
	for name, block := range map[string]*pem.Block{
		"matrix.crt": {Type: "CERTIFICATE", Bytes: cert},
		"matrix.key": {Type: "EC PRIVATE KEY", Bytes: keyDER},
	} {
		path := filepath.Join(dir, name)
		check(t, os.WriteFile(path, pem.EncodeToMemory(block), 0600))
		docker(t, "cp", path, f.id+":/tmp/"+name)
	}
	fingerprint := sha256.Sum256(cert)
	return hex.EncodeToString(fingerprint[:])
}

func configureReality(t *testing.T, f *fixture, stream, client, proxy map[string]any) {
	t.Helper()
	installCertificate(t, f)
	docker(t, "exec", "-d", f.id, "/tmp/echo-origin", "tls-target")
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	check(t, err)
	shortID := nonce(8)
	stream["security"] = "reality"
	stream["realitySettings"] = map[string]any{
		"target": "127.0.0.1:18443", "serverNames": []string{matrixServerName},
		"privateKey": base64.RawURLEncoding.EncodeToString(key.Bytes()), "shortIds": []string{shortID},
	}
	client["flow"] = "xtls-rprx-vision"
	proxy["flow"] = client["flow"]
	proxy["tls"] = true
	proxy["servername"] = matrixServerName
	proxy["client-fingerprint"] = "chrome"
	// Xray 26.11.9 requires the hybrid key share in the REALITY ClientHello.
	proxy["reality-opts"] = map[string]any{
		"support-x25519mlkem768": true,
		"public-key":             base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), "short-id": shortID,
	}
}
