package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"troth/internal/editor/hostsql"
	"troth/internal/editor/scope"
)

// Peer is what the link learned about an editor before LSP began.
type Peer struct {
	Origin Origin
}

// document is one open file. A change makes a new document, so a snapshot
// keeps the text it was taken with. Text is never logged or written anywhere.
type document struct {
	uri     string
	lang    string
	version int
	text    string
}

// root is one workspace folder of the editor.
type root struct {
	uri     string
	id      scope.RootIdentity
	key     string // id.String()
	problem string // why it cannot be placed; empty when id is valid
}

// session is one connected editor.
type session struct {
	srv    *Server
	w      *Writer
	conn   io.Closer
	origin Origin
	ctx    context.Context
	stop   context.CancelFunc
	work   sync.WaitGroup

	mu          sync.Mutex
	initialized bool
	shutdown    bool
	closed      bool
	client      string
	enc         Encoding
	roots       []*root
	docs        map[string]*document
	rules       map[string]*seenRules // by root key
	opts        Options
	builders    []hostsql.Builder
	epoch       uint64 // advances when folders, rules or options change
	inflight    map[string]context.CancelFunc
	cancelled   map[string]bool

	notify chan string
}

// Serve runs one editor's session until the connection ends or the editor
// exits. Its documents and pending requests are dropped when it returns.
func (s *Server) Serve(conn io.ReadWriteCloser, peer Peer) error {
	ctx, stop := context.WithCancel(context.Background())
	sess := &session{srv: s, w: NewWriter(conn), conn: conn, origin: peer.Origin, ctx: ctx, stop: stop,
		enc: UTF16, docs: map[string]*document{}, rules: map[string]*seenRules{},
		inflight: map[string]context.CancelFunc{}, cancelled: map[string]bool{}, notify: make(chan string, 1)}
	s.mu.Lock()
	if s.closed || len(s.sessions) >= maxSessions {
		s.mu.Unlock()
		conn.Close()
		return errors.New("lsp: the server takes no more editors")
	}
	s.sessions[sess] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.sessions, sess)
		s.mu.Unlock()
		sess.close()
		s.editorsChanged()
	}()
	go sess.notifier()

	r := NewReader(conn)
	for {
		msg, _, err := r.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if sess.handle(msg) {
			return nil
		}
	}
}

// close ends the session: requests in progress are cancelled and waited for,
// and every document is forgotten.
func (sess *session) close() {
	sess.mu.Lock()
	if sess.closed {
		sess.mu.Unlock()
		return
	}
	sess.closed = true
	sess.mu.Unlock()
	sess.stop()
	sess.conn.Close()
	sess.work.Wait()
	sess.mu.Lock()
	sess.docs = map[string]*document{}
	sess.rules = map[string]*seenRules{}
	sess.mu.Unlock()
}

func (sess *session) cancelInflight() {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	for _, cancel := range sess.inflight {
		cancel()
	}
}

// notifyStatus tells the editor, soon and at most a few times a second, that
// it should ask for the status again.
func (sess *session) notifyStatus(reason string) {
	select {
	case sess.notify <- reason:
	default:
	}
}

func (sess *session) notifier() {
	for {
		select {
		case <-sess.ctx.Done():
			return
		case reason := <-sess.notify:
			sess.mu.Lock()
			ready := sess.initialized && !sess.shutdown
			sess.mu.Unlock()
			if ready {
				_ = sess.w.Notify("troth/statusChanged", map[string]string{"reason": reason})
			}
			select {
			case <-sess.ctx.Done():
				return
			case <-time.After(150 * time.Millisecond):
			}
		}
	}
}

