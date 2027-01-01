package lsp

import (
	"context"
	"encoding/json"
	"strings"

	"troth/internal/api"
	"troth/internal/complete"
	"troth/internal/editor/scope"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// TargetView names a bound target for the editor's status bar.
type TargetView struct {
	Profile      m.ProfileID    `json:"profile"`
	Database     m.DatabaseID   `json:"database"`
	Connection   string         `json:"connection,omitempty"`
	DatabaseName string         `json:"databaseName,omitempty"`
	ReadOnly     bool           `json:"readOnly"`
	Also         []m.DatabaseID `json:"also"`
}

// CatalogView says how current the names are.
type CatalogView struct {
	Freshness string   `json:"freshness"` // current | stale | partial | not-read
	Notes     []string `json:"notes"`
}

// StatusResult is the answer to troth/status.
type StatusResult struct {
	State     State        `json:"state"`
	Reason    string       `json:"reason"`
	Action    string       `json:"action"` // what the editor should offer; see README
	Root      string       `json:"root,omitempty"`
	RootLabel string       `json:"rootLabel,omitempty"`
	File      string       `json:"file,omitempty"`
	Language  string       `json:"language,omitempty"` // sql, or the program's: php, java, kotlin, csharp, javascript, typescript, python, go
	Target    *TargetView  `json:"target,omitempty"`
	Catalog   *CatalogView `json:"catalog,omitempty"`
	Request   string       `json:"request,omitempty"` // the pending request, in StatePending
	// Dialect is what the user chose for a file that no database gives names.
	Dialect *DialectView `json:"dialect,omitempty"`
}

var actions = map[State]string{
	StateBound: "none", StateUnsupported: "none", StateUnmapped: "connect-workspace", StateNoRoot: "none",
	StateUnbound: "bind-folder", StatePending: "wait", StateRulesUnknown: "send-rules", StateRulesInvalid: "fix-rules",
	StateSuspended: "review-in-troth", StateUnboundAlias: "bind-alias-in-troth", StateNoTarget: "bind-folder",
	StateUnavailable: "open-troth",
}

// statusParams are those of troth/status and troth/explainTarget: a document,
// or one of the editor's workspace folders.
type statusParams struct {
	RootURI string `json:"rootUri,omitempty"`
}

// statusAsked is the status of the folder that the parameters name, or else
// of the snapshot's document.
func (sess *session) statusAsked(snap snapshot, params json.RawMessage) (StatusResult, binding, api.EditorCatalogInfo) {
	var p statusParams
	if json.Unmarshal(params, &p) == nil && p.RootURI != "" {
		return sess.statusOfFolder(snap, p.RootURI)
	}
	return sess.statusOf(snap)
}

func (sess *session) statusOf(snap snapshot) (StatusResult, binding, api.EditorCatalogInfo) {
	var res StatusResult
	if snap.doc == nil {
		res.State, res.Reason, res.Action = StateUnsupported, "Troth has not been sent this document.", "none"
		return res, binding{}, api.EditorCatalogInfo{}
	}
	switch languageOf(snap.doc) {
	case langSQL:
		res.Language = "sql"
	case langHost:
		res.Language = hostOf(snap.doc).ID
	}
	b := sess.bind(snap, snap.uri)
	if res.Language == "" && b.bound() {
		b.state, b.reason = StateUnsupported, whatTrothReads
	}
	info := sess.describeBinding(&res, &b)
	if res.State != StateBound {
		res.Dialect = snap.opts.DialectViewFor(snap.uri)
	}
	return res, b, info
}

// statusOfFolder is the status of a whole workspace folder: what its files
// get where no rule and no choice of their own says otherwise.
func (sess *session) statusOfFolder(snap snapshot, rootURI string) (StatusResult, binding, api.EditorCatalogInfo) {
	var res StatusResult
	r, _ := sess.rootOf(snap, bindingParams{RootURI: rootURI})
	switch {
	case r == nil:
		res.State, res.Reason = StateNoRoot, "This is none of the editor's workspace folders."
	case r.problem != "":
		res.State, res.Reason = StateUnmapped, r.problem
	}
	if res.State != "" {
		res.Action = actions[res.State]
		return res, binding{}, api.EditorCatalogInfo{}
	}
	b := sess.approved(snap, r)
	if b.state == StateNoTarget {
		b.resolveFolder(scope.WholeRoot)
	}
	info := sess.describeBinding(&res, &b)
	if res.State != StateBound {
		res.Dialect = snap.opts.DialectViewFor(rootURI)
	}
	return res, b, info
}

// describeBinding fills in the state of a binding, its database and how
// current the names are.
func (sess *session) describeBinding(res *StatusResult, b *binding) api.EditorCatalogInfo {
	var info api.EditorCatalogInfo
	var catalog complete.Catalog
	if b.bound() {
		catalog, info = sess.catalogFor(b)
	}
	res.State, res.Reason, res.Action = b.state, b.reason, actions[b.state]
	if b.root != nil {
		res.Root, res.RootLabel, res.File = b.root.key, rootLabel(b.root.id), b.file
		if b.state == StatePending {
			res.Request = string(sess.srv.pendingFor(b.root.key))
		}
	}
	if b.state == StateBound || b.state == StateUnavailable && !info.Missing && info.Connection != "" {
		res.Target = &TargetView{Profile: b.target.Profile, Database: b.target.Database, Connection: info.Connection,
			DatabaseName: info.DatabaseName, ReadOnly: info.ReadOnly, Also: b.target.Also}
		if res.Target.Also == nil {
			res.Target.Also = []m.DatabaseID{}
		}
	}
	if b.state == StateBound {
		res.Catalog = catalogView(catalog)
	}
	return info
}

func catalogView(catalog complete.Catalog) *CatalogView {
	v := &CatalogView{Freshness: "current", Notes: []string{}}
	for _, db := range catalog.Databases {
		var fresh string
		switch {
		case db.Refused != "":
			v.Notes = append(v.Notes, db.Name+": "+db.Refused)
			continue
		case db.Names == nil:
			fresh = "not-read"
			v.Notes = append(v.Notes, "The names in "+db.Name+" are not read yet.")
		case db.Old != "":
			fresh = "stale"
			v.Notes = append(v.Notes, db.Old)
		case db.OnlyVisible:
			fresh = "partial"
			v.Notes = append(v.Notes, "Only what the login can see of "+db.Name+".")
		}
		if db.Own && fresh != "" {
			v.Freshness = fresh
		} else if fresh != "" && v.Freshness == "current" {
			v.Freshness = fresh
		}
	}
	return v
}

func (sess *session) status(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	res, b, info := sess.statusAsked(snap, params)
	sess.beforeAnswer("troth/status")
	if !sess.current(snap) || (b.bound() && !sess.stillTrue(b.target, info.Generations)) {
		return nil, &ResponseError{Code: CodeContentModified, Message: "changed while the status was worked out; ask again"}
	}
	return res, nil
}

// CandidateView is one thing that matched the file, for troth/explainTarget.
type CandidateView struct {
	Source  string      `json:"source"`
	Alias   string      `json:"alias,omitempty"`
	Pattern string      `json:"pattern,omitempty"`
	Line    int         `json:"line,omitempty"`
	Won     bool        `json:"won"`
	Reason  string      `json:"reason"`
	Target  *TargetView `json:"target,omitempty"` // what the alias is bound to, if it is
}

// ExplainResult is the answer to troth/explainTarget.
type ExplainResult struct {
	StatusResult
	Candidates []CandidateView `json:"candidates"`
	Rules      *RulesView      `json:"rules,omitempty"`
}

type RulesView struct {
	Fingerprint string   `json:"fingerprint"`
	Reviewed    bool     `json:"reviewed"`
	Missing     bool     `json:"missing"` // the folder has no rule file
	Problem     string   `json:"problem,omitempty"`
	Aliases     []string `json:"aliases"` // touched by a change not yet reviewed
	Paths       []string `json:"paths"`
}

func (sess *session) explainTarget(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	res, b, info := sess.statusAsked(snap, params)
	out := ExplainResult{StatusResult: res, Candidates: []CandidateView{}}
	if b.rules != nil && b.grant != nil {
		rv := &RulesView{Fingerprint: b.rules.print, Reviewed: b.rules.problem == "" && b.rules.print == b.grant.print,
			Missing: b.rules.missing, Problem: b.rules.problem, Aliases: []string{}, Paths: []string{}}
		sess.srv.mu.Lock()
		if g := sess.srv.grants[b.grant.root]; g != nil && !rv.Reviewed {
			if change := sess.srv.changeOfLocked(g); change != nil {
				rv.Aliases, rv.Paths = change.Aliases, change.Paths
			}
		}
		sess.srv.mu.Unlock()
		out.Rules = rv
	}
	candidates := b.result.Candidates
	if b.grant == nil && b.root != nil {
		// Not approved yet: the rule file still says which rule would bind the
		// file, though no alias has a target.
		if rules := snap.rules[b.root.key]; rules != nil {
			out.Rules = &RulesView{Fingerprint: rules.print, Missing: rules.missing, Problem: rules.problem, Aliases: []string{}, Paths: []string{}}
			if rules.problem == "" {
				candidates = scope.Resolve(b.file, rules.rules, scope.Local{}, map[string]scope.Binding{}).Candidates
			}
		}
	}
	for _, c := range candidates {
		cv := CandidateView{Source: c.Source.String(), Alias: displayAlias(c.Alias), Pattern: c.Pattern, Line: c.Line, Won: c.Won, Reason: c.Reason}
		if b.grant != nil {
			t, ok := b.grant.aliases[c.Alias]
			switch {
			case c.Alias == defaultAlias:
				t, ok = b.grant.target, true
			case strings.HasPrefix(c.Alias, overrideAlias):
				t, ok = b.grant.overrides[strings.TrimPrefix(c.Alias, overrideAlias)]
			case strings.HasPrefix(c.Alias, folderAlias):
				t, ok = b.grant.folders[strings.TrimPrefix(c.Alias, folderAlias)]
			}
			if ok {
				info := sess.srv.cfg.Catalogs.EditorInfo(t)
				cv.Target = &TargetView{Profile: t.Profile, Database: t.Database, Connection: info.Connection,
					DatabaseName: info.DatabaseName, ReadOnly: info.ReadOnly, Also: t.Also}
			}
		}
		out.Candidates = append(out.Candidates, cv)
	}
	sess.beforeAnswer("troth/explainTarget")
	if !sess.current(snap) || (b.bound() && !sess.stillTrue(b.target, info.Generations)) {
		return nil, &ResponseError{Code: CodeContentModified, Message: "changed while the explanation was worked out; ask again"}
	}
	return out, nil
}

type bindingParams struct {
	TextDocument *TextDocumentIdentifier `json:"textDocument,omitempty"`
	RootURI      string                  `json:"rootUri,omitempty"`
	// Paths are for requestBinding only.
	Paths []PathParam `json:"paths,omitempty"`
}

type bindingResult struct {
	State   State  `json:"state"`
	Reason  string `json:"reason"`
	Request string `json:"request,omitempty"`
	Root    string `json:"root,omitempty"`
}

// rootOf finds the workspace folder a request names: by its URI, or as the
// folder of a document. For a document it also gives the root-relative file.
func (sess *session) rootOf(snap snapshot, p bindingParams) (*root, string) {
	switch {
	case p.RootURI != "":
		want := sess.newRoot(p.RootURI)
		for _, candidate := range snap.roots {
			if candidate.uri == p.RootURI || (want.problem == "" && candidate.problem == "" && candidate.key == want.key) {
				return candidate, ""
			}
		}
	case p.TextDocument != nil:
		b := sess.bind(snap, p.TextDocument.URI)
		return b.root, b.file
	}
	return nil, ""
}

// requestBinding asks Troth to approve a root (rootUri) or to give some files
// and folders a target of their own (paths, or textDocument for one file).
// Only the user answers, in Troth; this request never approves anything.
func (sess *session) requestBinding(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	var p bindingParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "the parameters could not be read"}
	}
	var r *root
	var paths []api.EditorPath
	if p.RootURI != "" {
		r, _ = sess.rootOf(snap, p)
	} else {
		if p.TextDocument != nil {
			p.Paths = []PathParam{{URI: p.TextDocument.URI}}
		}
		var at placed
		if at, paths = sess.placeAll(snap, p.Paths); at.root == nil {
			return bindingResult{State: at.state, Reason: at.reason}, nil
		} else {
			r = at.root
		}
	}
	if r == nil {
		return bindingResult{State: StateNoRoot, Reason: "Name one of the editor's workspace folders, or a file in one."}, nil
	}
	if r.problem != "" {
		return bindingResult{State: StateUnmapped, Reason: r.problem}, nil
	}
	granted := sess.srv.grantFor(r.key) != nil
	if granted && len(paths) == 0 {
		return bindingResult{State: StateBound, Reason: "This folder is approved in Troth.", Root: r.key}, nil
	}
	id := sess.srv.ask(r.id, snap.client, paths)
	if id == "" {
		return bindingResult{State: StateUnbound, Reason: "Troth could not take the request.", Root: r.key}, nil
	}
	// The user asked for this in the editor: Troth comes forward and shows
	// where to approve it. Completion in an unbound folder also files a
	// request (completion.go), and stays quiet.
	sess.srv.open(api.EditorOpen{Kind: api.EditorOpenRequest, Root: r.key, Client: snap.client})
	reason := "Approve this folder in Troth."
	if len(paths) > 0 {
		reason = "Choose a database for " + pathWords(paths) + " in Troth."
		if !granted {
			reason += " Approving it also approves the folder."
		}
	}
	return bindingResult{State: StatePending, Reason: reason, Request: string(id), Root: r.key}, nil
}

