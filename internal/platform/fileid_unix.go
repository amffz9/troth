//go:build unix

package platform

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// FileIdentity reads the device and inode, which together name the file on
// this machine.
func FileIdentity(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", ErrNoFileIdentity
	}
	return fmt.Sprintf("device %d inode %d", uint64(stat.Dev), uint64(stat.Ino)), nil
}

// CanWrite asks the system whether this user may write the file, or make a
// file in the folder. Nothing is written.
func CanWrite(path string, folder bool) bool {
	mode := uint32(unix.W_OK)
	if folder {
		mode |= unix.X_OK
	}
	return unix.Access(path, mode) == nil
}