// handle deals with one message and reports whether the session ends.
func (sess *session) handle(msg Message) bool {
	if msg.IsResponse() || (msg.Method == "" && len(msg.ID) == 0) {
		return false // Troth sends no requests that need an answer
	}
	sess.mu.Lock()
	initialized, shutdown := sess.initialized, sess.shutdown
	sess.mu.Unlock()

	switch msg.Method {
	case "initialize":
		if initialized {
			_ = sess.w.ReplyError(msg.ID, CodeInvalidRequest, "initialize was already received")
			return false
		}
		sess.initialize(msg)
		return false
	case "exit":
		return true
	}
	if !initialized {
		if msg.IsRequest() {
			_ = sess.w.ReplyError(msg.ID, CodeNotInitialized, "initialize first")
		}
		return false
	}
	if shutdown && msg.IsRequest() {
		_ = sess.w.ReplyError(msg.ID, CodeInvalidRequest, "the server is shutting down")
		return false
	}

	switch msg.Method {
	case "initialized", "workspace/didChangeConfiguration", "textDocument/didSave":
	case "shutdown":
		sess.mu.Lock()
		sess.shutdown = true
		sess.mu.Unlock()
		sess.cancelInflight()
		_ = sess.w.Reply(msg.ID, nil)
	case "$/cancelRequest":
		var p CancelParams
		if json.Unmarshal(msg.Params, &p) == nil {
			id := IDString(p.ID)
			sess.mu.Lock()
			if cancel, ok := sess.inflight[id]; ok {
				sess.cancelled[id] = true
				cancel()
			}
			sess.mu.Unlock()
		}
	case "textDocument/didOpen":
		var p DidOpenParams
		if json.Unmarshal(msg.Params, &p) == nil && p.TextDocument.URI != "" {
			sess.mu.Lock()
			delete(sess.docs, p.TextDocument.URI)
			// Beyond the limits the document is not kept: its requests get
			// no answers, as for a document that was never opened.
			if len(sess.docs) < maxDocs && sess.docBytes()+len(p.TextDocument.Text) <= maxDocBytes {
				sess.docs[p.TextDocument.URI] = &document{uri: p.TextDocument.URI, lang: p.TextDocument.LanguageID,
					version: p.TextDocument.Version, text: p.TextDocument.Text}
			}
			sess.mu.Unlock()
		}
	case "textDocument/didChange":
		sess.didChange(msg)
	case "textDocument/didClose":
		var p DidCloseParams
		if json.Unmarshal(msg.Params, &p) == nil {
			sess.mu.Lock()
			delete(sess.docs, p.TextDocument.URI)
			sess.mu.Unlock()
		}
	case "workspace/didChangeWorkspaceFolders":
		var p DidChangeWorkspaceFoldersParams
		if json.Unmarshal(msg.Params, &p) == nil {
			sess.changeFolders(p.Event)
		}
	case "troth/rules":
		sess.didSendRules(msg)
	case "troth/configure":
		var opts Options
		if err := json.Unmarshal(msg.Params, &opts); err != nil {
			_ = sess.w.ReplyError(msg.ID, CodeInvalidParams, "the options could not be read")
			return false
		}
		sess.configure(opts)
		_ = sess.w.Reply(msg.ID, map[string]any{})
	default:
		if handler, ok := requestHandlers[msg.Method]; ok && msg.IsRequest() {
			sess.spawn(msg, handler)
		} else if msg.IsRequest() {
			_ = sess.w.ReplyError(msg.ID, CodeMethodNotFound, "Troth does not offer "+msg.Method)
		}
	}
	return false
}

