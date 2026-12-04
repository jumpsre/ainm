//go:build linux || darwin

package mihomo

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"syscall"
)

const controllerKey = "external-controller-unix"

func endpoint(dir string) (addr, extra, env string, err error) {
	addr = filepath.Join(dir, "control.sock")
	if len(addr) < len(syscall.RawSockaddrUnix{}.Path) {
		return
	}
	extra, err = os.MkdirTemp("/tmp", "ainm-")
	if err == nil {
		addr = filepath.Join(extra, "control.sock")
	}
	return
}
func dial(ctx context.Context, addr string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", addr)
}

func privateDir(base string) (string, error) { return os.MkdirTemp(base, "ainm-mh-") }
