package hostsql

import (
	"strings"
	"testing"
)

const mark = "<|>"

// cursor removes the cursor marker and returns the source and its offset.
func cursor(t *testing.T, s string) (string, int) {
	t.Helper()
	i := strings.Index(s, mark)
	if i < 0 {
		t.Fatalf("no cursor in %q", s)
	}
	return s[:i] + s[i+len(mark):], i
}

func extract(t *testing.T, s string) Fragment {
	t.Helper()
	src, at := cursor(t, s)
	f, ok := PHP.At(src, at)
	if !ok {
		t.Fatalf("no fragment in %q", s)
	}
	return f
}

func TestForms(t *testing.T) {
	tests := []struct {
		name, src, sql string
		form           Form
	}{
		{"single", `<?php $a = 'SELECT <|>1 FROM t';`, "SELECT 1 FROM t", Single},
		{"single escapes", `<?php $a = 'it\'s a \\ \n <|>';`, `it's a \ \n `, Single},
		{"double", `<?php $a = "SELECT <|>1 FROM t";`, "SELECT 1 FROM t", Double},
		{"double escapes", `<?php $a = "a\tb\n\x41\101\u{e9}\u{1F600}\$\"\\\q<|>";`, "a\tb\nAA\u00e9\U0001F600$\"\\\\q", Double},
		{"double controls", `<?php $a = "\v\e\f\r<|>";`, "\v\x1b\f\r", Double},
		{"heredoc", "<?php\n$a = <<<SQL\nSELECT <|>1\nFROM t\nSQL;\n", "SELECT 1\nFROM t", Heredoc},
		{"heredoc quoted id", "<?php\n$a = <<<\"SQL\"\nSELECT <|>1\nSQL;\n", "SELECT 1", Heredoc},
		{"heredoc keeps backslash quote", "<?php\n$a = <<<SQL\nA \\\" \\n<|>\nSQL;\n", "A \\\" \n", Heredoc},
		{"heredoc indent", "<?php\n$a = <<<SQL\n    SELECT <|>1\n      FROM t\n    SQL;\n", "SELECT 1\n  FROM t", Heredoc},
		{"nowdoc", "<?php\n$a = <<<'SQL'\nSELECT $x \\n <|>\nSQL;\n", "SELECT $x \\n ", Nowdoc},
		{"nowdoc indent", "<?php\n$a = <<<'SQL'\n  SELECT <|>1\n  SQL;\n", "SELECT 1", Nowdoc},
		{"empty", `<?php $a = '<|>';`, "", Single},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := extract(t, tc.src)
			if f.SQL != tc.sql {
				t.Errorf("SQL = %q, want %q", f.SQL, tc.sql)
			}
			if len(f.Pieces) != 1 || f.Pieces[0].Form != tc.form {
				t.Errorf("pieces = %+v", f.Pieces)
			}
			if !f.Complete {
				t.Error("not complete")
			}
		})
	}
}

func TestOutsideLiterals(t *testing.T) {
	for _, s := range []string{
		"plain 'text <|>' here <?php ?>",
		`<?php // 'a<|>b'`,
		`<?php # "a<|>b"`,
		`<?php /* 'a<|>b' */`,
		`<?php $a = 1<|>;`,
	} {
		src, at := cursor(t, s)
		if f, ok := PHP.At(src, at); ok {
			t.Errorf("%q: found %q", s, f.SQL)
		}
	}
	// An attribute is not a comment.
	f := extract(t, `<?php #[Route('SELECT <|>1')] function f() {}`)
	if f.SQL != "SELECT 1" {
		t.Errorf("attribute: %q", f.SQL)
	}
	if _, ok := PHP.At("x", 5); ok {
		t.Error("offset past the end")
	}
}

