package platform

import (
	"errors"
	"os"
	"path/filepath"
)

const shortcutModifier = "Ctrl"

func defaultFolders(app string) (Folders, error) {
	roaming := os.Getenv("AppData")
	local := os.Getenv("LocalAppData")
	if roaming == "" || local == "" {
		return Folders{}, errors.New("AppData or LocalAppData is not set")
	}
	return Folders{
		Config: filepath.Join(roaming, app),
		Logs:   filepath.Join(local, app, "Logs"),
	}, nil
}
