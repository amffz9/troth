package lsp

import (
	"context"
	"slices"
	"testing"
)

// SQL in the strings of a program is coloured in each language, and ordinary
// text is not.
func TestHighlightLanguages(t *testing.T) {
	const want = "SELECT:keyword FROM:keyword WHERE:keyword =:operator"
	for _, c := range []struct{ lang, text string }{
		{"java", `String a = "Select an option from it"; String q = "SELECT Id " + "FROM Orders WHERE Id = " + id;`},
		{"kotlin", "val q = \"\"\"\n SELECT Id\n FROM Orders WHERE Id = $id\n\"\"\".trimIndent()"},
		{"csharp", `var q = $@"SELECT Id FROM Orders WHERE Id = {id}";`},
		{"javascript", "const q = `SELECT Id FROM Orders WHERE Id = ${id}`"},
		{"typescriptreact", "const q = <p>don't {`SELECT Id FROM Orders WHERE Id = ${id}`}</p>"},
		{"python", `q = ("SELECT Id " "FROM Orders WHERE Id = %s")`},
		{"go", "q := `SELECT Id FROM Orders WHERE Id = ` + id"},
	} {
		if got := shown(c.text, Highlight(c.lang, "file:///a", c.text, nil)); got != want {
			t.Errorf("%s\n got  %s\n want %s", c.lang, got, want)
		}
	}
}

// A marker makes any string SQL.
func TestMarkedStrings(t *testing.T) {
	for _, c := range []struct{ lang, text string }{
		{"java", `@Language("SQL") String q = "a = 1";`},
		{"java", "@org.intellij.lang.annotations.Language(value = \"PostgreSQL\")\nString q = \"a = 1\";"},
		{"kotlin", "// language=SQL\nval q = \"a = 1\""},
		{"csharp", `var q = /*lang=sql*/ "a = 1";`},
		{"typescript", "const q = sql`a = 1`"},
		{"python", "# language=SQL\nq = 'a = 1'"},
		{"go", `q := /* sql */ "a = 1"`},
	} {
		if got := shown(c.text, Highlight(c.lang, "file:///a", c.text, nil)); got != "=:operator 1:number" {
			t.Errorf("%s: %s", c.text, got)
		}
	}
	text := "const q = mysql`a = 1`"
	if got := Highlight("typescript", "file:///a", text, nil); got != nil {
		t.Errorf("%s was taken for marked", text)
	}
}

func TestNamesInLanguages(t *testing.T) {
	catalog := shopCatalog(t)
	for _, c := range []struct{ lang, text, want string }{
		{"java", `q = "SELECT o.Id, " + "o.Nope FROM dbo.Orders o";`, "Id:column Nope:unknown dbo.Orders:table"},
		// More may be added to these, or they are not SQL of this database: no warning.
		{"java", `sb.append("SELECT o.Id, x.Nope FROM dbo.Orders o, dbo.Gone x ");`, "Id:column dbo.Orders:table"},
		{"kotlin", `@Query("SELECT Id FROM Gone") fun all()`, ""},
	} {
		doc := &document{uri: "file:///c:/work/shop/q", lang: c.lang, text: c.text}
		if got := namesShown(c.text, namesIn(doc, catalog)); got != c.want {
			t.Errorf("%s\n  got  %q\n  want %q", c.text, got, c.want)
		}
	}
}

// Typing in the code of a program asks nobody to approve the folder; typing
// in SQL does. The columns then go into the string as it is quoted.
func TestCompletionInAProgram(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, nil)
	code := shopRoot + "/a.kt"
	c.complete(code, c.openAt(code, "kotlin", "val x = foo.<|>", 1, UTF16))
	if n := len(srv.EditorRequests(context.Background())); n != 0 {
		t.Fatalf("%d requests after typing code", n)
	}
	query := shopRoot + "/b.kt"
	c.complete(query, c.openAt(query, "kotlin", `val q = "SELECT o.<|> FROM dbo.Orders o"`, 1, UTF16))
	if n := len(srv.EditorRequests(context.Background())); n != 1 {
		t.Fatalf("%d requests after typing SQL", n)
	}

	bound := boundClient(t, newTestServer(t, shopStub(), false), billing, nil)
	pos := bound.openAt(query, "kotlin", `val q = "SELECT o.<|> FROM dbo.Orders o"`, 1, UTF16)
	if got := labels(bound.complete(query, pos)); !slices.Contains(got, "PlacedAt") {
		t.Fatalf("columns in a Kotlin string: %v", got)
	}
}