func (sess *session) initialize(msg Message) {
	var p InitializeParams
	if err := json.Unmarshal(msg.Params, &p); err != nil {
		_ = sess.w.ReplyError(msg.ID, CodeInvalidParams, "the initialize parameters could not be read")
		return
	}
	var opts Options
	if len(p.InitializationOptions) > 0 && string(p.InitializationOptions) != "null" {
		if err := json.Unmarshal(p.InitializationOptions, &opts); err != nil {
			_ = sess.w.ReplyError(msg.ID, CodeInvalidParams, "the initialization options could not be read")
			return
		}
	}
	folders := p.WorkspaceFolders
	if len(folders) == 0 && p.RootURI != nil && *p.RootURI != "" {
		folders = []WorkspaceFolder{{URI: *p.RootURI}}
	}
	enc := ChooseEncoding(p.Capabilities.General.PositionEncodings)
	sess.mu.Lock()
	sess.initialized = true
	sess.enc = enc
	if p.ClientInfo != nil {
		sess.client = strings.TrimSpace(p.ClientInfo.Name)
		if len(sess.client) > 80 {
			sess.client = sess.client[:80]
		}
	}
	for _, f := range folders {
		sess.roots = append(sess.roots, sess.newRoot(f.URI))
	}
	sess.setOptionsLocked(opts)
	sess.mu.Unlock()
	sess.srv.editorsChanged()

	_ = sess.w.Reply(msg.ID, InitializeResult{
		Capabilities: Capabilities(enc, opts),
		ServerInfo:   ServerInfo{Name: "troth", Version: sess.srv.cfg.Version},
		Troth:        LinkStatus{State: "running", Message: "Troth is running."},
	})
}

// Capabilities are what Troth offers an editor. The proxy offers the same
// while Troth is not running, and answers with what the text alone allows,
// so nothing has to be added when Troth comes.
func Capabilities(enc Encoding, opts Options) ServerCapabilities {
	triggers := []string{"."}
	if opts.SpaceTrigger {
		triggers = append(triggers, " ")
	}
	caps := ServerCapabilities{
		PositionEncoding:       string(enc),
		TextDocumentSync:       TextDocumentSyncOptions{OpenClose: true, Change: 2},
		CompletionProvider:     &CompletionOptions{TriggerCharacters: triggers, ResolveProvider: true},
		HoverProvider:          true,
		DefinitionProvider:     true,
		SemanticTokensProvider: TokensOptions(),
		DiagnosticProvider:     &DiagnosticOptions{Identifier: "troth"},
		CodeActionProvider:     &CodeActionOptions{CodeActionKinds: []string{kindRewrite}},
	}
	caps.Workspace = &struct {
		WorkspaceFolders struct {
			Supported           bool `json:"supported"`
			ChangeNotifications bool `json:"changeNotifications"`
		} `json:"workspaceFolders"`
	}{}
	caps.Workspace.WorkspaceFolders.Supported = true
	caps.Workspace.WorkspaceFolders.ChangeNotifications = true
	return caps
}

func (sess *session) newRoot(uri string) *root {
	id, problem := placeOf(uri, sess.origin, sess.srv.cfg.DrivePaths)
	r := &root{uri: uri, problem: problem}
	if problem == "" {
		r.id, r.key = id, id.String()
	}
	return r
}

// openRoots returns the editor's name and the folders it has open.
func (sess *session) openRoots() (client string, roots []string) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	client = sess.client
	if client == "" {
		client = "An editor"
	}
	for _, r := range sess.roots {
		if r.key != "" {
			roots = append(roots, r.key)
		}
	}
	return client, roots
}

func (sess *session) changeFolders(ev WorkspaceFoldersChangeEvent) {
	defer sess.srv.editorsChanged() // after the lock is given back
	sess.mu.Lock()
	defer sess.mu.Unlock()
	kept := sess.roots[:0]
	for _, r := range sess.roots {
		removed := false
		for _, f := range ev.Removed {
			removed = removed || f.URI == r.uri
		}
		if !removed {
			kept = append(kept, r)
		}
	}
	sess.roots = kept
	for _, f := range ev.Added {
		sess.roots = append(sess.roots, sess.newRoot(f.URI))
	}
	sess.epoch++
}

