package lsp

import (
	"strings"
	"testing"

	"troth/internal/complete"
)

// shopCatalog is Billing of shopStub, as the catalog a bound file gets.
func shopCatalog(t *testing.T) complete.Catalog {
	t.Helper()
	catalog, info := shopStub().EditorCatalog(billing)
	if info.Problem != "" {
		t.Fatal(info.Problem)
	}
	return catalog
}

// namesShown writes names as text:kind, in order.
func namesShown(text string, names []named) string {
	var parts []string
	for _, name := range names {
		kind := map[complete.UseKind]string{complete.UseTable: "table", complete.UseColumn: "column", complete.UseUnknown: "unknown"}[name.kind]
		parts = append(parts, text[name.from:name.to]+":"+kind)
	}
	return strings.Join(parts, " ")
}

func TestNamesInSQLAndPHP(t *testing.T) {
	catalog := shopCatalog(t)
	for _, c := range []struct{ lang, text, want string }{
		{"sql", "SELECT o.Id, o.Nope FROM dbo.Orders o", "Id:column Nope:unknown dbo.Orders:table"},
		// In PHP the places are those of the source, also behind an escape.
		{"php", `<?php $q = "SELECT o.Id\n FROM dbo.Orders o WHERE o.Wrong = ?";`, "Id:column dbo.Orders:table Wrong:unknown"},
		// A value from PHP does not make the string unsure; a name from PHP does.
		{"php", `<?php $q = "SELECT o.Wrong FROM dbo.Orders o WHERE o.Id = $id";`, "Wrong:unknown dbo.Orders:table Id:column"},
		{"php", `<?php $q = "SELECT o.Wrong, o.Id FROM dbo.Orders o JOIN $other x ON 1 = 1";`, "Id:column dbo.Orders:table"},
		// A string that is not SQL is not read.
		{"php", `<?php $q = "Orders are late";`, ""},
	} {
		doc := &document{uri: "file:///c:/work/shop/q." + c.lang, lang: c.lang, text: c.text}
		if got := namesShown(c.text, namesIn(doc, catalog)); got != c.want {
			t.Errorf("%s\n  got  %q\n  want %q", c.text, got, c.want)
		}
	}
}

// A file with a database gets its tables and columns coloured and its wrong
// names told; without one it gets the colours of the text and no warning.
func TestBoundFileGetsNamesAndWarnings(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := boundClient(t, srv, billing, nil)
	text := "SELECT o.Id, o.Nope\nFROM dbo.Orders o\nJOIN dbo.Gone g ON 1 = 1"
	check := func(uri string) (string, []Diagnostic) {
		c.open(uri, "sql", text, 1)
		var tokens SemanticTokens
		c.result(TokensMethod, SemanticTokensParams{TextDocument: TextDocumentIdentifier{URI: uri}}, &tokens)
		var kinds []string
		for i := 3; i < len(tokens.Data); i += 5 {
			kinds = append(kinds, tokenTypes[tokens.Data[i]])
		}
		var report DocumentDiagnosticReport
		c.result(DiagnosticMethod, DocumentDiagnosticParams{TextDocument: TextDocumentIdentifier{URI: uri}}, &report)
		return strings.Join(kinds, " "), report.Items
	}

	kinds, warnings := check(shopRoot + "/q.sql")
	if want := "keyword property keyword class keyword keyword number operator number"; kinds != want {
		t.Errorf("colours of a bound file:\n  got  %s\n  want %s", kinds, want)
	}
	if len(warnings) != 2 || warnings[0].Message != "Nope is not a column of dbo.Orders." || warnings[0].Severity != severityWarning ||
		warnings[0].Range != (Range{Start: Position{Line: 0, Character: 15}, End: Position{Line: 0, Character: 19}}) ||
		warnings[1].Message != "dbo.Gone is not among the tables and views Troth read in Billing." || warnings[1].Range.Start.Line != 2 {
		t.Errorf("warnings of a bound file: %+v", warnings)
	}

	kinds, warnings = check("file:///somewhere/else/q.sql")
	if strings.Contains(kinds, "class") || strings.Contains(kinds, "property") || len(warnings) != 0 {
		t.Errorf("a file without a database: %s, %+v", kinds, warnings)
	}
}
