package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// The parts themselves: which commands each one runs.

type runner struct {
	root  string
	logs  string // a folder for each command's output
	apart string // build/apart, built; empty where windows are not kept off the screen
	jobs  int
}

// do runs one command and keeps its output in a file named after what it is.
// An error says where that file is and ends with its last lines.
func (r *runner) do(what, dir string, env []string, name string, arguments ...string) error {
	logPath := filepath.Join(r.logs, strings.ReplaceAll(what, " ", "-")+".log")
	log, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer log.Close()
	command := exec.Command(name, arguments...)
	command.Dir = filepath.Join(r.root, dir)
	command.Env = append(os.Environ(), env...)
	command.Stdout, command.Stderr = log, log
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s: %v\n%s\n(all of it: %s)", what, err, lastLines(logPath, 25), logPath)
	}
	return nil
}

// unseen runs a command where its windows are not shown, where that can be done.
func (r *runner) unseen(what, dir string, env []string, name string, arguments ...string) error {
	if r.apart == "" {
		return r.do(what, dir, env, name, arguments...)
	}
	return r.do(what, dir, env, r.apart, append([]string{name}, arguments...)...)
}

func (r *runner) goVet() error { return r.do("go vet", "", nil, "go", "vet", "./...") }

// goTests runs every package. Go itself leaves out those whose sources and
// test inputs did not change since they last passed; fresh asks for all anew.
func (r *runner) goTests(fresh bool) error {
	arguments := []string{"test"}
	if fresh {
		arguments = append(arguments, "-count=1")
	}
	return r.unseen("go tests", "", nil, "go", append(arguments, "./...")...)
}

// front is the one test that has to be seen: whether Windows lets the window
// come forward cannot be learned on a desktop that is not shown.
func (r *runner) front() error {
	const what = "window to the front"
	if err := r.do(what, "", nil, "go", "test", "-count=1", "-v", "./cmd/troth", "-run", "TestTheWindowComesToTheFront"); err != nil {
		return err
	}
	// The test leaves itself out when Windows keeps its window back, as it does
	// while somebody types elsewhere. That is not a pass.
	logPath := filepath.Join(r.logs, strings.ReplaceAll(what, " ", "-")+".log")
	log, _ := os.ReadFile(logPath)
	switch {
	case strings.Contains(string(log), "--- SKIP"):
		return fmt.Errorf("%s: the test left itself out, so nothing was learned. Run it again and leave the keyboard alone.\n%s", what, lastLines(logPath, 6))
	case !strings.Contains(string(log), "--- PASS"):
		return fmt.Errorf("%s: no such test ran here; it is a test of the Windows program", what)
	}
	return nil
}

func (r *runner) pageFormat() error {
	return r.do("page format", "frontend", nil, npm(), "run", "check:format")
}

func (r *runner) pageBuild() error {
	return r.do("page build", "frontend", nil, npm(), "run", "build")
}

// someLeftOut finds a count of tests that node left out, in what it printed.
var someLeftOut = regexp.MustCompile(`(?m)^\S+ skipped [1-9]`)

// page runs the test files, several at a time. Each file starts a demo and a
// browser of its own, so they do not get in each other's way.
func (r *runner) page(files []string) error {
	if len(files) == 0 {
		found, err := filepath.Glob(filepath.Join(r.root, "frontend", "tests", "*.test.mjs"))
		if err != nil || len(found) == 0 {
			return errors.New("no test files in frontend/tests")
		}
		for _, file := range found {
			files = append(files, filepath.Base(file))
		}
	}
	sort.Strings(files)

	var wait sync.WaitGroup
	var mu sync.Mutex
	var failures []string
	free := make(chan struct{}, max(1, r.jobs))
	for _, file := range files {
		wait.Go(func() {
			free <- struct{}{}
			defer func() { <-free }()
			what := "page " + file
			err := r.do(what, "frontend", nil, "node", "--test", "--test-concurrency=1", "tests/"+file)
			// Tests leave themselves out where no browser is found. That is not a pass.
			logPath := filepath.Join(r.logs, strings.ReplaceAll(what, " ", "-")+".log")
			if log, _ := os.ReadFile(logPath); err == nil && someLeftOut.Match(log) {
				err = fmt.Errorf("%s: tests were left out, so they did not pass. Is there a browser for them?\n%s", what, lastLines(logPath, 8))
			}
			if err != nil {
				mu.Lock()
				failures = append(failures, err.Error())
				mu.Unlock()
			}
		})
	}
	wait.Wait()
	if len(failures) > 0 {
		sort.Strings(failures)
		return fmt.Errorf("%d of %d files failed:\n%s", len(failures), len(files), strings.Join(failures, "\n"))
	}
	return nil
}

// vscode runs the extension's checks, the last of them inside a real VS Code.
func (r *runner) vscode() error {
	const dir = "editors/vscode"
	if err := r.do("vscode lint", dir, nil, npm(), "run", "lint"); err != nil {
		return err
	}
	if err := r.do("vscode unit", dir, nil, npm(), "test"); err != nil {
		return err
	}
	return r.unseen("vscode in the editor", dir, nil, npm(), "run", "test:integration")
}

// jetbrains runs the plugin's tests. Gradle needs a JDK, which the plugin's
// README says how to name.
func (r *runner) jetbrains() error {
	if os.Getenv("JAVA_HOME") == "" {
		return errors.New("JAVA_HOME is not set, so Gradle cannot run (see editors/jetbrains/README.md)")
	}
	gradle := "./gradlew"
	if runtime.GOOS == "windows" {
		gradle = filepath.Join(r.root, "editors", "jetbrains", "gradlew.bat")
	}
	// --rerun: Gradle does not know that some tests start the Go programs, and
	// would take tests that passed before a change there as still passed.
	return r.do("jetbrains", "editors/jetbrains", nil, gradle, "test", "--rerun", "--console=plain")
}

func npm() string {
	if runtime.GOOS == "windows" {
		return "npm.cmd"
	}
	return "npm"
}

// lastLines are the last lines of a file, without the empty ones.
func lastLines(path string, count int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines[max(0, len(lines)-count):], "\n")
}
