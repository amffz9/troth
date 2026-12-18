package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"troth/internal/editor/link"
	"troth/internal/editor/lsp"
	"troth/internal/fakecore"
	"troth/internal/platform"
)

// The running program's editor link: a proxy's hello and initialize are
// answered by the program's own language server.
func TestEditorLinkStarts(t *testing.T) {
	f := fakecore.New()
	defer f.Close()
	dir := t.TempDir()
	name := fmt.Sprintf("troth-test-%d", time.Now().UnixNano()%1_000_000_000)
	editors, stop := startEditorLink(f, dir, name, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer stop()
	if editors == nil {
		t.Fatal("the editor link did not start")
	}
	conn, err := platform.DialEditor(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := link.ClientHandshake(conn, lsp.Origin{}, "test"); err != nil {
		t.Fatal(err)
	}
	w := lsp.NewWriter(conn)
	if err := w.Request("1", "initialize", map[string]any{"processId": nil, "capabilities": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	msg, _, err := lsp.NewReader(conn).Read()
	if err != nil {
		t.Fatal(err)
	}
	var res lsp.InitializeResult
	if err := json.Unmarshal(msg.Result, &res); err != nil || res.Troth.State != "running" || res.ServerInfo.Version != version {
		t.Fatalf("initialize: %s %v", msg.Result, err)
	}
	if len(editors.EditorGrants(t.Context())) != 0 {
		t.Fatal("grants from nowhere")
	}
}

// `troth editor` with no Troth running answers initialize itself, writes
// nothing to standard output but LSP, and exits 0 after shutdown and exit.
func TestEditorSubcommandAlone(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	exe := buildTroth(t)
	cmd := exec.Command(exe, "editor")
	var in bytes.Buffer
	w := lsp.NewWriter(&in)
	_ = w.Request("1", "initialize", map[string]any{"processId": nil, "capabilities": map[string]any{}})
	_ = w.Notify("initialized", map[string]any{})
	_ = w.Request("2", "textDocument/completion", map[string]any{"textDocument": map[string]string{"uri": "file:///c%3A/x.sql"}, "position": lsp.Position{}})
	_ = w.Request("3", "shutdown", nil)
	_ = w.Notify("exit", nil)
	cmd.Stdin = &in
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("exit: %v\n%s", err, errOut.String())
		}
	case <-time.After(30 * time.Second):
		cmd.Process.Kill()
		t.Fatal("troth editor did not exit")
	}
	r := lsp.NewReader(&out)
	var answers []lsp.Message
	for {
		msg, _, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("standard output is not only LSP: %v\n%q", err, out.String())
		}
		answers = append(answers, msg)
	}
	if len(answers) != 3 {
		t.Fatalf("answers: %d", len(answers))
	}
	var res lsp.InitializeResult
	if json.Unmarshal(answers[0].Result, &res) != nil || res.Troth.State != "not-running" {
		t.Fatalf("initialize: %s", answers[0].Result)
	}
	if !strings.Contains(string(answers[1].Result), `"items":[]`) {
		t.Fatalf("completion: %s", answers[1].Result)
	}
}

func TestEditorSubcommandArgs(t *testing.T) {
	if code := run([]string{"editor", "--nope"}); code != 2 {
		t.Fatalf("bad flag: %d", code)
	}
	if code := run([]string{"editor", "extra"}); code != 2 {
		t.Fatalf("extra argument: %d", code)
	}
}

// The demo keeps its editor approvals in a folder of its own, never beside
// the real ones, and shows a made-up grant and requests.
func TestDemoEditorLinkKeepsItsOwnGrants(t *testing.T) {
	f := fakecore.NewDemo()
	defer f.Close()
	dir := t.TempDir()
	name := fmt.Sprintf("troth-test-%d", time.Now().UnixNano()%1_000_000_000)
	editors, stop := startEditorLink(f, dir, name, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer stop()
	if editors == nil {
		t.Fatal("the editor link did not start")
	}
	if len(editors.EditorGrants(t.Context())) != 1 || len(editors.EditorRequests(t.Context())) != 2 {
		t.Fatalf("the demo shows %d grants and %d requests", len(editors.EditorGrants(t.Context())), len(editors.EditorRequests(t.Context())))
	}
	if _, err := os.Stat(filepath.Join(dir, "editor-grants.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the demo wrote beside the real grants: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "demo", "editor-grants.json")); err != nil {
		t.Fatalf("the demo's grants: %v", err)
	}
}
