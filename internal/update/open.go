package update

import (
	"os/exec"
	"runtime"
)

// OpenReleasePage shows the releases page in the user's browser. The address
// is fixed, so nothing read from the network reaches the command.
func (Checker) OpenReleasePage() error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", ReleasesPage)
	case "darwin":
		command = exec.Command("open", ReleasesPage)
	default:
		command = exec.Command("xdg-open", ReleasesPage)
	}
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }() // so that the finished process is not left behind
	return nil
}
