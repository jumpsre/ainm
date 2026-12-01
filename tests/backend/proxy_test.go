package backend_test

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jumpsre/ainm/services/api/xui"
)

func allocation(label string) xui.Account {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return xui.Account{Email: "anm-" + label, UUID: fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), Enable: true, SubID: nonce(8)}
}

// One uncompounded VLESS/TCP stream to the container-local echo origin.
func dialProxy(addr string, a xui.Account) (net.Conn, error) {
	uuid, err := hex.DecodeString(strings.ReplaceAll(a.UUID, "-", ""))
	if err != nil {
		return nil, err
	}
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Now().Add(2 * time.Second))
	header := append([]byte{0}, uuid...)
	// No addons, TCP CONNECT, port 18080 (network order), IPv4 loopback.
	header = append(header, 0, 1, 0x46, 0xa0, 1, 127, 0, 0, 1)
	// Send fresh data before reading the VLESS response; TCP accept alone
	// succeeds even for revoked credentials.
	challenge := []byte(nonce(8))
	if _, err = c.Write(append(header, challenge...)); err == nil {
		var reply [2]byte
		_, err = io.ReadFull(c, reply[:])
		if err == nil && reply != [2]byte{} {
			err = fmt.Errorf("unexpected VLESS response %x", reply)
		}
	}
	if err == nil {
		err = readEcho(c, challenge)
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}
func readEcho(c net.Conn, sent []byte) error {
	got := make([]byte, len(sent))
	if _, err := io.ReadFull(c, got); err != nil {
		return err
	}
	if !bytes.Equal(got, sent) {
		return fmt.Errorf("echo payload mismatch")
	}
	return nil
}
func exchange(c net.Conn, data []byte) error {
	c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Write(data); err != nil {
		return err
	}
	return readEcho(c, data)
}
func probe(addr string, a xui.Account) error {
	c, e := dialProxy(addr, a)
	if e == nil {
		c.Close()
	}
	return e
}
func live(t *testing.T, addr string, a xui.Account) net.Conn {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		c, e := dialProxy(addr, a)
		if e == nil {
			t.Cleanup(func() { c.Close() })
			return c
		}
		if time.Now().After(deadline) {
			t.Fatalf("no working proxy for %s: %v", a.Email, e)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// A deadline alone does not establish that Xray closed the TCP stream.
func disconnected(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNABORTED)
}

// Probe the original socket. A timeout or corrupted echo is inconclusive.
func streamAlive(t *testing.T, c net.Conn) bool {
	t.Helper()
	err := exchange(c, []byte(nonce(16)))
	if err != nil && !disconnected(err) {
		t.Fatalf("存量连接状态无法确认：%v", err)
	}
	return err == nil
}

func listenerOff(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || disconnected(err)
}
