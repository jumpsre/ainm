package clientcore

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows"
)

func stopRecorded(pid int, binary string) error {
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if errors.Is(e, windows.ERROR_INVALID_PARAMETER) {
		return nil
	}
	if e != nil {
		return e
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if e = windows.QueryFullProcessImageName(h, 0, &buf[0], &n); e != nil {
		return e
	}
	if !strings.EqualFold(binary, windows.UTF16ToString(buf[:n])) {
		return nil
	}
	if e = windows.TerminateProcess(h, 1); e != nil {
		return e
	}
	v, e := windows.WaitForSingleObject(h, 5000)
	if v == uint32(windows.WAIT_TIMEOUT) {
		return windows.WAIT_TIMEOUT
	}
	return e
}

func protectDirectory(path string) error {
	user, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		return e
	}
	sd, e := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")")
	if e != nil {
		return e
	}
	acl, _, e := sd.DACL()
	if e != nil {
		return e
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}