// disconnectFolder ends the folder's grant and its waiting requests. Taking
// access away needs no approval, so the editor may do it; it can name only
// one of its own workspace folders, or a file in one.
func (sess *session) disconnectFolder(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	var p bindingParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "the parameters could not be read"}
	}
	r, _ := sess.rootOf(snap, p)
	if r == nil {
		return bindingResult{State: StateNoRoot, Reason: "Name one of the editor's workspace folders, or a file in one."}, nil
	}
	if r.problem != "" {
		return bindingResult{State: StateUnmapped, Reason: r.problem}, nil
	}
	ended, err := sess.srv.disconnect(r.key)
	if err != nil {
		return nil, &ResponseError{Code: CodeRefused, Message: err.Error()}
	}
	reason := "This folder was not approved in Troth."
	if ended {
		reason = "Troth no longer gives names to this folder."
	}
	return bindingResult{State: StateUnbound, Reason: reason, Root: r.key}, nil
}

type previewParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Range        *Range                 `json:"range,omitempty"`
	Position     *Position              `json:"position,omitempty"`
	Show         bool                   `json:"show,omitempty"` // also show it in Troth's window
}

// PreviewResult is the statement that would be shown. Nothing is run: editors
// cannot run statements in this version (design §10.2).
type PreviewResult struct {
	Text     string      `json:"text"`
	URI      string      `json:"uri"`
	Range    *Range      `json:"range,omitempty"` // where the text is, when it maps to one place
	File     string      `json:"file,omitempty"`
	Target   *TargetView `json:"target,omitempty"`
	Rule     string      `json:"rule,omitempty"`
	Complete bool        `json:"complete"`
	Runnable bool        `json:"runnable"`
	Reasons  []string    `json:"reasons"`
	Shown    bool        `json:"shown"`
}

