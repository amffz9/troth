package platform

import "golang.org/x/sys/windows"

var allowSetForegroundWindow = windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow")

// LetOthersComeForward lets another process put its window in front. Windows
// allows that only to the program the user is working with, and only this one
// can pass it on. So whoever got the user's click calls this before it asks
// another process to show something. It lasts until the user's next click or key.
func LetOthersComeForward() {
	const anyProcess = 0xffffffff // ASFW_ANY: the process may not have started yet
	_, _, _ = allowSetForegroundWindow.Call(anyProcess)
}
