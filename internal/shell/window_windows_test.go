package shell

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"troth/internal/api"
)

// A Wails window must run on the main thread of its own process, so this test
// starts its own binary again with windowVariable set, and TestMain then runs
// the window instead of the tests.
const windowVariable = "TROTH_TEST_WINDOW"

func TestMain(m *testing.M) {
	switch os.Getenv(windowVariable) {
	case "foreign page":
		showForeignPage()
		return
	case "closing":
		closeWithTransaction()
		return
	case "background":
		goOnWithoutWindow()
		return
	case "window of background":
		showWindowOfBackground()
		return
	}
	os.Exit(m.Run())
}

// windowInProcess is a window whose program is in the same process, for tests
// of the window alone. The program is ended with it.
func windowInProcess(core api.Core, page fstest.MapFS) *Window {
	bridge := NewBridge(core, Info{})
	toWindow, fromProgram := io.Pipe()
	toProgram, fromWindow := io.Pipe()
	window := NewWindow(WindowOptions{Title: "Troth test", Dist: page, In: toWindow, Out: fromWindow})
	desktop := NewDesktop(bridge, DesktopOptions{
		Start: func() (*WindowProcess, error) {
			never := make(chan struct{})
			return &WindowProcess{In: fromProgram, Out: toProgram, Wait: func() error { <-never; return nil }, Kill: func() {}}, nil
		},
		Quit: func() {},
		Tell: func(string) {},
	})
	desktop.Show()
	return window
}

// ownScript calls the core as the real window does, with a harmless method.
const ownScript = `fetch("/wails/runtime", {method: "POST", headers: {"Content-Type": "application/json"},
  body: JSON.stringify({object: 0, method: 0, args: {"call-id": "own", methodName: "troth/internal/shell.Service.Invoke", args: ["connections", null]}})});`

// foreignPage tries to disconnect a connection from another origin.
const foreignPage = `<!doctype html><script>fetch("http://wails.localhost/wails/runtime", {method: "POST", mode: "no-cors",
  body: JSON.stringify({object: 0, method: 0, args: {"call-id": "foreign", methodName: "troth/internal/shell.Service.Invoke", args: ["disconnect", {profile: "p"}]}})});</script>`

// showForeignPage opens the window on its own page, sends it to a foreign one,
// waits, and prints every call that reached the core.
func showForeignPage() {
	core := &recorder{}
	visited := make(chan struct{}, 1)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Println("listen:", err)
		return
	}
	go http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, foreignPage)
		select {
		case visited <- struct{}{}:
		default:
		}
	}))

	window := windowInProcess(core, pageWith([]byte(ownScript)))
	go func() {
		time.Sleep(4 * time.Second) // the web view starts and loads the own page
		window.win.SetURL("http://" + listener.Addr().String() + "/")
		<-visited
		time.Sleep(3 * time.Second) // the foreign call, and the way back
		window.closes.Store(true)
		window.app.Quit()
	}()
	if err := window.Run(); err != nil {
		fmt.Println("window:", err)
	}
	fmt.Println("CALLS " + strings.Join(core.calls, " "))
}

