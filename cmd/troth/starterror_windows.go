package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// showMessage shows the message in a system message box, because a release
// build has no console, and also writes it to standard error for runs from a
// terminal. It returns when the user has closed the box.
func showMessage(title, message string) {
	fmt.Fprintln(os.Stderr, "troth:", message)
	text, textErr := windows.UTF16PtrFromString(message)
	caption, titleErr := windows.UTF16PtrFromString(title)
	if textErr != nil || titleErr != nil {
		return
	}
	_, _ = windows.MessageBox(0, text, caption, windows.MB_OK|windows.MB_ICONERROR|windows.MB_SETFOREGROUND)
}

// askYesNo asks in a message box. Closing it is a no.
func askYesNo(question string) bool {
	text, textErr := windows.UTF16PtrFromString(question)
	caption, titleErr := windows.UTF16PtrFromString("Troth")
	if textErr != nil || titleErr != nil {
		return false
	}
	const yes = 6 // IDYES
	answer, _ := windows.MessageBox(0, text, caption, windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_SETFOREGROUND)
	return answer == yes
}
