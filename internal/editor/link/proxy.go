package link

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"troth/internal/editor/lsp"
	"troth/internal/platform"
)

// The proxy is `troth editor`: the editor starts it and speaks LSP over its
// standard input and output; it relays to Troth over the link. While Troth is
// not running it answers itself: initialize with document sync only and the
// status "Troth is not running", every request with an empty answer. It keeps
// trying to connect, quietly. When Troth comes, it hands over the editor's
// initialize, its open documents, rule files and options, and registers
// completion, hover and definition with the editor, so nothing needs to be
// restarted. When Troth goes, pending requests get empty answers.
//
// The proxy holds open documents in memory to hand them over; it never writes
// them anywhere.

// ProxyConfig sets up a proxy.
type ProxyConfig struct {
	// Dial connects to Troth and completes the hello.
	Dial func() (io.ReadWriteCloser, error)
	// Retry is the pause between attempts while Troth is not running.
	Retry time.Duration
	// WritesWithin is how long one write to Troth may take; 0 means writesWithin.
	WritesWithin time.Duration
	Version      string
	// Start starts the Troth program when the editor asks (StartMethod);
	// nil if this proxy cannot.
	Start func() error
	// StartsUnasked reports whether the user lets an editor start Troth
	// without being asked to (LetEditorsStart); nil means no.
	StartsUnasked func() bool
}

// Dialer connects to the link of the desktop program called name.
func Dialer(name, dir, version string) func() (io.ReadWriteCloser, error) {
	o := platform.DetectEditorOrigin()
	origin := lsp.Origin{WSL: o.WSL, Distribution: o.Distribution}
	return func() (io.ReadWriteCloser, error) {
		conn, err := platform.DialEditor(name, dir)
		if err != nil {
			return nil, err
		}
		if _, err := ClientHandshake(conn, origin, "troth-proxy "+version); err != nil {
			conn.Close()
			return nil, err
		}
		return conn, nil
	}
}

// proxyPrefix marks the ids of the proxy's own requests.
const proxyPrefix = "troth-proxy-"

const replayTimeout = 5 * time.Second

type inbound struct {
	msg lsp.Message
	raw []byte
}

// mostWaiting is how many bytes a mailbox holds before its reader has to wait.
// It leaves room for the largest message and what follows it.
const mostWaiting = 64 << 20

// writesWithin is how long one write to Troth may take. A Troth that does not
// read for longer is let go; the next connection gets the texts of then, so no
// edit is lost.
const writesWithin = 10 * time.Second

// mailbox is a queue between a reader and the proxy's loop. It is large, so
// that a reader rarely waits, and never drops anything: when it is full the
// reader waits, and with it whoever writes to it.
type mailbox struct {
	mu     sync.Mutex
	room   *sync.Cond // the queue was taken, or closed
	items  []inbound
	bytes  int
	limit  int
	closed bool // nobody takes from it any more
	err    error
	signal chan struct{}
}

func newMailbox() *mailbox {
	b := &mailbox{signal: make(chan struct{}, 1), limit: mostWaiting}
	b.room = sync.NewCond(&b.mu)
	return b
}

// put adds a message, once there is room for it, or the error that ended
// the reading.
func (b *mailbox) put(in inbound, err error) {
	b.mu.Lock()
	for b.bytes > 0 && b.bytes+len(in.raw) > b.limit && !b.closed {
		b.room.Wait()
	}
	switch {
	case b.closed:
	case err != nil:
		b.err = err
	default:
		b.items = append(b.items, in)
		b.bytes += len(in.raw)
	}
	b.mu.Unlock()
	select {
	case b.signal <- struct{}{}:
	default:
	}
}

func (b *mailbox) take() ([]inbound, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	items := b.items
	b.items, b.bytes = nil, 0
	b.room.Broadcast()
	return items, b.err
}

// close lets a waiting reader go.
func (b *mailbox) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed, b.items, b.bytes = true, nil, 0
	b.room.Broadcast()
}

