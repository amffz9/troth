package scope

import (
	"reflect"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	tests := []struct {
		in, want string
		ok       bool
	}{
		{`src\a\b.php`, "src/a/b.php", true},
		{"./src/./a.php", "src/a.php", true},
		{"a/b/../c.sql", "a/c.sql", true},
		{"../x", "", false},
		{"/etc/x", "", false},
		{`C:\x`, "", false},
		{"a/../../x", "", false},
		{"", "", false},
		{".", "", false},
		{"a/..", "", false},
	}
	for _, tt := range tests {
		got, ok := Normalize(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("Normalize(%q) = %q, %v", tt.in, got, ok)
		}
	}
}

func TestMatches(t *testing.T) {
	tests := []struct {
		glob, file string
		want       bool
	}{
		{"src/**/*.php", "src/a.php", true},
		{"src/**/*.php", "src/x/y/a.php", true},
		{"src/**/*.php", "src/x/a.sql", false},
		{"src/**/*.php", "lib/a.php", false},
		{"src/Reports/**", "src/Reports/a.sql", true},
		{"src/Reports/**", "src/Reports/x/y.sql", true},
		{"src/Reports/**", "src/Reports", false},
		{"src/Reports/**", "src/Other/a.sql", false},
		{"*.sql", "a.sql", true},
		{"*.sql", "dir/a.sql", false},
		{"**", "a.sql", true},
		{"**", "a/b/c.sql", true},
		{"**/*.sql", "a.sql", true},
		{"a?c.sql", "abc.sql", true},
		{"a?c.sql", "a/c.sql", false},
		{"[a-c]*.sql", "bx.sql", true},
		{"[a-c]*.sql", "dx.sql", false},
		{"[^a-c]*.sql", "dx.sql", true},
		{"*.sql", "A.SQL", false},
		{"src/*", "src/a/b", false},
	}
	for _, tt := range tests {
		if got := matches(tt.glob, tt.file); got != tt.want {
			t.Errorf("matches(%q, %q) = %v", tt.glob, tt.file, got)
		}
	}
}

var testBindings = map[string]Binding{
	"billing":   {Profile: "p1", Database: "d1"},
	"reporting": {Profile: "p1", Database: "d2", Also: []string{"d1"}},
	"scratch":   {Profile: "p2", Database: "d3"},
}

func rulesOf(t *testing.T, text string) []Rule {
	t.Helper()
	rules, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

const sharedRules = `[[rule]]
path = "src/**/*.php"
target = "billing"

[[rule]]
path = "src/Reports/**"
target = "reporting"

[[rule]]
path = "src/Reports/special.php"
target = "scratch"
`

func TestResolvePrecedence(t *testing.T) {
	rules := rulesOf(t, sharedRules)
	tests := []struct {
		name, file string
		local      Local
		alias      string
		source     Source
		matched    int
	}{
		{"override beats exact, glob and default", "src/Reports/special.php",
			Local{FolderDefault: "scratch", FileOverrides: map[string]string{`src\Reports\special.php`: "billing"}},
			"billing", SourceLocalOverride, 5},
		{"exact beats globs", "src/Reports/special.php", Local{FolderDefault: "billing"}, "scratch", SourceSharedExact, 4},
		{"last glob wins", "src/Reports/a.php", Local{}, "reporting", SourceSharedGlob, 2},
		{"earlier glob alone", "src/Other/a.php", Local{}, "billing", SourceSharedGlob, 1},
		{"glob beats folder default", "src/Other/a.php", Local{FolderDefault: "scratch"}, "billing", SourceSharedGlob, 2},
		{"folder default last", "docs/a.md", Local{FolderDefault: "scratch"}, "scratch", SourceFolderDefault, 1},
		{"nearest folder wins, whole path parts only", "reports/a/b.sql", Local{FolderDefault: "scratch",
			FolderChoices: map[string]string{"reports": "scratch", "reports/a": "billing", "rep": "scratch", "reports/a/b": "scratch"}},
			"billing", SourceLocalFolder, 3},
		{"folder choice beats an exact rule", "src/Reports/special.php", Local{FolderChoices: map[string]string{"src": "billing"}}, "billing", SourceLocalFolder, 4},
		{"override beats folder choice", "a/b.sql", Local{FolderChoices: map[string]string{"a": "scratch"}, FileOverrides: map[string]string{"a/b.sql": "billing"}},
			"billing", SourceLocalOverride, 2},
		{"choice for the whole root loses to a rule", "src/Other/a.php", Local{FolderDefault: "scratch", FolderChoices: map[string]string{WholeRoot: "scratch"}},
			"billing", SourceSharedGlob, 3},
		{"choice for the whole root beats the default", "docs/a.md", Local{FolderDefault: "scratch", FolderChoices: map[string]string{WholeRoot: "billing"}},
			"billing", SourceLocalRoot, 2},
		{"override alone", "docs/a.md", Local{FileOverrides: map[string]string{"docs/a.md": "billing"}}, "billing", SourceLocalOverride, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := Resolve(tt.file, rules, tt.local, testBindings)
			if res.Status != StatusBound || res.Alias != tt.alias || !reflect.DeepEqual(res.Binding, testBindings[tt.alias]) {
				t.Fatalf("result = %+v", res)
			}
			if len(res.Candidates) != tt.matched || res.Candidates[0].Source != tt.source || !res.Candidates[0].Won {
				t.Fatalf("candidates = %+v", res.Candidates)
			}
			for _, c := range res.Candidates[1:] {
				if c.Won || !strings.HasPrefix(c.Reason, "overridden by ") {
					t.Errorf("loser = %+v", c)
				}
			}
		})
	}
}

