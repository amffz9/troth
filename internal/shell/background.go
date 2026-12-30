package shell

import (
	"context"
	_ "embed"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Closing the window need not end the program. While an editor or an assistant
// gets names from Troth it goes on without a window, shown by an icon in the
// system's notification area, whose menu opens the window again or quits. It
// ends by itself once nobody has used it for a while.
//
// Without a window nobody can answer a question or look at a result. So the
// closing window's queries end with it, exactly as when the program ends
// (closing.go); the connections stay.

const (
	// unusedFor is how long the program waits for an editor to come back, for
	// example one that is being restarted.
	unusedFor = 2 * time.Minute
	// usedCheckEvery is how often it looks whether anybody uses it.
	usedCheckEvery = 5 * time.Second
)

//go:embed trayicon.png
var trayIcon []byte

// afterClosing decides what follows a closed window: the program goes on
// without one, or ends.
func (w *Window) afterClosing() {
	w.mu.Lock()
	w.win = nil
	quits := w.quitAsked || !w.bridge.staysRunning() || !w.isUsed()
	w.mu.Unlock()
	w.bridge.windowClosed()
	if quits {
		w.app.Quit()
		return
	}
	w.bridge.endQueries(context.Background())
	w.goOnWithoutWindow()
}

// goOnWithoutWindow shows the icon and watches whether anybody uses the program.
func (w *Window) goOnWithoutWindow() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.win != nil {
		return // opened again meanwhile
	}
	w.showTray()
	go w.quitWhenUnused(unusedFor, usedCheckEvery)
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

// showTray puts the icon there. w.mu is held.
func (w *Window) showTray() {
	if w.tray != nil {
		return
	}
	menu := w.app.NewMenu()
	menu.Add("Open " + w.options.Title).OnClick(func(*application.Context) { go w.bringForward() })
	menu.AddSeparator()
	menu.Add("Quit " + w.options.Title).OnClick(func(*application.Context) { go w.app.Quit() })

	w.tray = w.app.SystemTray.New()
	w.tray.SetIcon(trayIcon)
	w.tray.SetTooltip(w.options.Title + " is running for your editors")
	w.tray.SetMenu(menu)
	w.tray.OnClick(func() { go w.bringForward() })
	w.tray.OnRightClick(w.tray.OpenMenu)
}

// removeTray takes the icon away. w.mu is held.
func (w *Window) removeTray() {
	if w.tray != nil {
		tray := w.tray
		w.tray = nil
		application.InvokeSync(tray.Destroy)
	}
}