// impatient is a connection whose writes end in time: one that takes too long
// closes it, and so fails.
type impatient struct {
	io.ReadWriteCloser
	limit time.Duration
}

func (c impatient) Write(p []byte) (int, error) {
	timer := time.AfterFunc(c.limit, func() { c.Close() })
	defer timer.Stop()
	return c.ReadWriteCloser.Write(p)
}

func readInto(r io.Reader, box *mailbox) {
	reader := lsp.NewReader(r)
	for {
		msg, raw, err := reader.Read()
		if err != nil && raw == nil {
			box.put(inbound{}, err)
			return
		}
		if err == nil {
			box.put(inbound{msg: msg, raw: raw}, nil)
		}
	}
}

type proxyDoc struct {
	lang    string
	version int
	text    string
}

type proxy struct {
	cfg    ProxyConfig
	editor *lsp.Writer

	conn    io.ReadWriteCloser // nil while not connected
	server  *lsp.Writer
	fromSrv *mailbox
	pending map[string]string // editor request id -> method, sent to Troth
	ownIDs  map[string]bool   // the proxy's requests not yet answered
	nextID  int

	initParams   json.RawMessage
	initID       json.RawMessage // the editor's initialize, while Troth works on it
	initDone     bool            // the editor got its initialize answer
	initialized  bool            // the editor sent initialized
	selfAnswered bool            // the proxy answered initialize itself
	enc          lsp.Encoding
	caps         lsp.ClientCapabilities
	folders      []lsp.WorkspaceFolder
	docs         map[string]*proxyDoc
	rules        map[string]json.RawMessage // troth/rules params by root URI
	options      json.RawMessage            // troth/configure params
	shutdown     bool
	wasThere     bool // see startUnasked
}

// RunProxy relays between the editor and Troth until the editor exits or
// closes its input. It returns the exit code LSP asks for: 0 after shutdown,
// 1 otherwise.
func RunProxy(ctx context.Context, in io.Reader, out io.Writer, cfg ProxyConfig) int {
	if cfg.Retry <= 0 {
		cfg.Retry = time.Second
	}
	if cfg.WritesWithin <= 0 {
		cfg.WritesWithin = writesWithin
	}
	p := &proxy{cfg: cfg, editor: lsp.NewWriter(out), pending: map[string]string{}, ownIDs: map[string]bool{},
		enc: lsp.UTF16, docs: map[string]*proxyDoc{}, rules: map[string]json.RawMessage{}}
	fromEditor := newMailbox()
	go readInto(in, fromEditor)
	defer fromEditor.close()
	defer p.disconnect()

	retry := time.NewTimer(0)
	defer retry.Stop()
	willRetry := true
	for {
		var srvSignal chan struct{}
		switch {
		case p.conn != nil:
			srvSignal = p.fromSrv.signal
		case !willRetry && !p.shutdown:
			// Here alone, however the connection was lost: by a failed read, a
			// failed write or a handover that broke off.
			retry.Reset(p.cfg.Retry)
			willRetry = true
		}
		select {
		case <-ctx.Done():
			return 1
		case <-fromEditor.signal:
			items, err := fromEditor.take()
			for _, item := range items {
				if exit := p.fromEditor(item); exit {
					if p.shutdown {
						return 0
					}
					return 1
				}
			}
			if err != nil {
				return 1 // the editor closed its side
			}
		case <-srvSignal:
			items, err := p.fromSrv.take()
			for _, item := range items {
				p.fromServer(item)
			}
			if err != nil {
				p.lost()
			}
		case <-retry.C:
			willRetry = false
			if p.conn == nil && !p.shutdown {
				p.connect()
				p.startUnasked()
			}
		}
	}
}

func (p *proxy) ownID() (string, json.RawMessage) {
	p.nextID++
	id := fmt.Sprintf("%s%d", proxyPrefix, p.nextID)
	raw, _ := json.Marshal(id)
	return id, raw
}

func (p *proxy) toServer(raw []byte) {
	if p.conn != nil {
		if p.server.WriteRaw(raw) != nil {
			p.lost()
		}
	}
}

