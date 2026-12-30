package link

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/complete"
	"troth/internal/editor/lsp"
	m "troth/internal/model"
)

func TestHello(t *testing.T) {
	a, b := net.Pipe()
	done := make(chan ClientHello, 1)
	go func() {
		h, err := ServerHandshake(b, "troth test")
		if err != nil {
			t.Error(err)
		}
		done <- h
	}()
	origin := lsp.Origin{WSL: true, Distribution: "Ubuntu"}
	answer, err := ClientHandshake(a, origin, "proxy")
	if err != nil || answer.Version != 1 || answer.Server != "troth test" {
		t.Fatalf("answer %+v %v", answer, err)
	}
	if h := <-done; h.Origin != origin || h.Client != "proxy" {
		t.Fatalf("hello %+v", h)
	}
	a.Close()
	b.Close()

	for name, line := range map[string]string{
		"newer only":  `{"troth":"editor-link","versions":[9],"capabilities":["lsp"]}`,
		"no lsp":      `{"troth":"editor-link","versions":[1],"capabilities":["dap"]}`,
		"not a hello": `Content-Length: 10`,
	} {
		a, b := net.Pipe()
		go func() {
			a.Write([]byte(line + "\n"))
		}()
		errc := make(chan error, 1)
		go func() { _, err := ServerHandshake(b, "t"); errc <- err }()
		reply, _ := readLine(a)
		var sh ServerHello
		if json.Unmarshal(reply, &sh) != nil || sh.Error == "" {
			t.Errorf("%s: reply %s", name, reply)
		}
		if err := <-errc; err == nil {
			t.Errorf("%s: accepted", name)
		}
		a.Close()
		b.Close()
	}

	// A peer that says nothing is dropped.
	a, b = net.Pipe()
	defer a.Close()
	start := time.Now()
	if _, err := ServerHandshake(b, "t"); err == nil || time.Since(start) > helloTimeout+2*time.Second {
		t.Fatalf("silent peer: %v after %v", err, time.Since(start))
	}
}

// stubCatalogs gives Billing with dbo.Orders.
type stubCatalogs struct{}

func (stubCatalogs) Subscribe(func(api.Event)) func() { return func() {} }

func (stubCatalogs) EditorCatalog(t api.EditorTarget) (complete.Catalog, api.EditorCatalogInfo) {
	if t.Profile != "p1" || t.Database != "b1" {
		return complete.Catalog{}, api.EditorCatalogInfo{Missing: true, Problem: "no such database"}
	}
	key := m.ObjectKey{Class: m.ClassTable, ID: "1"}
	names := &m.NamesAndEdges{DefaultSchema: "dbo", Schemas: []m.Schema{{Name: "dbo"}},
		Objects:  []m.Object{{Key: key, Schema: "dbo", Name: "Orders"}},
		Outlines: map[m.ObjectKey]m.Outline{key: {Columns: []m.OutlineColumn{{Name: "Id", Type: "int"}, {Name: "PlacedAt", Type: "datetime2"}}}}}
	return complete.Catalog{Databases: []complete.Database{{Name: "Billing", Own: true, Names: names}}},
		api.EditorCatalogInfo{Connection: "dev", DatabaseName: "Billing", Generations: map[m.DatabaseID]api.EditorGeneration{"b1": {Names: 1}}}
}

// editor is the editor's end of the proxy's standard input and output.
type editor struct {
	t    *testing.T
	w    *lsp.Writer
	in   chan lsp.Message
	next int
	seen []lsp.Message // notifications and requests from the proxy
	stop io.Closer
}

func startProxy(t *testing.T, cfg ProxyConfig) (*editor, chan int) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	e := &editor{t: t, w: lsp.NewWriter(inW), in: make(chan lsp.Message, 100), stop: inW}
	code := make(chan int, 1)
	go func() {
		code <- RunProxy(context.Background(), inR, outW, cfg)
		outW.Close()
	}()
	go func() {
		r := lsp.NewReader(outR)
		for {
			msg, _, err := r.Read()
			if err != nil {
				close(e.in)
				return
			}
			e.in <- msg
		}
	}()
	t.Cleanup(func() { inW.Close() })
	return e, code
}

