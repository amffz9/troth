package lsp

import (
	"context"
	"slices"
	"strings"
	"testing"

	"troth/internal/api"
)

// labelsWithoutNames completes at the | of text, with no database.
func labelsWithoutNames(languageID, text string) []string {
	at := strings.Index(text, "|")
	text = strings.Replace(text, "|", "", 1)
	list := CompletionWithoutNames(languageID, "file:///c:/work/q."+languageID, text, PositionAt(text, at, UTF16), UTF16, nil)
	labels := []string{}
	for _, item := range list.Items {
		labels = append(labels, item.Label)
	}
	return labels
}

// With no database, a SQL file gets the keywords, types and functions of the
// engine its text looks written for, by where the cursor stands.
func TestCompletionWithoutNamesInSQL(t *testing.T) {
	if got := labelsWithoutNames("sql", "SEL|"); !slices.Contains(got, "SELECT") {
		t.Errorf("a statement's first word: %v", got)
	}
	if got := labelsWithoutNames("sql", "SELECT a FROM t WH|"); !slices.Contains(got, "WHERE") {
		t.Errorf("after a table: %v", got)
	}
	if got := labelsWithoutNames("sql", "SELECT isn| FROM t"); !slices.Contains(got, "ISNULL") || !slices.Contains(got, "ISNUMERIC") {
		t.Errorf("SQL Server's functions: %v", got)
	}
	// Backticks are MySQL's: ISNUMERIC is not, GROUP_CONCAT is.
	if got := labelsWithoutNames("sql", "SELECT isnu| FROM `t`"); len(got) != 0 {
		t.Errorf("SQL Server's function in MySQL text: %v", got)
	}
	if got := labelsWithoutNames("sql", "SELECT group_| FROM `t`"); !slices.Equal(got, []string{"GROUP_CONCAT"}) {
		t.Errorf("MySQL's functions: %v", got)
	}
	if got := labelsWithoutNames("sql", "SELECT CAST(a AS dateti|"); !slices.Contains(got, "datetime2") {
		t.Errorf("data types: %v", got)
	}
	// Nor is the place of the missing database offered, which has no name.
	if got := labelsWithoutNames("sql", "SELECT * FROM |"); slices.Contains(got, "") {
		t.Errorf("a suggestion without a name: %q", got)
	}
	// No names are made up: after a qualifier nothing is known.
	if got := labelsWithoutNames("sql", "SELECT o.| FROM Orders o"); len(got) != 0 {
		t.Errorf("after a qualifier: %v", got)
	}
}

// In PHP only marked SQL gets keywords, with or without a database: an
// ordinary string is left alone.
func TestCompletionWithoutNamesInPHP(t *testing.T) {
	marked := "<?php $q = /** @lang SQL */ 'SELECT a FROM t WH|';"
	if got := labelsWithoutNames("php", marked); !slices.Contains(got, "WHERE") {
		t.Errorf("marked SQL: %v", got)
	}
	plain := "<?php $q = 'SELECT a FROM t WH|';"
	if got := labelsWithoutNames("php", plain); len(got) != 0 {
		t.Errorf("an unmarked statement: %v", got)
	}
	if got := labelsWithoutNames("php", "<?php $name = 'sel|';"); len(got) != 0 {
		t.Errorf("an ordinary string: %v", got)
	}
	if got := labelsWithoutNames("php", "<?php sel|"); len(got) != 0 {
		t.Errorf("PHP code: %v", got)
	}
}

// The edit of an item in a PHP string stays inside the string.
func TestCompletionWithoutNamesEditsInsideTheString(t *testing.T) {
	text := "<?php $q = /** @lang SQL */ 'SELECT a FROM t WH';"
	at := strings.Index(text, "WH") + 2
	list := CompletionWithoutNames("php", "file:///c:/work/q.php", text, PositionAt(text, at, UTF16), UTF16, nil)
	for _, item := range list.Items {
		if item.Label != "WHERE" {
			continue
		}
		from, to := Offset(text, item.TextEdit.Range.Start, UTF16), Offset(text, item.TextEdit.Range.End, UTF16)
		if text[from:to] != "WH" || item.TextEdit.NewText != "WHERE " {
			t.Fatalf("edit replaces %q with %q", text[from:to], item.TextEdit.NewText)
		}
		return
	}
	t.Fatal("WHERE was not offered")
}

// A folder no database is approved for still gets keywords and functions
// from Troth itself, and never a name.
func TestUnapprovedFolderGetsWordsButNoNames(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, nil)
	uri := shopRoot + "/words.sql"

	pos := c.openAt(uri, "sql", "SELECT dated<|> FROM dbo.Orders", 1, UTF16)
	if got := labels(c.complete(uri, pos)); !slices.Equal(got, []string{"DATEDIFF"}) {
		t.Fatalf("functions before approval: %v", got)
	}
	names := shopRoot + "/names.sql"
	pos = c.openAt(names, "sql", "SELECT * FROM dbo.Ord<|>", 1, UTF16)
	if got := labels(c.complete(names, pos)); len(got) != 0 {
		t.Fatalf("names before approval: %v", got)
	}
}

// Connecting a folder in the editor brings Troth to where it is approved;
// a request that completion files by itself does not.
func TestOnlyAnAskedRequestBringsTrothForward(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	var shown []api.EditorOpen
	defer srv.OnEditorOpen(func(o api.EditorOpen) bool { shown = append(shown, o); return true })()
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, nil)
	uri := shopRoot + "/q.sql"
	pos := c.openAt(uri, "sql", "SELECT o.<|> FROM dbo.Orders o", 1, UTF16)

	c.complete(uri, pos)
	if len(srv.EditorRequests(context.Background())) != 1 || len(shown) != 0 {
		t.Fatalf("after completion alone: %d requests, shown %+v", len(srv.EditorRequests(context.Background())), shown)
	}
	var res bindingResult
	c.result("troth/requestBinding", map[string]any{"rootUri": shopRoot}, &res)
	if res.State != StatePending || len(shown) != 1 || shown[0].Kind != api.EditorOpenRequest || shown[0].Root != "local:/work/shop" {
		t.Fatalf("after Connect Folder: %+v, shown %+v", res, shown)
	}
}

// The progress of a query is an event of the core too, but it changes no
// names: editors are not told to ask for everything again.
func TestQueryProgressDoesNotDisturbEditors(t *testing.T) {
	stub := newStub()
	srv, err := NewServer(Config{Catalogs: stub, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	sess := &session{srv: srv, notify: make(chan string, 1)}
	srv.mu.Lock()
	srv.sessions[sess] = struct{}{}
	srv.mu.Unlock()
	defer func() {
		srv.mu.Lock()
		delete(srv.sessions, sess)
		srv.mu.Unlock()
	}()
	for _, fn := range stub.subs {
		fn(api.Event{Profile: "p1", Query: "q1"})
	}
	if len(sess.notify) != 0 {
		t.Error("told about the progress of a query")
	}
	for _, fn := range stub.subs {
		fn(api.Event{Profile: "p1", Database: "b1"})
	}
	if len(sess.notify) != 1 {
		t.Error("not told about new names")
	}
}
