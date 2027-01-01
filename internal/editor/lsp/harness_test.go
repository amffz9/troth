package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/complete"
	m "troth/internal/model"
)

// stubCatalogs is a core with one connection, "p1", whose databases are set
// by the test. Changing one advances its generation and tells subscribers.
type stubCatalogs struct {
	mu      sync.Mutex
	dbs     map[m.DatabaseID]*stubDB
	problem string // the connection's: not connected
	subs    map[int]func(api.Event)
	next    int
}

type stubDB struct {
	name    string
	names   *m.NamesAndEdges
	gen     uint64
	old     string
	partial bool   // the login may not see everything
	problem string // another database under the name
}

func newStub() *stubCatalogs {
	return &stubCatalogs{dbs: map[m.DatabaseID]*stubDB{}, subs: map[int]func(api.Event){}}
}

func (s *stubCatalogs) add(id m.DatabaseID, name string, tables map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dbs[id] = &stubDB{name: name, names: namesOf(tables), gen: 1}
}

// change runs f on a database, advances its generation and tells listeners.
func (s *stubCatalogs) change(id m.DatabaseID, f func(db *stubDB)) {
	s.mu.Lock()
	if db := s.dbs[id]; db != nil {
		f(db)
		db.gen++
	}
	var subs []func(api.Event)
	for _, fn := range s.subs {
		subs = append(subs, fn)
	}
	s.mu.Unlock()
	for _, fn := range subs {
		fn(api.Event{Profile: "p1", Database: id})
	}
}

func (s *stubCatalogs) Subscribe(fn func(api.Event)) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.next
	s.next++
	s.subs[id] = fn
	return func() {
		s.mu.Lock()
		delete(s.subs, id)
		s.mu.Unlock()
	}
}

func (s *stubCatalogs) EditorCatalog(t api.EditorTarget) (complete.Catalog, api.EditorCatalogInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	own := s.dbs[t.Database]
	if t.Profile != "p1" || own == nil {
		return complete.Catalog{}, api.EditorCatalogInfo{Missing: true, Problem: "Troth has no such database."}
	}
	info := api.EditorCatalogInfo{Connection: "Local SQL", DatabaseName: own.name, ReadOnly: true,
		Generations: map[m.DatabaseID]api.EditorGeneration{}, Names: map[m.DatabaseID]string{}}
	catalog := complete.Catalog{User: "dev"}
	for _, id := range append([]m.DatabaseID{t.Database}, t.Also...) {
		db := s.dbs[id]
		if db == nil {
			continue
		}
		info.Generations[id] = api.EditorGeneration{Names: db.gen}
		info.Names[id] = db.name
		entry := complete.Database{Name: db.name, Own: id == t.Database, Names: db.names, Old: db.old, OnlyVisible: db.partial}
		if db.problem != "" {
			entry.Names, entry.Refused = nil, db.problem
		}
		catalog.Databases = append(catalog.Databases, entry)
	}
	switch {
	case s.problem != "":
		info.Problem = s.problem
	case own.problem != "":
		info.Problem = own.problem
	}
	if info.Problem != "" {
		return complete.Catalog{}, info
	}
	return catalog, info
}

// namesOf builds held names: "schema.Table" -> "Col type, Col type".
func namesOf(tables map[string]string) *m.NamesAndEdges {
	names := &m.NamesAndEdges{DefaultSchema: "dbo", Outlines: map[m.ObjectKey]m.Outline{}}
	keys := slices.Sorted(maps.Keys(tables))
	for i, full := range keys {
		schema, name, _ := strings.Cut(full, ".")
		key := m.ObjectKey{Class: m.ClassTable, ID: fmt.Sprint(i + 1)}
		names.Objects = append(names.Objects, m.Object{Key: key, Schema: schema, Name: name})
		var outline m.Outline
		for _, col := range strings.Split(tables[full], ",") {
			col = strings.TrimSpace(col)
			if col == "" {
				continue
			}
			n, typ, _ := strings.Cut(col, " ")
			outline.Columns = append(outline.Columns, m.OutlineColumn{Name: n, Type: typ})
		}
		names.Outlines[key] = outline
		if !slices.ContainsFunc(names.Schemas, func(s m.Schema) bool { return s.Name == schema }) {
			names.Schemas = append(names.Schemas, m.Schema{Name: schema})
		}
	}
	return names
}

// shopStub has Billing (b1) and Archive (a1), both with dbo.Orders.
func shopStub() *stubCatalogs {
	s := newStub()
	s.add("b1", "Billing", map[string]string{
		"dbo.Orders":    "Id bigint, PlacedAt datetime2, CustomerId int",
		"dbo.Customers": "Id int, Name nvarchar",
		"dbo.Odd":       "O'Brien int, Cost$Net money, Plain int",
	})
	s.add("a1", "Archive", map[string]string{"dbo.Orders": "ArchiveId int, ArchivedAt datetime2"})
	return s
}

func newTestServer(t *testing.T, catalogs Catalogs, drivePaths bool) *Server {
	t.Helper()
	srv, err := NewServer(Config{Catalogs: catalogs, Version: "test", DrivePaths: drivePaths})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return srv
}

// testClient is an editor on the other end of an in-memory link.
type testClient struct {
	t     *testing.T
	conn  net.Conn
	w     *Writer
	in    chan Message
	next  int
	mu    sync.Mutex
	notes []Message
	asked []Message // requests the server sent
	done  chan struct{}
}