func TestJoins(t *testing.T) {
	tests := []struct {
		name, src, sql string
		complete       bool
		pieces         int
	}{
		{"dot", `<?php $a = 'SELECT * ' . 'FROM <|>t' . ' WHERE 1';`, "SELECT * FROM t WHERE 1", true, 3},
		{"dot across lines", "<?php $a = 'SELECT * '\n   . 'FROM <|>t'\n   . ' WHERE 1';", "SELECT * FROM t WHERE 1", true, 3},
		{"mixed forms", `<?php $a = "SELECT * " . 'FROM <|>t';`, "SELECT * FROM t", true, 2},
		{"append", `<?php $sql = 'SELECT * FROM t'; $sql .= ' WHERE <|>1'; $sql .= ' ORDER BY 1';`, "SELECT * FROM t WHERE 1 ORDER BY 1", true, 3},
		{"append from first", `<?php
$sql = 'SELECT <|>* FROM t';
$sql .= ' WHERE 1';
return $sql;`, "SELECT * FROM t WHERE 1", true, 2},
		{"other variable is not joined", `<?php $a = 'A'; $b = 'B <|>'; $b .= 'C';`, "B C", true, 2},
		{"statement between", `<?php $sql = 'SELECT 1'; foo(); $sql .= ' <|>FROM t';`, " FROM t", false, 1},
		{"if between", `<?php $sql = 'SELECT <|>1'; if ($a) { $sql .= ' FROM t'; }`, "SELECT 1", false, 1},
		{"else branch", `<?php $sql = 'SELECT 1'; if ($a) $sql = 'x'; else $sql .= ' <|>FROM t';`, " FROM t", false, 1},
		{"loop", `<?php $sql = 'SELECT 1'; foreach ($a as $b) { $sql .= ' <|>AND 1'; }`, " AND 1", false, 1},
		{"function boundary", `<?php function a() { $sql = 'SELECT <|>1'; } function b() { $sql .= ' FROM t'; }`, "SELECT 1", true, 1},
		{"function boundary append", `<?php function a() { $sql = 'SELECT 1'; } function b() { $sql .= ' <|>FROM t'; }`, " FROM t", false, 1},
		{"ternary arm", `<?php $a = $c ? 'SELECT <|>1' : 'SELECT 2';`, "SELECT 1", false, 1},
		{"ternary other arm", `<?php $a = $c ? 'SELECT 1' : 'SELECT <|>2';`, "SELECT 2", false, 1},
		{"match arm", `<?php $a = match ($c) { 1 => 'SELECT <|>1', default => 'SELECT 2' };`, "SELECT 1", true, 1},
		{"array value", `<?php $a = ['sql' => 'SELECT <|>1', 'x' => 2];`, "SELECT 1", true, 1},
		{"call argument", `<?php $db->run('SELECT ' . '<|>1');`, "SELECT 1", true, 2},
		{"unterminated", `<?php $a = 'SELECT <|>1`, "SELECT 1", false, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := extract(t, tc.src)
			if f.SQL != tc.sql || f.Complete != tc.complete || len(f.Pieces) != tc.pieces {
				t.Errorf("got %q complete=%v pieces=%d; want %q %v %d", f.SQL, f.Complete, len(f.Pieces), tc.sql, tc.complete, tc.pieces)
			}
		})
	}
}

