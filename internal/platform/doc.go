// Package platform holds everything that differs between operating systems:
// the credential store, the private config and log folders, the single-instance
// check, the shortcut modifier, and a file's identity in the file system. No other package may test which system it
// runs on (design §8.1).
//
// Reading order:
//
//   - platform.go: system information, the folders of §8.1 and how they are
//     made readable only by the current user.
//   - credentials.go: passwords in the system credential store, keyed by
//     connection profile, with a clear answer when no store is available.
//   - instance.go: one running copy per user; a second copy tells the first
//     what is wanted, such as its window, and exits.
//   - signin.go, signin_windows.go, signin_other.go: starting when the user
//     signs in.
//   - folders_windows.go, folders_darwin.go, folders_linux.go: where the
//     folders are, and the shortcut modifier, per system.
//   - private_windows.go, private_unix.go, owner_unix.go: restricting a folder
//     to the current user.
//   - instance_windows.go, instance_unix.go: the single-instance channel, a
//     named pipe on Windows and a lock file with a Unix socket elsewhere.
//   - fileid.go, fileid_windows.go, fileid_unix.go, fileid_other.go: a file's
//     identity (volume and file index, or device and inode) and whether this
//     user may write it, for a database that keeps no identity of its own.
//   - platform_test.go: rows D2 to D4 of §9.
package platform
