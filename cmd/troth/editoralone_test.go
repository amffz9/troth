package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/editor/link"
	"troth/internal/editor/lsp"
	m "troth/internal/model"
	"troth/internal/platform"
)

// TestAnEditorAloneIsEnough opens an editor on a computer where Troth was set
// up once and is not running. The names of a real database are there without
// anybody opening Troth, and no window shows.
func TestAnEditorAloneIsEnough(t *testing.T) {
	if testing.Short() || os.Getenv("TROTH_SKIP_WINDOW") != "" || runtime.GOOS != "windows" {
		t.Skip("needs a real program on Windows: that an editor alone is enough stays unproven in this run")
	}
	// Set up: a database that connects by itself, approved for a folder.
	exe := buildTroth(t)
	settings := settingsApart(t)
	appData := strings.TrimPrefix(settings[len(settings)-1], "AppData=")
	project := t.TempDir()
	setUpOnce(t, filepath.Join(appData, "Troth"), project)

	// Act: the editor opens, and starts what its plugin starts.
	editor := openEditor(t, exe, settings)
	root := fileURI(project)
	editor.call("initialize", map[string]any{"processId": nil, "rootUri": root, "clientInfo": map[string]string{"name": "Test editor"}, "capabilities": map[string]any{}})
	editor.notify("initialized", map[string]any{})
	editor.notify("troth/rules", map[string]any{"rootUri": root, "text": nil})
	file := root + "/q.sql"
	editor.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": file, "languageId": "sql", "version": 1, "text": "SELECT * FROM "}})

	// Expect: the table's name, soon.
	var pid int
	t.Cleanup(func() {
		if process, err := os.FindProcess(pid); err == nil && pid != 0 {
			_ = process.Kill() // the copy the editor started; does nothing if it has ended
		}
	})
	hasNames := func() bool {
		answer := editor.call("textDocument/completion", map[string]any{"textDocument": map[string]string{"uri": file}, "position": lsp.Position{Character: 14}})
		return strings.Contains(string(answer), "Invoices")
	}
	named := waitUntil(15*time.Second, hasNames)
	pid = programOf(t, exe)
	if !named {
		status := editor.call("troth/status", map[string]any{"textDocument": map[string]string{"uri": file}})
		t.Fatalf("no names though everything was set up before; Troth is process %d, and the status is %s", pid, status)
	}
	if _, err := findWindow(pid, "Troth"); err == nil {
		t.Fatal("the editor's start opened a window")
	}

	// The user can still open the window, and close it: names stay.
	if out, err := runWithTimeout(startByUser(exe, settings), 10*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var window uintptr
	isOpen := func() (open bool) { found, err := findWindow(pid, "Troth"); window = found; return err == nil }
	if !waitUntil(5*time.Second, isOpen) {
		t.Fatal("no window when the user asks for it")
	}
	time.Sleep(time.Second) // the page loads
	closeWindow(window)
	if !waitUntil(5*time.Second, func() bool { return !isOpen() }) {
		t.Fatal("the window does not close")
	}
	time.Sleep(500 * time.Millisecond)
	if !hasNames() {
		t.Fatal("no names after the window closed")
	}

	// Without the editor the program ends with its window.
	editor.close()
	if out, err := runWithTimeout(startByUser(exe, settings), 10*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !waitUntil(5*time.Second, isOpen) {
		t.Fatal("no window when the user asks for it again")
	}
	time.Sleep(time.Second)
	closeWindow(window)
	if !waitUntil(10*time.Second, func() bool { return programOf(t, exe) == 0 }) {
		t.Fatal("it goes on without a window though nobody uses it")
	}
}

// startByUser starts Troth as its icon does.
func startByUser(exe string, settings []string) *exec.Cmd {
	cmd := exec.Command(exe)
	cmd.Env = settings
	return cmd
}

// setUpOnce does what the user does once in Troth: makes a connection that
// connects by itself, and approves its database for the project's folder.
func setUpOnce(t *testing.T, configDir, project string) {
	t.Helper()
	path := filepath.Join(project, "shop.db")
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec("CREATE TABLE Invoices (Id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	database.Close()
	if err := (platform.Folders{Config: configDir, Logs: t.TempDir()}).Prepare(); err != nil {
		t.Fatal(err)
	}
	core, _, err := newCore(false, configDir)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	ctx := context.Background()
	view, err := core.SaveConnection(ctx, api.ProfileInput{Profile: m.Profile{Label: "shop", Colour: "teal", Glyph: "S", Engine: m.EngineSQLite, File: path, ConnectAtStart: true}})
	if err != nil {
		t.Fatal(err)
	}
	if view, err = core.Connect(ctx, view.Profile.ID, ""); err != nil || len(view.Databases) == 0 {
		t.Fatalf("%v: %+v", err, view)
	}
	server, err := lsp.NewServer(lsp.Config{Catalogs: core.(lsp.Catalogs), Dir: configDir, DrivePaths: platform.UsesDrivePaths()})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	folder := filepath.ToSlash(project)
	request, err := server.Ask("local:"+strings.ToLower(folder[:1])+folder[1:], "Test editor") // the drive's letter is written small
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.ApproveEditorRequest(ctx, request, api.EditorTarget{Profile: view.Profile.ID, Database: view.Databases[0].ID}, nil); err != nil {
		t.Fatal(err)
	}
	if err := link.LetEditorsStart(configDir, true); err != nil { // as the running program does
		t.Fatal(err)
	}
}

func fileURI(path string) string {
	return "file:///" + strings.Replace(filepath.ToSlash(path), ":", "%3A", 1)
}

// testEditor is an editor's side of `troth editor`.
type testEditor struct {
	t     *testing.T
	out   *lsp.Writer
	in    chan lsp.Message
	next  int
	close func()
}

func openEditor(t *testing.T, exe string, settings []string) *testEditor {
	t.Helper()
	cmd := exec.Command(exe, "editor")
	cmd.Env = slices.Clone(settings)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	editor := &testEditor{t: t, out: lsp.NewWriter(stdin), in: make(chan lsp.Message, 100)}
	go func() {
		defer close(editor.in)
		for reader := lsp.NewReader(stdout); ; {
			msg, _, err := reader.Read()
			if err != nil {
				return
			}
			editor.in <- msg
		}
	}()
	editor.close = func() { _ = stdin.Close(); _ = cmd.Wait() }
	t.Cleanup(editor.close)
	return editor
}

func (e *testEditor) notify(method string, params any) {
	if err := e.out.Notify(method, params); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEditor) call(method string, params any) json.RawMessage {
	e.t.Helper()
	e.next++
	id := json.RawMessage(strconv.Itoa(e.next))
	raw, err := json.Marshal(params)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.out.Write(lsp.Message{ID: id, Method: method, Params: raw}); err != nil {
		e.t.Fatal(err)
	}
	timeout := time.After(10 * time.Second)
	for {
		select {
		case msg, ok := <-e.in:
			if !ok {
				e.t.Fatalf("the link ended during %s", method)
			}
			if msg.IsResponse() && string(msg.ID) == string(id) {
				return msg.Result
			}
		case <-timeout:
			e.t.Fatalf("no answer to %s", method)
		}
	}
}

// programOf returns the running Troth of this test, the one that is no
// `troth editor`, or 0.
func programOf(t *testing.T, exe string) int {
	t.Helper()
	out, err := powershell("Get-CimInstance Win32_Process -Filter \"Name='troth.exe'\" | Where-Object { $_.ExecutablePath -eq '" + exe + "' -and $_.CommandLine -notlike '* editor*' } | Select-Object -First 1 -ExpandProperty ProcessId")
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return pid
}