func TestHoles(t *testing.T) {
	tests := []struct {
		name, src, sql string
		kinds          []HoleKind
	}{
		{"value after equals", `<?php $a = 'SELECT * FROM t WHERE a = <|>' . $id;`, "SELECT * FROM t WHERE a = ?", []HoleKind{HoleValue}},
		{"value middle", `<?php $a = 'SELECT * FROM t WHERE a = ' . $id . ' AND <|>b = 1';`, "SELECT * FROM t WHERE a = ? AND b = 1", []HoleKind{HoleValue}},
		{"value in list", `<?php $a = 'SELECT <|>* FROM t WHERE a IN (' . $ids . ')';`, "SELECT * FROM t WHERE a IN (?)", []HoleKind{HoleValue}},
		{"value second in list", `<?php $a = 'SELECT <|>* FROM t WHERE a IN (1, ' . $ids . ')';`, "SELECT * FROM t WHERE a IN (1, ?)", []HoleKind{HoleValue}},
		{"values", `<?php $a = 'INSERT INTO t (a, b) VALUES (' . $a . ', ' . $b . ')<|>';`, "INSERT INTO t (a, b) VALUES (?, ?)", []HoleKind{HoleValue, HoleValue}},
		{"values second tuple", `<?php $a = 'INSERT INTO t (a) VALUES (1), (1, ' . $b . ')<|>';`, "INSERT INTO t (a) VALUES (1), (1, ?)", []HoleKind{HoleValue}},
		{"interpolated in quotes", `<?php $a = "SELECT <|>* FROM t WHERE a LIKE '%$q%'";`, "SELECT * FROM t WHERE a LIKE '%?%'", []HoleKind{HoleValue}},
		{"after from", `<?php $a = 'SELECT <|>* FROM ' . $table . ' WHERE 1';`, "SELECT * FROM __hole__ WHERE 1", []HoleKind{HoleIdentifier}},
		{"after join", `<?php $a = "SELECT <|>* FROM t JOIN {$j} x ON 1=1";`, "SELECT * FROM t JOIN __hole__ x ON 1=1", []HoleKind{HoleIdentifier}},
		{"after update", `<?php $a = "UPDATE $t SET <|>a = 1";`, "UPDATE __hole__ SET a = 1", []HoleKind{HoleIdentifier}},
		{"after into", `<?php $a = "INSERT INTO ${t} (a) VALUES (1)<|>";`, "INSERT INTO __hole__ (a) VALUES (1)", []HoleKind{HoleIdentifier}},
		{"attached to a name", `<?php $a = "SELECT <|>* FROM dbo.$t";`, "SELECT * FROM dbo.__hole__", []HoleKind{HoleIdentifier}},
		{"attached after dot", `<?php $a = "SELECT <|>$alias.Id FROM t $alias";`, "SELECT __hole__.Id FROM t __hole__", []HoleKind{HoleIdentifier, HoleUnknown}},
		{"attached prefix", `<?php $a = "SELECT <|>* FROM tbl_$suffix";`, "SELECT * FROM tbl___hole__", []HoleKind{HoleIdentifier}},
		{"unknown", `<?php $a = 'SELECT <|>* FROM t ORDER BY ' . $col;`, "SELECT * FROM t ORDER BY __hole__", []HoleKind{HoleUnknown}},
		{"unknown clause", `<?php $a = 'SELECT <|>* FROM t ' . $where;`, "SELECT * FROM t __hole__", []HoleKind{HoleUnknown}},
		{"call", `<?php $a = 'SELECT <|>* FROM t WHERE a = ' . $this->quote($x['k']) . ' AND 1';`, "SELECT * FROM t WHERE a = ? AND 1", []HoleKind{HoleValue}},
		{"constant", `<?php $a = 'SELECT <|>* FROM ' . self::TABLE;`, "SELECT * FROM __hole__", []HoleKind{HoleIdentifier}},
		{"two values side by side", `<?php $a = 'SELECT <|>* FROM t WHERE a = ' . $x . $y;`, "SELECT * FROM t WHERE a = ?", []HoleKind{HoleValue}},
		{"simple array index", `<?php $a = "SELECT <|>* FROM t WHERE a = $row[id] AND b = $o->p";`, "SELECT * FROM t WHERE a = ? AND b = ?", []HoleKind{HoleValue, HoleValue}},
		{"paren expression", `<?php $a = 'SELECT <|>* FROM t WHERE a = ' . ($x ? 1 : 2);`, "SELECT * FROM t WHERE a = ?", []HoleKind{HoleValue}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := extract(t, tc.src)
			if f.SQL != tc.sql {
				t.Fatalf("SQL = %q, want %q", f.SQL, tc.sql)
			}
			if f.Complete {
				t.Error("complete with a hole")
			}
			if len(f.Holes) != len(tc.kinds) {
				t.Fatalf("holes = %+v", f.Holes)
			}
			for i, h := range f.Holes {
				if h.Kind != tc.kinds[i] {
					t.Errorf("hole %d kind = %v, want %v", i, h.Kind, tc.kinds[i])
				}
				if h.SrcTo <= h.SrcFrom {
					t.Errorf("hole %d has no source span", i)
				}
				if _, ok := f.ToSource(h.From + 1); ok && h.To-h.From > 1 {
					t.Errorf("inside a placeholder maps to the source")
				}
			}
		})
	}
}

