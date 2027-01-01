// Command check runs the tests that a change calls for, side by side, and
// says in one line each how they went.
//
//	go run ./build/check                 what the uncommitted changes call for
//	go run ./build/check -since v0.7.0   what changed since a commit, too
//	go run ./build/check -all            everything, as before a release
//	go run ./build/check -list           only say what would run, and why
//
// It is quicker than running everything in three ways: Go keeps the result of
// a package whose sources did not change; the page's tests run eight files at
// a time; and the tests of the page and of the editor plugins run only when
// what they test has changed. On Windows the tests that open a real window
// run on a desktop that is never shown (build/apart), so the screen stays
// free. One test needs the screen and runs only with -front.
//
// Each part's output is kept in a folder that the last line names.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

func main() {
	since := flag.String("since", "", "also count what changed since this commit or tag")
	all := flag.Bool("all", false, "run everything, and trust no kept result")
	front := flag.Bool("front", false, "also test that the window comes to the front, which takes the screen for some seconds")
	list := flag.Bool("list", false, "say what would run, and run nothing")
	jobs := flag.Int("jobs", 8, "how many files of the page's tests run at a time")
	flag.Parse()

	root, err := output("", "git", "rev-parse", "--show-toplevel")
	if err != nil {
		fail("this is not a git checkout: %v", err)
	}
	root = filepath.FromSlash(strings.TrimSpace(root))
	changed, err := changedFiles(root, *since)
	if err != nil {
		fail("%v", err)
	}
	logs, err := os.MkdirTemp("", "troth-check-")
	if err != nil {
		fail("%v", err)
	}
	run := runner{root: root, logs: logs, jobs: *jobs}
	waves := plan(&run, changed, *all, *front)

	if *list || len(waves) == 0 {
		describe(waves, changed, *all)
		return
	}
	if runtime.GOOS == "windows" {
		run.apart = filepath.Join(logs, "apart.exe")
		if err := run.do("build apart", "", nil, "go", "build", "-o", run.apart, "./build/apart"); err != nil {
			fail("build/apart could not be built: %v", err)
		}
	}
	started := time.Now()
	failed := 0
	for _, wave := range waves {
		failed += runTogether(wave)
	}
	fmt.Printf("\n%d failed, in %s. Output: %s\n", failed, time.Since(started).Round(time.Second), logs)
	if failed > 0 {
		os.Exit(1)
	}
}

// part is one thing to run, with what called for it.
type part struct {
	name string
	why  string
	run  func() error
}

// runTogether runs parts side by side and prints each as it ends. It returns
// how many failed.
func runTogether(parts []part) (failed int) {
	var wait sync.WaitGroup
	var printing sync.Mutex
	for _, p := range parts {
		wait.Go(func() {
			started := time.Now()
			err := p.run()
			took := time.Since(started).Round(time.Second)
			printing.Lock()
			defer printing.Unlock()
			if err == nil {
				fmt.Printf("ok    %-22s %s\n", p.name, took)
				return
			}
			failed++
			fmt.Printf("FAIL  %-22s %s\n%s\n", p.name, took, indent(err.Error()))
		})
	}
	wait.Wait()
	return failed
}

func describe(waves [][]part, changed []string, all bool) {
	switch {
	case all:
		fmt.Println("Everything:")
	case len(changed) == 0:
		fmt.Println("Nothing has changed. Use -since <commit> for what was committed, or -all.")
		return
	default:
		fmt.Printf("%d files changed.\n", len(changed))
	}
	if len(waves) == 0 {
		fmt.Println("No test depends on them.")
	}
	for _, wave := range waves {
		for _, p := range wave {
			fmt.Printf("  %-22s %s\n", p.name, p.why)
		}
	}
}

func indent(text string) string {
	return "      " + strings.ReplaceAll(strings.TrimRight(text, "\n"), "\n", "\n      ")
}

func fail(format string, arguments ...any) {
	fmt.Fprintf(os.Stderr, "check: "+format+"\n", arguments...)
	os.Exit(2)
}

// output runs a command in a folder of the checkout and returns what it wrote.
func output(dir, name string, arguments ...string) (string, error) {
	command := exec.Command(name, arguments...)
	command.Dir = dir
	out, err := command.Output()
	return string(out), err
}
