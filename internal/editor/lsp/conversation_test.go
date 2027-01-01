package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/editor/hostsql"
	m "troth/internal/model"
)

const shopRoot = "file:///work/shop"

// boundClient is an editor whose folder /work/shop is approved for target,
// with no rule file.
func boundClient(t *testing.T, srv *Server, target api.EditorTarget, opts *Options, encodings ...string) *testClient {
	t.Helper()
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, opts, encodings...)
	c.rules(shopRoot, nil)
	bind(t, srv, c, shopRoot, target)
	return c
}

// SQL file: no names before the folder is approved, a pending request
// instead; then columns of the right table, with origin and freshness.
func TestSQLFileConversation(t *testing.T) {
	ctx := context.Background()
	srv := newTestServer(t, shopStub(), false)
	c := connectClient(t, srv, Origin{})
	res := c.initialize([]string{shopRoot}, nil)
	if res.Troth.State != "running" || res.Capabilities.PositionEncoding != "utf-16" ||
		!slices.Equal(res.Capabilities.CompletionProvider.TriggerCharacters, []string{"."}) || !res.Capabilities.HoverProvider {
		t.Fatalf("initialize: %+v", res)
	}
	uri := shopRoot + "/q.sql"
	pos := c.openAt(uri, "sql", "SELECT o.<|> FROM dbo.Orders AS o", 1, UTF16)

	if list := c.complete(uri, pos); len(list.Items) != 0 {
		t.Fatalf("names before approval: %v", labels(list))
	}
	reqs := srv.EditorRequests(ctx)
	if len(reqs) != 1 || reqs[0].Root != "local:/work/shop" || reqs[0].Client != "PhpStorm" || reqs[0].RootLabel != "/work/shop" {
		t.Fatalf("requests: %+v", reqs)
	}
	if st := c.status(uri); st.State != StatePending || st.Action != "wait" || st.Request != string(reqs[0].ID) {
		t.Fatalf("status while pending: %+v", st)
	}
	if _, err := srv.ApproveEditorRequest(ctx, reqs[0].ID, billing, nil); err != nil {
		t.Fatal(err)
	}
	if st := c.status(uri); st.State != StateRulesUnknown {
		t.Fatalf("status before the rule file was sent: %+v", st)
	}
	c.rules(shopRoot, nil)
	st := c.status(uri)
	if st.State != StateBound || st.Target == nil || st.Target.Connection != "Local SQL" || st.Target.DatabaseName != "Billing" ||
		!st.Target.ReadOnly || st.Catalog == nil || st.Catalog.Freshness != "current" || st.Language != "sql" {
		t.Fatalf("bound status: %+v", st)
	}

	list := c.complete(uri, pos)
	got := labels(list)
	if !slices.Contains(got, "PlacedAt") || slices.Contains(got, "ArchiveId") {
		t.Fatalf("after o.: %v", got)
	}
	item := itemNamed(t, list, "PlacedAt")
	if item.TextEdit == nil || item.TextEdit.Range != (Range{Start: Position{0, 9}, End: Position{0, 9}}) || item.TextEdit.NewText != "PlacedAt" {
		t.Fatalf("edit: %+v", item.TextEdit)
	}
	if item.Detail != "datetime2 · Billing.dbo.Orders" || item.Kind != kindField {
		t.Fatalf("detail: %q kind %d", item.Detail, item.Kind)
	}
	var resolved CompletionItem
	c.result("completionItem/resolve", item, &resolved)
	if resolved.Documentation == nil || !strings.Contains(resolved.Documentation.Value, "From Billing.dbo.Orders.") {
		t.Fatalf("resolve: %+v", resolved.Documentation)
	}
	if len(srv.EditorRequests(ctx)) != 0 {
		t.Fatal("the request stayed after approval")
	}

	// Right after a * the editor is offered its columns, to be written in its place.
	star := shopRoot + "/star.sql"
	afterStar := c.openAt(star, "sql", "SELECT o.*<|> FROM dbo.Orders AS o", 1, UTF16)
	columns := itemNamed(t, c.complete(star, afterStar), "o.*").TextEdit
	if columns == nil || columns.Range != (Range{Start: Position{0, 7}, End: Position{0, 10}}) || columns.NewText != "o.Id, o.PlacedAt, o.CustomerId" {
		t.Fatalf("the edit for o.*: %+v", columns)
	}
}

