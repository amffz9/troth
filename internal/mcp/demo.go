package mcp

import (
	"context"
	"encoding/json"
	"net"
	"time"
)

// DemoAssistant plays one assistant for the demo server, so that the window's
// MCP settings have a session to show without a real assistant: it connects
// over an in-process pipe as `troth mcp` would, makes two calls, suggests two
// queries, and then waits. Like `troth mcp` it tries again every retry while MCP is off, and
// never again once the user ended its session. It returns when ctx ends.
func DemoAssistant(ctx context.Context, hub *Hub, retry time.Duration) {
	for ctx.Err() == nil {
		if demoSession(ctx, hub) {
			return // ended by the user
		}
		select {
		case <-ctx.Done():
		case <-time.After(retry):
		}
	}
}

// demoSession runs one session and reports whether the user ended it.
func demoSession(ctx context.Context, hub *Hub) (endedByUser bool) {
	program, assistant := net.Pipe()
	go func() { _ = HandleConn(program, hub, "demo") }()
	stop := context.AfterFunc(ctx, func() { assistant.Close() })
	defer stop()
	defer assistant.Close()

	r := newLineReader(assistant, maxAnswerLine)
	hello := ClientHello{Troth: linkMagic, Versions: linkVersions, Client: "Claude Desktop (made up)",
		ClientVersion: "1.0", Protocol: "2025-06-18", Proxy: "troth-mcp demo"}
	if _, err := clientHandshake(assistant, r, hello); err != nil {
		return false
	}
	out := &lineWriter{w: assistant}
	calls := []linkRequest{
		{ID: 1, Tool: toolListDatabases, Arguments: json.RawMessage(`{}`)},
		{ID: 2, Tool: toolSearch, Arguments: json.RawMessage(`{"query":"Orders"}`)},
		{ID: 3, Tool: toolSuggestSQL, Arguments: json.RawMessage(`{"database":"Billing","title":"Orders by customer",` +
			`"why":"Shows which customers order most.",` +
			`"sql":"SELECT CustomerId, COUNT(*) AS Orders\nFROM dbo.Orders\nGROUP BY CustomerId\nORDER BY Orders DESC;\n"}`)},
		{ID: 4, Tool: toolSuggestSQL, Arguments: json.RawMessage(`{"database":"Billing","sql":"SELECT COUNT(*) FROM dbo.Customers;\n"}`)},
	}
	for {
		// One call after the other: the program answers calls that come
		// together in any order.
		if len(calls) > 0 {
			if out.write(calls[0]) != nil {
				return false
			}
			calls = calls[1:]
		}
		line, err := r.next()
		if err != nil {
			return false
		}
		var msg linkMessage
		if json.Unmarshal(line, &msg) == nil && msg.Ended != nil {
			return msg.Ended.Reason == "ended"
		}
	}
}
