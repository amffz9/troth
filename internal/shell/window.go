package shell

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// Service is the one object bound into the window. Its method names are part
// of the window's code: troth/internal/shell.Service.Invoke and .Events.
type Service struct {
	bridge   *Bridge
	setTheme func(string)
}

// Invoke runs one core call in process.
func (s *Service) Invoke(ctx context.Context, method string, args json.RawMessage) Reply {
	return s.bridge.Invoke(ctx, method, args)
}

// Events waits up to 20 seconds for events after since.
func (s *Service) Events(ctx context.Context, since uint64) EventBatch {
	return s.bridge.Events(ctx, since, 20*time.Second)
}

// SetWindowTheme keeps the native Windows caption in step with Appearance.
func (s *Service) SetWindowTheme(theme string) {
	if s.setTheme != nil {
		s.setTheme(theme)
	}
}

// Window is the desktop window, and the program around it that can go on
// without one (background.go).
type Window struct {
	app        *application.App
	bridge     *Bridge
	service    *Service
	pages      *pageWatch
	options    WindowOptions
	winOptions application.WebviewWindowOptions
	attach     func(*application.WebviewWindow, *Service) // see configureWindowFrame

	mu        sync.Mutex
	win       *application.WebviewWindow // nil while there is none
	quitAsked bool                       // the user wants to end the program, not only the window
}

// WindowOptions configure the desktop window.
type WindowOptions struct {
	Title  string
	Dist   fs.FS        // built frontend files, index.html at the root
	Logger *slog.Logger // receives Wails' own messages; never core data
	// Activation is how a second copy of the program brings this window
	// forward. May be nil.
	Activation *Activation
	// StartsClosed starts the program without a window.
	StartsClosed bool
	// EndsUnused ends a program that started closed once IsUsed has said for a
	// while that nobody uses it, and no window was opened.
	EndsUnused bool
	IsUsed     func() bool
}

// NewWindow prepares the Wails application. Run blocks until it closes.
func NewWindow(bridge *Bridge, options WindowOptions) *Window {
	// A development server address in the environment would replace the
	// embedded files with someone else's page, which could then call the core.
	_ = os.Unsetenv("FRONTEND_DEVSERVER_URL")
	_ = os.Unsetenv("WAILS_INTERNAL_DEV_READY_TOKEN")

	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	w := &Window{bridge: bridge, service: &Service{bridge: bridge}, pages: &pageWatch{}, options: options}
	appOptions := application.Options{
		Name:     "Troth",
		Services: []application.Service{application.NewService(w.service)},
		Assets:   application.AssetOptions{Handler: Assets(options.Dist), Middleware: w.pages.guard, DisableLogging: true},
		Logger:   logger,
		LogLevel: slog.LevelWarn,
		// Whether the program ends with its window is decided in afterClosing.
		Windows: application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		Linux:   application.LinuxOptions{DisableQuitOnLastWindowClosed: true},
		Mac:     application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
		// Quitting without closing the window first, as Cmd+Q does on a Mac.
		ShouldQuit: w.mayQuit,
	}
	w.winOptions = application.WebviewWindowOptions{
		Name:                       "main",
		Title:                      options.Title,
		Width:                      1440,
		Height:                     900,
		MinWidth:                   720,
		MinHeight:                  420,
		URL:                        "/",
		DefaultContextMenuDisabled: true,
	}
	w.attach = configureWindowFrame(&appOptions, &w.winOptions)
	w.app = application.New(appOptions)
	bridge.onQuit(w.app.Quit)
	if options.StartsClosed {
		bridge.windowClosed()
	} else {
		w.win = w.app.Window.NewWithOptions(w.winOptions)
		w.attach(w.win, w.service)
		w.setUp(w.win)
	}
	w.showTray()
	// A click on the program's icon in a Mac's Dock.
	w.app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { go w.bringForward() })
	w.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		if options.StartsClosed && options.EndsUnused {
			go w.quitWhenUnused(unusedFor, usedCheckEvery)
		}
		if options.Activation != nil {
			options.Activation.ready(w.bringForward) // before this event Wails cannot show or focus the window
		}
	})
	return w
}

// setUp gives a new window what it needs beside its page.
func (w *Window) setUp(win *application.WebviewWindow) {
	returnToOwnPage(win, w.pages)
	w.askBeforeClosing(win)
	offerSaveDialog(w.app, win, w.bridge)
	offerOpenDialog(w.app, win, w.bridge)
}

// mayQuit decides about a request to end the program.
func (w *Window) mayQuit() bool {
	w.mu.Lock()
	w.quitAsked = true
	w.mu.Unlock()
	return w.bridge.mayClose(true)
}

// returnToOwnPage goes back to the program's page whenever the web view has
// loaded another, for example a file dropped on the window. Wails reports a
// finished page only after the fact; ownPagesOnly is what keeps that page away
// from the core. Only Windows is covered: how the other web views ask for the
// program's page was not checked, and a wrong guess would reload without end.
func returnToOwnPage(win *application.WebviewWindow, pages *pageWatch) {
	win.OnWindowEvent(events.Windows.WebViewNavigationCompleted, func(*application.WindowEvent) {
		if pages.foreignPageLoaded() {
			win.SetURL("/")
		}
	})
}

// askBeforeClosing keeps the window open until the user has answered, when
// closing would undo something (closing.go).
func (w *Window) askBeforeClosing(win *application.WebviewWindow) {
	w.bridge.windowOpened(win.Close)
	win.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if w.bridge.mayClose(false) {
			go w.afterClosing()
			return
		}
		w.mu.Lock()
		w.quitAsked = false // this asks for the window alone, whatever was asked before
		w.mu.Unlock()
		event.Cancel()
	})
}

// bringForward shows the window above others, and opens one if there is none.
// A second copy of the program asks for it, and an editor that wants to show
// something.
func (w *Window) bringForward() {
	w.mu.Lock()
	win := w.win
	if win == nil {
		win = w.openAgain()
	}
	w.mu.Unlock()
	if win.IsMinimised() {
		win.Restore()
	}
	win.Show()
	win.Focus()
}

// openAgain makes a new window in a program that runs without one. It is
// shown by the caller, once everything is attached. w.mu is held.
func (w *Window) openAgain() *application.WebviewWindow {
	options := w.winOptions
	options.Hidden = true
	win := w.app.Window.NewWithOptions(options)
	application.InvokeSync(func() { w.attach(win, w.service) }) // the frame belongs to that thread
	w.setUp(win)
	w.win = win
	w.quitAsked = false
	return win
}

// Run shows the window and blocks until the program ends.
func (w *Window) Run() error { return w.app.Run() }
