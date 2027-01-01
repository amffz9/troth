package mcp

import (
	"context"
	"testing"
	"time"
)

// waitState waits until the hub's state passes ok.
func waitState(t *testing.T, hub *Hub, what string, ok func(n int, calls int, client string) bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		state := hub.MCPState(context.Background())
		calls, client := 0, ""
		if len(state.Sessions) > 0 {
			calls, client = state.Sessions[0].Calls, state.Sessions[0].Client
		}
		if ok(len(state.Sessions), calls, client) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no %s: %+v", what, hub.MCPState(context.Background()))
}

// The demo's assistant waits while MCP is off, connects when it is turned on,
// makes its calls, comes back after MCP was off again, and never comes back
// once the user ended its session.
func TestDemoAssistant(t *testing.T) {
	ctx := context.Background()
	hub := NewHub(Config{Structure: newFake(t)})
	t.Cleanup(hub.Close)
	if _, err := hub.ApproveMCPDatabase(ctx, billing.Profile, billing.Database); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		DemoAssistant(t.Context(), hub, 10*time.Millisecond)
		close(done)
	}()

	time.Sleep(50 * time.Millisecond)
	if state := hub.MCPState(ctx); state.Connected {
		t.Fatal("a session was admitted while MCP was off")
	}
	if _, err := hub.SetMCPEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	waitState(t, hub, "session with its calls", func(n, calls int, client string) bool {
		return n == 1 && calls == 4 && client == "Claude Desktop (made up)"
	})

	if _, err := hub.SetMCPEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	waitState(t, hub, "end of the session", func(n, _ int, _ string) bool { return n == 0 })
	if _, err := hub.SetMCPEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	waitState(t, hub, "the session again", func(n, calls int, _ string) bool { return n == 1 && calls == 4 })
	if waiting := hub.MCPState(ctx).Suggestions; len(waiting) != 2 || waiting[0].Title != "Orders by customer" {
		t.Fatalf("suggestions: %+v", waiting)
	}

	id := hub.MCPState(ctx).Sessions[0].ID
	if err := hub.EndMCPSession(ctx, id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the assistant tried again after the user ended its session")
	}
	if state := hub.MCPState(ctx); state.Connected {
		t.Fatalf("still connected: %+v", state.Sessions)
	}
}