// The regression case of design/editor-plugins.md, run against the demo
// data: Billing and Archive both have dbo.Orders. After o. only Billing's
// columns; after a. Archive's, and only while Archive is approved and held.
func TestRegressionTwoOrdersDemo(t *testing.T) {
	ctx := context.Background()
	f := newDemo(t)
	srv := newTestServer(t, f.fake, false)
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, nil)
	c.rules(shopRoot, nil)
	uri := shopRoot + "/src/OrderRepository.php"
	source := "<?php\n$sql = 'SELECT o. FROM Billing.dbo.Orders AS o '\n     . 'JOIN Archive.dbo.Orders a ON a.Id = o.Id';\n"
	c.open(uri, "php", source, 1)
	afterO := PositionAt(source, strings.Index(source, "o. FROM")+2, UTF16)
	afterA := PositionAt(source, strings.Index(source, "a.Id")+2, UTF16)
	billingCols := []string{"Id", "PlacedAt", "CustomerId", "Total"}
	archiveCols := []string{"ArchiveId", "OrderId", "ArchivedAt"}

	// Billing only.
	bind(t, srv, c, shopRoot, api.EditorTarget{Profile: f.demo.Profile, Database: f.demo.Billing})
	list := c.complete(uri, afterO)
	if got := labels(list); !slices.Equal(got, billingCols) {
		t.Fatalf("after o. with Billing only: %v", got)
	}
	edit := itemNamed(t, list, "PlacedAt").TextEdit
	if edit.Range.Start != afterO || edit.NewText != "PlacedAt" {
		t.Fatalf("edit after o.: %+v", edit)
	}
	if itemNamed(t, list, "PlacedAt").Detail != "datetime2(3) · Billing.dbo.Orders" {
		t.Fatalf("detail: %q", itemNamed(t, list, "PlacedAt").Detail)
	}
	if got := labels(c.complete(uri, afterA)); len(got) != 0 {
		t.Fatalf("after a. with Archive not approved: %v", got)
	}

	// Archive approved as well.
	if err := srv.RevokeEditorGrant(ctx, "local:/work/shop"); err != nil {
		t.Fatal(err)
	}
	if got := labels(c.complete(uri, afterO)); len(got) != 0 {
		t.Fatalf("names after revoking: %v", got)
	}
	bind(t, srv, c, shopRoot, api.EditorTarget{Profile: f.demo.Profile, Database: f.demo.Billing, Also: []m.DatabaseID{f.demo.Archive}})
	if got := labels(c.complete(uri, afterA)); !slices.Equal(got, archiveCols) {
		t.Fatalf("after a. with Archive approved: %v", got)
	}
	if got := labels(c.complete(uri, afterO)); !slices.Equal(got, billingCols) {
		t.Fatalf("after o. with Archive approved: %v", got)
	}
	a := itemNamed(t, c.complete(uri, afterA), "ArchivedAt")
	if a.Detail != "datetime2(0) · Archive.dbo.Orders" {
		t.Fatalf("Archive item detail: %q", a.Detail)
	}

	// Swapping the aliases swaps the suggestions at once.
	swapped := strings.Replace(strings.Replace(source, "Orders AS o", "Orders AS a", 1), "Orders a ON a.Id = o.Id", "Orders o ON a.Id = o.Id", 1)
	c.notify("textDocument/didChange", DidChangeParams{TextDocument: VersionedTextDocumentIdentifier{URI: uri, Version: 2},
		ContentChanges: []ContentChange{{Text: swapped}}})
	if got := labels(c.complete(uri, afterO)); !slices.Equal(got, archiveCols) {
		t.Fatalf("after o. once o is Archive's: %v", got)
	}
	if got := labels(c.complete(uri, afterA)); !slices.Equal(got, billingCols) {
		t.Fatalf("after a. once a is Billing's: %v", got)
	}
	c.notify("textDocument/didChange", DidChangeParams{TextDocument: VersionedTextDocumentIdentifier{URI: uri, Version: 3},
		ContentChanges: []ContentChange{{Text: source}}})

	// Archive becomes another database: its names go at once, Billing's stay.
	setIdentity(f, f.demo.Archive, true)
	if got := labels(c.complete(uri, afterA)); len(got) != 0 {
		t.Fatalf("after a. with a replaced Archive: %v", got)
	}
	if got := labels(c.complete(uri, afterO)); !slices.Equal(got, billingCols) {
		t.Fatalf("after o. with a replaced Archive: %v", got)
	}
	// The target itself replaced, then the connection closed: nothing.
	setIdentity(f, f.demo.Billing, true)
	if st := c.status(uri); st.State != StateUnavailable || len(labels(c.complete(uri, afterO))) != 0 {
		t.Fatalf("replaced Billing: %+v", st)
	}
	setIdentity(f, f.demo.Billing, false)
	if err := f.fake.Disconnect(ctx, f.demo.Profile); err != nil {
		t.Fatal(err)
	}
	if st := c.status(uri); st.State != StateUnavailable || !strings.Contains(st.Reason, "not connected") || len(labels(c.complete(uri, afterO))) != 0 {
		t.Fatalf("disconnected: %+v", st)
	}
}

