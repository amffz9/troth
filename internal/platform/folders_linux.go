package platform

import (
	"os"
	"path/filepath"
	"strings"
)

const shortcutModifier = "Ctrl"

// defaultFolders follows the XDG base directory rules: config in
// $XDG_CONFIG_HOME, logs in $XDG_STATE_HOME. Relative values are ignored, as
// the specification requires.
func defaultFolders(app string) (Folders, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Folders{}, err
	}
	name := strings.ToLower(app)
	return Folders{
		Config: filepath.Join(xdg("XDG_CONFIG_HOME", filepath.Join(home, ".config")), name),
		Logs:   filepath.Join(xdg("XDG_STATE_HOME", filepath.Join(home, ".local", "state")), name, "logs"),
	}, nil
}

func xdg(env, fallback string) string {
	if v := os.Getenv(env); v != "" && filepath.IsAbs(v) {
		return v
	}
	return fallback
}
