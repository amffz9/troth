package shell

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The system's own dialog for choosing a database file, for an engine that
// opens a file (SQLite). Only the desktop window has it; in the development
// server and the browser tests the path is typed. The path chosen only fills
// the field: the core checks it when the connection is saved.

// FileChoice is what the user chose in the dialog.
type FileChoice struct {
	Path      string `json:"path"`
	Cancelled bool   `json:"cancelled"`
	NoDialog  bool   `json:"noDialog"` // there is no dialog to show here
}

type chooseDatabaseFileArgs struct {
	Current string `json:"current"` // the path in the field, whose folder the dialog starts in
}

// openDialog shows the dialog, starting in a folder, and returns the path
// chosen, or "" when the user cancelled.
type openDialog func(folder string) (string, error)

func init() {
	methods["chooseDatabaseFile"] = takes(func(ctx context.Context, b *Bridge, args chooseDatabaseFileArgs) (any, error) {
		return b.chooseDatabaseFile(ctx, args)
	})
}

func (b *Bridge) chooseDatabaseFile(_ context.Context, args chooseDatabaseFileArgs) (FileChoice, error) {
	b.mu.Lock()
	show := b.openDialog
	b.mu.Unlock()
	if show == nil {
		return FileChoice{NoDialog: true}, nil
	}
	folder := ""
	if current := strings.TrimSpace(args.Current); filepath.IsAbs(current) {
		folder = filepath.Dir(current)
	}
	path, err := show(folder)
	if err != nil {
		return FileChoice{}, err
	}
	if path == "" {
		return FileChoice{Cancelled: true}, nil
	}
	return FileChoice{Path: path}, nil
}

// offerOpenDialog gives the bridge the system's dialog, shown over the window.
func offerOpenDialog(app *application.App, win *application.WebviewWindow, bridge *Bridge) {
	bridge.mu.Lock()
	defer bridge.mu.Unlock()
	bridge.openDialog = func(folder string) (string, error) {
		path, err := app.Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
			CanChooseFiles: true,
			Title:          "Choose the database file",
			ButtonText:     "Choose",
			Directory:      folder,
			Filters: []application.FileFilter{
				{DisplayName: "SQLite databases (*.db, *.sqlite, *.sqlite3)", Pattern: "*.db;*.sqlite;*.sqlite3"},
				{DisplayName: "All files (*.*)", Pattern: "*.*"},
			},
			Window: win,
		}).PromptForSingleSelection()
		if err != nil && err.Error() == cancelledByUser {
			return "", nil
		}
		return path, err
	}
}
