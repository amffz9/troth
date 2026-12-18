package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/editor/scope"
	m "troth/internal/model"
)

// A foreign key to a table of another database names that table nowhere in
// the object's text: the folder may not be approved for that database.
func TestObjectTextNamesNoOtherDatabase(t *testing.T) {
	stub := shopStub()
	stub.change("b1", func(db *stubDB) {
		orders := db.names.Objects[indexOf(db.names.Objects, "Orders")].Key
		orders.DB = "b1"
		other := m.ObjectKey{DB: "a1", Class: m.ClassTable, ID: "9"}
		db.names.Edges = append(db.names.Edges,
			m.Edge{Name: "FK_Secret", From: m.EdgeEnd{State: m.EndResolved, Key: orders, Schema: "dbo", Name: "Orders", Columns: []string{"Id"}},
				To: m.EdgeEnd{State: m.EndOutsideScope, Database: "Payroll", Schema: "hr", Name: "Salaries", Columns: []string{"Id"}}},
			m.Edge{Name: "FK_Elsewhere", From: m.EdgeEnd{State: m.EndResolved, Key: orders, Schema: "dbo", Name: "Orders", Columns: []string{"CustomerId"}},
				To: m.EdgeEnd{State: m.EndResolved, Key: other, Schema: "hr", Name: "Bonuses", Columns: []string{"Id"}}},
			m.Edge{Name: "FK_Back", From: m.EdgeEnd{State: m.EndResolved, Key: other, Schema: "hr", Name: "Bonuses", Columns: []string{"OrderId"}},
				To: m.EdgeEnd{State: m.EndResolved, Key: orders, Schema: "dbo", Name: "Orders", Columns: []string{"Id"}}})
		for i := range db.names.Objects {
			db.names.Objects[i].Key.DB = "b1"
		}
		outlines := map[m.ObjectKey]m.Outline{}
		for k, o := range db.names.Outlines {
			k.DB = "b1"
			outlines[k] = o
		}
		db.names.Outlines = outlines
	})
	srv := newTestServer(t, stub, false)
	c := boundClient(t, srv, billing, nil)
	var obj objectTextResult
	c.result("troth/objectText", map[string]string{"uri": "troth://object/p1/b1/dbo/Orders"}, &obj)
	if !strings.Contains(obj.Text, "FK_Secret") || !strings.Contains(obj.Text, "FK_Elsewhere") {
		t.Fatalf("the foreign keys are not listed: %q", obj.Text)
	}
	for _, name := range []string{"Payroll", "Salaries", "Bonuses", "hr.", "FK_Back"} {
		if strings.Contains(obj.Text, name) {
			t.Fatalf("the text names %s of another database: %q", name, obj.Text)
		}
	}
}

func indexOf(objects []m.Object, name string) int {
	for i, o := range objects {
		if o.Name == name {
			return i
		}
	}
	return -1
}

// An answer worked out before a revoke is not sent after it: objectText,
// openInTroth and explainTarget check the grant again, as completion does.
func TestAnswersCheckedAgainBeforeSending(t *testing.T) {
	const object = "troth://object/p1/b1/dbo/Orders"
	for _, tc := range []struct {
		method string
		params func(uri string) any
	}{
		{"troth/objectText", func(string) any { return map[string]string{"uri": object} }},
		{"troth/openInTroth", func(string) any { return map[string]string{"uri": object} }},
		{"troth/explainTarget", func(uri string) any {
			return map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}}
		}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			srv := newTestServer(t, shopStub(), false)
			opened := make(chan api.EditorOpen, 1)
			defer srv.OnEditorOpen(func(o api.EditorOpen) { opened <- o })()
			started, release := holdAnswers(srv, tc.method)
			c := boundClient(t, srv, billing, nil)
			uri := shopRoot + "/x.sql"
			c.open(uri, "sql", "SELECT 1", 1)
			id := c.send(tc.method, tc.params(uri))
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("the answer is not checked again before it is sent")
			}
			if err := srv.RevokeEditorGrant(context.Background(), "local:/work/shop"); err != nil {
				t.Fatal(err)
			}
			close(release)
			msg := c.wait(id)
			if msg.Error == nil || msg.Error.Code != CodeContentModified {
				t.Fatalf("answer after revoke: %s %+v", msg.Result, msg.Error)
			}
			select {
			case o := <-opened:
				t.Fatalf("the window was asked to open %+v after the revoke", o)
			default:
			}
		})
	}
}