func (e *editor) send(method string, params any) json.RawMessage {
	e.next++
	raw, _ := json.Marshal(params)
	id, _ := json.Marshal(e.next)
	if err := e.w.Write(lsp.Message{ID: id, Method: method, Params: raw}); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *editor) notify(method string, params any) {
	if err := e.w.Notify(method, params); err != nil {
		e.t.Fatal(err)
	}
}

// next reads until want says yes, keeping everything else.
func (e *editor) until(what string, want func(lsp.Message) bool) lsp.Message {
	e.t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case msg, ok := <-e.in:
			if !ok {
				e.t.Fatalf("the proxy ended while waiting for %s", what)
			}
			if want(msg) {
				return msg
			}
			e.seen = append(e.seen, msg)
		case <-timeout:
			e.t.Fatalf("no %s", what)
		}
	}
}

func (e *editor) call(method string, params any, out any) lsp.Message {
	e.t.Helper()
	id := e.send(method, params)
	msg := e.until("answer to "+method, func(m lsp.Message) bool { return m.IsResponse() && lsp.IDString(m.ID) == lsp.IDString(id) })
	if out != nil && msg.Error == nil {
		if err := json.Unmarshal(msg.Result, out); err != nil {
			e.t.Fatalf("%s: %v", method, err)
		}
	}
	return msg
}

func (e *editor) complete(uri string, pos lsp.Position) []string {
	e.t.Helper()
	var list lsp.CompletionList
	if msg := e.call("textDocument/completion", map[string]any{"textDocument": map[string]string{"uri": uri}, "position": pos}, &list); msg.Error != nil {
		e.t.Fatalf("completion: %v", msg.Error)
	}
	var out []string
	for _, it := range list.Items {
		out = append(out, it.Label)
	}
	return out
}

func statusNote(state string) func(lsp.Message) bool {
	return func(m lsp.Message) bool {
		if m.Method != "troth/statusChanged" {
			return false
		}
		var p map[string]string
		_ = json.Unmarshal(m.Params, &p)
		return p["state"] == state
	}
}

// troth is a desktop program that can be started and stopped under a proxy.
type troth struct {
	t     *testing.T
	srv   *lsp.Server
	up    atomic.Bool
	mu    sync.Mutex
	conns []net.Conn
}

