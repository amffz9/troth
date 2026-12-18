//go:build darwin || linux

package platform

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestEditorSocketOnlyForUser: the socket is 0600 in a 0700 folder, both owned
// by the user, so another account cannot open it. A client refuses a socket
// in a folder that others can open.
func TestEditorSocketOnlyForUser(t *testing.T) {
	name, dir := editorLinkName(), shortDir(t)
	ln, err := ListenEditor(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	info, err := os.Lstat(filepath.Join(dir, name+"-editor.sock"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 || !ownedByCurrentUser(info) {
		t.Fatalf("socket mode %v", info.Mode())
	}
	if err := CheckPrivate(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if _, err := DialEditor(name, dir); !errors.Is(err, ErrEditorLinkForeign) {
		t.Fatalf("dial into an open folder: %v, want ErrEditorLinkForeign", err)
	}
}
