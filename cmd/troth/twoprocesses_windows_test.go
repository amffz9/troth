package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"troth/internal/api"
	"troth/internal/editor/lsp"
	m "troth/internal/model"
	"troth/internal/platform"
)

// The program and its window are two processes. These tests end each of them
// while the other is in use, with a real database.

// TestTheWindowCrashes ends the window's process while a transaction is open,
// and then while a statement runs. Either lets go of the database at once, an
// editor keeps its session, and the window opens again.
func TestTheWindowCrashes(t *testing.T) {
	if testing.Short() || os.Getenv("TROTH_SKIP_WINDOW") != "" {
		t.Skip("skipped by -short or TROTH_SKIP_WINDOW: that Troth survives its window stays unproven")
	}
	// Set up: a real program, an editor that uses it, and its window.
	exe, port := buildWithPages(t)
	settings := settingsApart(t)
	appData := strings.TrimPrefix(settings[len(settings)-1], "AppData=")
	project := t.TempDir()
	setUpOnce(t, filepath.Join(appData, "Troth"), project)
	program := startWithPages(t, exe, port, settings)
	editor := openEditor(t, exe, settings)
	hasNames := openFile(editor, project)
	if !waitUntil(15*time.Second, hasNames) {
		t.Fatal("the editor has no names to begin with")
	}
	shop, err := sql.Open("sqlite", filepath.Join(project, "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer shop.Close()

	for _, scene := range []struct {
		name, text string
		mode       api.TransactionMode
		isBusy     func(api.QueryView) bool
	}{
		{"an open transaction", "INSERT INTO Invoices (Id) VALUES (1)", api.ManualTransaction,
			func(q api.QueryView) bool { return q.Transaction.Open && q.Run != nil && q.Run.State == api.RunDone }},
		{"a running statement", "WITH RECURSIVE n(i) AS (SELECT 10 UNION ALL SELECT i + 1 FROM n WHERE i < 4000000000) INSERT INTO Invoices (Id) SELECT i FROM n", api.KeepAtOnce,
			func(q api.QueryView) bool { return q.Run != nil && q.Run.State == api.RunRunning }},
	} {
		t.Run(scene.name, func(t *testing.T) {
			// Set up: the page has written to the database and holds its lock.
			page := program.page(t)
			connections := pageCall[[]api.ConnectionView](page, "connections", nil)
			profile, database := connections[0].Profile.ID, connections[0].Databases[0].ID
			at := map[string]any{"profile": profile, "database": database}
			pageCall[any](page, "setDatabaseSettings", with(at, "settings", api.DatabaseSettings{Access: m.AccessWritable}))
			query := pageCall[api.QueryView](page, "openQuery", at)
			pageCall[any](page, "setTransactionMode", map[string]any{"query": query.ID, "mode": scene.mode})
			pageCall[any](page, "runQuery", map[string]any{"query": query.ID, "input": api.QueryInput{Text: scene.text, To: len(scene.text), Limit: 10}})
			if !waitUntil(10*time.Second, func() bool {
				query = pageCall[api.QueryView](page, "query", map[string]any{"query": query.ID})
				return scene.isBusy(query)
			}) {
				t.Fatalf("the query never got there: %+v, run %+v", query, query.Run)
			}
			time.Sleep(200 * time.Millisecond) // a statement that runs has its lock by then
			if err := writeOne(shop); err == nil {
				t.Fatal("nothing holds the database, so nothing can be learned from this")
			}

			// Act.
			program.crashWindow(t)

			// Expect: the database is free, and holds nothing of what was not committed.
			var failure error
			if !waitUntil(10*time.Second, func() bool { failure = writeOne(shop); return failure == nil }) {
				t.Fatalf("the database is still held: %v", failure)
			}
			var rows int
			if err := shop.QueryRow("SELECT COUNT(*) FROM Invoices").Scan(&rows); err != nil || rows != 0 {
				t.Fatalf("%d rows of the ended query are there (%v)", rows, err)
			}
			// Expect: the same editor session goes on, and the user was told.
			if !hasNames() {
				t.Fatal("the editor lost its names")
			}
			program.closeMessage(t)
			if out, err := runWithTimeout(startByUser(exe, settings), 10*time.Second); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if queries := pageCall[[]api.QueryView](program.page(t), "queries", nil); len(queries) > 1 {
				t.Fatalf("the new window finds %d queries", len(queries))
			}
		})
	}
}

// TestTheProgramCrashes ends the program under its window: the page says so,
// and the window can still be closed.
func TestTheProgramCrashes(t *testing.T) {
	if testing.Short() || os.Getenv("TROTH_SKIP_WINDOW") != "" {
		t.Skip("skipped by -short or TROTH_SKIP_WINDOW: what the window says without its program stays unproven")
	}
	exe, port := buildWithPages(t)
	program := startWithPages(t, exe, port, settingsApart(t))
	page := program.page(t)
	window, err := childOf(program.process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if process, err := os.FindProcess(window); err == nil {
			_ = process.Kill() // does nothing if it has ended
		}
	})

	_ = program.process.Kill()

	if !waitUntil(5*time.Second, func() bool {
		return strings.Contains(string(page.eval(`document.querySelector(".lost-contact")?.textContent ?? ""`)), "Troth stopped")
	}) {
		t.Fatal("the page does not say that Troth stopped")
	}
	handle, err := windowOf(window, "Troth")
	if err != nil {
		t.Fatal(err)
	}
	closeWindow(handle)
	if !waitUntil(5*time.Second, func() bool { _, err := windowOf(window, "Troth"); return err != nil }) {
		t.Fatal("the window does not close without its program")
	}
}

// writeOne writes and takes it back, which fails while another holds the database.
func writeOne(database *sql.DB) error {
	tx, err := database.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec("INSERT INTO Invoices (Id) VALUES (999)")
	return err
}

func with(args map[string]any, name string, value any) map[string]any {
	more := map[string]any{name: value}
	for name, value := range args {
		more[name] = value
	}
	return more
}

// openFile opens a file of the project in the editor and returns what asks for
// the table's name in it.
func openFile(editor *testEditor, project string) (hasNames func() bool) {
	root := fileURI(project)
	editor.call("initialize", map[string]any{"processId": nil, "rootUri": root, "clientInfo": map[string]string{"name": "Test editor"}, "capabilities": map[string]any{}})
	editor.notify("initialized", map[string]any{})
	editor.notify("troth/rules", map[string]any{"rootUri": root, "text": nil})
	file := root + "/q.sql"
	editor.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": file, "languageId": "sql", "version": 1, "text": "SELECT * FROM "}})
	return func() bool {
		answer := editor.call("textDocument/completion", map[string]any{"textDocument": map[string]string{"uri": file}, "position": lsp.Position{Character: 14}})
		return strings.Contains(string(answer), "Invoices")
	}
}

// trothWithPages is a running Troth whose page the test can use.
type trothWithPages struct {
	process *os.Process
	port    int // where the web view lets itself be driven
}

// buildWithPages builds a Troth whose web view lets itself be driven on a port
// of this computer.
func buildWithPages(t *testing.T) (exe string, port int) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port = listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	return buildTroth(t, fmt.Sprintf("-X main.webViewArgument=--remote-debugging-port=%d", port)), port
}