func (sess *session) didChange(msg Message) {
	var p DidChangeParams
	if json.Unmarshal(msg.Params, &p) != nil {
		return
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	doc := sess.docs[p.TextDocument.URI]
	if doc == nil {
		return
	}
	text := doc.text
	room := maxDocBytes - (sess.docBytes() - len(doc.text))
	for _, ch := range p.ContentChanges {
		var err error
		if text, err = ApplyChange(text, ch, sess.enc); err != nil || len(text) > min(room, maxMessage) {
			// The editor and Troth no longer agree on the text, or it grew
			// past what Troth holds for an editor: forget it rather than
			// complete in a wrong one.
			delete(sess.docs, p.TextDocument.URI)
			return
		}
	}
	sess.docs[p.TextDocument.URI] = &document{uri: doc.uri, lang: doc.lang, version: p.TextDocument.Version, text: text}
}

// rulesParams is troth/rules: the saved content of <root>/.troth/scope.toml,
// or null when there is no such file.
type rulesParams struct {
	RootURI string  `json:"rootUri"`
	Text    *string `json:"text"`
}

const maxRulesFile = 256 << 10

func (sess *session) didSendRules(msg Message) {
	var p rulesParams
	if json.Unmarshal(msg.Params, &p) != nil {
		return
	}
	sess.mu.Lock()
	var target *root
	for _, r := range sess.roots {
		if r.uri == p.RootURI && r.problem == "" {
			target = r
		}
	}
	sess.mu.Unlock()
	if target == nil {
		return
	}
	seen := readRules(p.Text)
	sess.mu.Lock()
	sess.rules[target.key] = seen
	sess.epoch++
	sess.mu.Unlock()
	sess.srv.sawRules(target.key, seen)
	sess.notifyStatus("rules")
}

// readRules reads a rule file as an editor sent it; nil is no file.
func readRules(text *string) *seenRules {
	seen := &seenRules{}
	switch {
	case text == nil:
		seen.missing = true
		seen.print = scope.Fingerprint(nil)
	case len(*text) > maxRulesFile:
		seen.problem = "The rule file is too large."
	default:
		rules, err := scope.Parse([]byte(*text))
		if err != nil {
			seen.problem = err.Error()
		} else {
			seen.rules, seen.print = rules, scope.Fingerprint(rules)
		}
	}
	return seen
}

func (sess *session) configure(opts Options) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	sess.setOptionsLocked(opts)
	sess.epoch++
}

func (sess *session) setOptionsLocked(opts Options) {
	sess.opts = opts
	sess.builders = nil
	for _, b := range opts.Builders {
		kind, ok := builderKinds[b.Kind]
		if !ok || b.Method == "" || b.Argument < 0 {
			continue
		}
		sess.builders = append(sess.builders, hostsql.Builder{Method: b.Method, SQLArgument: b.Argument, Kind: kind})
	}
}

var builderKinds = map[string]hostsql.BuilderKind{
	"table": hostsql.BuilderTable, "columns": hostsql.BuilderColumns,
	"condition": hostsql.BuilderCondition, "raw": hostsql.BuilderRaw,
}

// snapshot is what a request works with, taken when it arrives.
type snapshot struct {
	uri      string
	doc      *document // nil when the document is not open
	epoch    uint64
	revision uint64
	roots    []*root
	rules    map[string]*seenRules
	opts     Options
	builders []hostsql.Builder
	enc      Encoding
	client   string
}

func (sess *session) snapshot(uri string) snapshot {
	revision := sess.srv.grantRevision()
	sess.mu.Lock()
	defer sess.mu.Unlock()
	snap := snapshot{uri: uri, doc: sess.docs[uri], epoch: sess.epoch, revision: revision,
		roots: append([]*root(nil), sess.roots...), rules: map[string]*seenRules{}, opts: sess.opts,
		builders: append([]hostsql.Builder(nil), sess.builders...), enc: sess.enc, client: sess.client}
	for k, v := range sess.rules {
		snap.rules[k] = v
	}
	return snap
}

