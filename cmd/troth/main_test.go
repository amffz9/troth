package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"troth/internal/editor/link"
	"troth/internal/platform"
)

// buildTroth builds the release-shaped binary: plain `go build`, no tags. Only
// its instance name differs, so that a copy of Troth the user has open neither
// answers for the one under test nor is brought forward by it.
func buildTroth(t *testing.T, linkerFlags ...string) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "troth"+exeSuffix())
	gobin := filepath.Join(runtime.GOROOT(), "bin", "go"+exeSuffix())
	ownName := "-X main.instanceName=" + unusedInstanceName()
	flags := strings.Join(append([]string{ownName}, linkerFlags...), " ") // a later one counts
	cmd := exec.Command(gobin, "build", "-ldflags", flags, "-o", exe, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return exe
}

// unusedInstanceName is a name that no other copy uses, also none of a test that
// runs at the same time.
func unusedInstanceName() string { return fmt.Sprintf("troth-test-%012x", rand.Int64N(1<<48)) }

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// TestX1AndD4Window opens the real demo window, checks that neither it nor
// any process it started listens on TCP or UDP (X1), then starts a second copy
// and checks that it exits and that the first one's window comes forward (D4).
func TestX1AndD4Window(t *testing.T) {
	if testing.Short() || os.Getenv("TROTH_SKIP_WINDOW") != "" {
		t.Skip("skipped by -short or TROTH_SKIP_WINDOW: X1 and D4 for the real window stay unproven in this run")
	}
	if runtime.GOOS != "windows" {
		t.Skip("socket listing is written for Windows only; X1 and D4 for the window stay unproven on " + runtime.GOOS)
	}
	// Set up: build the release binary and start the first copy with the demo core.
	exe := buildTroth(t)
	settings := settingsApart(t)
	first := exec.Command(exe, "--demo")
	first.Env = settings
	var firstOut bytes.Buffer
	first.Stdout, first.Stderr = &firstOut, &firstOut
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	pid := first.Process.Pid
	var exitError error // set before exited is closed
	exited := make(chan struct{})
	go func() {
		exitError = first.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		killTroth(first.Process)
		<-exited
	})

	// Give the web view time to start its own processes and load the page.
	select {
	case <-exited:
		t.Fatalf("window exited early: %v\n%s", exitError, firstOut.String())
	case <-time.After(8 * time.Second):
	}

	// Expect (X1): nothing in the window's process tree listens on the network.
	tree, err := processTree(pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) < 2 {
		t.Logf("note: only %d process in the tree; the web view may run elsewhere", len(tree))
	}
	listening, err := listeners(tree)
	if err != nil {
		t.Fatal(err)
	}
	if len(listening) > 0 {
		t.Fatalf("X1: listening sockets in the window's process tree %v:\n%s", tree, strings.Join(listening, "\n"))
	}
	t.Logf("X1: no listening TCP socket and no UDP endpoint in %d processes %v", len(tree), tree)

	// Set up (D4): minimise the window, so that coming forward can be seen.
	window, err := findWindow(pid, "Troth (demo data)")
	if err != nil {
		t.Fatal(err)
	}
	minimise(window)
	if !waitUntil(3*time.Second, func() bool { return isMinimised(window) }) {
		t.Fatal("D4: the window could not be minimised, so nothing can be learned from a second copy")
	}

	// Act (D4): start a second copy.
	second := exec.Command(exe, "--demo")
	second.Env = settings
	out, err := runWithTimeout(second, 10*time.Second)
	if err != nil {
		t.Fatalf("D4: second copy: %v\n%s", err, out)
	}
	// Expect: it hands over and exits, the first copy's window comes back, and
	// the first copy keeps running.
	if !strings.Contains(out, "already running") {
		t.Fatalf("D4: second copy did not hand over:\n%s", out)
	}
	if !waitUntil(5*time.Second, func() bool { return !isMinimised(window) }) {
		t.Fatal("D4: the second copy said it brought the window forward, but the window is still minimised")
	}
	select {
	case <-exited:
		t.Fatalf("D4: first copy exited when the second started: %v", exitError)
	case <-time.After(500 * time.Millisecond):
	}
	t.Log("D4: second copy handed over and exited; the first is still the owner")
}

