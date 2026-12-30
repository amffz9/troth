//go:build darwin || linux

package platform

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// On macOS and Linux the slot is an exclusive lock on a file in the private
// config folder, and the first copy listens on a Unix socket next to it.
func acquire(instance *Instance, name, dir string) (bool, error) {
	if err := EnsurePrivateDir(dir); err != nil {
		return false, err
	}
	lockPath := filepath.Join(dir, name+".lock")
	sockPath := socketPath(name, dir)

	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false, err
	}
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lockFile.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return false, nil
		}
		return false, err
	}
	_ = os.Remove(sockPath) // left by a copy that did not exit cleanly
	listener, err := net.Listen("unix", sockPath)
	if err != nil {
		lockFile.Close()
		return false, err
	}
	_ = os.Chmod(sockPath, 0o600)
	go func() {
		for {
			peer, err := listener.Accept()
			if err != nil {
				return
			}
			_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
			buf, _ := io.ReadAll(io.LimitReader(peer, longestWish))
			peer.Close()
			instance.hear(string(buf))
		}
	}()
	instance.closeFn = func() error {
		listener.Close()
		_ = os.Remove(sockPath)
		return lockFile.Close()
	}
	return true, nil
}

func socketPath(name, dir string) string { return filepath.Join(dir, name+".sock") }

// tellFirst gives the first copy the message. It keeps trying for a while: that
// copy may have the lock and not listen yet.
func tellFirst(name, dir, message string) error {
	sockPath := socketPath(name, dir)
	deadline := time.Now().Add(3 * time.Second)
	for {
		peer, err := net.DialTimeout("unix", sockPath, time.Second)
		if err == nil {
			defer peer.Close()
			_, err = peer.Write([]byte(message))
			return err
		}
		if time.Now().After(deadline) {
			return errors.New("another copy is running but did not answer")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
