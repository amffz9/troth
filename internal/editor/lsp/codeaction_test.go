package lsp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
)

// actionsFor asks for the actions of a range, as an editor does when the
// cursor or the selection moves.
func (c *testClient) actionsFor(uri string, at Range, only ...string) []CodeAction {
	c.t.Helper()
	var actions []CodeAction
	c.result(CodeActionMethod, actionParams(uri, at, only...), &actions)
	return actions
}

func actionParams(uri string, at Range, only ...string) CodeActionParams {
	return CodeActionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Range: at, Context: CodeActionContext{Only: only}}
}

// actionsAt opens text with a cursor marker, or two around a selection, and
// asks for the actions there. It returns the text without the markers too.
func (c *testClient) actionsAt(uri, lang, marked string) ([]CodeAction, string) {
	c.t.Helper()
	before, rest, ok := strings.Cut(marked, cursorMark)
	if !ok {
		c.t.Fatal("no cursor")
	}
	selected, after, isSelection := strings.Cut(rest, cursorMark)
	if !isSelection {
		selected, after = "", rest
	}
	text := before + selected + after
	c.open(uri, lang, text, 7)
	return c.actionsFor(uri, Range{Start: PositionAt(text, len(before), UTF16), End: PositionAt(text, len(before)+len(selected), UTF16)}), text
}

// writtenOut is the text once its one action was applied, or "" without one.
func writtenOut(t *testing.T, actions []CodeAction, uri, text string) string {
	t.Helper()
	if len(actions) == 0 {
		return ""
	}
	if len(actions) != 1 || actions[0].Title != "Write * out as column names" || actions[0].Kind != "refactor.rewrite" {
		t.Fatalf("actions: %+v", actions)
	}
	changes := actions[0].Edit.DocumentChanges
	if len(changes) != 1 || len(changes[0].Edits) != 1 || changes[0].TextDocument != (VersionedTextDocumentIdentifier{URI: uri, Version: 7}) {
		t.Fatalf("the edit is not for the one document in its version: %+v", changes)
	}
	return applyEdit(text, changes[0].Edits[0])
}

