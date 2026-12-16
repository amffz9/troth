package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// showStartErrorWindow shows the message in a system message box, because a
// release build has no console, and also writes it to standard error for
// runs from a terminal.
func showStartErrorWindow(message string) {
	fmt.Fprintln(os.Stderr, "troth:", message)
	text, textErr := windows.UTF16PtrFromString(message)
	title, titleErr := windows.UTF16PtrFromString("Troth could not start")
	if textErr != nil || titleErr != nil {
		return
	}
	_, _ = windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR|windows.MB_SETFOREGROUND)
}
