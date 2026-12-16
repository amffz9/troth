// What the user sees when Troth cannot start. A release build on Windows has
// no console, so the message must appear in a window of its own (design §2,
// R8: every failure is shown where the user is looking, with its reason).

package main

import (
	"errors"
	"path/filepath"
	"strings"

	"troth/internal/config"
)

// startErrorMessage explains a failed start of the real core in plain words.
// It names the settings file when the store reports which one is damaged, and
// the settings folder otherwise, so the user knows what to move aside.
func startErrorMessage(err error, configDir string) string {
	var message strings.Builder
	message.WriteString("Troth could not start, so no connection was opened.\n\n")
	message.WriteString(err.Error())
	message.WriteString("\n\n")
	var corrupt *config.CorruptError
	if errors.As(err, &corrupt) {
		message.WriteString("File: " + filepath.Join(configDir, corrupt.File) + "\n\n")
		message.WriteString("Move this file elsewhere to start with no saved connections, or restore a copy of it. Troth has not changed it.")
	} else {
		message.WriteString("Settings folder: " + configDir)
	}
	return message.String()
}