func newTroth(t *testing.T) *troth {
	srv, err := lsp.NewServer(lsp.Config{Catalogs: stubCatalogs{}, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return &troth{t: t, srv: srv}
}

func (tr *troth) dial() (io.ReadWriteCloser, error) {
	if !tr.up.Load() {
		return nil, errors.New("not running")
	}
	a, b := net.Pipe()
	go HandleConn(b, tr.srv, "test")
	if _, err := ClientHandshake(a, lsp.Origin{}, "proxy"); err != nil {
		a.Close()
		return nil, err
	}
	tr.mu.Lock()
	tr.conns = append(tr.conns, a)
	tr.mu.Unlock()
	return a, nil
}

func (tr *troth) stop() {
	tr.up.Store(false)
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for _, c := range tr.conns {
		c.Close()
	}
	tr.conns = nil
}

const root = "file:///work/shop"

func initParams(dynamic bool) map[string]any {
	reg := map[string]bool{"dynamicRegistration": dynamic}
	return map[string]any{"processId": nil, "rootUri": root, "clientInfo": map[string]string{"name": "Zed"},
		"capabilities": map[string]any{"general": map[string]any{"positionEncodings": []string{"utf-8", "utf-16"}},
			"textDocument": map[string]any{"completion": reg, "hover": reg, "definition": reg}}}
}

// The proxy starts before Troth: it answers itself, then hands the editor
// over when Troth starts, without a restart; when Troth goes away, it answers
// itself again.
func TestProxyBeforeDesktop(t *testing.T) {
	tr := newTroth(t)
	e, code := startProxy(t, ProxyConfig{Dial: tr.dial, Retry: 20 * time.Millisecond, Version: "test"})

	var init lsp.InitializeResult
	e.call("initialize", initParams(true), &init)
	// The proxy offers all that Troth does, so nothing is added when it comes.
	caps := init.Capabilities
	if init.Troth.State != "not-running" || init.Troth.Message != "Troth is not running." || caps.PositionEncoding != "utf-8" ||
		caps.CompletionProvider == nil || !caps.HoverProvider || !caps.DefinitionProvider || caps.Workspace == nil {
		t.Fatalf("own initialize: %+v", init)
	}
	e.notify("initialized", map[string]any{})
	e.notify("troth/rules", map[string]any{"rootUri": root, "text": nil})
	uri := root + "/q.sql"
	text := "SELECT o. FROM dbo.Orders o"
	e.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "sql", "version": 1, "text": text}})
	// Typing while Troth is away: incremental, in UTF-8 units.
	e.notify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": uri, "version": 2},
		"contentChanges": []map[string]any{{"range": lsp.Range{Start: lsp.Position{Line: 0, Character: 0}, End: lsp.Position{Line: 0, Character: 0}}, "text": "-- é\n"}}})
	at := lsp.Position{Line: 1, Character: 9}
	if got := e.complete(uri, at); len(got) != 0 {
		t.Fatalf("names while Troth is away: %v", got)
	}
	// Keywords and the engine's functions need no Troth: the proxy reads the text itself.
	words := root + "/words.sql"
	e.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": words, "languageId": "sql", "version": 1, "text": "SEL\nSELECT dated"}})
	if got := e.complete(words, lsp.Position{Line: 0, Character: 3}); !slices.Contains(got, "SELECT") {
		t.Fatalf("keywords while Troth is away: %v", got)
	}
	if got := e.complete(words, lsp.Position{Line: 1, Character: 12}); !slices.Equal(got, []string{"DATEDIFF"}) {
		t.Fatalf("functions while Troth is away: %v", got)
	}
	// SQL is coloured while Troth is away: the proxy reads the text itself.
	if init.Capabilities.SemanticTokensProvider == nil || len(init.Capabilities.SemanticTokensProvider.Legend.TokenTypes) == 0 {
		t.Fatalf("the proxy's own initialize offers no colouring: %+v", init.Capabilities)
	}
	var tokens lsp.SemanticTokens
	e.call(lsp.TokensMethod, lsp.SemanticTokensParams{TextDocument: lsp.TextDocumentIdentifier{URI: uri}}, &tokens)
	if len(tokens.Data) != 3*5 || tokens.Data[5] != 1 { // the comment; then SELECT and FROM one line down
		t.Fatalf("colouring while Troth is away: %v", tokens.Data)
	}
	var st lsp.StatusResult
	e.call("troth/status", map[string]any{"textDocument": map[string]string{"uri": uri}}, &st)
	if st.State != lsp.StateNotRunning {
		t.Fatalf("status: %+v", st)
	}
	var why lsp.ExplainResult
	e.call("troth/explainTarget", map[string]any{"textDocument": map[string]string{"uri": uri}}, &why)
	if why.State != lsp.StateNotRunning || why.Candidates == nil {
		t.Fatalf("explanation: %+v", why)
	}
	if msg := e.call("troth/objectText", map[string]string{"uri": "troth://object/p1/b1/dbo/Orders"}, nil); msg.Error == nil || msg.Error.Code != lsp.CodeNotRunning {
		t.Fatalf("objectText while away: %+v", msg)
	}

	tr.up.Store(true)
	e.until("running", statusNote("running"))

	var res struct {
		Request string `json:"request"`
	}
	e.call("troth/requestBinding", map[string]any{"rootUri": root}, &res)
	if res.Request == "" {
		t.Fatal("no request")
	}
	if _, err := tr.srv.ApproveEditorRequest(context.Background(), api.EditorRequestID(res.Request), api.EditorTarget{Profile: "p1", Database: "b1"}, nil); err != nil {
		t.Fatal(err)
	}
	// The document Troth got is the one the editor has now.
	if got := e.complete(uri, at); !slices.Equal(got, []string{"Id", "PlacedAt"}) {
		t.Fatalf("names after Troth started: %v", got)
	}

	tr.stop()
	e.until("not-running", statusNote("not-running"))
	if got := e.complete(uri, at); len(got) != 0 {
		t.Fatalf("names after Troth stopped: %v", got)
	}
	tr.up.Store(true)
	e.until("running again", statusNote("running"))
	if got := e.complete(uri, at); !slices.Equal(got, []string{"Id", "PlacedAt"}) {
		t.Fatalf("names after Troth came back: %v", got)
	}

	e.call("shutdown", nil, nil)
	e.notify("exit", nil)
	if c := <-code; c != 0 {
		t.Fatalf("exit code %d", c)
	}
}