// TestStartedByAnEditor starts Troth as an editor does: without a window, and
// a second such start leaves it so. Starting Troth as the user does opens it.
func TestStartedByAnEditor(t *testing.T) {
	if testing.Short() || os.Getenv("TROTH_SKIP_WINDOW") != "" || runtime.GOOS != "windows" {
		t.Skip("needs a real window on Windows: starting without one stays unproven in this run")
	}
	const title = "Troth (demo data)"
	exe := buildTroth(t)
	settings := settingsApart(t)
	start := func(more ...string) *exec.Cmd {
		cmd := exec.Command(exe, "--demo")
		cmd.Env = append(slices.Clone(settings), more...)
		return cmd
	}
	first := start(link.ForEditor + "=1")
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = first.Wait(); close(exited) }()
	t.Cleanup(func() {
		killTroth(first.Process)
		<-exited
	})
	hasWindow := func() bool { _, err := findWindow(first.Process.Pid, title); return err == nil }

	time.Sleep(2 * time.Second) // a window would be there by then
	out, err := runWithTimeout(start(link.ForEditor+"=1"), 10*time.Second)
	if err != nil || !strings.Contains(out, "already running") {
		t.Fatalf("a second start: %v\n%s", err, out)
	}
	time.Sleep(500 * time.Millisecond)
	if hasWindow() {
		t.Fatal("an editor's start opened a window")
	}
	select {
	case <-exited:
		t.Fatal("it ended although it was started for an editor")
	default:
	}
	if out, err := runWithTimeout(start(), 10*time.Second); err != nil {
		t.Fatalf("the user's start: %v\n%s", err, out)
	}
	if !waitUntil(5*time.Second, hasWindow) {
		t.Fatal("the user's start opened no window")
	}

	// Once the user has had its window, it stays when that closes. The first
	// time the page explains this; asking again is an answer too.
	window, err := findWindow(first.Process.Pid, title)
	if err != nil {
		t.Fatal(err)
	}
	closeForGood(t, window, func() bool { return !hasWindow() })
	select {
	case <-exited:
		t.Fatal("it ended with its window")
	case <-time.After(time.Second):
	}
}

// closeForGood closes a window whose page first explains that Troth keeps
// running, and is asked again over that question.
func closeForGood(t *testing.T, window uintptr, isClosed func() bool) {
	t.Helper()
	time.Sleep(2 * time.Second) // the page loads
	closeWindow(window)
	time.Sleep(3 * time.Second) // longer than a silent page gets
	if isClosed() {
		t.Fatal("it closed under the question")
	}
	closeWindow(window)
	if !waitUntil(5*time.Second, isClosed) {
		t.Fatal("the window does not close")
	}
}

// killTroth ends a Troth that the test started, and its window, which would
// otherwise stay open to say that the program is gone. It does nothing to one
// that has ended.
func killTroth(program *os.Process) {
	if window, err := childOf(program.Pid); err == nil {
		if process, err := os.FindProcess(window); err == nil {
			_ = process.Kill()
		}
	}
	_ = program.Kill()
}

// waitUntil checks a condition every 50 ms and reports whether it came true.
func waitUntil(limit time.Duration, condition func() bool) bool {
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if condition() {
			return true
		}
	}
	return condition()
}

// runWithTimeout runs a program we started and kills it, by its own process,
// if it does not exit in time.
func runWithTimeout(cmd *exec.Cmd, limit time.Duration) (string, error) {
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return buf.String(), err
	case <-time.After(limit):
		killTroth(cmd.Process)
		<-done
		return buf.String(), fmt.Errorf("did not exit within %v", limit)
	}
}

func powershell(script string) ([]byte, error) {
	return exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script).Output()
}

// processTree returns pid and all its descendants.
func processTree(pid int) ([]int, error) {
	out, err := powershell("Get-CimInstance Win32_Process | Select-Object ProcessId,ParentProcessId | ConvertTo-Json -Compress")
	if err != nil {
		return nil, err
	}
	var rows []struct{ ProcessId, ParentProcessId int }
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, err
	}
	children := map[int][]int{}
	for _, row := range rows {
		children[row.ParentProcessId] = append(children[row.ParentProcessId], row.ProcessId)
	}
	seen := map[int]bool{pid: true}
	queue := []int{pid}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, child := range children[parent] {
			if !seen[child] && child != parent {
				seen[child] = true
				queue = append(queue, child)
			}
		}
	}
	tree := make([]int, 0, len(seen))
	for member := range seen {
		tree = append(tree, member)
	}
	return tree, nil
}

// listeners returns listening TCP sockets and open UDP endpoints owned by
// pids, read with netstat, which ships with Windows.
//
// A UDP socket that names its other end takes nothing from anyone else, so it
// does not listen. The web view opens such ones to Microsoft by itself (HTTP/3).
func listeners(pids []int) ([]string, error) {
	own := map[string]bool{}
	for _, pid := range pids {
		own[strconv.Itoa(pid)] = true
	}
	var found []string
	for _, proto := range []string{"TCP", "TCPv6", "UDP", "UDPv6"} {
		out, err := exec.Command("netstat", "-ano", "-p", proto).Output()
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 4 || !strings.HasPrefix(strings.ToUpper(fields[0]), "TCP") && !strings.HasPrefix(strings.ToUpper(fields[0]), "UDP") {
				continue
			}
			owner := fields[len(fields)-1]
			open := fields[2] == "*:*"
			if strings.HasPrefix(strings.ToUpper(fields[0]), "TCP") {
				open = strings.Contains(strings.ToUpper(line), "LISTEN")
			}
			if own[owner] && open {
				found = append(found, strings.TrimSpace(line))
			}
		}
	}
	return found, nil
}

