package shell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"troth/internal/platform"
)

// eventsWait is how long the program lets a page wait for events.
const eventsWait = 20 * time.Second

// Service is the one object bound into the window. Its method names are part
// of the window's code: troth/internal/shell.Service.Invoke and .Events. It
// passes every call on to the program and its answer back, unread.
type Service struct {
	program  *link
	setTheme func(string)
}

// Invoke runs one core call in the program.
func (s *Service) Invoke(ctx context.Context, method string, args json.RawMessage) (json.RawMessage, error) {
	if method == "openReleasePage" || method == "showTraySettings" {
		platform.LetOthersComeForward() // the program opens another one's window
	}
	return s.program.ask(ctx, askInvoke, invokeQuestion{Method: method, Args: args})
}

// programEnded is the batch of events of a program that is gone for good: the
// page says so and stops asking.
var programEnded = json.RawMessage(`{"seq":0,"reset":false,"events":null,"programEnded":true}`)

// Events waits up to eventsWait for events after since.
func (s *Service) Events(ctx context.Context, since uint64) (json.RawMessage, error) {
	batch, err := s.program.ask(ctx, askEvents, since)
	if errors.Is(err, errLinkEnded) {
		return programEnded, nil
	}
	return batch, err
}

// SetWindowTheme keeps the native Windows caption in step with Appearance.
func (s *Service) SetWindowTheme(theme string) {
	if s.setTheme != nil {
		s.setTheme(theme)
	}
}

// Window is the desktop window, in a process of its own. It holds nothing but
// its page: everything the page asks goes to the program, which is the other
// end of the link (desktop.go).
type Window struct {
	app     *application.App
	win     *application.WebviewWindow
	program *link
	pages   *pageWatch
	closes  atomic.Bool // the window may close, and the process ends with it
}

// WindowOptions configure the desktop window.
type WindowOptions struct {
	Title  string
	Dist   fs.FS        // built frontend files, index.html at the root
	Logger *slog.Logger // receives Wails' own messages; never core data
	// In and Out are the program's end of the link.
	In  io.Reader
	Out io.Writer
	// WebViewArgument is for the tests of the real program; else "".
	WebViewArgument string
}

// NewWindow prepares the window. Run blocks until it closes.
func NewWindow(options WindowOptions) *Window {
	// A development server address in the environment would replace the
	// embedded files with someone else's page, which could then call the core.
	_ = os.Unsetenv("FRONTEND_DEVSERVER_URL")
	_ = os.Unsetenv("WAILS_INTERNAL_DEV_READY_TOKEN")

	w := &Window{pages: &pageWatch{}}
	var activation Activation
	w.program = newLink(options.Out, map[string]answerer{
		askComeForward: func(context.Context, json.RawMessage) (any, error) {
			go activation.Request()
			return nil, nil
		},
		askClose: func(context.Context, json.RawMessage) (any, error) {
			go w.win.Close() // askBeforeClosing decides
			return nil, nil
		},
		askSaveDialog: func(_ context.Context, value json.RawMessage) (any, error) {
			var question saveQuestion
			if err := json.Unmarshal(value, &question); err != nil {
				return nil, err
			}
			return showSaveDialog(w.app, w.win, question.Name, question.Format)
		},
		askOpenDialog: func(_ context.Context, value json.RawMessage) (any, error) {
			var folder string
			if err := json.Unmarshal(value, &folder); err != nil {
				return nil, err
			}
			return showOpenDialog(w.app, w.win, folder)
		},
	})
	service := &Service{program: w.program}

	appOptions := applicationOptions(options.Logger)
	appOptions.Services = []application.Service{application.NewService(service)}
	appOptions.Assets = application.AssetOptions{Handler: Assets(options.Dist), Middleware: w.pages.guard, DisableLogging: true}
	appOptions.ShouldQuit = w.mayQuit
	if options.WebViewArgument != "" {
		appOptions.Windows.AdditionalBrowserArgs = []string{options.WebViewArgument}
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
	w.app = application.New(appOptions)
	w.win = w.app.Window.NewWithOptions(winOptions)
	attachFrame(w.win, service)
	w.returnToOwnPage()
	w.askBeforeClosing()
	// A click on the program's icon in a Mac's Dock.
	w.app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { go w.comeForward() })
	w.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		activation.ready(w.comeForward) // before this event Wails cannot show or focus the window
	})
	go w.program.listen(options.In)
	return w
}

// applicationOptions are those of both processes, with no window yet.
func applicationOptions(logger *slog.Logger) application.Options {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return application.Options{
		Name:     "Troth",
		Logger:   logger,
		LogLevel: slog.LevelWarn,
		// When a process ends is decided here and in background.go.
		Windows: application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		Linux:   application.LinuxOptions{DisableQuitOnLastWindowClosed: true},
		Mac:     application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
	}
}

// Run shows the window and blocks until it has closed.
func (w *Window) Run() error { return w.app.Run() }

// askBeforeClosing keeps the window open until the program lets it close: the
// page is asked first, when closing would undo something (closing.go). A
// program that is gone, or says nothing, holds up nobody.
func (w *Window) askBeforeClosing() {
	w.win.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		ctx, cancel := context.WithTimeout(context.Background(), answersWithin)
		defer cancel()
		answer, err := w.program.ask(ctx, askMayClose, nil)
		mayClose := err != nil
		if err == nil {
			_ = json.Unmarshal(answer, &mayClose)
		}
		if !mayClose {
			event.Cancel()
			return
		}
		w.closes.Store(true)
		go w.app.Quit()
	})
}

// answersWithin is how long the program gets to say whether the window may
// close. It answers from memory.
const answersWithin = 5 * time.Second

// mayQuit decides about a request to end this process other than by closing
// the window, such as Cmd+Q on a Mac: that is meant for all of Troth. It runs
// on the window's own thread, so it does not wait for the program.
func (w *Window) mayQuit() bool {
	if w.closes.Load() || w.program.hasEnded() {
		return true
	}
	go func() { _, _ = w.program.ask(context.Background(), askQuit, nil) }()
	return false
}

// returnToOwnPage goes back to the program's page whenever the web view has
// loaded another, for example a file dropped on the window. Wails reports a
// finished page only after the fact; ownPagesOnly is what keeps that page away
// from the core. Only Windows is covered: how the other web views ask for the
// program's page was not checked, and a wrong guess would reload without end.
func (w *Window) returnToOwnPage() {
	w.win.OnWindowEvent(events.Windows.WebViewNavigationCompleted, func(*application.WindowEvent) {
		if w.pages.foreignPageLoaded() {
			w.win.SetURL("/")
		}
	})
}

// comeForward shows the window above others.
func (w *Window) comeForward() {
	if w.win.IsMinimised() {
		w.win.Restore()
	}
	w.win.Show()
	w.win.Focus()
}
