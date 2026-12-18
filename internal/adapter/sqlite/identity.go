package sqlite

import (
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"troth/internal/model"
	"troth/internal/platform"
)

// What the operating system says about the file, as the database's evidence
// (design §3.2). SQLite keeps no identity of its own, so the file's is used:
// on Windows the volume serial number and the file index, on Unix the device
// and inode (platform.FileIdentity). Both stay the same while
// the file is changed in place, also by VACUUM, and change when the file is
// replaced by another one, such as a copy moved over it. So a copy looks like
// another database, and a file edited in place is the same one. The file
// index can be reused by the file system after a file is deleted, so a new
// file in its place can, rarely, look like the old one.

// firstSeen begins the identity that stands in when there is none.
const firstSeen = "first seen "

// fileIdentity returns the file's identity as text, or the time first seen
// when the system gives none. A missing file is model.ErrUnreachable.
func (c *conn) fileIdentity() (string, error) {
	identity, err := platform.FileIdentity(c.path)
	switch {
	case err == nil:
		return identity, nil
	case errors.Is(err, platform.ErrNoFileIdentity):
		// The time the connection first saw the file stands in.
		return firstSeen + c.firstSeen.UTC().Format(time.RFC3339Nano), nil
	}
	return "", fileProblem(c.path, err)
}

// fileProblem turns a failure to reach the file into a model.Error. It never
// creates the file.
func fileProblem(path string, err error) *model.Error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return &model.Error{Kind: model.ErrUnreachable, Message: "the file " + path + " does not exist"}
	case errors.Is(err, fs.ErrPermission):
		return &model.Error{Kind: model.ErrUnreachable, Message: "the file " + path + " cannot be opened by this user"}
	}
	return &model.Error{Kind: model.ErrUnreachable, Message: "the file " + path + " cannot be read: " + err.Error()}
}

// checkFile makes sure that the path names an existing file, not a folder.
func checkFile(path string) *model.Error {
	info, err := os.Stat(path)
	if err != nil {
		return fileProblem(path, err)
	}
	if info.IsDir() {
		return &model.Error{Kind: model.ErrUnreachable, Message: path + " is a folder, not a database file"}
	}
	return nil
}

// evidence is the database's evidence as read now (§3.2): the base name as
// its name, the file's identity in place of a creation date, and the full
// path as the server's name. There is no GUID: SQLite has none, and none is
// made up.
func (c *conn) evidence() (model.DatabaseEvidence, error) {
	identity, err := c.fileIdentity()
	if err != nil {
		return model.DatabaseEvidence{}, err
	}
	evidence := model.DatabaseEvidence{Name: c.name, CreateDate: identity, State: "ONLINE", ServerName: c.path}
	if strings.HasPrefix(identity, firstSeen) {
		evidence.Note = "The operating system gives no identity of the file here, so the time Troth first saw it stands in, which tells nothing after Troth restarts."
	}
	return evidence, nil
}

// systemUser names the operating system user, who is the only principal a
// file has: whoever can open the file can read all of it.
func systemUser() string {
	if current, err := user.Current(); err == nil && current.Username != "" {
		return current.Username
	}
	for _, name := range []string{"USER", "USERNAME", "LOGNAME"} {
		if value := os.Getenv(name); value != "" {
			return value
		}
	}
	return "the operating system user (name not available)"
}

// writable says in words what this user may write: the file, and the folder
// beside it where SQLite makes its journal or WAL files. Nothing is written
// to find out. An empty list means that the file itself is read-only.
func writable(path string) []string {
	if !platform.CanWrite(path, false) {
		return nil
	}
	rights := []string{"change the database file"}
	folder := filepath.Dir(path)
	if platform.CanWrite(folder, true) {
		return append(rights, "make the journal and WAL files SQLite needs in the folder "+folder)
	}
	return append(rights, "but not make files in the folder "+folder+", so SQLite may be unable to write a journal and refuse a change")
}

// sameName reports whether two names are equal as SQLite compares names:
// without regard to case, in ASCII letters only.
func sameName(a, b string) bool { return foldName(a) == foldName(b) }

func foldName(name string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, name)
}
