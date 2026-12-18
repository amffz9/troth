package platform

import (
	"errors"
	"net"
	"testing"
	"time"
	"unsafe"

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

// A client that runs as another account is disconnected, never handed over.
// The test cannot run as a second account, so the listener is told to expect
// another one (LocalSystem) and the test's own client stands for the stranger.
func TestEditorPipeClientOfAnotherAccountRefused(t *testing.T) {
	name, dir := editorLinkName(), shortDir(t)
	ln, err := ListenEditor(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*pipeListener).user = system
	accepted := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			c.Close()
		}
		accepted <- err
	}()
	conn, err := DialEditor(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if n, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatalf("the refused client read %d bytes", n)
	}
	select {
	case err := <-accepted:
		t.Fatalf("Accept returned a client of another account: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	ln.Close()
	if err := <-accepted; !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Accept after Close: %v", err)
	}
}

// A later instance never joins a pipe of the same name that someone else
// made with another descriptor, as could happen once all of ours had closed.
func TestEditorPipeJoinsNoForeignPipe(t *testing.T) {
	sid, err := currentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	path, _, err := editorPipeName(editorLinkName() + "-editor")
	if err != nil {
		t.Fatal(err)
	}
	path16, _ := windows.UTF16PtrFromString(path)
	open, _ := windows.SecurityDescriptorFromString("O:" + sid.String() + "D:P(A;;FA;;;" + sid.String() + ")(A;;GA;;;WD)")
	attrs := func(d *windows.SECURITY_DESCRIPTOR) *windows.SecurityAttributes {
		return &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: d}
	}
	foreign, err := windows.CreateNamedPipe(path16, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_TYPE_BYTE, windows.PIPE_UNLIMITED_INSTANCES, 512, 512, 0, attrs(open))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(foreign)
	own, _ := windows.SecurityDescriptorFromString(editorPipeSDDL(sid))
	l := &pipeListener{path: path, path16: path16, user: sid, attrs: attrs(own)}
	if h, err := l.instance(false); err == nil {
		windows.CloseHandle(h)
		t.Fatal("a new instance joined a pipe that admits everyone")
	} else if !errors.Is(err, ErrEditorLinkForeign) {
		t.Fatalf("joining a foreign pipe: %v", err)
	}
}
