package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/fakecore"
	"troth/internal/platform"
)

// useMCPFolders points `troth mcp` at a test folder and an instance name no
// real copy uses, and gives it pipes for its standard input and output.
func useMCPFolders(t *testing.T) (dir, name string, in *io.PipeWriter, out *bufio.Scanner) {
	t.Helper()
	dir = t.TempDir()
	name = fmt.Sprintf("troth-test-%d", time.Now().UnixNano()%1_000_000_000)
	savedFolders, savedName, savedStdio := defaultFolders, instanceName, mcpStdio
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	defaultFolders = func(string) (platform.Folders, error) { return platform.Folders{Config: dir, Logs: dir}, nil }
	instanceName = name
	mcpStdio = func() (io.Reader, io.Writer) { return inR, outW }
	t.Cleanup(func() { defaultFolders, instanceName, mcpStdio = savedFolders, savedName, savedStdio })
	out = bufio.NewScanner(outR)
	out.Buffer(make([]byte, 1<<20), 8<<20)
	return dir, name, inW, out
}

func mcpExchange(t *testing.T, in io.Writer, out *bufio.Scanner, request string) map[string]any {
	t.Helper()
	if _, err := io.WriteString(in, request+"\n"); err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 1)
	go func() {
		if out.Scan() {
			got <- out.Text()
		}
		close(got)
	}()
	select {
	case line := <-got:
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("standard output is not only MCP: %q", line)
		}
		return msg
	case <-time.After(20 * time.Second):
		t.Fatal("no answer")
	}
	return nil
}

const mcpInitialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`

func toolText(t *testing.T, msg map[string]any) (string, bool) {
	t.Helper()
	res, _ := msg["result"].(map[string]any)
	content, _ := res["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("tool result: %v", msg)
	}
	isError, _ := res["isError"].(bool)
	return content[0].(map[string]any)["text"].(string), isError
}

// `troth mcp` with no Troth running answers initialize and says so for each
// call, and exits 0 when its input ends.
func TestMCPSubcommandAlone(t *testing.T) {
	_, _, in, out := useMCPFolders(t)
	code := make(chan int, 1)
	go func() { code <- run([]string{"mcp"}) }()
	init := mcpExchange(t, in, out, mcpInitialize)
	if res, _ := init["result"].(map[string]any); res["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize: %v", init)
	}
	call := mcpExchange(t, in, out, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_databases","arguments":{}}}`)
	if text, isError := toolText(t, call); !isError || text != "Troth is not running." {
		t.Fatalf("call: %v", call)
	}
	in.Close()
	select {
	case c := <-code:
		if c != 0 {
			t.Fatalf("exit code %d", c)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("troth mcp did not exit")
	}
}

// The running program's MCP link: off until the user turns it on, then the
// approved database only, over the real pipe or socket.
func TestMCPLinkStarts(t *testing.T) {
	dir, name, in, out := useMCPFolders(t)
	f := fakecore.New()
	defer f.Close()
	hub, stop := startMCP(f, dir, name, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer stop()
	if hub == nil {
		t.Fatal("the MCP link did not start")
	}
	go run([]string{"mcp"})
	defer in.Close()
	mcpExchange(t, in, out, mcpInitialize)
	call := `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"list_databases","arguments":{}}}`
	if text, isError := toolText(t, mcpExchange(t, in, out, fmt.Sprintf(call, 2))); !isError || !strings.Contains(text, "not sharing") {
		t.Fatalf("while off: %s", text)
	}
	ctx := context.Background()
	if _, err := hub.SetMCPEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.ApproveMCPDatabase(ctx, "p-billing", "p-billing/billing"); err != nil {
		t.Fatal(err)
	}
	text, isError := toolText(t, mcpExchange(t, in, out, fmt.Sprintf(call, 3)))
	if isError || !strings.Contains(text, `"databaseName":"Billing"`) || strings.Contains(text, "Reporting") {
		t.Fatalf("after approval: %s", text)
	}
	if state := hub.MCPState(ctx); !state.Connected || state.Sessions[0].Client != "test" {
		t.Fatalf("state: %+v", state)
	}
}

func TestMCPSubcommandArgs(t *testing.T) {
	if code := run([]string{"mcp", "--nope"}); code != 2 {
		t.Fatalf("bad flag: %d", code)
	}
	if code := run([]string{"mcp", "extra"}); code != 2 {
		t.Fatalf("extra argument: %d", code)
	}
}

// stateOnly is an api.MCP that only says how things are.
type stateOnly struct {
	api.MCP
	state api.MCPState
}

func (s stateOnly) MCPState(context.Context) api.MCPState { return s.state }

// A Troth that an editor started does not end while an assistant is connected,
// nor while a query it suggested waits to be seen.
func TestTrothIsUsedWhileASuggestionWaits(t *testing.T) {
	for _, c := range []struct {
		assistants api.MCP
		want       bool
	}{
		{nil, false},
		{stateOnly{}, false},
		{stateOnly{state: api.MCPState{Connected: true}}, true},
		{stateOnly{state: api.MCPState{Suggestions: []api.MCPSuggestion{{ID: "q1"}}}}, true},
	} {
		if got := isUsed(nil, c.assistants); got != c.want {
			t.Errorf("%+v: used %v, want %v", c.assistants, got, c.want)
		}
	}
}