// The program refuses to start the development server unless built with it.
func TestNoServeFlagInReleaseBuild(t *testing.T) {
	if code := run([]string{"--serve", "127.0.0.1:0"}); code != 2 {
		t.Fatalf("--serve accepted by a release build (exit %d)", code)
	}
}

// A damaged settings file stops the real program with a message that names
// the file. It must never fall back to the demo data, which would show made-up
// structure as if it were real (design §2, R6).
func TestDamagedSettingsStopWithMessage(t *testing.T) {
	// Set up: private temporary folders whose state file is not JSON, an
	// instance name no real copy uses, and a message that is recorded instead
	// of opening a window.
	base := t.TempDir()
	folders := platform.Folders{Config: filepath.Join(base, "config"), Logs: filepath.Join(base, "logs")}
	if err := folders.Prepare(); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(folders.Config, "state.json")
	if err := os.WriteFile(statePath, []byte("{ this is not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var shown []string
	restore := replaceStartHooks(t, folders, func(message string) { shown = append(shown, message) })
	defer restore()

	// Act: start without --demo.
	code := run(nil)

	// Expect: a failure exit, one message naming the file, and no window.
	if code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
	if len(shown) != 1 {
		t.Fatalf("messages shown: %q", shown)
	}
	if !strings.Contains(shown[0], statePath) || !strings.Contains(shown[0], "could not start") {
		t.Fatalf("message does not name the file:\n%s", shown[0])
	}
	if strings.Contains(strings.ToLower(shown[0]), "demo") {
		t.Fatalf("message mentions demo data:\n%s", shown[0])
	}
	data, err := os.ReadFile(statePath)
	if err != nil || string(data) != "{ this is not json" {
		t.Fatalf("the damaged file was changed: %q %v", data, err)
	}
}

// replaceStartHooks points run at test folders and a recording message
// function, and returns a function that restores the real ones.
func replaceStartHooks(t *testing.T, folders platform.Folders, show func(string)) func() {
	t.Helper()
	savedFolders, savedName, savedShow := defaultFolders, instanceName, showStartError
	defaultFolders = func(string) (platform.Folders, error) { return folders, nil }
	instanceName = unusedInstanceName()
	showStartError = show
	return func() { defaultFolders, instanceName, showStartError = savedFolders, savedName, savedShow }
}

// settingsApart returns an environment whose settings folder is the test's
// own, so that the program under test writes no settings into the user's:
// Troth writes down where it runs from at each start, and an editor plugin
// would then start the test's program, which is gone. The folder for caches
// stays the user's: a web view with a fresh one talks to its maker on first
// run, which X1 would count.
func settingsApart(t *testing.T) []string {
	t.Helper()
	var env []string
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); !strings.EqualFold(name, "AppData") {
			env = append(env, entry)
		}
	}
	return append(env, "AppData="+webViewFolder(t))
}

// webViewFolder is a folder that goes with the test, as t.TempDir is. The web
// view's processes write to it for a moment after Troth has ended.
func webViewFolder(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "troth-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !waitUntil(10*time.Second, func() bool { return os.RemoveAll(dir) == nil }) {
			t.Logf("%s could not be removed", dir)
		}
	})
	return dir
}

// TestStartedAtSignIn starts Troth as its sign-in entry does: without a
// window, and it stays although nobody uses it. Starting Troth as the user
// does opens the window.
func TestStartedAtSignIn(t *testing.T) {
	if testing.Short() || os.Getenv("TROTH_SKIP_WINDOW") != "" || runtime.GOOS != "windows" {
		t.Skip("needs a real window on Windows: a start at sign-in stays unproven in this run")
	}
	exe := buildTroth(t)
	settings := settingsApart(t)
	start := func(args ...string) *exec.Cmd {
		cmd := exec.Command(exe, append([]string{"--demo"}, args...)...)
		cmd.Env = settings
		return cmd
	}
	first := start(platform.BackgroundFlag)
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killTroth(first.Process); _ = first.Wait() })
	hasWindow := func() bool { _, err := findWindow(first.Process.Pid, "Troth (demo data)"); return err == nil }

	time.Sleep(2 * time.Second) // a window would be there by then
	if out, err := runWithTimeout(start(platform.BackgroundFlag), 10*time.Second); err != nil || !strings.Contains(out, "already running") {
		t.Fatalf("a second such start: %v\n%s", err, out)
	}
	time.Sleep(500 * time.Millisecond)
	if hasWindow() {
		t.Fatal("a start at sign-in opened a window")
	}
	if out, err := runWithTimeout(start(), 10*time.Second); err != nil {
		t.Fatalf("the user's start: %v\n%s", err, out)
	}
	if !waitUntil(5*time.Second, hasWindow) {
		t.Fatal("the user's start opened no window")
	}
}