// current reports whether the document, the folders, the rules and every
// grant are still as they were when snap was taken.
func (sess *session) current(snap snapshot) bool {
	if sess.srv.grantRevision() != snap.revision {
		return false
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.closed || sess.epoch != snap.epoch {
		return false
	}
	if snap.doc == nil {
		return true
	}
	doc := sess.docs[snap.uri]
	return doc != nil && doc.version == snap.doc.version && doc.text == snap.doc.text
}

// handler works out the answer to a request from its snapshot.
type handler func(sess *session, ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError)

var requestHandlers map[string]handler

func init() {
	requestHandlers = map[string]handler{
		"textDocument/completion": (*session).completion,
		"completionItem/resolve":  (*session).resolveItem,
		"textDocument/hover":      (*session).hover,
		"textDocument/definition": (*session).definition,
		DiagnosticMethod:          (*session).diagnostic,
		TokensMethod:              (*session).semanticTokens,
		CodeActionMethod:          (*session).codeAction,
		"troth/status":            (*session).status,
		"troth/explainTarget":     (*session).explainTarget,
		"troth/requestBinding":    (*session).requestBinding,
		"troth/disconnectFolder":  (*session).disconnectFolder,
		"troth/choices":           (*session).choices,
		"troth/choose":            (*session).choose,
		"troth/shareRule":         (*session).shareRule,
		"troth/objectText":        (*session).objectText,
		"troth/openInTroth":       (*session).openInTroth,
		"troth/previewStatement":  (*session).previewStatement,
	}
}

// spawn answers a request in the background. Its snapshot is taken now, so a
// change that arrives meanwhile is not mixed into it.
// docBytes is the text of every open document together. Called with sess.mu.
func (sess *session) docBytes() int {
	n := 0
	for _, d := range sess.docs {
		n += len(d.text)
	}
	return n
}

func (sess *session) spawn(msg Message, h handler) {
	var doc struct {
		TextDocument TextDocumentIdentifier `json:"textDocument"`
	}
	_ = json.Unmarshal(msg.Params, &doc)
	snap := sess.snapshot(doc.TextDocument.URI)
	id := IDString(msg.ID)
	ctx, cancel := context.WithCancel(sess.ctx)
	sess.mu.Lock()
	if sess.closed {
		sess.mu.Unlock()
		cancel()
		return
	}
	if _, ok := sess.inflight[id]; ok {
		// A second request under the same id would take the first one's
		// cancel handle; the editor reuses ids only by mistake.
		sess.mu.Unlock()
		cancel()
		_ = sess.w.ReplyError(msg.ID, CodeInvalidRequest, "a request with this id is still being answered")
		return
	}
	if len(sess.inflight) >= maxInflight {
		sess.mu.Unlock()
		cancel()
		_ = sess.w.ReplyError(msg.ID, CodeRequestFailed, fmt.Sprintf("Troth is answering %d requests of this editor already; ask again when one has an answer.", maxInflight))
		return
	}
	sess.inflight[id] = cancel
	sess.work.Add(1)
	sess.mu.Unlock()
	go func() {
		defer sess.work.Done()
		result, rerr := sess.run(h, ctx, snap, msg)
		sess.mu.Lock()
		delete(sess.inflight, id)
		wasCancelled := sess.cancelled[id]
		delete(sess.cancelled, id)
		sess.mu.Unlock()
		cancel()
		switch {
		case wasCancelled:
			_ = sess.w.ReplyError(msg.ID, CodeRequestCancelled, "cancelled")
		case rerr != nil:
			_ = sess.w.ReplyError(msg.ID, rerr.Code, rerr.Message)
		default:
			_ = sess.w.Reply(msg.ID, result)
		}
	}()
}

// run calls a handler. A panic in one is answered as an internal error and
// logged, rather than ending the whole program with every editor and window.
func (sess *session) run(h handler, ctx context.Context, snap snapshot, msg Message) (result any, rerr *ResponseError) {
	defer func() {
		if p := recover(); p != nil {
			if log := sess.srv.cfg.Log; log != nil {
				log.Error("An editor request failed.", "method", msg.Method, "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			}
			result, rerr = nil, &ResponseError{Code: CodeInternalError, Message: "Troth failed to answer this request; the log says why."}
		}
	}()
	return h(sess, ctx, snap, msg.Params)
}

// beforeAnswer lets a test hold an answer between working it out and
// checking it.
func (sess *session) beforeAnswer(method string) {
	if hook := sess.srv.testBeforeAnswer; hook != nil {
		hook(method)
	}
}