// More than maxInflight requests at a time are refused at once.
func TestRequestsInFlightAreBounded(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	started, release := holdAnswers(srv, "textDocument/hover")
	c := boundClient(t, srv, billing, nil)
	uri := shopRoot + "/h.sql"
	c.open(uri, "sql", "SELECT o.PlacedAt FROM dbo.Orders o", 1)
	hover := TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: Position{0, 12}}
	var ids []json.RawMessage
	for range maxInflight {
		ids = append(ids, c.send("textDocument/hover", hover))
	}
	for range maxInflight {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("the held requests did not start")
		}
	}
	extra := c.wait(c.send("textDocument/hover", hover))
	if extra.Error == nil || extra.Error.Code != CodeRequestFailed {
		t.Fatalf("a request beyond the limit: %s %+v", extra.Result, extra.Error)
	}
	close(release)
	// wait drops answers to other requests, and these come in any order.
	want := map[string]bool{}
	for _, id := range ids {
		want[IDString(id)] = true
	}
	timeout := time.After(5 * time.Second)
	for len(want) > 0 {
		select {
		case msg := <-c.in:
			if msg.IsResponse() && want[IDString(msg.ID)] {
				if msg.Error != nil {
					t.Fatalf("a held request: %+v", msg.Error)
				}
				delete(want, IDString(msg.ID))
			}
		case <-timeout:
			t.Fatalf("held requests without an answer: %v", want)
		}
	}
}

// Documents beyond the limits, in number or in size together, also by
// growing through changes, are not kept: they get no answers.
func TestOpenDocumentsAreBounded(t *testing.T) {
	docs, bytes := maxDocs, maxDocBytes
	maxDocs, maxDocBytes = 3, 200
	defer func() { maxDocs, maxDocBytes = docs, bytes }()
	srv := newTestServer(t, shopStub(), false)
	c := boundClient(t, srv, billing, nil)
	text := "SELECT o.PlacedAt FROM dbo.Orders o" // 35 bytes
	hovers := func(uri string) bool {
		msg := c.call("textDocument/hover", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: Position{0, 12}})
		return string(msg.Result) != "null" && len(msg.Result) > 0
	}
	for _, name := range []string{"a", "b", "c", "d"} {
		c.open(shopRoot+"/"+name+".sql", "sql", text, 1)
	}
	if !hovers(shopRoot+"/c.sql") || hovers(shopRoot+"/d.sql") {
		t.Fatal("a fourth document was kept beyond the limit of three")
	}
	c.notify("textDocument/didClose", DidCloseParams{TextDocument: TextDocumentIdentifier{URI: shopRoot + "/c.sql"}})
	c.open(shopRoot+"/big.sql", "sql", text+strings.Repeat(" ", 150), 1)
	if hovers(shopRoot + "/big.sql") {
		t.Fatal("a document beyond the size of all together was kept")
	}
	c.notify("textDocument/didChange", DidChangeParams{TextDocument: VersionedTextDocumentIdentifier{URI: shopRoot + "/a.sql", Version: 2},
		ContentChanges: []ContentChange{{Range: &Range{Start: Position{0, 35}, End: Position{0, 35}}, Text: strings.Repeat(" ", 140)}}})
	if hovers(shopRoot + "/a.sql") {
		t.Fatal("a document that grew past the size of all together was kept")
	}
	if !hovers(shopRoot + "/b.sql") {
		t.Fatal("a document within the limits was dropped")
	}
}

// endless gives one byte forever, counting what was read.
type endless struct{ n int }

func (e *endless) Read(p []byte) (int, error) {
	if e.n > 8<<20 {
		return 0, io.EOF
	}
	for i := range p {
		p[i] = 'a'
	}
	e.n += len(p)
	return len(p), nil
}