// An editor that cannot register features later needs no restart: the proxy
// offered everything from the start, and only says that Troth runs now.
func TestProxyNeedsNoRestart(t *testing.T) {
	tr := newTroth(t)
	e, _ := startProxy(t, ProxyConfig{Dial: tr.dial, Retry: 20 * time.Millisecond})
	e.call("initialize", initParams(false), nil)
	e.notify("initialized", map[string]any{})
	tr.up.Store(true)
	e.until("running", statusNote("running"))
	for _, m := range e.seen {
		if m.Method == "client/registerCapability" || statusNote("restart-needed")(m) {
			t.Fatalf("the editor was asked for more: %s", m.Method)
		}
	}
}

// The editor starting after Troth: everything is Troth's own answer.
func TestProxyWithDesktopRunning(t *testing.T) {
	tr := newTroth(t)
	tr.up.Store(true)
	e, code := startProxy(t, ProxyConfig{Dial: tr.dial, Retry: 20 * time.Millisecond})
	time.Sleep(50 * time.Millisecond)
	var init lsp.InitializeResult
	e.call("initialize", initParams(true), &init)
	if init.Troth.State != "running" || init.Capabilities.CompletionProvider == nil {
		t.Fatalf("initialize: %+v", init)
	}
	e.stop.Close() // the editor goes without shutdown
	if c := <-code; c != 1 {
		t.Fatalf("exit code %d", c)
	}
}

// Over the real pipe or socket: Listen, the proxy's Dialer, completion.
func TestLinkOverPlatformPipe(t *testing.T) {
	srv, err := lsp.NewServer(lsp.Config{Catalogs: stubCatalogs{}, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	name := fmt.Sprintf("troth-linktest-%d-%d", os.Getpid(), time.Now().UnixNano()%100000)
	dir := t.TempDir()
	l, err := Listen(name, dir, srv, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	e, _ := startProxy(t, ProxyConfig{Dial: Dialer(name, dir, "test"), Retry: 20 * time.Millisecond})
	time.Sleep(100 * time.Millisecond)
	var init lsp.InitializeResult
	e.call("initialize", initParams(true), &init)
	if init.Troth.State != "running" {
		t.Fatalf("initialize over the pipe: %+v", init)
	}
	e.notify("initialized", map[string]any{})
	e.notify("troth/rules", map[string]any{"rootUri": root, "text": nil})
	var res struct {
		Request string `json:"request"`
	}
	e.call("troth/requestBinding", map[string]any{"rootUri": root}, &res)
	if res.Request == "" {
		// The test process may run where /work/shop is not a valid root.
		t.Skipf("no request for %s", root)
	}
	if _, err := srv.ApproveEditorRequest(context.Background(), api.EditorRequestID(res.Request), api.EditorTarget{Profile: "p1", Database: "b1"}, nil); err != nil {
		t.Fatal(err)
	}
	uri := root + "/q.sql"
	e.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "sql", "version": 1, "text": "SELECT o. FROM dbo.Orders o"}})
	if got := e.complete(uri, lsp.Position{Line: 0, Character: 9}); !strings.Contains(strings.Join(got, ","), "PlacedAt") {
		t.Fatalf("over the pipe: %v", got)
	}
}

