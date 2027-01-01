package shell

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"github.com/wailsapp/wails/v3/pkg/application"

	"troth/internal/api"
)

// The system's own dialog for choosing where an exported result goes. Only
// the desktop window has it; the development server and the browser tests
// have none, and the window copies to the clipboard instead. The path that
// comes back goes to the core, which writes there and nowhere else.

// ExportChoice is what the user chose in the dialog.
type ExportChoice struct {
	Path string `json:"path"`
	// Replace is set when the file is there already and the dialog has asked
	// the user whether to replace it, as the dialog of Windows does.
	Replace bool `json:"replace"`
	// Cancelled is set when the user closed the dialog without choosing.
	Cancelled bool `json:"cancelled"`
	// NoDialog is set where there is no dialog to show.
	NoDialog bool `json:"noDialog"`
}

type chooseExportFileArgs struct {
	Format api.ExportFormat `json:"format"`
	Name   string           `json:"name"` // what the file is called at first
}

// saveDialog shows the dialog and returns the path chosen, or "" when the
// user cancelled.
type saveDialog func(name string, format api.ExportFormat) (string, error)

var formatNames = map[api.ExportFormat]struct{ label, extension string }{
	api.ExportCSV:  {"CSV", "csv"},
	api.ExportTSV:  {"Tab-separated text", "tsv"},
	api.ExportJSON: {"JSON", "json"},
	api.ExportSQL:  {"SQL", "sql"},
}

func (b *Bridge) chooseExportFile(_ context.Context, args chooseExportFileArgs) (ExportChoice, error) {
	format, known := formatNames[args.Format]
	if !known {
		return ExportChoice{}, errors.New("there is no such format")
	}
	b.mu.Lock()
	show := b.saveDialog
	b.mu.Unlock()
	if show == nil {
		return ExportChoice{NoDialog: true}, nil
	}
	name := fileName(args.Name)
	path, err := show(strings.TrimSuffix(name, "."+format.extension)+"."+format.extension, args.Format)
	if err != nil {
		return ExportChoice{}, err
	}
	if path == "" {
		return ExportChoice{Cancelled: true}, nil
	}
	_, statErr := os.Stat(path)
	return ExportChoice{Path: path, Replace: statErr == nil && dialogAsksBeforeReplacing}, nil
}

// fileName makes the name of a query or a table into one a file can have on
// every system. A query's name can come from an assistant that suggested it.
func fileName(given string) string {
	allowed := strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || strings.ContainsRune(`<>:"|?*`, r) {
			return ' '
		}
		return r
	}, filepath.Base(given))
	name := strings.Join(strings.Fields(allowed), " ")
	if name == "" || name == "." {
		return "result"
	}
	return name
}

// showSaveDialog shows the system's dialog over the window, in its process.
func showSaveDialog(app *application.App, win *application.WebviewWindow, name string, chosen api.ExportFormat) (string, error) {
	format := formatNames[chosen]
	path, err := app.Dialog.SaveFileWithOptions(&application.SaveFileDialogOptions{
		CanCreateDirectories: true,
		Title:                "Export the result",
		Filename:             name,
		ButtonText:           "Export",
		Filters:              []application.FileFilter{{DisplayName: format.label + " (*." + format.extension + ")", Pattern: "*." + format.extension}},
		Window:               win,
	}).PromptForSingleSelection()
	if err != nil && err.Error() == cancelledByUser {
		return "", nil
	}
	return path, err
}

// dialogAsksBeforeReplacing is set where the dialog itself asks before it
// returns a file that exists: on Windows, whose dialog keeps the system's
// overwrite prompt. Elsewhere this was not checked, so the window asks.
var dialogAsksBeforeReplacing = runtime.GOOS == "windows"

// cancelledByUser is the error of the Windows dialog when it is closed; its
// package is internal to Wails, so it is known by its text.
const cancelledByUser = "cancelled by user"
