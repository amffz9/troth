//go:build darwin || linux

package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const drivePaths = false

func detectEditorOrigin() EditorOrigin { return EditorOrigin{} }

// maxSocketPath is the shortest limit of the supported systems (macOS: 104
// bytes including the terminating zero).
const maxSocketPath = 103

func editorSocketPath(name, dir string) (string, error) {
	if dir == "" || !filepath.IsAbs(dir) {
		return "", errors.New("the editor link needs an absolute private folder")
	}
	p := filepath.Join(dir, name+"-editor.sock")
	if len(p) > maxSocketPath {
		return "", fmt.Errorf("the editor link path is too long for a Unix socket (%d bytes, at most %d)", len(p), maxSocketPath)
	}
	return p, nil
}

// On macOS and Linux the link is a Unix socket in the private config folder:
// the folder is 0700 and the socket 0600, both owned by the user. Every
// accepted connection is also checked for the peer's user id.
func listenEditor(name, dir string) (net.Listener, error) {
	path, err := editorSocketPath(name, dir)
	if err != nil {
		return nil, err
	}
	if err := EnsurePrivateDir(dir); err != nil {
		return nil, err
	}
	if err := CheckPrivate(dir); err != nil {
		return nil, err
	}
	// A socket left by a copy that did not exit cleanly is removed; one that
	// still answers is not taken over.
	if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSocket != 0 {
		if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
			conn.Close()
			return nil, errors.New("the editor link is already open")
		}
		_ = os.Remove(path)
	}
	// The folder is private (0700, the user's), so no other user can reach
	// the socket between its creation and the chmod. The umask is left alone:
	// it is process-wide.
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		listener.Close()
		return nil, err
	}
	return &socketListener{Listener: listener}, nil
}

type socketListener struct{ net.Listener }

// Accept returns only connections whose peer runs as the current user.
func (l *socketListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if uid, err := peerUID(conn); err == nil && uid == os.Getuid() {
			return conn, nil
		}
		conn.Close()
	}
}

func dialEditor(name, dir string) (net.Conn, error) {
	path, err := editorSocketPath(name, dir)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrEditorLinkAbsent
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&fs.ModeSocket == 0 || !ownedByCurrentUser(info) || info.Mode().Perm()&0o077 != 0 {
		return nil, ErrEditorLinkForeign
	}
	if err := CheckPrivate(dir); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrEditorLinkForeign, err)
	}
	conn, err := net.Dial("unix", path)
	if err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, fs.ErrNotExist) {
			return nil, ErrEditorLinkAbsent
		}
		return nil, err
	}
	if uid, err := peerUID(conn); err != nil || uid != os.Getuid() {
		conn.Close()
		return nil, ErrEditorLinkForeign
	}
	return conn, nil
}

// peerUID reads the user id of the process at the other end.
func peerUID(conn net.Conn) (int, error) {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return -1, errors.New("not a Unix socket")
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return -1, err
	}
	uid, opErr := -1, error(nil)
	if err := raw.Control(func(fd uintptr) { uid, opErr = peerUIDOf(int(fd)) }); err != nil {
		return -1, err
	}
	return uid, opErr
}
