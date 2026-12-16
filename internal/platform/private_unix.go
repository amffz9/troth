//go:build darwin || linux

package platform

import (
	"fmt"
	"os"
)

func restrictToUser(dir string) error {
	return os.Chmod(dir, 0o700)
}

func checkPrivate(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: mode %v", ErrNotPrivate, info.Mode().Perm())
	}
	if !ownedByCurrentUser(info) {
		return fmt.Errorf("%w: owned by another user", ErrNotPrivate)
	}
	return nil
}
