package shell

import (
	"context"
	_ "embed"
	"runtime"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Troth is a program in the background, with a window onto it. An icon in the
// system's notification area (the menu bar on a Mac) is there as long as the
// program runs; its menu opens the window or quits. Closing the window leaves
// the program running, unless the user has turned that off, so that editors
// and assistants keep their names and connections stay open.
//
// Without a window nobody can answer a question or look at a result. So the
// closing window's queries end with it, exactly as when the program ends
// (closing.go).
//
// A program that an editor started, and whose window nobody has opened, ends
// by itself once nobody uses it: nobody asked for it to stay.

const (
	// unusedFor is how long the program waits for an editor to come back, for
	// example one that is being restarted.
	unusedFor = 2 * time.Minute
	// usedCheckEvery is how often it looks whether anybody uses it.
	usedCheckEvery = 5 * time.Second
)

// The program's own icon (build/windows-icon.ps1), in the two sizes the
// systems want: Windows scales pictures badly, so it gets one of its own size.
var (
	//go:embed trayicon.png
	trayIcon []byte
	//go:embed trayicon_large.png
	trayIconLarge []byte
)

// afterClosing decides what follows a closed window: the program goes on
// without one, or ends.
func (w *Window) afterClosing() {
	w.mu.Lock()
	w.win = nil
	quits := w.quitAsked || !w.bridge.staysRunning()
	w.mu.Unlock()
	w.bridge.windowClosed()
	if quits {
		w.app.Quit()
		return
	}
	w.bridge.endQueries(context.Background())
}

// isUsed reports whether an editor or an assistant uses the program now.
func (w *Window) isUsed() bool { return w.options.IsUsed != nil && w.options.IsUsed() }

// quitWhenUnused ends the program when nobody has used it for a time. It
// returns when there is a window again.
func (w *Window) quitWhenUnused(limit, every time.Duration) {
	used := time.Now()
	for {
		time.Sleep(every)
		if w.hasWindow() {
			return
		}
		if w.isUsed() {
			used = time.Now()
		} else if time.Since(used) >= limit {
			w.app.Quit()
			return
		}
	}
}

func (w *Window) hasWindow() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil
}

// showTray puts the icon there, until the program ends.
func (w *Window) showTray() {
	menu := w.app.NewMenu()
	menu.Add("Open " + w.options.Title).OnClick(func(*application.Context) { go w.bringForward() })
	menu.AddSeparator()
	menu.Add("Quit " + w.options.Title).OnClick(func(*application.Context) { go w.app.Quit() })

	icon := trayIconLarge
	if runtime.GOOS == "windows" {
		icon = trayIcon
	}
	tray := w.app.SystemTray.New()
	tray.SetIcon(icon)
	tray.SetTooltip(w.options.Title)
	tray.SetMenu(menu)
	tray.OnClick(func() { go w.bringForward() })
	tray.OnRightClick(tray.OpenMenu)
}