// All four PHP string forms: the insertion is escaped for the form, stays in
// the one literal, and reading the string again gives the intended SQL.
func TestPHPFormsEscaping(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := boundClient(t, srv, billing, nil)
	cases := []struct {
		name, src        string
		obrien, costNet  string
		keywordsExpected bool
	}{
		{"single", "<?php $q = 'SELECT o.<|> FROM dbo.Odd o';", `[O\'Brien]`, "Cost$Net", false},
		{"double", `<?php $q = "SELECT o.<|> FROM dbo.Odd o";`, `[O'Brien]`, `Cost\$Net`, false},
		{"heredoc", "<?php\n$q = <<<SQL\nSELECT o.<|> FROM dbo.Odd o\nSQL;\n", `[O'Brien]`, `Cost\$Net`, true},
		{"nowdoc", "<?php\n$q = <<<'SQL'\nSELECT o.<|> FROM dbo.Odd o\nSQL;\n", `[O'Brien]`, "Cost$Net", true},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			uri := shopRoot + "/forms" + string(rune('a'+i)) + ".php"
			pos := c.openAt(uri, "php", tc.src, 1, UTF16)
			source := strings.Replace(tc.src, cursorMark, "", 1)
			list := c.complete(uri, pos)
			obrien, cost := itemNamed(t, list, "O'Brien"), itemNamed(t, list, "Cost$Net")
			if !strings.Contains(obrien.TextEdit.NewText, tc.obrien) || !strings.Contains(cost.TextEdit.NewText, tc.costNet) {
				t.Fatalf("escaped: %q %q", obrien.TextEdit.NewText, cost.TextEdit.NewText)
			}
			for _, item := range []CompletionItem{obrien, cost} {
				edited := applyEdit(source, *item.TextEdit)
				at := Offset(edited, item.TextEdit.Range.Start, UTF16) + len(item.TextEdit.NewText)
				frag, ok := hostsql.PHP.At(edited, at)
				if !ok || !strings.Contains(frag.SQL, "SELECT o."+unescapedInsert(item)+" FROM dbo.Odd o") {
					t.Fatalf("read again: %q (ok %v)", frag.SQL, ok)
				}
			}
		})
	}
}

// unescapedInsert is what complete inserts for the two test columns.
func unescapedInsert(item CompletionItem) string {
	if item.Label == "O'Brien" {
		return "[O'Brien]"
	}
	if strings.Contains(item.TextEdit.NewText, "[") {
		return "[Cost$Net]"
	}
	return "Cost$Net"
}

func applyEdit(text string, e TextEdit) string {
	from, to := Offset(text, e.Range.Start, UTF16), Offset(text, e.Range.End, UTF16)
	return text[:from] + e.NewText + text[to:]
}

// Positions across CRLF, an emoji and multi-byte text, in each encoding the
// client may choose; in a SQL file and in a PHP string.
func TestCRLFAndEmojiOffsets(t *testing.T) {
	for _, tc := range []struct {
		enc  Encoding
		char int
	}{{UTF16, 16}, {UTF8, 18}, {UTF32, 15}} {
		t.Run(string(tc.enc), func(t *testing.T) {
			srv := newTestServer(t, shopStub(), false)
			c := boundClient(t, srv, billing, nil, string(tc.enc))
			text := "-- é\r\nSELECT /*😀*/ o. FROM dbo.Orders o\r\n"
			uri := shopRoot + "/e.sql"
			c.open(uri, "sql", text, 1)
			pos := Position{Line: 1, Character: tc.char} // after "o.", counted by hand
			item := itemNamed(t, c.complete(uri, pos), "PlacedAt")
			if item.TextEdit.Range.Start != pos || item.TextEdit.Range.End != pos {
				t.Fatalf("range %+v, want at %+v", item.TextEdit.Range, pos)
			}
			// The same in a PHP string after CRLF; the edit goes back to the
			// same place.
			php := "<?php // ü\r\n$q = 'SELECT /*😀*/ o. FROM dbo.Orders o';\r\n"
			phpURI := shopRoot + "/e.php"
			c.open(phpURI, "php", php, 1)
			ppos := PositionAt(php, strings.Index(php, "o. FROM")+2, tc.enc)
			want := map[Encoding]int{UTF16: 22, UTF8: 24, UTF32: 21}[tc.enc]
			if ppos.Line != 1 || ppos.Character != want {
				t.Fatalf("hand count: %+v", ppos)
			}
			pitem := itemNamed(t, c.complete(phpURI, ppos), "PlacedAt")
			if pitem.TextEdit.Range.Start != ppos {
				t.Fatalf("PHP range %+v, want %+v", pitem.TextEdit.Range, ppos)
			}
			// Typing in that line keeps working: an incremental change in the
			// client's encoding.
			c.notify("textDocument/didChange", DidChangeParams{TextDocument: VersionedTextDocumentIdentifier{URI: phpURI, Version: 2},
				ContentChanges: []ContentChange{{Range: &Range{Start: ppos, End: ppos}, Text: "Pl"}}})
			after := Position{Line: 1, Character: ppos.Character + 2}
			typed := c.complete(phpURI, after)
			if got := labels(typed); !slices.Contains(got, "PlacedAt") || slices.Contains(got, "CustomerId") {
				t.Fatalf("after typing Pl: %v", got)
			}
			if r := itemNamed(t, typed, "PlacedAt").TextEdit.Range; r.Start != ppos || r.End != after {
				t.Fatalf("replace range after typing: %+v", r)
			}
		})
	}
}