func TestHoleSourceSpan(t *testing.T) {
	f := extract(t, `<?php $a = 'SELECT <|>* FROM t WHERE a = ' . $this->quote($x) . ' AND 1';`)
	h := f.Holes[0]
	src := `<?php $a = 'SELECT * FROM t WHERE a = ' . $this->quote($x) . ' AND 1';`
	if got := src[h.SrcFrom:h.SrcTo]; got != "$this->quote($x)" {
		t.Errorf("hole source = %q", got)
	}
	f = extract(t, `<?php $a = "SELECT <|>* FROM t WHERE a = {$x['k']} AND b = ${y}";`)
	src = `<?php $a = "SELECT * FROM t WHERE a = {$x['k']} AND b = ${y}";`
	if got := src[f.Holes[0].SrcFrom:f.Holes[0].SrcTo]; got != "{$x['k']}" {
		t.Errorf("complex = %q", got)
	}
	if got := src[f.Holes[1].SrcFrom:f.Holes[1].SrcTo]; got != "${y}" {
		t.Errorf("dollar brace = %q", got)
	}
}

func TestClassify(t *testing.T) {
	yes := []string{
		"SELECT * FROM Orders",
		"select id, name from users where id = 1",
		"  \n -- comment\n SELECT a.b FROM t a",
		"/* hi */ SELECT COUNT(*) FROM t",
		"SELECT TOP 5 * FROM t",
		"SELECT TOP (5) Id FROM t",
		"SELECT DISTINCT Id FROM dbo.t",
		"SELECT * FROM ",
		"UPDATE Orders SET Total = 1",
		"update dbo.Orders o set o.Total = 1",
		"UPDATE Orders SET ",
		"INSERT INTO Orders (Id) VALUES (1)",
		"insert into Orders values (1)",
		"INSERT INTO ",
		"INSERT INTO dbo.Orders",
		"DELETE FROM Orders",
		"DELETE FROM Orders WHERE Id = 1",
		"delete from Orders o where o.Id = 1",
		"WITH x AS (SELECT 1) SELECT * FROM x",
		"WITH RECURSIVE x (a) AS (SELECT 1)",
		"SELECT * FROM __hole__ WHERE a = ?",
	}
	no := []string{
		"", "   ", "Select an option", "Select an option from the list", "select an option from the list",
		"Select option from list",
		"WHERE x = 1", "x = 1 AND y = 2", "ORDER BY a", "FROM Orders",
		"SELECT 1", "SELECT", "Update settings", "Update the set of options", "Update available",
		"Insert into the document", "insert into the document", "Delete from the list", "delete from cart",
		"delete from the list", "With a little help", "With a as", "Hello world",
		"SELECT a b FROM t", "'SELECT * FROM t'",
	}
	for _, s := range yes {
		if got := Classify(s); got != Statement {
			t.Errorf("Classify(%q) = %v, want statement", s, got)
		}
	}
	for _, s := range no {
		if got := Classify(s); got != None {
			t.Errorf("Classify(%q) = %v, want none", s, got)
		}
	}
	if Marked <= Statement || Statement <= None {
		t.Error("levels are not ordered")
	}
}

