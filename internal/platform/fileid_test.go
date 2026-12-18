package platform

import (
	"os"
	"path/filepath"
	"testing"
)

// A file changed in place keeps its identity; another file put in its place
// has another one. Nothing is written to find out whether a file is writable.
func TestFileIdentity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.db")
	if err := os.WriteFile(path, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := FileIdentity(path)
	if err == ErrNoFileIdentity {
		t.Skip("this system gives no file identity")
	}
	if err != nil || first == "" {
		t.Fatalf("identity %q: %v", first, err)
	}
	if err := os.WriteFile(path, []byte("changed in place"), 0o600); err != nil {
		t.Fatal(err)
	}
	if again, _ := FileIdentity(path); again != first {
		t.Errorf("changed in place: %q, was %q", again, first)
	}
	other := filepath.Join(dir, "b.db")
	if err := os.WriteFile(other, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, path); err != nil {
		t.Fatal(err)
	}
	if replaced, _ := FileIdentity(path); replaced == first {
		t.Errorf("a file put in its place has the same identity %q", replaced)
	}
	if !CanWrite(path, false) || !CanWrite(dir, true) {
		t.Error("the user's own file and folder are not writable")
	}
	if _, err := FileIdentity(filepath.Join(dir, "missing.db")); err == nil {
		t.Error("a missing file has an identity")
	}
}
