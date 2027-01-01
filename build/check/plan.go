package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

// What runs for which change. The rules are here and nowhere else.

// changedFiles are the files that differ from the last commit, new ones
// included, and with since also those committed after it. Paths are relative
// to the checkout, with forward slashes.
func changedFiles(root, since string) ([]string, error) {
	status, err := output(root, "git", "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return nil, fmt.Errorf("git status failed: %w", err)
	}
	seen := map[string]bool{}
	var files []string
	add := func(file string) {
		file = strings.Trim(strings.TrimSpace(file), `"`)
		if file != "" && !seen[file] {
			seen[file] = true
			files = append(files, file)
		}
	}
	for _, line := range strings.Split(status, "\n") {
		if len(line) < 4 {
			continue
		}
		// A file that was moved counts where it was and where it is: what
		// used it at the old place may be broken now.
		from, to, isRename := strings.Cut(line[3:], " -> ")
		add(from)
		if isRename {
			add(to)
		}
	}
	if since != "" {
		committed, err := output(root, "git", "diff", "--name-only", "--no-renames", since+"..HEAD")
		if err != nil {
			return nil, fmt.Errorf("git knows no commit %q", since)
		}
		for _, file := range strings.Split(committed, "\n") {
			add(file)
		}
	}
	return files, nil
}

// plan decides what to run: the parts of a wave side by side, the waves one
// after the other. The window is built before anything else, since the page's
// tests open the built one and the Go program has it built in. The editors'
// own tests are heavy and start whole editors, so they are a wave of their own.
func plan(run *runner, changed []string, all, front bool) [][]part {
	why := reasons(changed, all, goFoldersBehind(run.root, "devserver", "./internal/shell/demoserver"))
	var build, first, editors, screen []part

	if why.page != "" && why.pageBuild {
		build = append(build, part{"page build", why.page, run.pageBuild})
	}

	if why.goCode != "" {
		first = append(first, part{"go vet", why.goCode, run.goVet})
		first = append(first, part{"go tests", why.goCode, func() error { return run.goTests(all) }})
	}
	if why.page != "" {
		first = append(first, part{"page tests", why.page, func() error { return run.page(why.pageFiles) }})
	}
	if why.pageFormat != "" {
		first = append(first, part{"page format", why.pageFormat, run.pageFormat})
	}
	if why.vscode != "" {
		editors = append(editors, part{"vscode", why.vscode, run.vscode})
	}
	if why.jetbrains != "" {
		editors = append(editors, part{"jetbrains", why.jetbrains, run.jetbrains})
	}
	if front {
		screen = append(screen, part{"window to the front", "asked for with -front; it takes the screen", run.front})
	}
	var waves [][]part
	for _, wave := range [][]part{build, first, editors, screen} {
		if len(wave) > 0 {
			waves = append(waves, wave)
		}
	}
	return waves
}

// needs says for each part why it has to run, or "" when it does not.
type needs struct {
	goCode     string
	page       string
	pageBuild  bool     // the window has to be built again before its tests
	pageFiles  []string // the test files to run; none means all
	pageFormat string
	vscode     string
	jetbrains  string
}

// reasons reads the rules. behindPage are the folders of the Go code that the
// page's tests run against: the demo they open.
func reasons(changed []string, all bool, behindPage map[string]bool) needs {
	if all {
		const asked = "asked for with -all"
		return needs{goCode: asked, page: asked, pageBuild: true, pageFormat: asked, vscode: asked, jetbrains: asked}
	}
	var n needs
	onlyPageTests := true // so far, nothing but files of the page's tests calls for them
	for _, file := range changed {
		under := func(folder string) bool { return strings.HasPrefix(file, folder+"/") }
		isGo := strings.HasSuffix(file, ".go") || file == "go.mod" || file == "go.sum" || strings.Contains(file, "/testdata/")
		switch {
		case under("editors/vscode"):
			n.vscode = first(n.vscode, file+" changed")
		case under("editors/jetbrains"):
			n.jetbrains = first(n.jetbrains, file+" changed")
		case under("frontend/dist"):
			// The built window is part of the program, and what its tests open.
			n.goCode = first(n.goCode, "the built window changed")
			n.page, onlyPageTests = first(n.page, "the built window changed"), false
		case under("frontend/tests") && strings.HasSuffix(file, ".test.mjs"):
			n.page = first(n.page, file+" changed")
			n.pageFiles = append(n.pageFiles, filepath.Base(file))
			n.pageFormat = first(n.pageFormat, file+" changed")
		case under("frontend") && !isGo:
			n.page, onlyPageTests = first(n.page, file+" changed"), false
			if !under("frontend/tests") {
				n.pageBuild = true
			}
			if under("frontend/src") || under("frontend/tests") || under("frontend/scripts") {
				n.pageFormat = first(n.pageFormat, file+" changed")
			}
		case strings.HasSuffix(file, "_test.go"):
			n.goCode = first(n.goCode, file+" changed") // a Go test is part of nothing but its own package
		case isGo:
			n.goCode = first(n.goCode, file+" changed")
			if behindPage[filepath.ToSlash(filepath.Dir(file))] {
				n.page, onlyPageTests = first(n.page, file+" is part of the demo the page is tested with"), false
			}
			// The plugins talk to Troth through these; their own suites start real editors.
			if under("internal/editor") || under("cmd/troth-editor") || under("editors/helper") {
				n.vscode = first(n.vscode, file+" is what the plugins talk through")
				n.jetbrains = first(n.jetbrains, file+" is what the plugins talk through")
			}
		}
	}
	if !onlyPageTests {
		n.pageFiles = nil
	}
	return n
}

func first(already, now string) string {
	if already != "" {
		return already
	}
	return now
}

// goFoldersBehind are the folders of the checkout whose Go code a package is
// built from, relative to it and with forward slashes.
func goFoldersBehind(root, tags, pkg string) map[string]bool {
	listed, err := output(root, "go", "list", "-deps", "-tags", tags, "-f", "{{if not .Standard}}{{.Dir}}{{end}}", pkg)
	folders := map[string]bool{}
	if err != nil {
		return folders
	}
	for _, dir := range strings.Split(listed, "\n") {
		if relative, err := filepath.Rel(root, strings.TrimSpace(dir)); err == nil && !strings.HasPrefix(relative, "..") {
			folders[filepath.ToSlash(relative)] = true
		}
	}
	return folders
}