func TestCRLF(t *testing.T) {
	src := "<?php\r\n$a = 'SELECT *'\r\n  . ' FROM t';\r\n$b = <<<SQL\r\n  SELECT 1\r\n  FROM t\r\n  SQL;\r\n"
	at := strings.Index(src, "FROM t';")
	f, ok := PHP.At(src, at)
	if !ok || f.SQL != "SELECT * FROM t" {
		t.Fatalf("concat: %q", f.SQL)
	}
	at = strings.Index(src, "SELECT 1")
	f, ok = PHP.At(src, at)
	if !ok || f.SQL != "SELECT 1\r\nFROM t" {
		t.Fatalf("heredoc: %q", f.SQL)
	}
	if !strings.HasPrefix(src[strings.Index(src, "SQL;"):], "SQL;") {
		t.Fatal("setup")
	}
	roundTrip(t, f)
}

func TestMultiByte(t *testing.T) {
	src := "<?php // 😀 ünï\n$x = \"é😀\"; $a = 'SELECT ü😀 ' . \"é\\u{1F600}\" . ' FROM t';"
	at := strings.Index(src, "FROM")
	f, ok := PHP.At(src, at)
	if !ok {
		t.Fatal("no fragment")
	}
	if f.SQL != "SELECT ü😀 é😀 FROM t" {
		t.Fatalf("SQL = %q", f.SQL)
	}
	// A byte offset maps with the extra bytes of multi-byte text counted.
	want := strings.Index(f.SQL, "FROM")
	if got, ok := f.ToSQL(at); !ok || got != want {
		t.Errorf("ToSQL = %d %v, want %d", got, ok, want)
	}
	if got, ok := f.ToSource(want); !ok || got != at {
		t.Errorf("ToSource = %d %v, want %d", got, ok, at)
	}
	// The cursor in the first, unrelated literal gives that literal alone.
	f, ok = PHP.At(src, strings.Index(src, "é😀\"")+1)
	if !ok || f.SQL != "é😀" {
		t.Errorf("unrelated = %q", f.SQL)
	}
	roundTrip(t, f)
}

func TestMaps(t *testing.T) {
	src := "<?php $a = \"SELECT\\t*\\u{e9} $x FROM \\x41\";"
	f, ok := PHP.At(src, strings.Index(src, "FROM"))
	if !ok {
		t.Fatal("no fragment")
	}
	if f.SQL != "SELECT\t*\u00e9 __hole__ FROM A" {
		t.Errorf("SQL = %q", f.SQL)
	}
	// Inside an escape there is no answer; at its edges there is.
	esc := strings.Index(src, `\u{e9}`)
	if _, ok := f.ToSQL(esc + 2); ok {
		t.Error("inside \\u{e9} mapped")
	}
	a, ok1 := f.ToSQL(esc)
	b, ok2 := f.ToSQL(esc + len(`\u{e9}`))
	if !ok1 || !ok2 || b-a != 2 {
		t.Errorf("edges: %d %v %d %v", a, ok1, b, ok2)
	}
	if _, ok := f.ToSource(a + 1); ok {
		t.Error("middle of a two-byte character mapped")
	}
	roundTrip(t, f)
}

// roundTrip checks ToSQL(ToSource(x)) == x for every SQL offset that maps.
func roundTrip(t *testing.T, f Fragment) {
	t.Helper()
	for _, p := range f.Pieces {
		for x := p.From; x <= p.To; x++ {
			s, ok := f.ToSource(x)
			if !ok {
				continue
			}
			back, ok := f.ToSQL(s)
			if !ok || back != x {
				t.Errorf("sql %d -> source %d -> %d %v (SQL %q)", x, s, back, ok, f.SQL)
			}
		}
	}
}

func firstFragment(src string) (Fragment, bool) {
	for at := 0; at <= len(src); at++ {
		if f, ok := PHP.At(src, at); ok {
			return f, true
		}
	}
	return Fragment{}, false
}