// fromEditor handles one message from the editor and reports an exit.
func (p *proxy) fromEditor(in inbound) bool {
	msg := in.msg
	if msg.IsResponse() {
		id := lsp.IDString(msg.ID)
		if p.ownIDs[id] {
			delete(p.ownIDs, id)
			return false
		}
		p.toServer(in.raw)
		return false
	}
	switch msg.Method {
	case "initialize":
		var params lsp.InitializeParams
		_ = json.Unmarshal(msg.Params, &params)
		p.initParams, p.caps = msg.Params, params.Capabilities
		p.enc = lsp.ChooseEncoding(params.Capabilities.General.PositionEncodings)
		p.folders = params.WorkspaceFolders
		if len(p.folders) == 0 && params.RootURI != nil && *params.RootURI != "" {
			p.folders = []lsp.WorkspaceFolder{{URI: *params.RootURI}}
		}
		if p.conn != nil {
			p.initID = msg.ID
			p.pending[lsp.IDString(msg.ID)] = msg.Method
			p.toServer(in.raw)
			return false
		}
		p.answerInitialize(msg.ID)
		return false
	case "initialized":
		p.initialized = true
	case "exit":
		p.toServer(in.raw)
		return true
	case "shutdown":
		p.shutdown = true
	case "textDocument/didOpen":
		var params lsp.DidOpenParams
		if json.Unmarshal(msg.Params, &params) == nil {
			d := params.TextDocument
			p.docs[d.URI] = &proxyDoc{lang: d.LanguageID, version: d.Version, text: d.Text}
		}
	case "textDocument/didChange":
		var params lsp.DidChangeParams
		if json.Unmarshal(msg.Params, &params) == nil {
			if d := p.docs[params.TextDocument.URI]; d != nil {
				for _, ch := range params.ContentChanges {
					text, err := lsp.ApplyChange(d.text, ch, p.enc)
					if err != nil {
						delete(p.docs, params.TextDocument.URI)
						break
					}
					d.text = text
				}
				d.version = params.TextDocument.Version
			}
		}
	case "textDocument/didClose":
		var params lsp.DidCloseParams
		if json.Unmarshal(msg.Params, &params) == nil {
			delete(p.docs, params.TextDocument.URI)
		}
	case "workspace/didChangeWorkspaceFolders":
		var params lsp.DidChangeWorkspaceFoldersParams
		if json.Unmarshal(msg.Params, &params) == nil {
			p.changeFolders(params.Event)
		}
	case "troth/rules":
		var params struct {
			RootURI string `json:"rootUri"`
		}
		if json.Unmarshal(msg.Params, &params) == nil {
			p.rules[params.RootURI] = msg.Params
		}
	case "troth/configure":
		p.options = msg.Params
	case StartMethod:
		// The proxy's own: Troth cannot start itself.
		_ = p.editor.Reply(msg.ID, p.start())
		return false
	}
	if p.conn != nil {
		if msg.IsRequest() {
			p.pending[lsp.IDString(msg.ID)] = msg.Method
		}
		p.toServer(in.raw)
	} else if msg.IsRequest() {
		p.answerNotRunning(msg.ID, msg.Method, msg.Params)
	}
	if msg.Method == "troth/configure" {
		p.refresh() // the colours depend on the chosen dialects
	}
	return false
}

func (p *proxy) changeFolders(ev lsp.WorkspaceFoldersChangeEvent) {
	kept := p.folders[:0]
	for _, f := range p.folders {
		removed := false
		for _, r := range ev.Removed {
			removed = removed || r.URI == f.URI
		}
		if !removed {
			kept = append(kept, f)
		}
	}
	p.folders = append(kept, ev.Added...)
}

func notRunning() lsp.LinkStatus {
	return lsp.LinkStatus{State: "not-running", Message: "Troth is not running."}
}

