//go:build darwin || linux

package platform

import (
	"os"
	"syscall"
)

func ownedByCurrentUser(info os.FileInfo) bool {
	sys, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(sys.Uid) == os.Getuid()
}
