package platform

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

// TestEditorPipeOnlyForUser reads the security descriptor of a live editor
// pipe, as a client sees it: the owner is the current user, the list is
// protected, and no entry grants anyone else access. Another account could
// therefore not open it. A second account is not available to the test, so
// that is checked through the descriptor, not by trying.
func TestEditorPipeOnlyForUser(t *testing.T) {
	name, dir := editorLinkName(), shortDir(t)
	ln, err := ListenEditor(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			defer c.Close()
			c.Read(make([]byte, 1))
		}
	}()
	conn, err := DialEditor(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	h := conn.(*pipeConn).h
	sid, err := currentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	descriptor, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkUserOnlyDescriptor(descriptor, sid); err != nil {
		t.Fatalf("pipe descriptor: %v (%s)", err, descriptor.String())
	}
	dacl, _, _ := descriptor.DACL()
	if dacl.AceCount != 1 {
		t.Fatalf("access list has %d entries, want 1: %s", dacl.AceCount, descriptor.String())
	}
}

// TestEditorPipeForeignRefused: the client's check refuses a pipe owned by
// another account, one whose list is inherited, and one that admits Everyone.
func TestEditorPipeForeignRefused(t *testing.T) {
	sid, err := currentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	for name, sddl := range map[string]string{
		"other owner": "O:S-1-5-32-544D:P(A;;FA;;;" + sid.String() + ")",
		"inherited":   "O:" + sid.String() + "D:(A;;FA;;;" + sid.String() + ")",
		"everyone":    "O:" + sid.String() + "D:P(A;;FA;;;" + sid.String() + ")(A;;GR;;;WD)",
		"no list":     "O:" + sid.String(),
	} {
		descriptor, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			t.Fatal(name, err)
		}
		if err := checkUserOnlyDescriptor(descriptor, sid); !errors.Is(err, ErrEditorLinkForeign) {
			t.Errorf("%s: %v, want ErrEditorLinkForeign", name, err)
		}
	}
	good, _ := windows.SecurityDescriptorFromString(editorPipeSDDL(sid))
	if err := checkUserOnlyDescriptor(good, sid); err != nil {
		t.Errorf("own descriptor refused: %v", err)
	}
}