// Edits at the place where two concatenated literals meet stay in one of
// them; a word that spans both gets no edit at all.
func TestConcatenationBoundaries(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := boundClient(t, srv, billing, nil)
	src := "<?php $q = 'SELECT o.' . 'Id FROM dbo.Orders o';"
	uri := shopRoot + "/c.php"
	c.open(uri, "php", src, 1)
	first := [2]int{strings.Index(src, "'SELECT") + 1, strings.Index(src, "o.'") + 2}
	second := [2]int{strings.Index(src, "'Id") + 1, strings.Index(src, "o';") + 1}
	confined := func(list CompletionList) {
		t.Helper()
		for _, it := range list.Items {
			from, to := Offset(src, it.TextEdit.Range.Start, UTF16), Offset(src, it.TextEdit.Range.End, UTF16)
			in1 := first[0] <= from && to <= first[1]
			in2 := second[0] <= from && to <= second[1]
			if !in1 && !in2 {
				t.Fatalf("%s: edit %d..%d leaves the literal", it.Label, from, to)
			}
		}
	}
	atEnd := c.complete(uri, PositionAt(src, first[1], UTF16))
	if len(atEnd.Items) == 0 {
		t.Fatal("nothing at the end of the first literal")
	}
	confined(atEnd)
	inSecond := c.complete(uri, PositionAt(src, second[0]+1, UTF16)) // after the I of Id
	if len(inSecond.Items) == 0 {
		t.Fatal("nothing in the second literal")
	}
	confined(inSecond)

	split := "<?php $q = 'SELECT o.Placed' . 'At FROM dbo.Orders o';"
	c.open(shopRoot+"/s.php", "php", split, 1)
	list := c.complete(shopRoot+"/s.php", PositionAt(split, strings.Index(split, "Placed")+3, UTF16))
	for _, it := range list.Items {
		from, to := Offset(split, it.TextEdit.Range.Start, UTF16), Offset(split, it.TextEdit.Range.End, UTF16)
		if strings.Contains(split[from:to], "'") {
			t.Fatalf("an edit spans the two literals: %q", split[from:to])
		}
	}
}

