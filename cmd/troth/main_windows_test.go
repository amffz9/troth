package main

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Minimising a window and asking whether it is minimised, which is how the
// test sees that a second copy really brought the first one's window forward.

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	showWindowAsync = user32.NewProc("ShowWindowAsync")
	isIconic        = user32.NewProc("IsIconic")
	getWindowTextW  = user32.NewProc("GetWindowTextW")
	postMessageW    = user32.NewProc("PostMessageW")
)

const (
	swMinimise = 6
	wmClose    = 0x10
)

// findWindow returns Troth's window. pid is the program, and the window is of a
// process that it started.
func findWindow(pid int, title string) (uintptr, error) {
	child, err := childOf(pid)
	if err != nil {
		return 0, err
	}
	return windowOf(child, title)
}

// childOf returns the process that Troth, as process pid, shows its window in.
func childOf(pid int) (int, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if int(entry.ParentProcessID) == pid && windows.UTF16ToString(entry.ExeFile[:]) == "troth.exe" {
			return int(entry.ProcessID), nil
		}
	}
	return 0, fmt.Errorf("process %d has started no window", pid)
}

// windowOf returns the visible window of a process that has this title.
func windowOf(pid int, title string) (uintptr, error) {
	var found windows.HWND
	visit := syscall.NewCallback(func(window windows.HWND, _ uintptr) uintptr {
		var owner uint32
		_, _ = windows.GetWindowThreadProcessId(window, &owner)
		if int(owner) == pid && windows.IsWindowVisible(window) && windowTitle(window) == title {
			found = window
			return 0 // stop
		}
		return 1 // go on
	})
	_ = windows.EnumWindows(visit, nil) // reports an error when stopped early
	if found == 0 {
		return 0, fmt.Errorf("process %d has no visible window titled %q", pid, title)
	}
	return uintptr(found), nil
}

func windowTitle(window windows.HWND) string {
	var text [256]uint16
	_, _, _ = getWindowTextW.Call(uintptr(window), uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)))
	return windows.UTF16ToString(text[:])
}

func minimise(window uintptr) { _, _, _ = showWindowAsync.Call(window, swMinimise) }

// closeWindow asks a window to close, as its close button does.
func closeWindow(window uintptr) { _, _, _ = postMessageW.Call(window, wmClose, 0, 0) }

func isMinimised(window uintptr) bool {
	answer, _, _ := isIconic.Call(window)
	return answer != 0
}
