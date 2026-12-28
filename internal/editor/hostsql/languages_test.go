package hostsql

import (
	"math/rand"
	"strings"
	"testing"
	"time"
)

// Each case has the cursor at <|>. holes are shown as they stand in the SQL:
// "?" for a value, __hole__ for what may be a name.
func TestLanguages(t *testing.T) {
	const q = `"""`
	for _, tc := range []struct {
		name string
		lang *Language
		src  string
		want string
	}{
		{"java string", Java, `String s = "SELECT <|>1";`, "SELECT 1"},
		{"java joined over lines", Java, "String s = \"SELECT <|>o.Id \"\n  + \"FROM Orders o\";", "SELECT o.Id FROM Orders o"},
		{"java value", Java, `run("SELECT 1 FROM t WHERE a = <|>" + id + " AND b = 1");`, "SELECT 1 FROM t WHERE a = ? AND b = 1"},
		{"java text block", Java, "var s = " + q + "\n    SELECT \"a\" <|>\n    FROM t\\\n x" + q + ".formatted(x);", "\n    SELECT \"a\" \n    FROM t x"},
		{"java escapes", Java, `s = "a\"b\u0041\101\n<|>";`, "a\"bAA\n"},
		{"java quote character", Java, `char c = '"'; String s = "x<|>";`, "x"},
		{"java appends", Java, "String s = \"SELECT a \";\ns += \"FROM <|>t\";", "SELECT a FROM t"},
		{"java format", Java, `String.format("SELECT <|>a FROM %s WHERE b = %d", t, n)`, "SELECT a FROM __hole__ WHERE b = ?"},
		{"java comment", Java, "/* \" */ String s = \"x<|>\"; // \"", "x"},
		{"kotlin raw", Kotlin, "val s = " + q + "\n  SELECT <|>\\d FROM ${t.name(\"}\")} WHERE a = $id\n" + q + ".trimIndent()", "\n  SELECT \\d FROM __hole__ WHERE a = ?\n"},
		{"kotlin dollar kept", Kotlin, `val s = "a \$b<|>"`, "a $b"},
		{"kotlin two dollars", Kotlin, "val s = $$" + q + "a = '$x' and b = $$y<|>" + q, "a = '$x' and b = ?"},
		{"kotlin ends with a quote", Kotlin, "val s = " + q + "a \"b<|>\"" + q, `a "b"`},
		{"kotlin appends without semicolons", Kotlin, "var s: String = \"SELECT a \"\ns += \"FROM <|>t\"\nprintln(s)", "SELECT a FROM t"},
		{"kotlin nested comment", Kotlin, "/* /* \" */ \" */ val s = \"x<|>\"", "x"},
		{"c# verbatim", CSharp, "var s = @\"SELECT \"\"a\"\" <|>\\n\nFROM t\";", "SELECT \"a\" \\n\nFROM t"},
		{"c# interpolated", CSharp, `var s = $"SELECT <|>1 FROM t WHERE a = {x["k"]} AND b = '{{}}'";`, "SELECT 1 FROM t WHERE a = ? AND b = '{}'"},
		{"c# verbatim interpolated", CSharp, `var s = $@"a = {x} <|>""b""";`, `a = ? "b"`},
		{"c# raw", CSharp, "var s = " + q + "\n  SELECT \"a\" <|>FROM t\n  " + q + ";", "\n  SELECT \"a\" FROM t\n  "},
		{"c# raw with two dollars", CSharp, "var s = $$" + q + "a = {{x}} AND b = '{y}'<|>" + q + ";", "a = ? AND b = '{y}'"},
		{"c# format", CSharp, `string.Format("SELECT <|>a FROM {0}", t)`, "SELECT a FROM __hole__"},
		{"c# region", CSharp, "#region don't \"\nvar s = \"x<|>\";", "x"},
		{"javascript template", JavaScript, "const s = `SELECT <|>a FROM ${f(`x${1}`)} WHERE b = ${id}`;", "SELECT a FROM __hole__ WHERE b = ?"},
		{"javascript single", JavaScript, `q('it\'s<|> ' + "x")`, "it's x"},
		{"javascript pattern", JavaScript, "const r = /[\"/`]/g; const s = 'x<|>'", "x"},
		{"javascript division", JavaScript, "const r = a / b; const s = 'x<|>' // /", "x"},
		{"typescript type", TypeScript, "let s: string = 'SELECT a '\ns += 'FROM <|>t'", "SELECT a FROM t"},
		{"python side by side", Python, "s = (\"SELECT a \"\n     'FROM <|>t')", "SELECT a FROM t"},
		{"python lines apart", Python, "s = 'one<|>'\n'two'", "one"},
		{"python triple", Python, "cur.execute(" + q + "SELECT \"a\" <|>FROM t WHERE b = %s" + q + ", (b,))", "SELECT \"a\" FROM t WHERE b = ?"},
		{"python named", Python, `cur.execute("SELECT <|>a FROM t WHERE b = %(b)s")`, "SELECT a FROM t WHERE b = ?"},
		{"python f-string", Python, `s = f"SELECT <|>a FROM {t['x']} WHERE b = '{{}}'"`, "SELECT a FROM __hole__ WHERE b = '{}'"},
		{"python raw", Python, `s = r"\d<|>\n"`, `\d\n`},
		{"python comment", Python, "# don't\ns = 'x<|>'", "x"},
		{"go raw", Go, "s := `SELECT <|>\"a\"\nFROM t`", "SELECT \"a\"\nFROM t"},
		{"go appends", Go, "s := \"SELECT a \"\ns += \"FROM <|>t\"\n", "SELECT a FROM t"},
		{"go format", Go, `fmt.Sprintf("SELECT <|>a FROM %[1]s WHERE b LIKE '%%x'", t)`, "SELECT a FROM __hole__ WHERE b LIKE '%%x'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := strings.Index(tc.src, "<|>")
			src := strings.Replace(tc.src, "<|>", "", 1)
			f, ok := tc.lang.At(src, at)
			if !ok || f.SQL != tc.want {
				t.Fatalf("found %v\n got %q\nwant %q", ok, f.SQL, tc.want)
			}
			if sql, ok := f.ToSQL(at); !ok {
				t.Fatal("the cursor has no place in the SQL")
			} else if back, ok := f.ToSource(sql); !ok || back != at {
				t.Fatalf("the cursor at %d came back as %d, %v", at, back, ok)
			}
		})
	}
}