// The table of design/editor-plugins.md "PHP extraction".
func TestPHPExtractionTable(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	builders := &Options{Builders: []BuilderOption{{Method: "table", Argument: 0, Kind: "table"}, {Method: "where", Argument: 0, Kind: "condition"}}}
	plain := boundClient(t, srv, billing, nil)
	configured := connectClient(t, srv, Origin{})
	configured.initialize([]string{shopRoot}, builders)
	configured.rules(shopRoot, nil)

	n := 0
	run := func(c *testClient, src string) CompletionList {
		t.Helper()
		n++
		uri := shopRoot + "/t" + string(rune('a'+n)) + ".php"
		return c.complete(uri, c.openAt(uri, "php", src, 1, UTF16))
	}
	hasKind := func(list CompletionList, kind int) bool {
		return slices.ContainsFunc(list.Items, func(it CompletionItem) bool { return it.Kind == kind })
	}
	if got := run(plain, "<?php $m = 'Select an o<|>ption';"); len(got.Items) != 0 {
		t.Errorf("prose: %v", labels(got))
	}
	if got := run(plain, "<?php $w = 'WHERE o.<|>Id = 1';"); len(got.Items) != 0 {
		t.Errorf("a lone WHERE fragment: %v", labels(got))
	}
	if got := run(plain, "<?php $q = 'SELECT o.<|> FROM dbo.Orders o';"); !slices.Contains(labels(got), "PlacedAt") {
		t.Errorf("unmarked statement: %v", labels(got))
	}
	if got := run(plain, "<?php $q = 'SELECT Id FROM dbo.Orders o WH<|>';"); hasKind(got, kindKeyword) {
		t.Errorf("keywords in an unmarked statement: %v", labels(got))
	}
	if got := run(plain, "<?php $q = /** @lang SQL */ 'SELECT Id FROM dbo.Orders o WH<|>';"); !hasKind(got, kindKeyword) {
		t.Errorf("no keywords in a marked string: %v", labels(got))
	}
	if got := run(plain, "<?php\n// language=SQL\n$q = 'SELECT Id FROM dbo.Orders o WH<|>';"); !hasKind(got, kindKeyword) {
		t.Errorf("no keywords after // language=SQL: %v", labels(got))
	}
	if got := run(plain, `<?php $q = "SELECT x.<|> FROM $table x";`); len(got.Items) != 0 {
		t.Errorf("dynamic table: %v", labels(got))
	}
	if got := run(plain, `<?php $q = "SELECT o.<|> FROM dbo.Orders o WHERE o.Id = $id";`); !slices.Contains(labels(got), "PlacedAt") {
		t.Errorf("dynamic value: %v", labels(got))
	}
	if got := run(plain, `<?php $q = "SELECT Pl<|> FROM dbo.Orders o JOIN $t x ON 1 = 1";`); slices.Contains(labels(got), "PlacedAt") {
		t.Errorf("bare column beside a dynamic table: %v", labels(got))
	}
	if got := run(plain, `<?php $q = "SELECT o.Pl<|> FROM dbo.Orders o JOIN $t x ON 1 = 1";`); !slices.Contains(labels(got), "PlacedAt") {
		t.Errorf("qualified column beside a dynamic table: %v", labels(got))
	}
	for _, it := range run(plain, `<?php $q = "SELECT * FROM {$t} AS z WHERE z<|>";`).Items {
		if strings.Contains(it.Label, holeName) || strings.Contains(it.TextEdit.NewText, holeName) {
			t.Errorf("a placeholder was offered: %+v", it)
		}
	}
	chain := "<?php $qb->table('dbo.Orders o')->where('o.<|> = ?');"
	if got := run(plain, chain); len(got.Items) != 0 {
		t.Errorf("builder without configuration: %v", labels(got))
	}
	if got := run(configured, chain); !slices.Contains(labels(got), "PlacedAt") || slices.Contains(labels(got), "Name") {
		t.Errorf("configured builder: %v", labels(got))
	}
	if got := run(configured, "<?php $db->query('o.<|> = 1');"); len(got.Items) != 0 {
		t.Errorf("a method called query is not assumed to take SQL: %v", labels(got))
	}
	// troth/configure replaces the builders.
	configured.result("troth/configure", Options{}, nil)
	if got := run(configured, chain); len(got.Items) != 0 {
		t.Errorf("builder after configuration was removed: %v", labels(got))
	}
}

// holdAnswers makes the server wait before it checks and sends an answer to
// method, until the test lets it go.
func holdAnswers(srv *Server, method string) (started chan struct{}, release chan struct{}) {
	started, release = make(chan struct{}, 4), make(chan struct{})
	srv.testBeforeAnswer = func(m string) {
		if m == method {
			started <- struct{}{}
			<-release
		}
	}
	return started, release
}

func TestLateAnswerDroppedAfterChange(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	started, release := holdAnswers(srv, "textDocument/completion")
	c := boundClient(t, srv, billing, nil)
	uri := shopRoot + "/l.sql"
	pos := c.openAt(uri, "sql", "SELECT o.<|> FROM dbo.Orders o", 1, UTF16)
	id := c.send("textDocument/completion", CompletionParams{TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: pos}})
	<-started
	c.notify("textDocument/didChange", DidChangeParams{TextDocument: VersionedTextDocumentIdentifier{URI: uri, Version: 2},
		ContentChanges: []ContentChange{{Range: &Range{Start: Position{0, 0}, End: Position{0, 0}}, Text: "-- x\n"}}})
	c.status(uri) // the change has been read once this is answered
	close(release)
	var list CompletionList
	if msg := c.wait(id); json.Unmarshal(msg.Result, &list) != nil || len(list.Items) != 0 || !list.IsIncomplete {
		t.Fatalf("late answer: %s", msg.Result)
	}
}

func TestRevokeWhileRequestPending(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	started, release := holdAnswers(srv, "textDocument/completion")
	c := boundClient(t, srv, billing, nil)
	uri := shopRoot + "/r.sql"
	pos := c.openAt(uri, "sql", "SELECT o.<|> FROM dbo.Orders o", 1, UTF16)
	id := c.send("textDocument/completion", CompletionParams{TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: pos}})
	<-started
	if err := srv.RevokeEditorGrant(context.Background(), "local:/work/shop"); err != nil {
		t.Fatal(err)
	}
	close(release)
	var list CompletionList
	if msg := c.wait(id); json.Unmarshal(msg.Result, &list) != nil || len(list.Items) != 0 {
		t.Fatalf("answer after revoke: %s", msg.Result)
	}
	if st := c.status(uri); st.State != StateUnbound {
		t.Fatalf("status after revoke: %+v", st)
	}
}