func (sess *session) previewStatement(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	var p previewParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "the parameters could not be read"}
	}
	if snap.doc == nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "Troth has not been sent this document."}
	}
	status, b, info := sess.statusOf(snap)
	if !b.bound() {
		return nil, &ResponseError{Code: CodeRefused, Message: status.Reason}
	}
	res := PreviewResult{URI: snap.uri, File: b.file, Target: status.Target, Rule: b.reason, Reasons: []string{}}
	text := snap.doc.text
	var from, to int
	switch {
	case p.Range != nil:
		from, to = Offset(text, p.Range.Start, snap.enc), Offset(text, p.Range.End, snap.enc)
	case p.Position != nil:
		from = Offset(text, *p.Position, snap.enc)
		to = from
	default:
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "Give a position or a selection."}
	}
	if to < from {
		from, to = to, from
	}
	switch languageOf(snap.doc) {
	case langSQL:
		if from == to {
			var ok bool
			if from, to, ok = statementAt(text, from); !ok {
				return nil, &ResponseError{Code: CodeRefused, Message: "Place the cursor inside one statement, or select the text to preview."}
			}
		}
		res.Text, res.Complete = text[from:to], true
		res.Range = &Range{Start: PositionAt(text, from, snap.enc), End: PositionAt(text, to, snap.enc)}
	case langHost:
		frag, ok := hostOf(snap.doc).At(text, from)
		if !ok {
			return nil, &ResponseError{Code: CodeRefused, Message: "The cursor is not in a string."}
		}
		a, okA := frag.ToSQL(from)
		z, okZ := frag.ToSQL(to)
		if !okA || !okZ {
			return nil, &ResponseError{Code: CodeRefused, Message: "The selection does not lie within one SQL text."}
		}
		if from == to {
			a, z = 0, len(frag.SQL)
		}
		res.Text = frag.SQL[a:z]
		res.Complete = frag.Complete && len(frag.Holes) == 0
		if len(frag.Holes) > 0 {
			res.Reasons = append(res.Reasons, "It has dynamic parts, shown as placeholders; their values are known only when the program runs.")
		}
		if !frag.Complete && len(frag.Holes) == 0 {
			res.Reasons = append(res.Reasons, "Troth could not read the whole string with certainty.")
		}
	default:
		return nil, &ResponseError{Code: CodeRefused, Message: whatTrothReads}
	}
	res.Reasons = append(res.Reasons, "Editors cannot run statements in this version of Troth.")
	sess.beforeAnswer("troth/previewStatement")
	if !sess.current(snap) || !sess.stillTrue(b.target, info.Generations) {
		return nil, &ResponseError{Code: CodeContentModified, Message: "changed while the preview was made; ask again"}
	}
	if p.Show {
		res.Shown = sess.srv.open(api.EditorOpen{Kind: api.EditorOpenPreview, Root: b.root.key, Client: snap.client,
			Profile: b.target.Profile, Database: b.target.Database,
			Preview: &api.EditorPreview{Text: res.Text, File: b.file, Complete: res.Complete, Reasons: res.Reasons}})
	}
	return res, nil
}

// statementAt returns the one statement that holds offset. Between two
// statements, or with none, there is no answer: Troth never expands to the
// whole file.
func statementAt(text string, offset int) (int, int, bool) {
	var hit []sqltext.Statement
	for _, s := range sqltext.Statements(text) {
		if s.Start <= offset && offset <= s.End {
			hit = append(hit, s)
		}
	}
	if len(hit) != 1 {
		return 0, 0, false
	}
	return hit[0].Start, hit[0].End, true
}