// A header line without an end, or too many header lines, is refused after
// little has been read, never held whole.
func TestHeaderReadIsBounded(t *testing.T) {
	src := &endless{}
	if _, _, err := NewReader(src).Read(); !errors.Is(err, errHeader) || src.n > 256<<10 {
		t.Fatalf("a header line without an end: %v after %d bytes", err, src.n)
	}
	many := bytes.Repeat([]byte("X-Pad: 1\r\n"), 1000)
	if _, _, err := NewReader(bytes.NewReader(many)).Read(); !errors.Is(err, errHeader) {
		t.Fatalf("a thousand header lines: %v", err)
	}
	ok := []byte("Content-Length: 2\r\n\r\n{}")
	if _, _, err := NewReader(bytes.NewReader(ok)).Read(); err != nil {
		t.Fatalf("a plain message: %v", err)
	}
}

// A path is matched to its folder without lowering it first: the Kelvin sign
// lowers to a shorter k, which would cut the rest at the wrong byte.
func TestWithinKeepsByteOffsets(t *testing.T) {
	local := func(p string) scope.RootIdentity { return scope.RootIdentity{Kind: scope.RootLocal, Path: p} }
	if rest, ok := within(local("c:/\u212Aa"), local("c:/\u212Aa/x.sql")); !ok || rest != "x.sql" {
		t.Fatalf("a folder with a Kelvin sign: %q %v", rest, ok)
	}
	if rest, ok := within(local("c:/k"), local("c:/\u212A/x.sql")); ok {
		t.Fatalf("a k folder took a file of a Kelvin folder: %q", rest)
	}
	if rest, ok := within(local("c:/Work"), local("C:/work/a/b.sql")); !ok || rest != "a/b.sql" {
		t.Fatalf("drive paths without regard to case: %q %v", rest, ok)
	}
	if _, ok := within(local("/srv/Work"), local("/srv/work/b.sql")); ok {
		t.Fatal("paths without a drive took no regard of case")
	}
}

// A second request under an id still being answered is refused, and the
// first keeps its cancel handle.
func TestDuplicateRequestIDRefused(t *testing.T) {
	srv := newTestServer(t, shopStub(), false)
	started, release := holdAnswers(srv, "textDocument/hover")
	c := boundClient(t, srv, billing, nil)
	uri := shopRoot + "/d.sql"
	c.open(uri, "sql", "SELECT o.PlacedAt FROM dbo.Orders o", 1)
	params, _ := json.Marshal(TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: Position{0, 12}})
	id := json.RawMessage(`"same"`)
	for range 2 {
		if err := c.w.Write(Message{ID: id, Method: "textDocument/hover", Params: params}); err != nil {
			t.Fatal(err)
		}
	}
	<-started
	if msg := c.wait(id); msg.Error == nil || msg.Error.Code != CodeInvalidRequest {
		t.Fatalf("the second request under one id: %s %+v", msg.Result, msg.Error)
	}
	c.notify("$/cancelRequest", CancelParams{ID: id})
	close(release)
	if msg := c.wait(id); msg.Error == nil || msg.Error.Code != CodeRequestCancelled {
		t.Fatalf("the first request was not cancelled: %s %+v", msg.Result, msg.Error)
	}
}

// A handler that panics is answered with an error; the session goes on.
func TestHandlerPanicAnswered(t *testing.T) {
	requestHandlers["troth/testPanic"] = func(*session, context.Context, snapshot, json.RawMessage) (any, *ResponseError) {
		panic("on purpose")
	}
	defer delete(requestHandlers, "troth/testPanic")
	srv := newTestServer(t, shopStub(), false)
	c := boundClient(t, srv, billing, nil)
	if msg := c.call("troth/testPanic", map[string]any{}); msg.Error == nil || msg.Error.Code != CodeInternalError {
		t.Fatalf("a panic: %s %+v", msg.Result, msg.Error)
	}
	if st := c.status(shopRoot + "/x.sql"); st.State == "" {
		t.Fatal("the session ended after a panic")
	}
}
