package shell

import (
	_ "embed"
	"log/slog"
	"runtime"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// Background is Troth's own process: it owns the core and everything else that
// lasts, and has no window. An icon in the system's notification area (the
// menu bar on a Mac) is there as long as it runs; its menu opens the window or
// quits. The window is a process of its own (desktop.go), so that a web view
// that fails takes no connection, transaction or editor with it.
//
// Closing the window leaves the program running, unless the user has turned
// that off, so that editors and assistants keep their names and connections
// stay open. Its queries end with it, since without a window nobody can answer
// a question or look at a result.
//
// A program that an editor started, and whose window nobody has opened, ends
// by itself once nobody uses it: nobody asked for it to stay.
type Background struct {
	app     *application.App
	desktop *Desktop
	options BackgroundOptions
}

// BackgroundOptions configure the program.
type BackgroundOptions struct {
	Title  string
	Logger *slog.Logger // receives Wails' own messages; never core data
	// Activation is how a second copy of the program asks for the window.
	Activation *Activation
	// StartsClosed starts without the window.
	StartsClosed bool
	// EndsUnused ends a program that started closed once IsUsed has said for a
	// while that nobody uses it, and no window was opened.
	EndsUnused bool
	IsUsed     func() bool
	// EndWanted tells that a newer copy of the program is to take over.
	EndWanted <-chan struct{}
	// StartWindow and Tell are those of DesktopOptions.
	StartWindow func() (*WindowProcess, error)
	Tell        func(message string)
}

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

// NewBackground prepares the program. Run blocks until it ends.
func NewBackground(bridge *Bridge, options BackgroundOptions) *Background {
	b := &Background{options: options}
	b.desktop = NewDesktop(bridge, DesktopOptions{
		Start: options.StartWindow, Quit: func() { b.app.Quit() }, Tell: options.Tell, Logger: options.Logger,
	})
	appOptions := applicationOptions(options.Logger)
	appOptions.ShouldQuit = b.desktop.MayQuit
	// The window has a place in the Dock, and this process none.
	appOptions.Mac.ActivationPolicy = application.ActivationPolicyAccessory
	b.app = application.New(appOptions)
	bridge.onQuit(b.app.Quit)
	b.showTray()
	// Troth was opened again on a Mac, which starts no second copy.
	b.app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { go b.desktop.Show() })
	b.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		if options.StartsClosed && options.EndsUnused {
			go b.quitWhenUnused(unusedFor, usedCheckEvery)
		}
		if !options.StartsClosed {
			options.Activation.Request()
		}
		options.Activation.ready(b.desktop.Show)
		go func() {
			for range options.EndWanted {
				go b.desktop.ComeForward() // the user may have to answer something in it
				b.app.Quit()
			}
		}()
	})
	return b
}

// Run blocks until the program ends.
func (b *Background) Run() error { return b.app.Run() }

// quitWhenUnused ends the program when nobody has used it for a time. It
// returns once a window was opened.
func (b *Background) quitWhenUnused(limit, every time.Duration) {
	used := time.Now()
	for {
		time.Sleep(every)
		if b.desktop.WasOpened() {
			return
		}
		if b.options.IsUsed != nil && b.options.IsUsed() {
			used = time.Now()
		} else if time.Since(used) >= limit {
			b.app.Quit()
			return
		}
	}
}

// showTray puts the icon there, until the program ends.
func (b *Background) showTray() {
	menu := b.app.NewMenu()
	menu.Add("Open " + b.options.Title).OnClick(func(*application.Context) { go b.desktop.Show() })
	menu.AddSeparator()
	menu.Add("Quit " + b.options.Title).OnClick(func(*application.Context) { go b.app.Quit() })

	icon := trayIconLarge
	if runtime.GOOS == "windows" {
		icon = trayIcon
	}
	tray := b.app.SystemTray.New()
	tray.SetIcon(icon)
	tray.SetTooltip(b.options.Title)
	tray.SetMenu(menu)
	tray.OnClick(func() { go b.desktop.Show() })
	tray.OnRightClick(tray.OpenMenu)
}
