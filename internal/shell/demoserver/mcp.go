//go:build devserver

package main

import (
	"context"
	"time"

	"troth/internal/fakecore"
	"troth/internal/mcp"
)

// demoMCP serves the MCP settings of the window from the made-up core: the
// switch and approvals in memory only, Billing approved, and one made-up
// assistant that connects whenever MCP is on and suggests two queries, until
// the user ends its session. MCP starts off, as it does in Troth.
func demoMCP(ctx context.Context, fake *fakecore.Fake) (*mcp.Hub, func()) {
	hub := mcp.NewHub(mcp.Config{Structure: fake, Command: []string{`C:\Tools\Troth demo\troth.exe`, "mcp", "--demo"}})
	_, _ = hub.ApproveMCPDatabase(ctx, "p-billing", "p-billing/billing")
	ctx, cancel := context.WithCancel(ctx)
	go mcp.DemoAssistant(ctx, hub, 300*time.Millisecond)
	return hub, func() {
		cancel()
		hub.Close()
	}
}
