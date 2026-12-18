package scope

import (
	"errors"
	"strings"
	"testing"
)

func TestParseValid(t *testing.T) {
	text := "# shared\n\n[[rule]]\npath = \"src/**/*.php\" # php\ntarget = 'billing'\nalso = [\"reporting\", 'audit',]\n\n[[rule]]\ntarget=\"a.b_c-1\"\npath=\"x\\u0079/\\\"q\\\".sql\"\n"
	rules, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 2 {
		t.Fatalf("got %d rules", len(rules))
	}
	r := rules[0]
	if r.Path != "src/**/*.php" || r.Target != "billing" || len(r.Also) != 2 || r.Also[1] != "audit" || r.Line != 3 {
		t.Errorf("rule 0 = %+v", r)
	}
	if rules[1].Path != `xy/"q".sql` || rules[1].Line != 8 {
		t.Errorf("rule 1 = %+v", rules[1])
	}
}

func TestParseLineEndingsAndBOM(t *testing.T) {
	text := "\uFEFF[[rule]]\r\npath = \"a.sql\"\r\ntarget = \"x\"\r\n"
	rules, err := Parse([]byte(text))
	if err != nil || len(rules) != 1 || rules[0].Path != "a.sql" || rules[0].Target != "x" {
		t.Fatalf("rules=%+v err=%v", rules, err)
	}
	if Fingerprint(rules) != mustFingerprint(t, "[[rule]]\npath = \"a.sql\"\ntarget = \"x\"\n") {
		t.Error("CRLF and BOM changed the fingerprint")
	}
}

func TestParseErrors(t *testing.T) {
	const head = "[[rule]]\n"
	tests := []struct {
		name, text string
		line       int
		contains   string
	}{
		{"unknown key", head + "path = \"a\"\ncolor = \"red\"\n", 3, "unknown key"},
		{"unterminated string", head + "path = \"a\ntarget = \"x\"\n", 2, "unterminated"},
		{"unterminated literal", head + "path = 'a\n", 2, "unterminated"},
		{"other table", head + "path = \"a\"\n[server]\n", 3, "only [[rule]]"},
		{"single bracket table", "[rule]\n", 1, "only [[rule]]"},
		{"duplicate key", head + "path = \"a\"\ntarget = \"x\"\npath = \"b\"\n", 4, "repeated"},
		{"key before header", "path = \"a\"\n", 1, "after a [[rule]]"},
		{"no equals", head + "path\n", 2, "key = value"},
		{"bare value", head + "path = a\n", 2, "quoted"},
		{"trailing text", head + "path = \"a\" x\n", 2, "unexpected text"},
		{"bad escape", head + "path = \"a\\q\"\n", 2, "escape"},
		{"also not a list", head + "path = \"a\"\ntarget = \"x\"\nalso = \"y\"\n", 4, "list"},
		{"path as list", head + "path = [\"a\"]\n", 2, "one string"},
		{"open array", head + "also = [\"a\",\n", 2, "same line"},
		{"missing comma", head + "also = [\"a\" \"b\"]\n", 2, "comma"},
		{"missing path", head + "target = \"x\"\n", 1, "no path"},
		{"missing target", head + "path = \"a\"\n", 1, "no target"},
		{"empty path", head + "path = \"\"\ntarget = \"x\"\n", 2, "empty"},
		{"empty target", head + "path = \"a\"\ntarget = \"\"\n", 3, "empty"},
		{"bad alias", head + "path = \"a\"\ntarget = \"x y\"\n", 3, "not an alias"},
		{"bad also alias", head + "path = \"a\"\ntarget = \"x\"\nalso = [\"ok\", \"b/d\"]\n", 4, "not an alias"},
		{"bad class", head + "path = \"a[\"\ntarget = \"x\"\n", 2, "character class"},
		{"invalid utf8", "[[rule]]\n\xff\n", 1, "UTF-8"},
		{"array in comment-less table", head + "path = \"a\"\ntarget = \"x\"\n[[rules]]\n", 4, "only [[rule]]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.text))
			var se *Error
			if !errors.As(err, &se) {
				t.Fatalf("err = %v", err)
			}
			if se.Line != tt.line || !strings.Contains(se.Reason, tt.contains) {
				t.Errorf("got line %d %q, want line %d containing %q", se.Line, se.Reason, tt.line, tt.contains)
			}
		})
	}
}

func TestParseRootEscapes(t *testing.T) {
	for _, p := range []string{"../x", "/etc/x", `C:\x`, "C:/x", `a\b`, "a/../../x", "a/../b", "./a", "a//b", "dir/", "a:b"} {
		_, err := Parse([]byte("[[rule]]\npath = '" + p + "'\ntarget = \"x\"\n"))
		if err == nil {
			t.Errorf("%q was accepted", p)
		}
	}
}

func TestParseDuplicateExact(t *testing.T) {
	ok := "[[rule]]\npath = \"a/*.sql\"\ntarget = \"x\"\n[[rule]]\npath = \"a/*.sql\"\ntarget = \"y\"\n"
	if _, err := Parse([]byte(ok)); err != nil {
		t.Errorf("repeated globs are allowed: %v", err)
	}
	bad := "[[rule]]\npath = \"a/b.sql\"\ntarget = \"x\"\n[[rule]]\npath = \"a/b.sql\"\ntarget = \"y\"\n"
	_, err := Parse([]byte(bad))
	var se *Error
	if !errors.As(err, &se) || se.Line != 4 || !strings.Contains(se.Reason, "line 1") {
		t.Errorf("err = %v", err)
	}
}

func TestParseErrorQuotesLittle(t *testing.T) {
	_, err := Parse([]byte("[[rule]]\npath = \"" + strings.Repeat("a", 500) + "\"\ntarget = \"x y\"\n"))
	if err == nil || len(err.Error()) > 200 {
		t.Errorf("err = %v", err)
	}
}

func mustFingerprint(t *testing.T, text string) string {
	t.Helper()
	rules, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return Fingerprint(rules)
}
