package platform

import (
	"os"
	"path/filepath"
)

const shortcutModifier = "Cmd"

func defaultFolders(app string) (Folders, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Folders{}, err
	}
	return Folders{
		Config: filepath.Join(home, "Library", "Application Support", app),
		Logs:   filepath.Join(home, "Library", "Logs", app),
	}, nil
}
