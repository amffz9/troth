package hostsql

import (
	"strings"
	"testing"
)

// apply performs the edit on the source the fragment came from.
func apply(src string, e SourceEdit) string { return src[:e.From] + e.Text + src[e.To:] }

func TestEdit(t *testing.T) {
	tests := []struct {
		name     string
		src      string
		from, to string // the SQL span to replace, by text; to=="" means insert before from
		insert   string
		want     string // the SQL after the edit
		text     string // the escaped text in the source; "" to skip
	}{
		{"single", `<?php $a = 'SELECT <|>Ord FROM t';`, "Ord", "", "it's \\ x", "SELECT it's \\ x FROM t", `it\'s \\ x`},
		{"double", `<?php $a = "SELECT <|>Ord FROM t";`, "Ord", "", `a"b$c{$d}\e`, `SELECT a"b$c{$d}\e FROM t`, `a\"b\$c{\$d}\\e`},
		{"double after interpolation", `<?php $a = "SELECT $x <|>Ord FROM t";`, "Ord", "", "[Orders]", "SELECT __hole__ [Orders] FROM t", "[Orders]"},
		{"heredoc", "<?php $a = <<<SQL\nSELECT <|>Ord\nSQL;\n", "Ord", "", `a"b$c\d`, `SELECT a"b$c\d`, `a"b\$c\\d`},
		{"heredoc indent", "<?php $a = <<<SQL\n    SELECT <|>Ord\n    FROM t\n    SQL;\n", "Ord", "", "a\nb", "SELECT a\nb\nFROM t", "a\n    b"},
		{"heredoc at line start", "<?php $a = <<<SQL\n    SELECT 1\n    <|>FROM t\n    SQL;\n", "FROM", "", "UNION\nFROM", "SELECT 1\nUNION\nFROM t", ""},
		{"nowdoc", "<?php $a = <<<'SQL'\nSELECT <|>Ord $x \\n\nSQL;\n", "Ord", "", `a'b"c$d\e`, `SELECT a'b"c$d\e $x \n`, `a'b"c$d\e`},
		{"insert only", `<?php $a = 'SELECT <|>FROM t';`, "FROM", "FROM", "* ", "SELECT * FROM t", "* "},
		{"delete", `<?php $a = 'SELECT <|>* FROM t';`, "* ", "", "", "SELECT FROM t", ""},
		{"inside one of two literals", `<?php $a = 'SELECT ' . 'FROM <|>Ord' . ' WHERE 1';`, "Ord", "", "Orders", "SELECT FROM Orders WHERE 1", "Orders"},
		{"end of first literal", `<?php $a = 'SELECT <|>' . 'FROM t';`, "FROM", "FROM", "* ", "SELECT * FROM t", "* "},
		{"variable append", `<?php $s = 'SELECT 1'; $s .= ' FROM <|>Ord';`, "Ord", "", "Orders", "SELECT 1 FROM Orders", "Orders"},
		{"emoji before", "<?php // 😀\n$x = '😀'; $a = 'SELECT 😀 <|>Ord';", "Ord", "", "é'", "SELECT 😀 é'", `é\'`},
		{"emoji inside", `<?php $a = 'SELECT 😀 <|>Ord 😀';`, "Ord", "", "x", "SELECT 😀 x 😀", "x"},
		{"crlf concat", "<?php\r\n$a = 'SELECT '\r\n . 'FROM <|>Ord\r\n WHERE';", "Ord", "", "T", "SELECT FROM T\r\n WHERE", "T"},
		{"crlf heredoc", "<?php\r\n$a = <<<SQL\r\n  SELECT <|>Ord\r\n  FROM t\r\n  SQL;\r\n", "Ord", "", "a\r\nb", "SELECT a\r\nb\r\nFROM t", ""},
		{"after escape", `<?php $a = 'a\'b <|>c';`, "c", "", "d", "a'b d", "d"},
		{"escape replaced whole", `<?php $a = "a\n<|>b";`, "\nb", "", "X", "aX", "X"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src, at := cursor(t, tc.src)
			f, ok := PHP.At(src, at)
			if !ok {
				t.Fatal("no fragment")
			}
			from := strings.Index(f.SQL, tc.from)
			if from < 0 {
				t.Fatalf("%q not in %q", tc.from, f.SQL)
			}
			to := from + len(tc.from)
			if tc.to == tc.from && tc.to != "" {
				to = from // insert before
			}
			e, err := f.Edit(from, to, tc.insert)
			if err != nil {
				t.Fatalf("Edit: %v", err)
			}
			if tc.text != "" && e.Text != tc.text {
				t.Errorf("text = %q, want %q", e.Text, tc.text)
			}
			changed := apply(src, e)
			again, ok := PHP.At(changed, e.From)
			if !ok || again.SQL != tc.want {
				t.Errorf("after edit %q, want %q\nsource: %q", again.SQL, tc.want, changed)
			}
		})
	}
}