func connectClient(t *testing.T, srv *Server, origin Origin) *testClient {
	t.Helper()
	a, b := net.Pipe()
	c := &testClient{t: t, conn: a, w: NewWriter(a), in: make(chan Message, 1000), done: make(chan struct{})}
	go func() {
		srv.Serve(b, Peer{Origin: origin})
		close(c.done)
	}()
	go func() {
		r := NewReader(a)
		for {
			msg, _, err := r.Read()
			if err != nil {
				close(c.in)
				return
			}
			c.in <- msg
		}
	}()
	t.Cleanup(func() { a.Close() })
	return c
}

func (c *testClient) send(method string, params any) json.RawMessage {
	c.next++
	raw, _ := json.Marshal(params)
	id, _ := json.Marshal(c.next)
	if err := c.w.Write(Message{ID: id, Method: method, Params: raw}); err != nil {
		c.t.Fatal(err)
	}
	return id
}

func (c *testClient) notify(method string, params any) {
	if err := c.w.Notify(method, params); err != nil {
		c.t.Fatal(err)
	}
}

func (c *testClient) wait(id json.RawMessage) Message {
	c.t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case msg, ok := <-c.in:
			if !ok {
				c.t.Fatal("the connection ended")
			}
			switch {
			case msg.IsResponse() && IDString(msg.ID) == IDString(id):
				return msg
			case msg.IsNotification():
				c.mu.Lock()
				c.notes = append(c.notes, msg)
				c.mu.Unlock()
			case msg.IsRequest():
				c.asked = append(c.asked, msg)
			}
		case <-timeout:
			c.t.Fatalf("no answer to request %s", id)
		}
	}
}

func (c *testClient) call(method string, params any) Message {
	c.t.Helper()
	return c.wait(c.send(method, params))
}

func (c *testClient) result(method string, params any, out any) {
	c.t.Helper()
	msg := c.call(method, params)
	if msg.Error != nil {
		c.t.Fatalf("%s: %v", method, msg.Error)
	}
	if out != nil {
		if err := json.Unmarshal(msg.Result, out); err != nil {
			c.t.Fatalf("%s: %v in %s", method, err, msg.Result)
		}
	}
}

func (c *testClient) initialize(folders []string, opts *Options, encodings ...string) InitializeResult {
	c.t.Helper()
	params := map[string]any{"processId": nil, "clientInfo": map[string]string{"name": "PhpStorm"},
		"capabilities": map[string]any{"general": map[string]any{"positionEncodings": encodings}}}
	var wf []WorkspaceFolder
	for _, f := range folders {
		wf = append(wf, WorkspaceFolder{URI: f, Name: f})
	}
	params["workspaceFolders"] = wf
	if opts != nil {
		params["initializationOptions"] = opts
	}
	var res InitializeResult
	c.result("initialize", params, &res)
	c.notify("initialized", map[string]any{})
	return res
}

func (c *testClient) rules(root string, text *string) {
	c.notify("troth/rules", map[string]any{"rootUri": root, "text": text})
}

func (c *testClient) open(uri, lang, text string, version int) {
	c.notify("textDocument/didOpen", DidOpenParams{TextDocument: TextDocumentItem{URI: uri, LanguageID: lang, Version: version, Text: text}})
}

const cursorMark = "<|>"

// openAt opens text with a cursor marker and returns the cursor's position.
func (c *testClient) openAt(uri, lang, marked string, version int, enc Encoding) Position {
	c.t.Helper()
	i := strings.Index(marked, cursorMark)
	if i < 0 {
		c.t.Fatal("no cursor")
	}
	text := marked[:i] + marked[i+len(cursorMark):]
	c.open(uri, lang, text, version)
	return PositionAt(text, i, enc)
}

func (c *testClient) complete(uri string, pos Position) CompletionList {
	c.t.Helper()
	var list CompletionList
	c.result("textDocument/completion", CompletionParams{TextDocumentPositionParams: TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri}, Position: pos}}, &list)
	return list
}

func (c *testClient) status(uri string) StatusResult {
	c.t.Helper()
	var st StatusResult
	c.result("troth/status", map[string]any{"textDocument": TextDocumentIdentifier{URI: uri}}, &st)
	return st
}

func labels(list CompletionList) []string {
	var out []string
	for _, it := range list.Items {
		out = append(out, it.Label)
	}
	return out
}

func itemNamed(t *testing.T, list CompletionList, label string) CompletionItem {
	t.Helper()
	for _, it := range list.Items {
		if it.Label == label {
			return it
		}
	}
	t.Fatalf("no item %q in %v", label, labels(list))
	return CompletionItem{}
}

// bind asks for a root and approves it as the user would in Troth.
func bind(t *testing.T, srv *Server, c *testClient, rootURI string, target api.EditorTarget) {
	t.Helper()
	var res bindingResult
	c.result("troth/requestBinding", map[string]any{"rootUri": rootURI}, &res)
	if res.State != StatePending || res.Request == "" {
		t.Fatalf("request binding: %+v", res)
	}
	if _, err := srv.ApproveEditorRequest(context.Background(), api.EditorRequestID(res.Request), target, nil); err != nil {
		t.Fatal(err)
	}
}

func strp(s string) *string { return &s }

var billing = api.EditorTarget{Profile: "p1", Database: "b1"}

// shownObjects passes on what an editor asked the window to show, without
// the request to approve a folder that binding one also sends.
func shownObjects(opened chan<- api.EditorOpen) func(api.EditorOpen) bool {
	return func(o api.EditorOpen) bool {
		if o.Kind != api.EditorOpenRequest {
			opened <- o
		}
		return true
	}
}

func (s *stubCatalogs) EditorInfo(target api.EditorTarget) api.EditorCatalogInfo {
	_, info := s.EditorCatalog(target)
	return info
}