func TestLanguageEdits(t *testing.T) {
	const q = `"""`
	for _, tc := range []struct {
		name, insert, want string
		lang               *Language
		src                string
	}{
		{"java", `"Order"`, `s = "FROM \"Order\"";`, Java, `s = "FROM <|>";`},
		{"java text block", `"Order"`, "s = " + q + "\nFROM \\\"Order\\\"\n" + q + ";", Java, "s = " + q + "\nFROM <|>\n" + q + ";"},
		{"kotlin", `"a$b"`, `s = "FROM \"a\$b\""`, Kotlin, `s = "FROM <|>"`},
		{"kotlin raw", `"Order"`, "s = " + q + "FROM \"Order\" " + q, Kotlin, "s = " + q + "FROM <|> " + q},
		{"c# verbatim", `"Order"`, `s = @"FROM ""Order""";`, CSharp, `s = @"FROM <|>";`},
		{"c# interpolated", `[a{b]`, `s = $"FROM [a{{b]";`, CSharp, `s = $"FROM <|>";`},
		{"javascript", "`Order`", "s = `FROM \\`Order\\``", JavaScript, "s = `FROM <|>`"},
		{"python", `"Order"`, `s = 'FROM "Order"'`, Python, `s = 'FROM <|>'`},
		{"go raw", `"Order"`, "s := `FROM \"Order\"`", Go, "s := `FROM <|>`"},
		// Refused: what the string cannot hold, or would read as something else.
		{"go raw backtick", "`Order`", "", Go, "s := `FROM <|>`"},
		{"kotlin raw dollar", "a$b", "", Kotlin, "s = " + q + "FROM <|>" + q},
		{"c# raw line", "a\nb", "", CSharp, "s = " + q + "\n  FROM <|>\n  " + q + ";"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := strings.Index(tc.src, "<|>")
			src := strings.Replace(tc.src, "<|>", "", 1)
			f, _ := tc.lang.At(src, at)
			sql, _ := f.ToSQL(at)
			e, err := f.Edit(sql, sql, tc.insert)
			if tc.want == "" {
				if err == nil {
					t.Fatalf("not refused: %q", e.Text)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := src[:e.From] + e.Text + src[e.To:]; got != tc.want {
				t.Fatalf("\n got %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestPartial(t *testing.T) {
	for _, tc := range []struct {
		lang *Language
		src  string
		want bool
	}{
		{Java, `db.query("SELECT 1<|>")`, false},
		{Java, `sb.append("SELECT 1<|>")`, true},
		{CSharp, `sb.AppendLine("SELECT 1<|>")`, true},
		{Kotlin, "@Query(\"SELECT 1<|>\")\nfun all()", true},
		{Java, `em.createQuery("SELECT 1<|>")`, true},
		{Java, `String s = "SELECT 1<|>"; if (x) { s += "x"; }`, true},
		{Go, "s := \"SELECT 1<|>\"\nif x {\n\ts += \"x\"\n}", true},
	} {
		at := strings.Index(tc.src, "<|>")
		f, ok := tc.lang.At(strings.Replace(tc.src, "<|>", "", 1), at)
		if !ok || f.Partial != tc.want {
			t.Errorf("%s: found %v, partial %v, want %v", tc.src, ok, f.Partial, tc.want)
		}
	}
}

func TestLanguageOf(t *testing.T) {
	for _, tc := range []struct {
		id, uri string
		want    *Language
	}{
		{"php", "file:///a", PHP}, {"typescriptreact", "file:///a", TypeScript}, {"", "file:///A.KT", Kotlin},
		{"", "file:///a.cs", CSharp}, {"plaintext", "file:///a.py", Python}, {"ruby", "file:///a.rb", nil},
	} {
		if got := LanguageOf(tc.id, tc.uri); got != tc.want {
			t.Errorf("%q %q: got %v", tc.id, tc.uri, got)
		}
	}
}

// Sources made of the pieces that open and close things, in any order, are
// read without a panic and in time that grows with their length.
func TestLanguagesOnJunk(t *testing.T) {
	pieces := []string{`"`, `"""`, "'", "`", "${", "{", "}", "{{", "$", "$$", "@", "f", "r", `\`, `\u`, "/*", "*/", "//", "#", "\n",
		"(", ")", "+", "+=", "=", "s", ".", "SELECT a FROM t", "%s", "%(", "{0}", "/", ";", "é😀"}
	random := rand.New(rand.NewSource(1))
	for n := 0; n < 3000; n++ {
		var b strings.Builder
		for k := random.Intn(30); k >= 0; k-- {
			b.WriteString(pieces[random.Intn(len(pieces))])
		}
		for _, lang := range Languages {
			for _, f := range lang.Fragments(b.String()) {
				if len(f.Pieces) == 0 {
					t.Fatalf("%s: a fragment without a piece in %q", lang.Name, b.String())
				}
				for at := 0; at <= len(f.SQL); at++ {
					f.ToSource(at)
				}
				f.Edit(0, 0, `"x$`)
			}
		}
	}
	for _, unit := range []string{"`${", `f"{`, `"${`, "s += \"a\"\n", "'a' ", "sb.append(\"a\")\n", `$"{`, "{"} {
		source := strings.Repeat(unit, 100_000/len(unit))
		for _, lang := range Languages[1:] {
			start := time.Now()
			lang.lex(source)
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("%s took %s for %d bytes of %q", lang.Name, took, len(source), unit)
			}
		}
	}
}
