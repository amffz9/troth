package platform

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// Info describes the running system for the window.
type Info struct {
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Modifier string `json:"modifier"` // "Ctrl" or "Cmd"
}

// Current reports the running system and its shortcut modifier.
func Current() Info {
	return Info{OS: runtime.GOOS, Arch: runtime.GOARCH, Modifier: shortcutModifier}
}

// Folders are the places Troth keeps its files on this system.
type Folders struct {
	Config string `json:"config"` // connections, what is remembered of databases, the log
	Logs   string `json:"logs"`
}

// DefaultFolders returns the standard folders for the named application.
// It does not create them; call Prepare for that.
func DefaultFolders(app string) (Folders, error) {
	return defaultFolders(app)
}

// Prepare creates both folders if needed and restricts them to the current user.
func (f Folders) Prepare() error {
	for _, dir := range []string{f.Config, f.Logs} {
		if err := EnsurePrivateDir(dir); err != nil {
			return err
		}
	}
	return nil
}

// EnsurePrivateDir creates dir (and its parents) and makes it readable by the
// current user only. An existing folder has its permissions tightened.
func EnsurePrivateDir(dir string) error {
	if dir == "" || !filepath.IsAbs(dir) {
		return errors.New("folder path must be absolute")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return restrictToUser(dir)
}

// CheckPrivate returns nil only when dir is accessible to the current user alone.
func CheckPrivate(dir string) error {
	return checkPrivate(dir)
}

// ErrNotPrivate is returned by CheckPrivate when someone else can open the folder.
var ErrNotPrivate = errors.New("folder can be opened by other users")
