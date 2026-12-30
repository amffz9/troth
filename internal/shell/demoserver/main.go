//go:build devserver

// Command demoserver serves the window with the made-up core to a browser on
// a loopback address. The window's browser tests and screenshots use it. It
// depends only on the fake core, so it builds while the real core is being
// changed. Development only:
//
//	go run -tags devserver ./internal/shell/demoserver 127.0.0.1:0
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"troth/frontend"
	"troth/internal/config"
	"troth/internal/fakecore"
	"troth/internal/platform"
	"troth/internal/shell"
)

func main() {
	addr := "127.0.0.1:0"
	if len(os.Args) > 1 {
		addr = os.Args[1]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	fake := fakecore.NewDemo()
	bridge := shell.NewBridge(fake, shell.Info{Platform: platform.Current(), Demo: true, Version: "dev"})
	defer bridge.Close()
	hub, stopMCP := demoMCP(ctx, fake)
	defer stopMCP()
	background, _ := config.OpenBackground("") // kept in memory
	bridge.Attach(shell.Services{MCP: hub, Background: background})
	editors, stopEditors := demoEditors(fake)
	defer stopEditors()
	if editors != nil {
		bridge.Attach(shell.Services{Editors: editors})
	}

	printURL := func(url string) { fmt.Println("TROTH-DEV-URL", url) }
	if err := shell.ServeDev(ctx, addr, bridge, frontend.Dist(), printURL); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