func TestWriteStarOut(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := connectClient(t, srv, Origin{})
	offered := c.initialize([]string{shopRoot}, nil).Capabilities.CodeActionProvider
	if offered == nil || !slices.Equal(offered.CodeActionKinds, []string{"refactor.rewrite"}) {
		t.Fatalf("offered at initialize: %+v", offered)
	}
	c.rules(shopRoot, nil)
	bind(t, srv, c, shopRoot, billing)

	for _, tc := range []struct {
		name, file, lang, marked string
		want                     string // "" when nothing is offered
	}{
		{"before the star", "a.sql", "sql", "SELECT <|>* FROM dbo.Orders", "SELECT Id, PlacedAt, CustomerId FROM dbo.Orders"},
		{"after the star", "b.sql", "sql", "SELECT *<|> FROM dbo.Orders", "SELECT Id, PlacedAt, CustomerId FROM dbo.Orders"},
		{"with the table before it", "c.sql", "sql", "SELECT o.<|>* FROM dbo.Orders o JOIN dbo.Customers c ON c.Id = o.CustomerId",
			"SELECT o.Id, o.PlacedAt, o.CustomerId FROM dbo.Orders o JOIN dbo.Customers c ON c.Id = o.CustomerId"},
		{"a selection around it", "d.sql", "sql", "<|>SELECT 2 * 3, x.* FROM dbo.Customers x<|>", "SELECT 2 * 3, x.Id, x.Name FROM dbo.Customers x"},

		{"elsewhere in the statement", "e.sql", "sql", "SELECT * FR<|>OM dbo.Orders", ""},
		{"times", "f.sql", "sql", "SELECT Id *<|> 2 FROM dbo.Orders", ""},
		{"count", "g.sql", "sql", "SELECT COUNT(*<|>) FROM dbo.Orders", ""},
		{"a comment", "h.sql", "sql", "/*<|> SELECT * FROM dbo.Orders */ SELECT 1", ""},
		{"an unknown table", "i.sql", "sql", "SELECT *<|> FROM dbo.Nowhere", ""},
		{"a known and an unknown table", "j.sql", "sql", "SELECT *<|> FROM dbo.Orders o CROSS JOIN dbo.Nowhere n", ""},
		{"columns joined by name", "k.sql", "sql", "SELECT *<|> FROM dbo.Orders o NATURAL JOIN dbo.Customers c", ""},

		{"PHP, quoted", "a.php", "php", `<?php $q = 'SELECT *<|> FROM dbo.Odd';`, `<?php $q = 'SELECT [O\'Brien], Cost$Net, Plain FROM dbo.Odd';`},
		{"PHP, with values", "b.php", "php", `<?php $q = "SELECT o.*<|> FROM dbo.Orders o WHERE o.Id = $id";`,
			`<?php $q = "SELECT o.Id, o.PlacedAt, o.CustomerId FROM dbo.Orders o WHERE o.Id = $id";`},
		{"Kotlin", "a.kt", "kotlin", `val q = "SELECT *<|> FROM dbo.Odd"`, `val q = "SELECT [O'Brien], Cost\$Net, Plain FROM dbo.Odd"`},
		{"in the program itself", "b.kt", "kotlin", `val area = width *<|> height; val q = "SELECT * FROM dbo.Orders"`, ""},
		{"a string that is no statement", "c.kt", "kotlin", `val q = "SELECT *<|> carefully"`, ""},
		{"a table put in by code", "d.kt", "kotlin", `val q = "SELECT *<|> FROM $table"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uri := shopRoot + "/" + tc.file
			actions, text := c.actionsAt(uri, tc.lang, tc.marked)
			if got := writtenOut(t, actions, uri, text); got != tc.want {
				t.Fatalf("%s\n got %q\nwant %q", tc.marked, got, tc.want)
			}
		})
	}
}

// The Kotlin and PHP cases above escape the names; here the SQL goes on in
// the next string, and only the one that holds the * is changed.
func TestWriteStarOutInJoinedStrings(t *testing.T) {
	c := boundClient(t, newTestServer(t, shopStub(), false), billing, nil)
	uri := shopRoot + "/joined.kt"
	actions, text := c.actionsAt(uri, "kotlin", `val q = "SELECT *<|> " + "FROM dbo.Customers"`)
	if got := writtenOut(t, actions, uri, text); got != `val q = "SELECT Id, Name " + "FROM dbo.Customers"` {
		t.Fatalf("got %q", got)
	}
}

// An editor that asks for other kinds only, such as quick fixes, gets nothing.
func TestWriteStarOutOnlyWhenItsKindIsWanted(t *testing.T) {
	c := boundClient(t, newTestServer(t, shopStub(), false), billing, nil)
	uri := shopRoot + "/kinds.sql"
	_, text := c.actionsAt(uri, "sql", "SELECT *<|> FROM dbo.Orders")
	at := PositionAt(text, strings.Index(text, "*"), UTF16)
	for only, want := range map[string]int{"refactor": 1, "refactor.rewrite": 1, "quickfix": 0, "refactor.rewrite.more": 0, "refactor.re": 0} {
		if got := c.actionsFor(uri, Range{Start: at, End: at}, only); len(got) != want {
			t.Errorf("only %s: %d actions, want %d", only, len(got), want)
		}
	}
}

// Names that may have changed, or that are only a part, write no * out; the
// names of another database do not matter to it.
func TestWriteStarOutNeedsCurrentNames(t *testing.T) {
	const own, other = "SELECT *<|> FROM dbo.Orders", "SELECT *<|> FROM Archive.dbo.Orders"
	stub := shopStub()
	target := api.EditorTarget{Profile: "p1", Database: "b1", Also: []m.DatabaseID{"a1"}}
	c := boundClient(t, newTestServer(t, stub, false), target, nil)
	isOffered := func(marked string) bool {
		actions, _ := c.actionsAt(shopRoot+"/fresh.sql", "sql", marked)
		return len(actions) == 1
	}
	if !isOffered(own) || !isOffered(other) {
		t.Fatal("not offered while all names are current")
	}
	stub.change("a1", func(db *stubDB) { db.old = "The names in Archive may have changed." })
	if !isOffered(own) || isOffered(other) {
		t.Error("with Archive's names stale, only Billing's * may be written out")
	}
	stub.change("a1", func(db *stubDB) { db.old = "" })
	stub.change("b1", func(db *stubDB) { db.partial = true })
	if !isOffered(own) || !isOffered(other) {
		t.Error("a login that sees a part of Billing's names still gets its * written out")
	}
	stub.change("b1", func(db *stubDB) { db.partial, db.names = false, nil })
	if isOffered(own) {
		t.Error("offered before the names were read")
	}
}

// An action that was being worked out while the text or the names changed is
// not given.
func TestLateActionIsDropped(t *testing.T) {
	stub := shopStub()
	srv := newTestServer(t, stub, false)
	c := boundClient(t, srv, billing, nil)
	uri := shopRoot + "/late.sql"
	_, text := c.actionsAt(uri, "sql", "SELECT *<|> FROM dbo.Orders")
	at := PositionAt(text, strings.Index(text, "*"), UTF16)
	started, release := holdAnswers(srv, CodeActionMethod)
	for what, change := range map[string]func(){
		"the text": func() {
			c.notify("textDocument/didChange", DidChangeParams{TextDocument: VersionedTextDocumentIdentifier{URI: uri, Version: 8},
				ContentChanges: []ContentChange{{Range: &Range{}, Text: "-- x\n"}}})
			c.status(uri) // the change has been read once this is answered
		},
		"the names": func() { stub.change("b1", func(*stubDB) {}) },
	} {
		c.open(uri, "sql", text, 7)
		id := c.send(CodeActionMethod, actionParams(uri, Range{Start: at, End: at}))
		<-started
		change()
		release <- struct{}{}
		var actions []CodeAction
		if msg := c.wait(id); json.Unmarshal(msg.Result, &actions) != nil || len(actions) != 0 {
			t.Errorf("after a change of %s: %s", what, msg.Result)
		}
	}
}

// Moving the cursor over a * asks Troth for no approval, and a folder
// without one gets no action.
func TestWriteStarOutAsksForNoApproval(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, nil)
	if actions, _ := c.actionsAt(shopRoot+"/q.sql", "sql", "SELECT *<|> FROM dbo.Orders"); len(actions) != 0 {
		t.Fatalf("offered without approval: %+v", actions)
	}
	if requests := srv.EditorRequests(t.Context()); len(requests) != 0 {
		t.Fatalf("approval was asked for: %+v", requests)
	}
}
