package shell

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"os"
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

// Window is a running desktop window.
type Window struct {
	app *application.App
	win *application.WebviewWindow
}

// WindowOptions configure the desktop window.
type WindowOptions struct {
	Title  string
	Dist   fs.FS        // built frontend files, index.html at the root
	Logger *slog.Logger // receives Wails' own messages; never core data
	// Activation is how a second copy of the program brings this window
	// forward. May be nil.
	Activation *Activation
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
	pages := &pageWatch{}
	service := &Service{bridge: bridge}
	appOptions := application.Options{
		Name:     "Troth",
		Services: []application.Service{application.NewService(service)},
		Assets:   application.AssetOptions{Handler: Assets(options.Dist), Middleware: pages.guard, DisableLogging: true},
		Logger:   logger,
		LogLevel: slog.LevelWarn,
		Mac:      application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		// Quitting without closing the window first, as Cmd+Q does on a Mac.
		ShouldQuit: bridge.mayClose,
	}
	winOptions := application.WebviewWindowOptions{
		Name:                       "main",
		Title:                      options.Title,
		Width:                      1440,
		Height:                     900,
		MinWidth:                   720,
		MinHeight:                  420,
		URL:                        "/",
		DefaultContextMenuDisabled: true,
	}
	attachFrame := configureWindowFrame(&appOptions, &winOptions)
	app := application.New(appOptions)
	win := app.Window.NewWithOptions(winOptions)
	attachFrame(win, service)
	returnToOwnPage(win, pages)
	askBeforeClosing(win, bridge)
	offerSaveDialog(app, win, bridge)
	offerOpenDialog(app, win, bridge)
	window := &Window{app: app, win: win}
	if options.Activation != nil {
		// Before this event Wails cannot show or focus the window.
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
			options.Activation.ready(window.bringForward)
		})
	}
	return window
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
func askBeforeClosing(win *application.WebviewWindow, bridge *Bridge) {
	bridge.mu.Lock()
	bridge.closeNow = win.Close
	bridge.mu.Unlock()
	win.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if !bridge.mayClose() {
			event.Cancel()
		}
	})
}

// bringForward shows the window above others; a second copy asks for it.
func (w *Window) bringForward() {
	if w.win.IsMinimised() {
		w.win.Restore()
	}
	w.win.Show()
	w.win.Focus()
}

// Run shows the window and blocks until the user closes it.
func (w *Window) Run() error { return w.app.Run() }