// pageWith is a page that runs a script.
func pageWith(script []byte) fstest.MapFS {
	return fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><title>own</title><script src="/own.js"></script>`)},
		"own.js":     {Data: script},
	}
}

// A foreign page in the real window cannot call the core, and the window goes
// back to its own page by itself.
func TestForeignPageInTheRealWindow(t *testing.T) {
	if testing.Short() || os.Getenv("TROTH_SKIP_WINDOW") != "" {
		t.Skip("skipped by -short or TROTH_SKIP_WINDOW: that a foreign page cannot call the core stays unproven for the real window")
	}
	// Set up and act: run the window in its own process.
	calls := callsInWindow(t, "foreign page")

	// Expect: the own page called twice, before and after; the foreign never.
	if calls != "Connections() Connections()" {
		t.Fatalf("calls that reached the core: %q, want two from the own page and none from the foreign one", calls)
	}
}

// callsInWindow runs a window in a process of its own until it closes, and
// returns the calls that reached the core.
func callsInWindow(t *testing.T, scene string) string {
	t.Helper()
	child := exec.Command(os.Args[0])
	child.Env = append(os.Environ(), windowVariable+"="+scene)
	timer := time.AfterFunc(40*time.Second, func() { _ = child.Process.Kill() }) // our own process
	defer timer.Stop()
	output, err := child.CombinedOutput()
	if err != nil {
		t.Fatalf("window process: %v\n%s", err, output)
	}
	_, calls, found := strings.Cut(string(output), "CALLS ")
	if !found {
		t.Fatalf("the window process did not report its calls:\n%s", output)
	}
	return strings.TrimSpace(calls)
}

// closingScript listens for events as the real window does. Asked whether the
// window may close, it makes a call that shows it was asked, and then agrees:
// the program ends too, or goes on.
func closingScript(ends bool) []byte { return fmt.Appendf(nil, closingScriptFormat, ends) }

const closingScriptFormat = `
const call = (method, args) => fetch("/wails/runtime", {method: "POST", headers: {"Content-Type": "application/json"},
  body: JSON.stringify({object: 0, method: 0, args: {"call-id": "c" + Math.random(), methodName: "troth/internal/shell.Service." + method, args}})});
(async () => {
  for (let since = Number.MAX_SAFE_INTEGER;;) { // starts over, as contact.ts does
    const batch = await (await call("Events", [since])).json();
    since = batch.seq;
    if (!batch.events?.some(entry => entry.closing)) continue;
    await call("Invoke", ["connections", null]);
    await call("Invoke", ["closeWindow", {ends: %t}]);
  }
})();`

// closeWithTransaction closes the window once, as its close button does, while
// a transaction is open.
func closeWithTransaction() {
	core := &busyCore{query: withTransaction}
	window := windowInProcess(core, pageWith(closingScript(true)))
	go func() {
		time.Sleep(4 * time.Second) // the web view starts and loads the page
		window.win.Close()
	}()
	if err := window.Run(); err != nil {
		fmt.Println("window:", err)
	}
	fmt.Println("CALLS " + strings.Join(core.calls, " "))
}

// The real window stays open while its page is asked, and closes by the answer.
func TestClosingTheRealWindowAsksFirst(t *testing.T) {
	if testing.Short() || os.Getenv("TROTH_SKIP_WINDOW") != "" {
		t.Skip("skipped by -short or TROTH_SKIP_WINDOW: that the real window asks before it closes stays unproven")
	}
	if calls := callsInWindow(t, "closing"); calls != "Connections()" {
		t.Fatalf("calls of the page: %q, want the one it makes when it is asked", calls)
	}
}

// showWindowOfBackground is the window's process of goOnWithoutWindow.
func showWindowOfBackground() {
	toProgram := os.Stdout
	os.Stdout = os.Stderr
	window := NewWindow(WindowOptions{Title: "Troth test", Dist: pageWith(closingScript(false)), In: os.Stdin, Out: toProgram})
	if err := window.Run(); err != nil {
		fmt.Println("window:", err)
	}
}

// goOnWithoutWindow opens the window, closes it, lets a second copy ask for it
// again, lets that one crash, opens a third, and then ends the program.
func goOnWithoutWindow() {
	core := &busyCore{query: withTransaction}
	core.query.ID = "q1"
	bridge := NewBridge(core, Info{})
	activation := &Activation{}
	var processes []*exec.Cmd
	told := make(chan string, 1)
	background := NewBackground(bridge, BackgroundOptions{
		Title:      "Troth test",
		Activation: activation,
		StartWindow: func() (*WindowProcess, error) {
			cmd := exec.Command(os.Args[0])
			cmd.Env = append(os.Environ(), windowVariable+"=window of background")
			cmd.Stderr = os.Stderr
			in, _ := cmd.StdinPipe()
			out, _ := cmd.StdoutPipe()
			processes = append(processes, cmd)
			return &WindowProcess{In: in, Out: out, Wait: cmd.Wait, Kill: func() { _ = cmd.Process.Kill() }}, cmd.Start()
		},
		Tell: func(message string) { told <- message },
	})
	desktop := background.desktop
	step := func(what string, is func() bool) {
		for deadline := time.Now().Add(12 * time.Second); !is(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				fmt.Println("CALLS never: " + what)
				_ = processes[len(processes)-1].Process.Kill() // our own
				os.Exit(0)
			}
		}
	}
	listens := func() bool {
		bridge.mu.Lock()
		defer bridge.mu.Unlock()
		return bridge.listening > 0
	}
	isGone := func() bool {
		desktop.mu.Lock()
		defer desktop.mu.Unlock()
		return desktop.open == nil
	}
	go func() {
		step("the page listens", listens)
		desktop.mu.Lock()
		open := desktop.open
		desktop.mu.Unlock()
		_, _ = open.link.ask(context.Background(), askClose, nil) // the window then asks, as by its close button
		step("the window has gone", isGone)

		activation.Request()
		step("the page of the second window listens", listens)
		_ = processes[1].Process.Kill()
		step("the crashed window has gone", isGone)
		if message := <-told; message != windowEnded {
			fmt.Println("CALLS told: " + message)
			os.Exit(0)
		}

		activation.Request()
		step("the page of the third window listens", listens)
		background.app.Quit()
	}()
	if err := background.Run(); err != nil {
		fmt.Println("background:", err)
	}
	fmt.Println("CALLS " + strings.Join(core.calls, " "))
}

// Closing the window ends its queries and not the program, and so does a crash
// of the window; asking for the window opens another. Quitting asks the page
// and ends all.
func TestTheProgramGoesOnWithoutItsWindow(t *testing.T) {
	if testing.Short() || os.Getenv("TROTH_SKIP_WINDOW") != "" {
		t.Skip("skipped by -short or TROTH_SKIP_WINDOW: that the program goes on without its window stays unproven")
	}
	want := "Connections() CloseQuery(q1, true)" + // closed, after its page was asked
		" CloseQuery(q1, true)" + // crashed
		" Connections() CloseQuery(q1, true)" // quit, after its page was asked
	if calls := callsInWindow(t, "background"); calls != want {
		t.Fatalf("calls:\n%s\nwant:\n%s", calls, want)
	}
}
