package platform

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

func editorLinkName() string { return fmt.Sprintf("troth-test-%d", time.Now().UnixNano()%1e12) }

// shortDir is a private folder with a short path, so a Unix socket fits.
func shortDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestEditorLinkRoundTrip: a client of the same user connects, both ends can
// write at the same time, and closing the listener ends Accept.
func TestEditorLinkRoundTrip(t *testing.T) {
	name, dir := editorLinkName(), shortDir(t)
	if _, err := DialEditor(name, dir); !errors.Is(err, ErrEditorLinkAbsent) {
		t.Fatalf("dial before listen: %v, want ErrEditorLinkAbsent", err)
	}
	ln, err := ListenEditor(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			served <- err
			return
		}
		defer conn.Close()
		// Echo with a twist: the server writes while the client still writes.
		wrote := make(chan error, 1)
		go func() {
			_, err := fmt.Fprintf(conn, "hello from server\n")
			wrote <- err
		}()
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err == nil && line != "hello from client\n" {
			err = fmt.Errorf("server read %q", line)
		}
		if werr := <-wrote; err == nil {
			err = werr
		}
		served <- err
	}()
	conn, err := DialEditor(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go fmt.Fprintf(conn, "hello from client\n")
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || line != "hello from server\n" {
		t.Fatalf("client read %q, %v", line, err)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}

	// A second client is served by the next instance.
	go func() {
		c, err := ln.Accept()
		if err == nil {
			c.Write([]byte("x"))
			c.Close()
		}
	}()
	second, err := DialEditor(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	guard := time.AfterFunc(5*time.Second, func() { second.Close() })
	buf, _ := io.ReadAll(second)
	guard.Stop()
	second.Close()
	if string(buf) != "x" {
		t.Fatalf("second client read %q", buf)
	}

	accepting := make(chan error, 1)
	go func() {
		_, err := ln.Accept()
		accepting <- err
	}()
	time.Sleep(50 * time.Millisecond)
	ln.Close()
	select {
	case err := <-accepting:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Accept after Close: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Accept did not end when the listener closed")
	}
	if _, err := DialEditor(name, dir); !errors.Is(err, ErrEditorLinkAbsent) {
		t.Fatalf("dial after close: %v, want ErrEditorLinkAbsent", err)
	}
}

// TestEditorLinkNotTakenOver: a second listener on the same link is refused.
// (On Unix it checks by connecting, so the first listener sees one
// connection that closes at once.)
func TestEditorLinkNotTakenOver(t *testing.T) {
	name, dir := editorLinkName(), shortDir(t)
	ln, err := ListenEditor(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if second, err := ListenEditor(name, dir); err == nil {
		second.Close()
		t.Fatal("a second listener took over the link")
	}
}

// TestEditorLinkCloseUnblocksRead: closing a connection ends a read that waits.
func TestEditorLinkCloseUnblocksRead(t *testing.T) {
	name, dir := editorLinkName(), shortDir(t)
	ln, err := ListenEditor(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			time.Sleep(2 * time.Second)
			c.Close()
		}
	}()
	conn, err := DialEditor(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := conn.Read(make([]byte, 10))
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	conn.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("read returned no error after close")
		}
	case <-time.After(time.Second):
		t.Fatal("read did not end when the connection closed")
	}
}

func TestWSLOrigin(t *testing.T) {
	tests := []struct {
		env, cwd string
		want     EditorOrigin
	}{
		{"", `C:\work`, EditorOrigin{}},
		{"", `\\wsl.localhost\Ubuntu\home\me`, EditorOrigin{WSL: true, Distribution: "Ubuntu"}},
		{"", `\\wsl$\Debian\home\me`, EditorOrigin{WSL: true, Distribution: "Debian"}},
		{"Ubuntu-22.04", `C:\Windows`, EditorOrigin{WSL: true, Distribution: "Ubuntu-22.04"}},
		{"Ubuntu", `\\wsl.localhost\ubuntu\x`, EditorOrigin{WSL: true, Distribution: "Ubuntu"}},
		{"Ubuntu", `\\wsl.localhost\Debian\x`, EditorOrigin{WSL: true}}, // the signs disagree
		{"", `\\wsl.localhost`, EditorOrigin{WSL: true}},
		{"bad/name", ``, EditorOrigin{WSL: true}},
		{"", `\\server\share\x`, EditorOrigin{}},
	}
	for _, tc := range tests {
		if got := wslOrigin(tc.env, tc.cwd); got != tc.want {
			t.Errorf("wslOrigin(%q, %q) = %+v, want %+v", tc.env, tc.cwd, got, tc.want)
		}
	}
}

func isWindows() bool { return drivePaths }