// answerInitialize answers the editor's initialize while Troth is not
// running, with all that Troth itself offers: the proxy answers from the
// text alone until Troth comes (answerNotRunning), and the editor need not
// be told anything new then.
func (p *proxy) answerInitialize(id json.RawMessage) {
	p.selfAnswered, p.initDone = true, true
	var params lsp.InitializeParams
	var opts lsp.Options
	if json.Unmarshal(p.initParams, &params) == nil && len(params.InitializationOptions) > 0 {
		_ = json.Unmarshal(params.InitializationOptions, &opts)
	}
	_ = p.editor.Reply(id, lsp.InitializeResult{
		Capabilities: lsp.Capabilities(p.enc, opts),
		ServerInfo:   lsp.ServerInfo{Name: "troth-proxy", Version: p.cfg.Version},
		Troth:        notRunning(),
	})
}

// answerNotRunning gives a request the answer it gets while Troth is away.
func (p *proxy) answerNotRunning(id json.RawMessage, method string, params json.RawMessage) {
	switch method {
	case "initialize":
		p.answerInitialize(id)
	case "shutdown":
		_ = p.editor.Reply(id, nil)
	case "textDocument/completion":
		_ = p.editor.Reply(id, p.complete(params))
	case "completionItem/resolve":
		_ = p.editor.Reply(id, params)
	case "textDocument/hover", "textDocument/definition":
		_ = p.editor.Reply(id, nil)
	case lsp.TokensMethod:
		_ = p.editor.Reply(id, p.colour(params))
	case lsp.DiagnosticMethod:
		_ = p.editor.Reply(id, lsp.NoDiagnostics())
	case lsp.CodeActionMethod:
		// Asked whenever the cursor moves: no action, and no error to show.
		_ = p.editor.Reply(id, []lsp.CodeAction{})
	case "troth/status":
		_ = p.editor.Reply(id, p.status(params))
	case "troth/explainTarget":
		_ = p.editor.Reply(id, lsp.ExplainResult{StatusResult: p.status(params), Candidates: []lsp.CandidateView{}})
	case "troth/configure":
		_ = p.editor.Reply(id, map[string]any{})
	default:
		_ = p.editor.ReplyError(id, lsp.CodeNotRunning, "Troth is not running.")
	}
}

// start starts the Troth program, unless the proxy is already talking to it.
func (p *proxy) start() StartResult {
	switch {
	case p.conn != nil:
		return StartResult{Started: true}
	case p.cfg.Start == nil:
		return StartResult{Reason: errNotInstalled.Error(), NotInstalled: true}
	}
	if err := p.cfg.Start(); err != nil {
		return StartResult{Reason: err.Error(), NotInstalled: errors.Is(err, errNotInstalled)}
	}
	return StartResult{Started: true}
}

// startUnasked starts Troth for an editor that has just opened, if the user
// lets it. It does so once at most, and never after Troth has been there: the
// user has then quit it.
func (p *proxy) startUnasked() {
	switch {
	case p.conn != nil:
		p.wasThere = true
	case p.initialized && !p.wasThere && p.cfg.StartsUnasked != nil && p.cfg.StartsUnasked():
		p.wasThere = true
		_ = p.start() // if it fails, the editor's own "Start Troth" says why
	}
}

// status says that Troth is not running, and what still applies without it.
func (p *proxy) status(raw json.RawMessage) lsp.StatusResult {
	var params struct {
		TextDocument lsp.TextDocumentIdentifier `json:"textDocument"`
	}
	_ = json.Unmarshal(raw, &params)
	return lsp.StatusResult{State: lsp.StateNotRunning, Reason: "Troth is not running.", Action: "start-troth",
		Dialect: p.settings().DialectViewFor(params.TextDocument.URI)}
}

// complete answers completion from the text the proxy holds: keywords,
// data types and functions, no names.
func (p *proxy) complete(raw json.RawMessage) lsp.CompletionList {
	var params lsp.CompletionParams
	if json.Unmarshal(raw, &params) != nil {
		return lsp.CompletionList{Items: []lsp.CompletionItem{}}
	}
	doc := p.docs[params.TextDocument.URI]
	if doc == nil {
		return lsp.CompletionList{Items: []lsp.CompletionItem{}}
	}
	uri := params.TextDocument.URI
	return lsp.CompletionWithoutNames(doc.lang, uri, doc.text, params.Position, p.enc, p.settings().DialectFor(uri))
}