// A changed rule file suspends the grant until it is reviewed in Troth; the
// explanation lists every match with its line.
func TestRuleFileChangeSuspends(t *testing.T) {
	ctx := context.Background()
	srv := newTestServer(t, shopStub(), false)
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, nil)
	v1 := "[[rule]]\npath = \"src/**/*.php\"\ntarget = \"billing\"\n"
	c.rules(shopRoot, strp(v1))
	bind(t, srv, c, shopRoot, api.EditorTarget{Profile: "p1", Database: "a1"}) // the folder default: Archive
	if _, err := srv.SetEditorAlias(ctx, "local:/work/shop", "billing", &api.EditorTarget{Profile: "p1", Database: "b1"}); err != nil {
		t.Fatal(err)
	}
	uri := shopRoot + "/src/Repo/A.php"
	pos := c.openAt(uri, "php", "<?php $q = 'SELECT o.<|> FROM dbo.Orders o';", 1, UTF16)
	if got := labels(c.complete(uri, pos)); !slices.Contains(got, "PlacedAt") {
		t.Fatalf("bound by the rule's alias: %v", got)
	}
	var ex ExplainResult
	c.result("troth/explainTarget", map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}}, &ex)
	if len(ex.Candidates) != 2 || ex.Candidates[0].Alias != "billing" || ex.Candidates[0].Line != 1 || !ex.Candidates[0].Won ||
		ex.Candidates[0].Source != "shared glob rule" || ex.Candidates[1].Source != "local folder default" || ex.Candidates[1].Won ||
		ex.Candidates[0].Target == nil || ex.Candidates[0].Target.DatabaseName != "Billing" || ex.Rules == nil || !ex.Rules.Reviewed {
		t.Fatalf("explanation: %+v", ex)
	}
	// A local file override wins over the rule.
	if _, err := srv.SetEditorPaths(ctx, "local:/work/shop", []api.EditorPath{{Path: "src/Repo/A.php"}}, &api.EditorTarget{Profile: "p1", Database: "a1"}); err != nil {
		t.Fatal(err)
	}
	if got := labels(c.complete(uri, pos)); !slices.Contains(got, "ArchiveId") {
		t.Fatalf("with a file override: %v", got)
	}
	if _, err := srv.SetEditorPaths(ctx, "local:/work/shop", []api.EditorPath{{Path: "src/Repo/A.php"}}, nil); err != nil {
		t.Fatal(err)
	}

	v2 := v1 + "\n[[rule]]\npath = \"src/Repo/**\"\ntarget = \"reporting\"\n"
	c.rules(shopRoot, strp(v2))
	if st := c.status(uri); st.State != StateSuspended || st.Action != "review-in-troth" {
		t.Fatalf("after the rule file changed: %+v", st)
	}
	if got := labels(c.complete(uri, pos)); len(got) != 0 {
		t.Fatalf("names while suspended: %v", got)
	}
	grants := srv.EditorGrants(ctx)
	if len(grants) != 1 || grants[0].Changed == nil || !slices.Contains(grants[0].Changed.Aliases, "reporting") || !slices.Contains(grants[0].Changed.Paths, "src/Repo/**") {
		t.Fatalf("grant shows no change: %+v", grants)
	}
	if _, err := srv.ReviewEditorRules(ctx, "local:/work/shop", grants[0].Rules.Fingerprint); err == nil {
		t.Fatal("the old fingerprint was accepted as a review")
	}
	if _, err := srv.ReviewEditorRules(ctx, "local:/work/shop", grants[0].Changed.Rules.Fingerprint); err != nil {
		t.Fatal(err)
	}
	if st := c.status(uri); st.State != StateUnboundAlias || st.Action != "bind-alias-in-troth" {
		t.Fatalf("after review, the new alias has no target: %+v", st)
	}
	if _, err := srv.SetEditorAlias(ctx, "local:/work/shop", "reporting", &api.EditorTarget{Profile: "p1", Database: "a1"}); err != nil {
		t.Fatal(err)
	}
	if got := labels(c.complete(uri, pos)); !slices.Contains(got, "ArchiveId") {
		t.Fatalf("after binding the new alias: %v", got)
	}
	c.rules(shopRoot, strp("[[rule]]\npath = \"/abs\"\ntarget = \"x\"\n"))
	if st := c.status(uri); st.State != StateRulesInvalid {
		t.Fatalf("an unreadable rule file: %+v", st)
	}
}

