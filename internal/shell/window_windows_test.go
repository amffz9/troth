package shell

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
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
	}
	os.Exit(m.Run())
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

	window := NewWindow(NewBridge(core, Info{}), WindowOptions{Title: "Troth test", Dist: fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><title>own</title><script src="/own.js"></script>`)},
		"own.js":     {Data: []byte(ownScript)},
	}})
	go func() {
		time.Sleep(4 * time.Second) // the web view starts and loads the own page
		window.win.SetURL("http://" + listener.Addr().String() + "/")
		<-visited
		time.Sleep(3 * time.Second) // the foreign call, and the way back
		window.app.Quit()
	}()
	if err := window.Run(); err != nil {
		fmt.Println("window:", err)
	}
	fmt.Println("CALLS " + strings.Join(core.calls, " "))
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
// window may close, it makes a call that shows it was asked, and then agrees.
const closingScript = `
const call = (method, args) => fetch("/wails/runtime", {method: "POST", headers: {"Content-Type": "application/json"},
  body: JSON.stringify({object: 0, method: 0, args: {"call-id": "c" + Math.random(), methodName: "troth/internal/shell.Service." + method, args}})});
(async () => {
  for (let since = Number.MAX_SAFE_INTEGER;;) { // starts over, as contact.ts does
    const batch = await (await call("Events", [since])).json();
    since = batch.seq;
    if (!batch.events?.some(entry => entry.closing)) continue;
    await call("Invoke", ["connections", null]);
    await call("Invoke", ["closeWindow", null]);
  }
})();`

// closeWithTransaction closes the window once, as its close button does, while
// a transaction is open.
func closeWithTransaction() {
	core := &busyCore{query: withTransaction}
	window := NewWindow(NewBridge(core, Info{}), WindowOptions{Title: "Troth test", Dist: fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><title>own</title><script src="/own.js"></script>`)},
		"own.js":     {Data: []byte(closingScript)},
	}})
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

// goOnWithoutWindow closes the window while an editor uses the program, lets
// a second copy ask for the window, and then stops using it and closes again.
func goOnWithoutWindow() {
	core := &busyCore{query: withTransaction}
	core.query.ID = "q1"
	var isUsed atomic.Bool
	isUsed.Store(true)
	activation := &Activation{}
	window := NewWindow(NewBridge(core, Info{}), WindowOptions{Title: "Troth test", Activation: activation, IsUsed: isUsed.Load, Dist: fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><title>own</title><script src="/own.js"></script>`)},
		"own.js":     {Data: []byte(closingScript)},
	}})
	step := func(what string, is func() bool) {
		for deadline := time.Now().Add(8 * time.Second); !is(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				fmt.Println("CALLS never: " + what)
				os.Exit(0)
			}
		}
	}
	listens := func() bool {
		window.bridge.mu.Lock()
		defer window.bridge.mu.Unlock()
		return window.bridge.listening > 0
	}
	hasTray := func() bool {
		window.mu.Lock()
		defer window.mu.Unlock()
		return window.win == nil && window.tray != nil
	}
	current := func() *application.WebviewWindow {
		window.mu.Lock()
		defer window.mu.Unlock()
		return window.win
	}
	go func() {
		step("the page listens", listens)
		first := current()
		first.Close()
		step("it goes on without a window", hasTray)
		step("the page of the closed window has gone", func() bool { return !window.bridge.mayAsk() })

		activation.Request()
		step("a new window is there", func() bool { win := current(); return win != nil && win != first && win.IsVisible() })
		step("the new page listens", window.bridge.mayAsk)

		isUsed.Store(false)
		current().Close()
	}()
	if err := window.Run(); err != nil {
		fmt.Println("window:", err)
	}
	fmt.Println("CALLS " + strings.Join(core.calls, " "))
}

// While an editor uses the program, closing its window ends the queries and
// not the program, and asking for the window opens another. Without an editor
// the program ends with its window.
func TestTheProgramGoesOnWithoutItsWindow(t *testing.T) {
	if testing.Short() || os.Getenv("TROTH_SKIP_WINDOW") != "" {
		t.Skip("skipped by -short or TROTH_SKIP_WINDOW: that the program goes on without its window stays unproven")
	}
	if calls := callsInWindow(t, "background"); calls != "Connections() CloseQuery(q1, true) Connections()" {
		t.Fatalf("calls: %q, want one from each window as it is asked, and the query ended between", calls)
	}
}