// colour answers the colouring of a document without Troth: it needs the
// text only, which the proxy holds for the handover.
func (p *proxy) colour(params json.RawMessage) lsp.SemanticTokens {
	var wanted lsp.SemanticTokensParams
	_ = json.Unmarshal(params, &wanted)
	doc := p.docs[wanted.TextDocument.URI]
	if doc == nil {
		return lsp.SemanticTokens{Data: []uint32{}}
	}
	uri := wanted.TextDocument.URI
	return lsp.TokensOf(doc.lang, uri, doc.text, p.enc, p.settings().DialectFor(uri))
}

// settings are the options the editor gave last: with troth/configure, else at
// initialize.
func (p *proxy) settings() lsp.Options {
	raw := p.options
	if raw == nil {
		var params lsp.InitializeParams
		_ = json.Unmarshal(p.initParams, &params)
		raw = params.InitializationOptions
	}
	var opts lsp.Options
	_ = json.Unmarshal(raw, &opts)
	return opts
}

// fromServer relays one message from Troth.
func (p *proxy) fromServer(in inbound) {
	msg := in.msg
	if msg.IsResponse() {
		id := lsp.IDString(msg.ID)
		if p.ownIDs[id] {
			delete(p.ownIDs, id)
			return
		}
		method, ok := p.pending[id]
		if !ok {
			return // an answer to a request of an earlier connection
		}
		delete(p.pending, id)
		if method == "initialize" {
			var result struct {
				Capabilities lsp.ServerCapabilities `json:"capabilities"`
			}
			if json.Unmarshal(msg.Result, &result) == nil && result.Capabilities.PositionEncoding != "" {
				p.enc = lsp.Encoding(result.Capabilities.PositionEncoding)
			}
			p.initDone, p.initID = true, nil
		}
	}
	_ = p.editor.WriteRaw(in.raw)
	if msg.Method == "troth/statusChanged" {
		p.refresh() // an approval, a database read again, a rule file
	}
}

// refresh tells the editor that the colours and warnings of its documents
// may have changed: they depend on the database a file has, and on whether
// Troth runs. Only an editor that asks again on being told is told.
func (p *proxy) refresh() {
	if !p.initialized {
		return // no request may reach the editor before its initialized
	}
	asks := p.caps.Workspace
	for _, list := range []struct {
		method string
		asked  bool
	}{
		{"workspace/semanticTokens/refresh", asks.SemanticTokens.RefreshSupport},
		{"workspace/diagnostic/refresh", asks.Diagnostics.RefreshSupport},
	} {
		if list.asked {
			id, rawID := p.ownID()
			p.ownIDs[lsp.IDString(rawID)] = true
			_ = p.editor.Request(id, list.method, nil)
		}
	}
}

// lost ends the connection to Troth. Requests it had are answered as if Troth
// were not running, and the editor is told.
func (p *proxy) lost() {
	if p.conn == nil {
		return
	}
	p.disconnect()
	for id, method := range p.pending {
		p.answerNotRunning(json.RawMessage(id), method, nil)
	}
	p.pending = map[string]string{}
	if p.initDone {
		_ = p.editor.Notify("troth/statusChanged", map[string]string{"reason": "link", "state": "not-running"})
		p.refresh()
	}
}

func (p *proxy) disconnect() {
	if p.conn != nil {
		p.conn.Close()
		p.fromSrv.close()
		p.conn, p.server, p.fromSrv = nil, nil, nil
	}
}

