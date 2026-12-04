package mihomo

import (
	"context"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const controllerKey = "external-controller-pipe"

func endpoint(dir string) (addr, extra, env string, err error) {
	sid, err := currentSID()
	if err != nil {
		return "", "", "", err
	}
	return `\\.\pipe\ainm-` + rand.Text(), "", "LISTEN_NAMEDPIPE_SDDL=D:P(A;;GA;;;" + sid + ")", nil
}

type pipe struct{ *os.File }
type pipeAddr string

func (a pipeAddr) Network() string  { return "pipe" }
func (a pipeAddr) String() string   { return string(a) }
func (p pipe) LocalAddr() net.Addr  { return pipeAddr(p.Name()) }
func (p pipe) RemoteAddr() net.Addr { return pipeAddr(p.Name()) }
func dial(ctx context.Context, addr string) (net.Conn, error) {
	path, err := syscall.UTF16PtrFromString(addr)
	if err != nil {
		return nil, err
	}
	for {
		h, err := syscall.CreateFile(path, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT, 0)
		if err == nil {
			return pipe{os.NewFile(uintptr(h), addr)}, nil
		}
		if err != syscall.Errno(231) {
			return nil, err
		} // ERROR_PIPE_BUSY
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func currentSID() (string, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

// Go's Unix permission bits do not install a Windows DACL. Create the
// directory with a protected ACL inherited by the credential-bearing files.
func privateDir(base string) (string, error) {
	if base == "" {
		base = os.TempDir()
	}
	sid, err := currentSID()
	if err != nil {
		return "", err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + sid + ")")
	if err != nil {
		return "", err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	path := filepath.Join(base, "ainm-mh-"+rand.Text())
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	return path, windows.CreateDirectory(name, &sa)
}
