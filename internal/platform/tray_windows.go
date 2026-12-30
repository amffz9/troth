package platform

import "os/exec"

// ShowTraySettings opens the page of the Windows settings where the user can
// put Troth's icon beside the clock. Windows hides new icons behind an arrow
// and leaves it to the user, not to the program, to bring one out.
func ShowTraySettings() error {
	command := exec.Command("rundll32", "url.dll,FileProtocolHandler", "ms-settings:taskbar")
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }() // so that the finished process is not left behind
	return nil
}