// connect tries once to reach Troth, and hands over the editor's state. It
// leaves p.conn nil if either failed.
func (p *proxy) connect() {
	conn, err := p.cfg.Dial()
	if err != nil {
		return
	}
	conn = impatient{conn, p.cfg.WritesWithin}
	p.conn, p.server, p.fromSrv = conn, lsp.NewWriter(conn), newMailbox()
	go readInto(conn, p.fromSrv)
	if p.initParams == nil || !p.initDone {
		return // nothing to hand over yet
	}
	if err := p.replay(); err != nil {
		p.disconnect()
		return
	}
	_ = p.editor.Notify("troth/statusChanged", map[string]string{"reason": "link", "state": "running"})
	p.refresh()
}

// replay gives a new connection what the editor has said so far.
func (p *proxy) replay() error {
	params, err := replayParams(p.initParams, p.enc, p.folders)
	if err != nil {
		return err
	}
	id, rawID := p.ownID()
	if err := p.server.Write(lsp.Message{ID: rawID, Method: "initialize", Params: params}); err != nil {
		return err
	}
	result, err := p.await(id)
	if err != nil {
		return err
	}
	var answer struct {
		Capabilities lsp.ServerCapabilities `json:"capabilities"`
	}
	if json.Unmarshal(result, &answer) != nil {
		return fmt.Errorf("link: Troth's initialize answer could not be read")
	}
	if got := answer.Capabilities.PositionEncoding; got != "" && got != string(p.enc) {
		return fmt.Errorf("link: Troth chose another position encoding")
	}
	if p.initialized {
		if err := p.server.Notify("initialized", map[string]any{}); err != nil {
			return err
		}
	}
	if p.options != nil {
		_, rawID := p.ownID()
		p.ownIDs[lsp.IDString(rawID)] = true
		if err := p.server.Write(lsp.Message{ID: rawID, Method: "troth/configure", Params: p.options}); err != nil {
			return err
		}
	}
	for _, params := range p.rules {
		if err := p.server.Write(lsp.Message{Method: "troth/rules", Params: params}); err != nil {
			return err
		}
	}
	for uri, d := range p.docs {
		opened := lsp.DidOpenParams{TextDocument: lsp.TextDocumentItem{URI: uri, LanguageID: d.lang, Version: d.version, Text: d.text}}
		if err := p.server.Notify("textDocument/didOpen", opened); err != nil {
			return err
		}
	}
	return nil
}

// await reads Troth's messages until the answer to id arrives.
func (p *proxy) await(id string) (json.RawMessage, error) {
	deadline := time.After(replayTimeout)
	want, _ := json.Marshal(id)
	for {
		items, err := p.fromSrv.take()
		for _, item := range items {
			if item.msg.IsResponse() && lsp.IDString(item.msg.ID) == string(want) {
				if item.msg.Error != nil {
					return nil, item.msg.Error
				}
				return item.msg.Result, nil
			}
		}
		if err != nil {
			return nil, err
		}
		select {
		case <-p.fromSrv.signal:
		case <-deadline:
			return nil, fmt.Errorf("link: Troth did not answer initialize")
		}
	}
}

// replayParams is the editor's initialize with the encoding already in use
// and the folders open now.
func replayParams(original json.RawMessage, enc lsp.Encoding, folders []lsp.WorkspaceFolder) (json.RawMessage, error) {
	var params map[string]json.RawMessage
	if err := json.Unmarshal(original, &params); err != nil {
		return nil, err
	}
	var caps map[string]json.RawMessage
	if raw, ok := params["capabilities"]; ok {
		_ = json.Unmarshal(raw, &caps)
	}
	if caps == nil {
		caps = map[string]json.RawMessage{}
	}
	var general map[string]json.RawMessage
	if raw, ok := caps["general"]; ok {
		_ = json.Unmarshal(raw, &general)
	}
	if general == nil {
		general = map[string]json.RawMessage{}
	}
	general["positionEncodings"], _ = json.Marshal([]string{string(enc)})
	caps["general"], _ = json.Marshal(general)
	params["capabilities"], _ = json.Marshal(caps)
	if folders == nil {
		folders = []lsp.WorkspaceFolder{}
	}
	params["workspaceFolders"], _ = json.Marshal(folders)
	return json.Marshal(params)
}