// An editor that asks again when told is told whenever colours and warnings
// may have changed: Troth came, and an approval was given.
func TestProxyAsksTheEditorToRefresh(t *testing.T) {
	tr := newTroth(t)
	e, _ := startProxy(t, ProxyConfig{Dial: tr.dial, Retry: 20 * time.Millisecond})
	params := initParams(false)
	params["capabilities"].(map[string]any)["workspace"] = map[string]any{
		"semanticTokens": map[string]bool{"refreshSupport": true}, "diagnostics": map[string]bool{"refreshSupport": true}}
	var init lsp.InitializeResult
	e.call("initialize", params, &init)
	if init.Capabilities.DiagnosticProvider == nil {
		t.Fatal("the proxy's own initialize offers no warnings")
	}
	e.notify("initialized", map[string]any{})
	uri := root + "/q.sql"
	e.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "sql", "version": 1, "text": "SELECT * FROM dbo.Gone"}})
	var report lsp.DocumentDiagnosticReport
	e.call(lsp.DiagnosticMethod, lsp.DocumentDiagnosticParams{TextDocument: lsp.TextDocumentIdentifier{URI: uri}}, &report)
	if report.Kind != "full" || len(report.Items) != 0 {
		t.Fatalf("warnings while Troth is away: %+v", report)
	}

	asked := func(method string) int {
		n := 0
		for _, m := range e.seen {
			if m.Method == method {
				n++
			}
		}
		return n
	}
	tr.up.Store(true)
	e.until("tokens refresh", func(m lsp.Message) bool { return m.Method == "workspace/semanticTokens/refresh" })
	e.until("warnings refresh", func(m lsp.Message) bool { return m.Method == "workspace/diagnostic/refresh" })
	before := asked("workspace/diagnostic/refresh")

	var res struct {
		Request string `json:"request"`
	}
	e.call("troth/requestBinding", map[string]any{"rootUri": root}, &res)
	if _, err := tr.srv.ApproveEditorRequest(context.Background(), api.EditorRequestID(res.Request), api.EditorTarget{Profile: "p1", Database: "b1"}, nil); err != nil {
		t.Fatal(err)
	}
	e.until("refresh after the approval", func(lsp.Message) bool { return asked("workspace/diagnostic/refresh") > before })
}

// breaking is a connection that fails to write after some writes, while its
// reading side stays open: only the write tells that Troth has gone.
type breaking struct {
	io.ReadWriteCloser
	left atomic.Int32
}

func (b *breaking) Write(p []byte) (int, error) {
	if b.left.Add(-1) < 0 {
		return 0, errors.New("made to fail by the test")
	}
	return b.ReadWriteCloser.Write(p)
}

// A connection can break at any write: while the proxy hands the editor over,
// or later. It always connects again, and Troth then has the text and the
// rules as they are now.
func TestProxyConnectsAgainAfterAFailedWrite(t *testing.T) {
	for writes := range int32(9) {
		t.Run(fmt.Sprintf("after %d writes", writes), func(t *testing.T) {
			tr := newTroth(t)
			var dials atomic.Int32
			dial := func() (io.ReadWriteCloser, error) {
				conn, err := tr.dial()
				if err != nil || dials.Add(1) > 1 {
					return conn, err
				}
				first := &breaking{ReadWriteCloser: conn}
				first.left.Store(writes)
				return first, nil
			}
			e, _ := startProxy(t, ProxyConfig{Dial: dial, Retry: 10 * time.Millisecond})
			e.call("initialize", initParams(true), nil)
			e.notify("initialized", map[string]any{})
			e.notify("troth/rules", map[string]any{"rootUri": root, "text": nil})
			uri := root + "/q.sql"
			e.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "sql", "version": 1, "text": "SELECT 1"}})

			tr.up.Store(true)
			e.until("running", statusNote("running"))
			e.notify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": uri, "version": 2},
				"contentChanges": []map[string]any{{"text": "SELECT o. FROM dbo.Orders o"}}})
			for deadline := time.Now().Add(5 * time.Second); dials.Load() < 2; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the proxy did not connect again")
				}
				e.call("troth/status", map[string]any{"textDocument": map[string]string{"uri": uri}}, nil) // something to write
			}

			var res struct {
				Request string `json:"request"`
			}
			for deadline := time.Now().Add(5 * time.Second); res.Request == ""; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("Troth never took the request: it has no rules of the folder")
				}
				e.call("troth/requestBinding", map[string]any{"rootUri": root}, &res)
			}
			if _, err := tr.srv.ApproveEditorRequest(context.Background(), api.EditorRequestID(res.Request), api.EditorTarget{Profile: "p1", Database: "b1"}, nil); err != nil {
				t.Fatal(err)
			}
			if got := e.complete(uri, lsp.Position{Line: 0, Character: 9}); !slices.Equal(got, []string{"Id", "PlacedAt"}) {
				t.Fatalf("names in the text of now: %v", got)
			}
		})
	}
}