func TestEditRefused(t *testing.T) {
	tests := []struct {
		name, src, from, to, insert string
	}{
		{"spans two literals", `<?php $a = 'SELECT ' . 'FROM t';`, "T ", "FROM", "x"},
		{"spans a hole", `<?php $a = 'SELECT ' . $x . ' FROM t';`, "T ", "FROM", "x"},
		{"touches a hole after", `<?php $a = 'SELECT <|>FROM ' . $x;`, "FROM ", "", "x"},
		{"touches a hole before", `<?php $a = $x . 'a <|>b';`, "", "", "x"},
		{"inside an escape", `<?php $a = "a\u{e9}<|>b";`, "\xa9", "", "x"},
		{"nowdoc end", "<?php $a = <<<'SQL'\nSELECT <|>1\nSQL;\n", "1", "", "x\nSQL\ny"},
		{"nowdoc end with indent and semicolon", "<?php $a = <<<'SQL'\nSELECT <|>1\nSQL;\n", "1", "", "x\n  SQL;"},
		{"heredoc end", "<?php $a = <<<SQL\nSELECT <|>1\nSQL;\n", "1", "", "x\nSQL"},
		{"dollar joins the text", `<?php $a = "cost <|>$";`, "$", "", ""}, // empty insert is fine; see below
		{"unterminated", `<?php $a = 'SELECT <|>1`, "1", "", "x"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.src
			if !strings.Contains(s, mark) {
				s = strings.Replace(s, "FROM", mark+"FROM", 1)
			}
			src, at := cursor(t, s)
			f, ok := PHP.At(src, at)
			if !ok {
				t.Fatal("no fragment")
			}
			from := strings.Index(f.SQL, tc.from)
			if tc.from == "" {
				from = 0
				if len(f.Holes) > 0 {
					from = f.Holes[0].To
				}
			}
			if from < 0 {
				t.Fatalf("%q not in %q", tc.from, f.SQL)
			}
			to := from + len(tc.from)
			if tc.to != "" {
				to = strings.Index(f.SQL, tc.to) + len(tc.to)
			}
			if tc.name == "dollar joins the text" {
				if _, err := f.Edit(from, to, tc.insert); err != nil {
					t.Errorf("deleting should work: %v", err)
				}
				return
			}
			if e, err := f.Edit(from, to, tc.insert); err == nil {
				t.Errorf("accepted: %+v", e)
			}
		})
	}
}

// A literal "$" that would join the inserted text into an interpolation is
// caught by reading the edited source again.
func TestEditVerificationCatchesJoin(t *testing.T) {
	src := `<?php $a = "cost $";`
	f, _ := PHP.At(src, strings.Index(src, "cost"))
	if _, err := f.Edit(len(f.SQL), len(f.SQL), "x"); err == nil {
		t.Error("`$` followed by x became a variable but the edit was accepted")
	}
	if _, err := f.Edit(0, 0, "x"); err != nil {
		t.Errorf("a harmless edit was refused: %v", err)
	}
}

func TestEditOutOfRange(t *testing.T) {
	f, _ := PHP.At(`<?php $a = 'abc';`, 12)
	for _, r := range [][2]int{{-1, 0}, {2, 1}, {0, 4}} {
		if _, err := f.Edit(r[0], r[1], "x"); err == nil {
			t.Errorf("accepted %v", r)
		}
	}
}
