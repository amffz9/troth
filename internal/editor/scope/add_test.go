package scope

import (
	"strings"
	"testing"
)

func TestAddRuleKeepsTheFileAndAddsAtItsEnd(t *testing.T) {
	const old = "# ours\n[[rule]] # first\npath = 'src/**'\ntarget = \"main\"\n"
	const added = "[[rule]]\npath = \"reports/**\"\ntarget = \"archive\"\n"
	for name, c := range map[string]struct{ file, path, want string }{
		"after a line end":    {old, "reports", old + "\n" + added},
		"after an empty line": {old + "\n", "reports", old + "\n" + added},
		"without a line end":  {strings.TrimSuffix(old, "\n"), "reports", old + "\n" + added},
		"Windows line ends":   {crlf(old), "reports", crlf(old + "\n" + added)},
		"a new file":          {"", "reports", newFileComment + "\n" + added},
		"the whole folder":    {old, ".", old + "\n" + strings.Replace(added, "reports/**", "**", 1)},
	} {
		if got, err := AddRule(c.file, c.path, true, "archive"); err != nil || got != c.want {
			t.Errorf("%s: %v\n%q\nwant\n%q", name, err, got, c.want)
		}
	}
	got, err := AddRule(old, `a "b"/x.sql`, false, "main")
	if err != nil {
		t.Fatal(err)
	}
	if rules, err := Parse([]byte(got)); err != nil || rules[1].Path != `a "b"/x.sql` {
		t.Fatalf("%+v %v", rules, err)
	}
}

func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

func TestAddRuleRefuses(t *testing.T) {
	const file = "[[rule]]\npath = \"a.sql\"\ntarget = \"main\"\n[[rule]]\npath = \"src/**\"\ntarget = \"main\"\n"
	for name, c := range map[string]struct {
		file, path string
		folder     bool
		alias      string
		says       string
	}{
		"a mistake in the file": {"[rule]", "b.sql", false, "main", "line 1"},
		"glob characters":       {file, "pages/[id]", true, "main", "meaning of their own"},
		"a bad alias":           {file, "b.sql", false, "my db", "letters, digits"},
		"a file named already":  {file, "a.sql", false, "other", "line 1"},
		"the same folder rule":  {file, "src", true, "main", "line 4"},
		"a path outside":        {file, "../x", true, "main", "cannot name this path"},
	} {
		if got, err := AddRule(c.file, c.path, c.folder, c.alias); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	// A folder may go to another database: the later rule wins.
	if _, err := AddRule(file, "src", true, "other"); err != nil {
		t.Error(err)
	}
}