func TestRoundTrip(t *testing.T) {
	for _, s := range []string{
		`<?php $a = 'a\'b\\c' . "d\n\u{e9}e" . 'f';`,
		"<?php $a = <<<SQL\n  a\n    b \\t c\n\n  d $x e\n  SQL;",
		"<?php $a = <<<'SQL'\n\ta\n\t\tb\n\tSQL;",
		"<?php $a = \"a $x b {$y['k']} c \\101\";",
		"<?php $a = <<<SQL\r\n  a\r\n  b\r\n  SQL;",
	} {
		f, ok := firstFragment(s)
		if !ok {
			t.Fatalf("no fragment in %q", s)
		}
		roundTrip(t, f)
		// Every source offset in a piece maps to an SQL offset that maps back to it
		// or to the same place.
		for _, p := range f.Pieces {
			for x := p.SrcFrom; x <= p.SrcTo; x++ {
				if v, ok := f.ToSQL(x); ok && (v < p.From || v > p.To) {
					t.Errorf("source %d maps outside its piece: %d", x, v)
				}
			}
		}
	}
}

func TestRoundTripRandom(t *testing.T) {
	pieces := []string{"a", "SELECT ", " ", "\\n", "\\'", "\\\\", "\\$", "$x", "{$y}", "é", "😀", "\\u{e9}", "\\x41",
		"\\101", "\n", "\r\n", "\t", "\"", "'", "$", "{", "}", "\\", ".", "[", "$a[0]", "$o->p"}
	seed := uint32(12345)
	next := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>8) % n
	}
	for iter := 0; iter < 3000; iter++ {
		var b strings.Builder
		for n := next(12); n >= 0; n-- {
			b.WriteString(pieces[next(len(pieces))])
		}
		body := b.String()
		var src string
		switch next(4) {
		case 0:
			src = "<?php $a = '" + body + "';"
		case 1:
			src = "<?php $a = \"" + body + "\";"
		case 2:
			src = "<?php $a = <<<EOT\n" + strings.ReplaceAll(body, "\n", "\n  ") + "\n  EOT;"
		default:
			src = "<?php $a = <<<'EOT'\n" + body + "\nEOT;"
		}
		for at := 0; at <= len(src); at++ {
			f, ok := PHP.At(src, at)
			if !ok {
				continue
			}
			for _, p := range f.Pieces {
				for x := p.From; x <= p.To; x++ {
					s, ok := f.ToSource(x)
					if !ok {
						continue
					}
					if back, ok := f.ToSQL(s); !ok || back != x {
						t.Fatalf("%q: sql %d -> source %d -> %d %v", src, x, s, back, ok)
					}
				}
			}
			break // one cursor per source is enough; the fragment is the same
		}
	}
}

// Whatever the source looks like, nothing panics and the maps stay consistent.
func TestNoPanicOnJunk(t *testing.T) {
	bits := []string{"<?php ", "?>", "'", "\"", "`", "<<<SQL\n", "<<<'SQL'\n", "\nSQL;", "$a", " . ", ".=", " = ", ";", "{", "}", "(", ")", "[", "]",
		"$", "{$", "${", "\\", "->", "::", "function ", "new ", "if ", "'SELECT * FROM t'", "->where(", "->table(", ",", "#[", "/*", "*/", "//", "\n", "é", "😀"}
	seed := uint32(99)
	next := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>8) % n
	}
	for iter := 0; iter < 2000; iter++ {
		var b strings.Builder
		b.WriteString("<?php ")
		for n := next(25); n >= 0; n-- {
			b.WriteString(bits[next(len(bits))])
		}
		src := b.String()
		for at := 0; at <= len(src); at++ {
			PHP.BuilderAt(src, at, []Builder{{Method: "where", Kind: BuilderCondition}, {Method: "table", Kind: BuilderTable}})
			f, ok := PHP.At(src, at)
			if !ok {
				continue
			}
			Classify(f.SQL)
			for x := 0; x <= len(f.SQL); x++ {
				f.Edit(x, x, "z")
			}
			roundTrip(t, f)
		}
	}
}
