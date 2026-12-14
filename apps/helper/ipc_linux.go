package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

type server struct {
	service             *service
	credentials         func(net.Conn) (uint32, error)
	frameTime, idleTime time.Duration
}

func peerUID(c net.Conn) (uint32, error) {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("expected Unix socket")
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *syscall.Ucred
	var e error
	err = raw.Control(func(fd uintptr) { cred, e = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED) })
	if err != nil || e != nil {
		return 0, errors.Join(err, e)
	}
	return cred.Uid, nil
}
func (s server) serve(ctx context.Context, l net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	slots := make(chan struct{}, 4)
	var wg sync.WaitGroup
	closeListener := context.AfterFunc(ctx, func() { l.Close() })
	defer func() { cancel(); l.Close(); closeListener(); wg.Wait() }()
	for {
		c, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		uid, e := s.credentials(c)
		if e != nil || uid == 0 || uid != s.service.uid {
			c.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			c.Close()
			continue
		}
		wg.Add(1)
		go func() { defer wg.Done(); defer func() { <-slots }(); s.handle(ctx, c) }()
	}
}
func (s server) handle(ctx context.Context, c net.Conn) {
	p := &peer{c}
	defer s.service.disconnect(p)
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	reader := bufio.NewReaderSize(c, 16<<10)
	for {
		c.SetReadDeadline(time.Now().Add(s.idleTime))
		if _, err := reader.Peek(1); err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() && s.service.owner.Load() == p {
				continue
			}
			return
		}
		c.SetReadDeadline(time.Now().Add(s.frameTime))
		var line []byte
		var frameErr error
		for {
			part, e := reader.ReadSlice('\n')
			if len(line)+len(part) > maxFrame {
				line = append(line, part[:maxFrame-len(line)]...)
				frameErr = invalid
				break
			}
			line = append(line, part...)
			if e != bufio.ErrBufferFull {
				frameErr = e
				break
			}
		}
		r, e := parseRequest(line)
		resp := response{ID: r.id}
		if frameErr != nil || e != nil {
			resp.Error = bad
			if resp.ID == "" {
				resp.ID = prefixID(line)
			}
		} else {
			opCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
			resp.Result, resp.Error = s.service.call(opCtx, p, r)
			cancel()
			resp.OK = resp.Error == nil
		}
		c.SetWriteDeadline(time.Now().Add(s.frameTime))
		if _, err := c.Write(encode(resp)); err != nil || frameErr != nil || e != nil {
			return
		}
	}
}

// Recover a complete top-level id even if a subsequent field was truncated.
func prefixID(line []byte) string {
	d := json.NewDecoder(bytes.NewReader(line))
	tok, e := d.Token()
	if e != nil || tok != json.Delim('{') {
		return ""
	}
	for d.More() {
		key, e := d.Token()
		if e != nil {
			return ""
		}
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return ""
		}
		if key == "id" {
			var id string
			if json.Unmarshal(v, &id) == nil && defs["RequestID"].accepts(id) {
				return id
			}
			return ""
		}
	}
	return ""
}
func serveInstalled(i installation) error { return serveKernel(i, packagedKernel) }

func serveKernel(i installation, binary func(string) (string, string, error)) error {
	if err := i.check(); err != nil {
		return err
	}
	data, err := os.ReadFile(i.path("etc/ainm/helper.json"))
	if err != nil {
		return err
	}
	var reg registration
	if json.Unmarshal(data, &reg) != nil || reg.UID == 0 {
		return errors.New("invalid helper registration")
	}
	f, err := i.self()
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	f.Close()
	if err != nil || fmt.Sprintf("%x", h.Sum(nil)) != reg.SHA256 {
		return errors.New("installed helper SHA-256 mismatch")
	}
	run := i.path("run/ainm")
	info, err := os.Lstat(run)
	if err != nil {
		return err
	}
	if !info.IsDir() || i.verify(run, info) != nil {
		return errors.New("unsafe runtime directory")
	}
	dir := i.path("var/lib/ainm")
	n := hostNetwork()
	if err := recoverState(dir, n); err != nil {
		return err
	}
	path := filepath.Join(run, "helper.sock")
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return errors.New("unexpected object at socket path")
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	mask := syscall.Umask(0111)
	l, err := net.Listen("unix", path)
	syscall.Umask(mask)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	return (server{newService(reg.UID, n, launcher(dir, binary)), peerUID, 10 * time.Second, 5 * time.Minute}).serve(ctx, l)
}