// Two WSL distributions with the same path are two roots; an editor whose
// distribution is not known gets no names and causes no request.
func TestWSLDistributionsKeptApart(t *testing.T) {
	ctx := context.Background()
	srv := newTestServer(t, shopStub(), true)
	root := "file:///home/me/app"
	uri := root + "/q.sql"
	text := "SELECT o.<|> FROM dbo.Orders o"
	ubuntu := connectClient(t, srv, Origin{WSL: true, Distribution: "Ubuntu"})
	ubuntu.initialize([]string{root}, nil)
	ubuntu.rules(root, nil)
	bind(t, srv, ubuntu, root, billing)
	pos := ubuntu.openAt(uri, "sql", text, 1, UTF16)
	if got := labels(ubuntu.complete(uri, pos)); !slices.Contains(got, "PlacedAt") {
		t.Fatalf("Ubuntu: %v", got)
	}
	if g := srv.EditorGrants(ctx); len(g) != 1 || g[0].Root != "wsl://Ubuntu/home/me/app" || g[0].RootLabel != `\\wsl.localhost\Ubuntu\home\me\app` {
		t.Fatalf("grant: %+v", g)
	}

	debian := connectClient(t, srv, Origin{WSL: true, Distribution: "Debian"})
	debian.initialize([]string{root}, nil)
	debian.rules(root, nil)
	debian.openAt(uri, "sql", text, 1, UTF16)
	if got := labels(debian.complete(uri, pos)); len(got) != 0 {
		t.Fatalf("Debian got Ubuntu's names: %v", got)
	}
	reqs := srv.EditorRequests(ctx)
	if len(reqs) != 1 || reqs[0].Root != "wsl://Debian/home/me/app" {
		t.Fatalf("requests: %+v", reqs)
	}
	if st := debian.status(uri); st.State != StatePending || st.Root != "wsl://Debian/home/me/app" {
		t.Fatalf("Debian status: %+v", st)
	}

	unknown := connectClient(t, srv, Origin{WSL: true})
	unknown.initialize([]string{root}, nil)
	unknown.openAt(uri, "sql", text, 1, UTF16)
	if got := labels(unknown.complete(uri, pos)); len(got) != 0 {
		t.Fatalf("unknown distribution got names: %v", got)
	}
	if st := unknown.status(uri); st.State != StateUnmapped || st.Action != "connect-workspace" {
		t.Fatalf("unknown distribution status: %+v", st)
	}
	if len(srv.EditorRequests(ctx)) != 1 {
		t.Fatal("an unknown distribution caused a request")
	}
}

func TestHoverDefinitionAndObjectText(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	opened := make(chan api.EditorOpen, 1)
	cancel := srv.OnEditorOpen(shownObjects(opened))
	defer cancel()
	c := boundClient(t, srv, billing, nil)
	uri := shopRoot + "/h.sql"
	text := "SELECT o.PlacedAt FROM dbo.Orders o"
	c.open(uri, "sql", text, 1)

	var h Hover
	c.result("textDocument/hover", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: Position{0, 12}}, &h)
	if !strings.Contains(h.Contents.Value, "**PlacedAt**") || !strings.Contains(h.Contents.Value, "Billing.dbo.Orders") ||
		h.Range == nil || *h.Range != (Range{Start: Position{0, 9}, End: Position{0, 17}}) {
		t.Fatalf("hover: %+v %+v", h.Contents.Value, h.Range)
	}
	var locs []Location
	c.result("textDocument/definition", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: Position{0, 30}}, &locs)
	if len(locs) != 1 || locs[0].URI != "troth://object/p1/b1/dbo/Orders" {
		t.Fatalf("definition: %+v", locs)
	}
	var obj objectTextResult
	c.result("troth/objectText", map[string]string{"uri": locs[0].URI}, &obj)
	if !strings.HasPrefix(obj.Text, "Billing.dbo.Orders (table)") || !strings.Contains(obj.Text, "PlacedAt") || !strings.Contains(obj.Text, "Columns") {
		t.Fatalf("object text: %q", obj.Text)
	}
	if msg := c.call("troth/objectText", map[string]string{"uri": "troth://object/p1/a1/dbo/Orders"}); msg.Error == nil || msg.Error.Code != CodeRefused {
		t.Fatalf("object of a database not granted: %+v", msg)
	}
	var delivered map[string]bool
	c.result("troth/openInTroth", map[string]string{"uri": locs[0].URI}, &delivered)
	select {
	case o := <-opened:
		if !delivered["delivered"] || o.Kind != api.EditorOpenObject || o.Database != "b1" || o.Schema != "dbo" || o.Name != "Orders" || o.Root != "local:/work/shop" {
			t.Fatalf("open: %+v", o)
		}
	case <-time.After(time.Second):
		t.Fatal("nothing was passed to the window")
	}
}