// An editor that shuts down while Troth is away is let go, and Troth is not
// tried again.
func TestProxyStopsTryingAtShutdown(t *testing.T) {
	var dials atomic.Int32
	dial := func() (io.ReadWriteCloser, error) {
		dials.Add(1)
		return nil, errors.New("not running")
	}
	e, code := startProxy(t, ProxyConfig{Dial: dial, Retry: 10 * time.Millisecond})
	e.call("initialize", initParams(true), nil)
	e.call("shutdown", nil, nil)
	before := dials.Load()
	time.Sleep(100 * time.Millisecond)
	if after := dials.Load(); after != before {
		t.Errorf("tried %d times after the shutdown", after-before)
	}
	e.notify("exit", nil)
	if c := <-code; c != 0 {
		t.Fatalf("exit code %d", c)
	}
}

func (s stubCatalogs) EditorInfo(target api.EditorTarget) api.EditorCatalogInfo {
	_, info := s.EditorCatalog(target)
	return info
}

// stalling is a connection that stops taking anything once told to, as a
// Troth that hangs: a write to it returns only when it is closed.
type stalling struct {
	io.ReadWriteCloser
	stalls atomic.Bool
	closed chan struct{}
	once   sync.Once
}

func (s *stalling) Write(p []byte) (int, error) {
	if s.stalls.Load() {
		<-s.closed
		return 0, errors.New("closed")
	}
	return s.ReadWriteCloser.Write(p)
}

func (s *stalling) Close() error {
	s.once.Do(func() { close(s.closed) })
	return s.ReadWriteCloser.Close()
}

// A Troth that hangs is let go, and the next connection has every edit made
// meanwhile.
func TestProxyLeavesATrothThatHangs(t *testing.T) {
	tr := newTroth(t)
	tr.up.Store(true)
	var dials atomic.Int32
	first := &stalling{closed: make(chan struct{})}
	dial := func() (io.ReadWriteCloser, error) {
		conn, err := tr.dial()
		if err != nil || dials.Add(1) > 1 {
			return conn, err
		}
		first.ReadWriteCloser = conn
		return first, nil
	}
	e, _ := startProxy(t, ProxyConfig{Dial: dial, Retry: 10 * time.Millisecond, WritesWithin: 50 * time.Millisecond})
	e.call("initialize", initParams(true), nil)
	e.notify("initialized", map[string]any{})
	e.notify("troth/rules", map[string]any{"rootUri": root, "text": nil})
	uri := root + "/q.sql"
	e.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "sql", "version": 1, "text": ""}})
	var res struct {
		Request string `json:"request"`
	}
	e.call("troth/requestBinding", map[string]any{"rootUri": root}, &res)
	if _, err := tr.srv.ApproveEditorRequest(context.Background(), api.EditorRequestID(res.Request), api.EditorTarget{Profile: "p1", Database: "b1"}, nil); err != nil {
		t.Fatal(err)
	}

	first.stalls.Store(true)
	text := "SELECT o. FROM dbo.Orders o"
	for i := range text { // typed letter by letter
		e.notify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": uri, "version": 2 + i},
			"contentChanges": []map[string]any{{"range": lsp.Range{Start: lsp.Position{Character: i}, End: lsp.Position{Character: i}}, "text": text[i : i+1]}}})
	}
	e.until("running again", func(m lsp.Message) bool { return dials.Load() > 1 && statusNote("running")(m) })
	if got := e.complete(uri, lsp.Position{Character: 9}); !slices.Equal(got, []string{"Id", "PlacedAt"}) {
		t.Fatalf("names in the text of now: %v", got)
	}
}

// A full mailbox makes its reader wait and drops nothing; a message larger
// than the limit passes alone; closing lets a waiting reader go.
func TestMailboxIsBounded(t *testing.T) {
	box := newMailbox()
	box.limit = 10
	put := func(size int) chan struct{} {
		done := make(chan struct{})
		go func() { box.put(inbound{raw: make([]byte, size)}, nil); close(done) }()
		return done
	}
	waits := func(done chan struct{}) bool {
		select {
		case <-done:
			return false
		case <-time.After(50 * time.Millisecond):
			return true
		}
	}
	if waits(put(100)) {
		t.Fatal("a large message has to pass when nothing waits")
	}
	second := put(1)
	if !waits(second) {
		t.Fatal("no limit")
	}
	if items, _ := box.take(); len(items) != 1 || waits(second) {
		t.Fatal("the reader did not go on")
	}
	third := put(10)
	if !waits(third) {
		t.Fatal("no limit the second time")
	}
	box.close()
	if waits(third) {
		t.Fatal("closing left the reader waiting")
	}
}
