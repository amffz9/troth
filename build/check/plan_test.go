package main

import (
	"slices"
	"testing"
)

// Each change calls for the parts that can be broken by it, and for no others.
func TestReasons(t *testing.T) {
	behindPage := map[string]bool{"internal/fakecore": true, "internal/complete": true}
	cases := []struct {
		changed   string
		parts     []string // of: go, page, format, vscode, jetbrains
		build     bool
		pageFiles []string
	}{
		{changed: "README.md"},
		{changed: "design/full-tool-plan.md"},
		{changed: "internal/mcp/answer.go", parts: []string{"go"}},
		{changed: "internal/sqlserver/testdata/names.sql", parts: []string{"go"}},
		{changed: "go.mod", parts: []string{"go"}},
		{changed: "internal/complete/columns.go", parts: []string{"go", "page"}},
		{changed: "internal/complete/complete_test.go", parts: []string{"go"}},
		{changed: "internal/editor/lsp/conversation_test.go", parts: []string{"go"}},
		{changed: "internal/editor/lsp/completion.go", parts: []string{"go", "vscode", "jetbrains"}},
		{changed: "cmd/troth-editor/main.go", parts: []string{"go", "vscode", "jetbrains"}},
		{changed: "editors/vscode/src/extension.ts", parts: []string{"vscode"}},
		{changed: "editors/jetbrains/src/main/kotlin/Plugin.kt", parts: []string{"jetbrains"}},
		{changed: "frontend/src/querymenu.ts", parts: []string{"page", "format"}, build: true},
		{changed: "frontend/package.json", parts: []string{"page"}, build: true},
		{changed: "frontend/dist/index.html", parts: []string{"go", "page"}},
		{changed: "frontend/embed.go", parts: []string{"go"}},
		{changed: "frontend/tests/query.test.mjs", parts: []string{"page", "format"}, pageFiles: []string{"query.test.mjs"}},
		{changed: "frontend/tests/scene.mjs", parts: []string{"page", "format"}},
	}
	for _, c := range cases {
		n := reasons([]string{c.changed}, false, behindPage)
		var parts []string
		for name, why := range map[string]string{"go": n.goCode, "page": n.page, "format": n.pageFormat, "vscode": n.vscode, "jetbrains": n.jetbrains} {
			if why != "" {
				parts = append(parts, name)
			}
		}
		slices.Sort(parts)
		want := slices.Sorted(slices.Values(c.parts))
		if !slices.Equal(parts, want) || n.pageBuild != c.build || !slices.Equal(n.pageFiles, c.pageFiles) {
			t.Errorf("%s\n  runs %v (build %v, files %v)\n  want %v (build %v, files %v)", c.changed, parts, n.pageBuild, n.pageFiles, want, c.build, c.pageFiles)
		}
	}
}

// One test file alone runs alone; together with a source of the page, all run.
func TestOneTestFileOnlyWhileNothingElseChanged(t *testing.T) {
	n := reasons([]string{"frontend/tests/query.test.mjs", "frontend/src/querymenu.ts"}, false, nil)
	if n.page == "" || len(n.pageFiles) != 0 || !n.pageBuild {
		t.Errorf("page %q, files %v, build %v: want all files, built anew", n.page, n.pageFiles, n.pageBuild)
	}
}

func TestEverythingWhenAsked(t *testing.T) {
	n := reasons(nil, true, nil)
	if n.goCode == "" || n.page == "" || n.pageFormat == "" || n.vscode == "" || n.jetbrains == "" || !n.pageBuild {
		t.Errorf("-all leaves something out: %+v", n)
	}
}
