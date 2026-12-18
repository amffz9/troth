package platform

import "errors"

// A file's identity in the file system, for a database that keeps none of its
// own (SQLite): on Windows the volume serial number and the file index, on
// Unix the device and inode (fileid_windows.go, fileid_unix.go). Both stay the
// same while the file is changed in place and change when another file is put
// in its place. CanWrite tells whether this user may write a file or add one
// to a folder, without writing anything.

// ErrNoFileIdentity says that the system gives no file identity this program
// can read.
var ErrNoFileIdentity = errors.New("the operating system gives no file identity")
