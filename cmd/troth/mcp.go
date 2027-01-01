package main

// `troth mcp` is the MCP server an AI assistant starts: it opens no window,
// writes nothing but MCP messages to standard output, and relays tool calls
// to the running program's MCP link. The running program listens on that
// link as long as it runs, with or without its window; MCP itself is off
// until the user turns it on there. See internal/mcp.

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"

	"troth/internal/api"
	"troth/internal/fakecore"
	"troth/internal/mcp"
)

// mcpStdio is a variable so the tests can talk to `troth mcp` in process.
var mcpStdio = func() (io.Reader, io.Writer) { return os.Stdin, os.Stdout }

// runMCP serves the assistant until it closes standard input.
func runMCP(args []string) int {
	fs := flag.NewFlagSet("troth mcp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	demo := fs.Bool("demo", false, "use the MCP link of `troth --demo`")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	// The folders are found, not prepared: the proxy creates nothing.
	folders, err := defaultFolders("Troth")
	if err != nil {
		fmt.Fprintln(os.Stderr, "troth mcp: the settings folder could not be found:", err)
		return 1
	}
	name := instanceName
	if *demo {
		name += "-demo"
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	in, out := mcpStdio()
	return mcp.RunProxy(ctx, in, out, mcp.ProxyConfig{Dial: mcp.Dialer(name, folders.Config), Version: version})
}

// mcpCommand is how an assistant starts `troth mcp` for this program: by the
// path of this very file, so that it reaches this version and not another.
func mcpCommand(demo bool) []string {
	own, err := os.Executable()
	if err != nil {
		return nil // the settings then offer nothing to copy
	}
	command := []string{own, "mcp"}
	if demo {
		command = append(command, "--demo")
	}
	return command
}

// startMCP opens the MCP link for the running program. Without it the
// program works as before; the reason is logged without any names. The
// returned hub is the program's api.MCP.
func startMCP(core api.Core, configDir, name string, logger *slog.Logger) (api.MCP, func()) {
	structure, ok := core.(mcp.Structure)
	if !ok {
		return nil, func() {}
	}
	// The demo's approvals stay in memory: its made-up databases must not
	// reach the permissions file of the real program, which shares the folder.
	permissionsDir := configDir
	_, demo := core.(*fakecore.Fake)
	if demo {
		permissionsDir = ""
	}
	hub := mcp.NewHub(mcp.Config{Structure: structure, Dir: permissionsDir, Command: mcpCommand(demo)})
	if hub.MCPState(context.Background()).Problem != "" {
		logger.Warn("MCP is off: its permissions file could not be read.")
	}
	l, err := mcp.Listen(name, configDir, hub, version)
	if err != nil {
		logger.Warn("The MCP link is off: it could not listen.")
		hub.Close()
		return nil, func() {}
	}
	return hub, func() {
		l.Close()
		hub.Close()
	}
}