// startWithPages starts such a Troth as the user does.
func startWithPages(t *testing.T, exe string, port int, settings []string) *trothWithPages {
	t.Helper()
	cmd := startByUser(exe, settings)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killTroth(cmd.Process); _ = cmd.Wait() })
	return &trothWithPages{process: cmd.Process, port: port}
}

// crashWindow ends the window's process as a crash does.
func (p *trothWithPages) crashWindow(t *testing.T) {
	t.Helper()
	window, err := childOf(p.process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	process, err := os.FindProcess(window)
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Kill(); err != nil {
		t.Fatal(err)
	}
}

// closeMessage expects the program's message to the user and closes it.
func (p *trothWithPages) closeMessage(t *testing.T) {
	t.Helper()
	var message uintptr
	if !waitUntil(5*time.Second, func() (isThere bool) {
		found, err := windowOf(p.process.Pid, "Troth")
		message = found
		return err == nil
	}) {
		t.Fatal("the user is not told that the window ended")
	}
	closeWindow(message)
}

// testPage is the page in Troth's window, used through the web view's own
// protocol for developers.
type testPage struct {
	t    *testing.T
	conn *websocket.Conn
	last int
}

// page waits until the page of the open window has loaded, and returns it.
func (p *trothWithPages) page(t *testing.T) *testPage {
	t.Helper()
	page := &testPage{t: t}
	if !waitUntil(20*time.Second, func() bool {
		answer, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/json", p.port))
		if err != nil {
			return false
		}
		defer answer.Body.Close()
		var targets []struct{ Type, URL, WebSocketDebuggerURL string }
		if json.NewDecoder(answer.Body).Decode(&targets) != nil {
			return false
		}
		for _, target := range targets {
			if target.Type == "page" && strings.HasPrefix(target.URL, "http://wails.localhost") {
				page.conn, _, err = websocket.Dial(context.Background(), target.WebSocketDebuggerURL, nil)
				return err == nil
			}
		}
		return false
	}) {
		t.Fatal("the window shows no page")
	}
	page.conn.SetReadLimit(-1)
	t.Cleanup(func() { _ = page.conn.CloseNow() })
	if !waitUntil(10*time.Second, func() bool { return string(page.eval(`!!document.querySelector("#panel")`)) == "true" }) {
		t.Fatal("the page does not load")
	}
	return page
}

// eval runs an expression in the page and returns its value as JSON.
func (p *testPage) eval(expression string) json.RawMessage {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	p.last++
	question, _ := json.Marshal(map[string]any{"id": p.last, "method": "Runtime.evaluate",
		"params": map[string]any{"expression": expression, "awaitPromise": true, "returnByValue": true}})
	if err := p.conn.Write(ctx, websocket.MessageText, question); err != nil {
		p.t.Fatal(err)
	}
	for {
		_, data, err := p.conn.Read(ctx)
		if err != nil {
			p.t.Fatal(err)
		}
		var answer struct {
			ID     int
			Result struct {
				Result           struct{ Value json.RawMessage }
				ExceptionDetails json.RawMessage
			}
		}
		if json.Unmarshal(data, &answer) != nil || answer.ID != p.last {
			continue
		}
		if answer.Result.ExceptionDetails != nil {
			p.t.Fatalf("%s: %s", expression, answer.Result.ExceptionDetails)
		}
		return answer.Result.Result.Value
	}
}

// pageCall calls the program as the page does.
func pageCall[T any](p *testPage, method string, args any) T {
	p.t.Helper()
	call, _ := json.Marshal(map[string]any{"object": 0, "method": 0, "args": map[string]any{
		"call-id": fmt.Sprintf("test-%d-%d", p.last, time.Now().UnixNano()), "methodName": "troth/internal/shell.Service.Invoke", "args": []any{method, args}}})
	body, _ := json.Marshal(string(call))
	raw := p.eval(`fetch("/wails/runtime", {method: "POST", headers: {"Content-Type": "application/json"}, body: ` + string(body) + `}).then(answer => answer.json())`)
	var reply struct {
		Value T
		Error string
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		p.t.Fatalf("%s: %v in %s", method, err, raw)
	}
	if reply.Error != "" {
		p.t.Fatalf("%s: %s", method, reply.Error)
	}
	return reply.Value
}

// TestTheWindowComesToTheFront starts Troth from a program the user is working
// with, as Windows' search does, and expects its window before that program's:
// when Troth is not running, when its window is open behind others, and when it
// runs without one. The window is of a process that the user did not start,
// and Windows can leave such a one behind.
func TestTheWindowComesToTheFront(t *testing.T) {
	if testing.Short() || os.Getenv("TROTH_SKIP_WINDOW") != "" {
		t.Skip("skipped by -short or TROTH_SKIP_WINDOW: that the window comes to the front stays unproven")
	}
	exe := buildTroth(t)
	other := openOtherProgram(t, settingsApart(t))
	var program int
	t.Cleanup(func() {
		if process, err := os.FindProcess(program); err == nil && program != 0 {
			killTroth(process)
		}
	})
	const title = "Troth (demo data)"
	for _, scene := range []string{"not running", "behind", "without a window"} {
		if scene == "without a window" {
			window, err := findWindow(program, title)
			if err != nil {
				t.Fatal(err)
			}
			closeForGood(t, window, func() bool { _, err := findWindow(program, title); return err != nil })
		}
		other.comeForward(t)
		started := other.start(exe, "--demo")
		if program == 0 {
			program = started
		}
		if !waitUntil(8*time.Second, func() bool {
			window, err := findWindow(program, title)
			return err == nil && window == uintptr(windows.GetForegroundWindow())
		}) {
			t.Errorf("%s: the window stays behind", scene)
		}
	}
}

// otherProgram is a program with a window that starts others, as Windows'
// search does.
type otherProgram struct {
	to     *json.Encoder
	from   *bufio.Scanner
	window uintptr
}

// otherProgramScript shows a small window, comes forward or starts a program
// when it reads that, and prints a line for each.
const otherProgramScript = `
Add-Type -AssemblyName System.Windows.Forms
Add-Type -Namespace U -Name W -MemberDefinition '[DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h); [DllImport("user32.dll")] public static extern void keybd_event(byte k, byte s, uint f, UIntPtr e);'
$form = New-Object Windows.Forms.Form -Property @{ Text = 'Troth test: another program'; Width = 420; Height = 120 }
$form.Show()
[Console]::WriteLine($form.Handle)
$lines = New-Object IO.StreamReader ([Console]::OpenStandardInput()) # [Console]::In would block
$next = $lines.ReadLineAsync()
while ($true) {
  [Windows.Forms.Application]::DoEvents()
  Start-Sleep -Milliseconds 20
  if (-not $next.IsCompleted) { continue }
  if ($null -eq $next.Result) { break }
  $what = $next.Result | ConvertFrom-Json
  $next = $lines.ReadLineAsync()
  if ($what.start) {
    [Console]::WriteLine((Start-Process -PassThru -FilePath $what.start -ArgumentList $what.with).Id)
  } else {
    # Windows lets a program come forward that has just got a key. This one does nothing.
    [U.W]::keybd_event(0x87, 0, 0, [UIntPtr]::Zero); [U.W]::keybd_event(0x87, 0, 2, [UIntPtr]::Zero)
    [void][U.W]::SetForegroundWindow($form.Handle)
    [Console]::WriteLine('asked')
  }
}`

func openOtherProgram(t *testing.T, settings []string) *otherProgram {
	t.Helper()
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command", otherProgramScript)
	cmd.Env = settings
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	other := &otherProgram{to: json.NewEncoder(in), from: bufio.NewScanner(out)}
	other.window = uintptr(other.number())
	return other
}

func (o *otherProgram) number() int {
	o.from.Scan()
	number, _ := strconv.Atoi(strings.TrimSpace(o.from.Text()))
	return number
}

// comeForward makes it the program the user is working with.
func (o *otherProgram) comeForward(t *testing.T) {
	t.Helper()
	if !waitUntil(5*time.Second, func() bool {
		_ = o.to.Encode(map[string]string{})
		o.from.Scan()
		time.Sleep(200 * time.Millisecond)
		return uintptr(windows.GetForegroundWindow()) == o.window
	}) {
		t.Skip("Windows does not let the test's own window come forward now, so nothing can be learned about Troth's")
	}
}

func (o *otherProgram) start(program, with string) (pid int) {
	_ = o.to.Encode(map[string]string{"start": program, "with": with})
	return o.number()
}

// TestANewerTrothTakesOver runs an older Troth and starts a newer copy from
// another folder. After the user's yes the older ends, the newer shows its
// window, an editor's session goes on with it, and it is the one that starts
// at sign-in from then on.
func TestANewerTrothTakesOver(t *testing.T) {
	if testing.Short() || os.Getenv("TROTH_SKIP_WINDOW") != "" {
		t.Skip("skipped by -short or TROTH_SKIP_WINDOW: that a newer Troth takes over stays unproven")
	}
	// Set up: the older one runs, starts at sign-in, and an editor uses it.
	name := unusedInstanceName()
	older := buildTroth(t, "-X main.instanceName="+name)
	newer := filepath.Join(t.TempDir(), "troth.exe")
	program, err := os.ReadFile(older)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newer, program, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := settingsApart(t)
	configDir := filepath.Join(strings.TrimPrefix(settings[len(settings)-1], "AppData="), "Troth")
	project := t.TempDir()
	setUpOnce(t, configDir, project)
	signIn := platform.NewSignIn(name, older)
	t.Cleanup(func() { _ = signIn.Set(false) })
	if err := signIn.Set(true); err != nil {
		t.Fatal(err)
	}
	first := startByUser(older, settings)
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _ = first.Wait(); close(ended) }()
	t.Cleanup(func() { killTroth(first.Process); <-ended })
	hasNames := openFile(openEditor(t, older, settings), project)
	if !waitUntil(15*time.Second, hasNames) {
		t.Fatal("the editor has no names to begin with")
	}
	if !waitUntil(8*time.Second, func() bool { _, err := findWindow(first.Process.Pid, "Troth"); return err == nil }) {
		t.Fatal("the older one shows no window")
	}
	time.Sleep(2 * time.Second) // its page loads
	// Both are the same build, so the older one is made to say that it is older.
	running, isKnown := whatRuns(configDir)
	running.build = build{Version: "0.0.1"}
	if _, err := sayRunning(configDir, running); err != nil || !isKnown {
		t.Fatal(err)
	}

	// Act: the user starts the newer one and says yes.
	second := startByUser(newer, settings)
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killTroth(second.Process); _ = second.Wait() })
	var question uintptr
	if !waitUntil(8*time.Second, func() (isThere bool) {
		found, err := windowOf(second.Process.Pid, "Troth")
		question = found
		return err == nil
	}) {
		t.Fatal("the user is not asked")
	}
	const wmCommand, idYes = 0x111, 6
	_, _, _ = postMessageW.Call(question, wmCommand, idYes, 0)

	// Expect.
	select {
	case <-ended:
	case <-time.After(15 * time.Second):
		t.Fatal("the older one does not end")
	}
	if !waitUntil(10*time.Second, func() bool { _, err := findWindow(second.Process.Pid, "Troth"); return err == nil }) {
		t.Fatal("the newer one shows no window")
	}
	if !waitUntil(20*time.Second, hasNames) {
		t.Error("the editor's session does not go on with the newer one")
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	if command, _, err := key.GetStringValue(name); err != nil || command != `"`+newer+`" --background` {
		t.Errorf("at sign-in starts %s (%v), want the newer one", command, err)
	}
}
