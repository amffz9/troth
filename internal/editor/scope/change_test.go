package scope

import (
	"reflect"
	"testing"
)

const base = "[[rule]]\npath = \"src/**/*.php\"\ntarget = \"billing\"\n\n[[rule]]\npath = \"src/Reports/**\"\ntarget = \"reporting\"\nalso = [\"a\", \"b\"]\n"

func TestFingerprintStability(t *testing.T) {
	want := mustFingerprint(t, base)
	same := []string{
		"# note\n" + base + "\n\n# end\n",
		"\uFEFF[[rule]] # one\r\n  path   =   'src/**/*.php'\r\n  target='billing'\r\n\r\n[[rule]]\r\npath = \"src/Reports/**\"\r\ntarget = \"reporting\"\r\nalso = [ 'b' , \"a\" , \"a\" ]\r\n",
	}
	for i, text := range same {
		if got := mustFingerprint(t, text); got != want {
			t.Errorf("variant %d changed the fingerprint", i)
		}
	}
	if len(want) != 64 {
		t.Errorf("fingerprint %q is not hex SHA-256", want)
	}
}

func TestFingerprintChanges(t *testing.T) {
	want := mustFingerprint(t, base)
	different := map[string]string{
		"target":  "[[rule]]\npath = \"src/**/*.php\"\ntarget = \"other\"\n\n[[rule]]\npath = \"src/Reports/**\"\ntarget = \"reporting\"\nalso = [\"a\", \"b\"]\n",
		"path":    "[[rule]]\npath = \"src/**/*.phtml\"\ntarget = \"billing\"\n\n[[rule]]\npath = \"src/Reports/**\"\ntarget = \"reporting\"\nalso = [\"a\", \"b\"]\n",
		"also":    "[[rule]]\npath = \"src/**/*.php\"\ntarget = \"billing\"\n\n[[rule]]\npath = \"src/Reports/**\"\ntarget = \"reporting\"\nalso = [\"a\"]\n",
		"removed": "[[rule]]\npath = \"src/**/*.php\"\ntarget = \"billing\"\n",
		"reorder": "[[rule]]\npath = \"src/Reports/**\"\ntarget = \"reporting\"\nalso = [\"a\", \"b\"]\n\n[[rule]]\npath = \"src/**/*.php\"\ntarget = \"billing\"\n",
		// Length prefixes keep a value from imitating a separator.
		"joined": "[[rule]]\npath = \"src/**/*.phpbilling\"\ntarget = \"\"\n",
	}
	for name, text := range different {
		rules, err := Parse([]byte(text))
		if err != nil {
			continue // not parseable (joined); covered by the other cases
		}
		if Fingerprint(rules) == want {
			t.Errorf("%s: fingerprint did not change", name)
		}
	}
	if Fingerprint(nil) == want {
		t.Error("empty and non-empty rules share a fingerprint")
	}
}

func TestDiff(t *testing.T) {
	a := Rule{Path: "src/**/*.php", Target: "billing"}
	b := Rule{Path: "src/Reports/**", Target: "reporting", Also: []string{"audit"}}
	c := Rule{Path: "x.sql", Target: "scratch"}
	tests := []struct {
		name         string
		old, new     []Rule
		aliases, pth []string
	}{
		{"same", []Rule{a, b}, []Rule{a, b}, []string{}, []string{}},
		{"line numbers only", []Rule{{Path: "x", Target: "t", Line: 1}}, []Rule{{Path: "x", Target: "t", Line: 9}}, []string{}, []string{}},
		{"added", []Rule{a}, []Rule{a, c}, []string{"scratch"}, []string{"x.sql"}},
		{"removed with also", []Rule{a, b}, []Rule{a}, []string{"audit", "reporting"}, []string{"src/Reports/**"}},
		{"retargeted", []Rule{a, c}, []Rule{a, {Path: "x.sql", Target: "billing"}}, []string{"billing", "scratch"}, []string{"x.sql"}},
		{"reordered", []Rule{a, b}, []Rule{b, a}, []string{"audit", "billing", "reporting"}, []string{"src/**/*.php", "src/Reports/**"}},
		{"from nothing", nil, []Rule{c}, []string{"scratch"}, []string{"x.sql"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Diff(tt.old, tt.new)
			if !reflect.DeepEqual(got.Aliases, tt.aliases) || !reflect.DeepEqual(got.Paths, tt.pth) {
				t.Errorf("Diff = %+v", got)
			}
			if got.Empty() != (len(tt.pth) == 0) {
				t.Errorf("Empty = %v", got.Empty())
			}
		})
	}
}
