// Command troth is the structure browser. It is two processes: the program
// itself, and its window (window.go), which it starts. `troth --demo` shows made-up data
// and connects to nothing. `troth --background` starts without the window.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"troth/frontend"
	"troth/internal/api"
	"troth/internal/editor/link"
	"troth/internal/platform"
	"troth/internal/shell"
	"troth/internal/update"
)

const version = "0.8.0"

func main() { os.Exit(run(os.Args[1:])) }

// These are variables so the tests can use temporary folders, an instance
// name no real copy uses, and a message that does not open a window.
var (
	defaultFolders = platform.DefaultFolders
	instanceName   = "troth"
	showStartError = func(message string) { showMessage("Troth could not start", message) }
	tell           = func(message string) { showMessage("Troth", message) }
	askUser        = askYesNo
)

func run(args []string) int {
	if len(args) > 0 && args[0] == "editor" {
		return runEditor(args[1:])
	}
	if len(args) > 0 && args[0] == "mcp" {
		return runMCP(args[1:])
	}
	if len(args) > 0 && args[0] == windowCommand {
		return runWindow(args[1:])
	}
	fs := flag.NewFlagSet("troth", flag.ContinueOnError)
	demo := fs.Bool("demo", false, "show made-up data; connects to nothing")
	inBackground := fs.Bool(strings.TrimPrefix(platform.BackgroundFlag, "--"), false, "start without the window; the icon by the clock opens it")
	dev := devFlags(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	folders, err := defaultFolders("Troth")
	if err == nil {
		err = folders.Prepare()
	}
	if err != nil {
		showStartError("Troth could not prepare its settings and log folders.\n\n" + err.Error())
		return 1
	}
	logger, closeLog := openLog(folders.Logs)
	defer closeLog()

	// One owner per user. A second copy tells the first what is wanted and exits.
	// It may do so while this one is still starting; activation remembers that.
	var activation shell.Activation
	var staysAnyway atomic.Bool // also if an editor started it and has gone
	endWanted := make(chan struct{}, 1)
	own := thisCopy()
	onWish := func(wish platform.Wish) {
		switch wish {
		case platform.WishWindow:
			activation.Request()
		case platform.WishStay:
			staysAnyway.Store(true)
		case platform.WishQuit(own.ID):
			select {
			case endWanted <- struct{}{}:
			default: // it was asked already
			}
		}
	}
	name := instanceName
	if *demo {
		name += "-demo"
	}
	forEditor := os.Getenv(link.ForEditor) != ""
	inst, first, err := platform.AcquireInstance(name, folders.Config, onWish)
	switch {
	case err != nil || first:
	case forEditor: // it wants its names, and those are there
	case *inBackground:
		err = platform.TellFirst(name, folders.Config, platform.WishStay)
	default:
		if !*demo {
			second := secondCopy{name: name, configDir: folders.Config, own: own.build, onWish: onWish, ask: askUser, tell: tell}
			inst, err = second.takeOver()
			first = inst != nil
		}
		if err == nil && !first {
			platform.LetOthersComeForward()
			err = platform.TellFirst(name, folders.Config, platform.WishWindow)
		}
	}
	if err != nil {
		showStartError("Troth is already running, or could not find out whether it is.\n\n" + err.Error())
		return 1
	}
	if !first {
		if forEditor || *inBackground {
			fmt.Println("Troth is already running.")
		} else {
			fmt.Println("Troth is already running; its window was brought forward.")
		}
		return 0
	}
	defer inst.Close()
	// Editor plugins start Troth from where it ran last (link.FindProgram). A
	// demo or a test is not the program they are to start.
	if !*demo && !dev.enabled() {
		if err := link.RecordProgram(folders.Config); err != nil {
			logger.Warn("Where Troth runs from could not be written down; an editor may not find it.")
		}
		stopSaying, err := sayRunning(folders.Config, own)
		if err != nil {
			logger.Warn("Which Troth runs could not be written down; a newer one will not know that it is.")
		}
		defer stopSaying()
	}
	background, signIn := openBackground(*demo, name, folders.Config, logger)
	if !dev.enabled() {
		if err := signIn.FollowProgram(); err != nil {
			logger.Warn("What starts at sign-in could not be read or changed; it may start an older place of Troth.")
		}
	}

	// A core that fails to start stops the program with a message. It never
	// falls back to the demo data, which could be taken for the real thing.
	core, isFake, err := newCore(*demo, folders.Config)
	if err != nil {
		showStartError(startErrorMessage(err, folders.Config))
		return 1
	}
	defer core.Close()
	connecting := core.ConnectAtStart(context.Background())
	if !isFake && !dev.enabled() {
		defer tellEditorsWhetherToStart(core, folders.Config, logger)()
	}
	editors, stopEditorLink := startEditorLink(core, folders.Config, name, logger)
	defer stopEditorLink()
	mcpHub, stopMCP := startMCP(core, folders.Config, name, logger)
	defer stopMCP()
	bridge := shell.NewBridge(core, programInfo(isFake))
	defer bridge.Close()
	bridge.Attach(shell.Services{Editors: editors, MCP: mcpHub, Bring: activation.Request, Background: background, SignIn: signIn, Log: logger})
	if !isFake { // the demo connects to nothing
		bridge.Attach(shell.Services{Updates: update.Checker{Current: version}})
	}

	if dev.enabled() {
		if err := dev.run(context.Background(), bridge, frontend.Dist()); err != nil {
			fmt.Fprintln(os.Stderr, "troth:", err)
			return 1
		}
		return 0
	}

	bridge.Attach(shell.Services{ShowTraySettings: platform.ShowTraySettings})
	title := "Troth"
	if isFake {
		title = "Troth (demo data)"
	}
	program := shell.NewBackground(bridge, shell.BackgroundOptions{Title: title, Logger: logger, Activation: &activation,
		EndWanted:   endWanted,
		StartWindow: windowStarter(title),
		Tell:        tell,
		// With nothing that connects by itself an editor would get no names, so
		// the user needs the window.
		StartsClosed: *inBackground || forEditor && connecting > 0,
		EndsUnused:   !*inBackground,
		IsUsed:       func() bool { return staysAnyway.Load() || isUsed(editors, mcpHub) }})
	if err := program.Run(); err != nil {
		logger.Error("Troth stopped with an error")
		return 1
	}
	return 0
}

// isUsed reports whether an editor with an approved folder, or an assistant,
// is connected now, or a query that an assistant suggested waits to be seen:
// it would be lost with the program. A Troth that an editor started ends when nobody is. Either
// may be nil, when its link is off.
func isUsed(editors api.Editors, assistants api.MCP) bool {
	ctx := context.Background()
	if editors != nil && slices.ContainsFunc(editors.EditorGrants(ctx), func(grant api.EditorGrant) bool { return len(grant.Connected) > 0 }) {
		return true
	}
	if assistants == nil {
		return false
	}
	state := assistants.MCPState(ctx)
	return state.Connected || len(state.Suggestions) > 0
}

// openLog writes warnings and errors to troth.log in the private log folder.
// Only the message is kept: attributes could carry names or server text.
func openLog(dir string) (*slog.Logger, func()) {
	f, err := os.OpenFile(filepath.Join(dir, "troth.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	var w io.Writer = io.Discard
	if err == nil {
		w = f
	}
	h := slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelWarn, ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) == 0 && (a.Key == slog.TimeKey || a.Key == slog.LevelKey || a.Key == slog.MessageKey) {
			return a
		}
		return slog.Attr{}
	}})
	return slog.New(h), func() {
		if f != nil {
			f.Close()
		}
	}
}
