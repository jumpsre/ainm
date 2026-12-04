package mihomo

import (
	"context"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestPipeAndConfigACL(t *testing.T) {
	m, err := StartBinary(context.Background(), kernelOptions(t), testConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer stopManager(t, m)
	sid, err := currentSID()
	if err != nil {
		t.Fatal(err)
	}
	c, err := dial(context.Background(), m.Socket())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	handle := windows.Handle(c.(pipe).Fd())
	pipeSD, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	fileSD, err := windows.GetNamedSecurityInfo(m.active, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	for _, sd := range []*windows.SECURITY_DESCRIPTOR{pipeSD, fileSD} {
		acl, _, err := sd.DACL()
		if err != nil || acl == nil || acl.AceCount != 1 {
			t.Fatalf("expected a single ACE: %v", err)
		}
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, 0, &ace); err != nil {
			t.Fatal(err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String() != sid {
			t.Fatal("unexpected ACL trustee")
		}
	}
}