func TestResolveExplanationNamesLines(t *testing.T) {
	res := Resolve("src/Reports/a.php", rulesOf(t, sharedRules), Local{}, testBindings)
	if len(res.Candidates) != 2 {
		t.Fatalf("candidates = %+v", res.Candidates)
	}
	if res.Candidates[0].Line != 5 || res.Candidates[1].Line != 1 || res.Candidates[1].Pattern != "src/**/*.php" {
		t.Errorf("candidates = %+v", res.Candidates)
	}
	if !strings.Contains(res.Candidates[1].Reason, "line 5") {
		t.Errorf("reason = %q", res.Candidates[1].Reason)
	}
}

func TestResolveDuplicateExactInHandBuiltRules(t *testing.T) {
	rules := []Rule{{Path: "a.sql", Target: "billing", Line: 1}, {Path: "a.sql", Target: "scratch", Line: 5}}
	res := Resolve("a.sql", rules, Local{}, testBindings)
	if res.Alias != "scratch" {
		t.Errorf("alias = %s", res.Alias)
	}
}

func TestResolveUnbound(t *testing.T) {
	res := Resolve("docs/a.md", rulesOf(t, sharedRules), Local{}, testBindings)
	if res.Status != StatusUnbound || res.Reason == "" || len(res.Candidates) != 0 {
		t.Errorf("result = %+v", res)
	}
}

func TestResolveUnboundAliasBlocksFallback(t *testing.T) {
	rules := rulesOf(t, sharedRules)
	// The winner is the exact rule for "scratch"; billing and reporting would
	// both work, but must not be used.
	bindings := map[string]Binding{"billing": testBindings["billing"], "reporting": testBindings["reporting"]}
	res := Resolve("src/Reports/special.php", rules, Local{FolderDefault: "billing"}, bindings)
	if res.Status != StatusUnboundAlias || res.NeedsAlias != "scratch" || res.Binding.Profile != "" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Candidates) != 4 || !strings.Contains(res.Reason, "scratch") {
		t.Errorf("result = %+v", res)
	}
	// A binding with no database counts as no binding.
	bindings["scratch"] = Binding{Profile: "p2"}
	if got := Resolve("src/Reports/special.php", rules, Local{}, bindings); got.Status != StatusUnboundAlias {
		t.Errorf("status = %v", got.Status)
	}
	// Nor is a folder choice that cannot be used.
	if got := Resolve("a/b.sql", nil, Local{FolderDefault: "billing", FolderChoices: map[string]string{"a": "nobody"}}, bindings); got.Status != StatusUnboundAlias {
		t.Errorf("result = %+v", got)
	}
	// An unbound folder default is not rescued by anything either.
	if got := Resolve("docs/a.md", rules, Local{FolderDefault: "nobody"}, bindings); got.Status != StatusUnboundAlias || got.NeedsAlias != "nobody" {
		t.Errorf("result = %+v", got)
	}
}

func TestResolveOutsideRoot(t *testing.T) {
	rules := rulesOf(t, "[[rule]]\npath = \"**\"\ntarget = \"billing\"\n")
	local := Local{FolderDefault: "billing"}
	for _, f := range []string{"../x", "/etc/x", `C:\x`, "a/../../x"} {
		res := Resolve(f, rules, local, testBindings)
		if res.Status != StatusOutsideRoot || res.Alias != "" || len(res.Candidates) != 0 {
			t.Errorf("%q: %+v", f, res)
		}
	}
}

func TestResolveConflictingOverrides(t *testing.T) {
	local := Local{FileOverrides: map[string]string{"a.sql": "billing", `.\a.sql`: "scratch"}}
	res := Resolve("a.sql", nil, local, testBindings)
	if res.Status != StatusUnbound || !strings.Contains(res.Reason, "two local overrides") {
		t.Errorf("result = %+v", res)
	}
}

func TestResolveCaseSensitive(t *testing.T) {
	rules := rulesOf(t, "[[rule]]\npath = \"src/A.sql\"\ntarget = \"billing\"\n")
	if res := Resolve("src/a.sql", rules, Local{}, testBindings); res.Status != StatusUnbound {
		t.Errorf("result = %+v", res)
	}
}