func TestPreviewStatement(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := boundClient(t, srv, billing, nil)
	uri := shopRoot + "/p.sql"
	text := "SELECT 1;\nSELECT o.Id FROM dbo.Orders o;\n"
	c.open(uri, "sql", text, 1)
	var pr PreviewResult
	c.result("troth/previewStatement", map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}, "position": Position{1, 3}}, &pr)
	if !strings.HasPrefix(pr.Text, "SELECT o.Id FROM dbo.Orders o") || strings.Contains(pr.Text, "SELECT 1") || pr.Runnable || !pr.Complete ||
		pr.Target == nil || pr.Target.DatabaseName != "Billing" {
		t.Fatalf("preview: %+v", pr)
	}
	c.result("troth/previewStatement", map[string]any{"textDocument": TextDocumentIdentifier{URI: uri},
		"range": Range{Start: Position{1, 7}, End: Position{1, 11}}}, &pr)
	if pr.Text != "o.Id" {
		t.Fatalf("selection: %q", pr.Text)
	}
	php := `<?php $q = "SELECT o.Id FROM dbo.Orders o WHERE o.Id = $id";`
	c.open(shopRoot+"/p.php", "php", php, 1)
	c.result("troth/previewStatement", map[string]any{"textDocument": TextDocumentIdentifier{URI: shopRoot + "/p.php"}, "position": Position{0, 20}}, &pr)
	if pr.Complete || pr.Runnable || !strings.Contains(pr.Text, "o.Id = ?") || len(pr.Reasons) < 2 {
		t.Fatalf("PHP preview with a value: %+v", pr)
	}
}

// Another database under the target's name, or a lost connection, clears the
// names at once and tells the editor.
func TestIdentityChangeClearsNames(t *testing.T) {
	stub := shopStub()
	srv := newTestServer(t, stub, false)
	c := boundClient(t, srv, billing, nil)
	uri := shopRoot + "/i.sql"
	pos := c.openAt(uri, "sql", "SELECT o.<|> FROM dbo.Orders o", 1, UTF16)
	if len(c.complete(uri, pos).Items) == 0 {
		t.Fatal("no names to begin with")
	}
	stub.change("b1", func(db *stubDB) { db.problem = "Another database answers under the name Billing." })
	if st := c.status(uri); st.State != StateUnavailable || len(c.complete(uri, pos).Items) != 0 {
		t.Fatalf("after the identity changed: %+v", st)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		c.status(uri)
		c.mu.Lock()
		told := slices.ContainsFunc(c.notes, func(n Message) bool { return n.Method == "troth/statusChanged" })
		c.mu.Unlock()
		if told {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the editor was not told")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Closing the connection ends the session and forgets its documents.
func TestDisconnectDropsSession(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	c := boundClient(t, srv, billing, nil)
	c.open(shopRoot+"/d.sql", "sql", "SELECT 1", 1)
	c.status(shopRoot + "/d.sql")
	c.conn.Close()
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
		t.Fatal("the session did not end")
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.sessions) != 0 {
		t.Fatal("the session is still registered")
	}
}

// An approval names the rule file the user was shown. If the editor has sent
// another one since, nothing is granted until the user has seen that one.
func TestApprovalNamesTheRulesThatWereShown(t *testing.T) {
	ctx := context.Background()
	srv := newTestServer(t, shopStub(), false)
	c := connectClient(t, srv, Origin{})
	c.initialize([]string{shopRoot}, nil)
	c.rules(shopRoot, strp("[[rule]]\npath = \"src/**/*.php\"\ntarget = \"billing\"\n"))
	var res bindingResult
	c.result("troth/requestBinding", map[string]any{"rootUri": shopRoot}, &res)
	id := api.EditorRequestID(res.Request)
	shownRules := func() string {
		requests := srv.EditorRequests(ctx)
		if len(requests) != 1 || requests[0].Rules == nil {
			t.Fatalf("one request with its rules: %+v", requests)
		}
		return requests[0].Rules.Fingerprint
	}
	shown := shownRules()

	c.rules(shopRoot, strp("[[rule]]\npath = \"**/*.sql\"\ntarget = \"archive\"\n"))
	for deadline := time.Now().Add(5 * time.Second); shownRules() == shown; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the second rule file did not arrive")
		}
	}

	if _, err := srv.ApproveEditorRequest(ctx, id, billing, &shown); !errors.Is(err, errRulesChangedSinceShown) {
		t.Fatalf("rules the user has not seen were approved: %v", err)
	}
	if len(srv.EditorGrants(ctx)) != 0 {
		t.Fatal("the refused approval granted the folder")
	}
	now := shownRules()
	if grant, err := srv.ApproveEditorRequest(ctx, id, billing, &now); err != nil || grant.Rules.Fingerprint != now {
		t.Fatalf("the rules now shown are approved: %+v %v", grant.Rules, err)
	}
}
