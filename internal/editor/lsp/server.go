package lsp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"troth/internal/api"
	"troth/internal/complete"
	"troth/internal/editor/scope"
)

// Catalogs is what the server needs of the core: the catalog an editor
// target may use, and a signal when anything held changes. *core.Core and
// *fakecore.Fake implement it.
type Catalogs interface {
	EditorCatalog(target api.EditorTarget) (complete.Catalog, api.EditorCatalogInfo)
	// EditorInfo is what EditorCatalog says beside the names. It costs the
	// same however many databases a connection has, so it is what checks
	// whether an answer still holds.
	EditorInfo(target api.EditorTarget) api.EditorCatalogInfo
	Subscribe(fn func(api.Event)) (cancel func())
}

// Config sets up a Server.
type Config struct {
	Catalogs Catalogs
	// Dir is the private config folder, where editor-grants.json is kept.
	// Empty keeps grants in memory only.
	Dir     string
	Version string // Troth's version, for serverInfo
	// DrivePaths is set when Troth runs on Windows (platform.UsesDrivePaths).
	DrivePaths bool
	Now        func() time.Time
	// Log receives what went wrong inside a request; nil discards it.
	Log *slog.Logger
}

const (
	maxRequests = 16
	requestLife = 15 * time.Minute
	maxSessions = 64
	// An editor is answered at most maxInflight requests at a time, as MCP
	// is; more are refused at once rather than queued, so a runaway client
	// cannot hold memory or goroutines.
	maxInflight = 8
)

// An editor's open documents: how many, and their text together, so that no
// client can make Troth hold more than this for it. Variables only so that
// tests need not send 64 MiB.
var (
	maxDocs     = 512
	maxDocBytes = 64 << 20
)

// Server is the desktop side of every connected editor: the grants, the
// pending requests and one session per editor. It implements api.Editors.
type Server struct {
	cfg Config

	mu        sync.Mutex
	closed    bool
	grants    map[string]*grant
	requests  []*request
	look      func(name string) (isFolder bool, err error) // at the disk; the demo has a made-up one
	seen      map[string]*seenRules                        // per root: the rule file editors sent last
	sessions  map[*session]struct{}
	revision  uint64 // advances with every change of any grant
	nextID    int
	subs      map[int]func(api.EditorEvent)
	openers   map[int]func(api.EditorOpen) bool
	nextSub   int
	stopWatch func()

	// testBeforeAnswer, when set, runs after an answer was worked out and
	// before it is checked and sent.
	testBeforeAnswer func(method string)
}

type request struct {
	api.EditorRequest
}

// seenRules is a rule file as an editor sent it. It never changes once made.
type seenRules struct {
	print   string
	rules   []scope.Rule
	problem string // the file could not be read
	missing bool   // the editor says there is no file
}

var _ api.Editors = (*Server)(nil)

// NewServer loads the grants. A grants file that cannot be read is an error:
// the editor link then stays off rather than forget approvals.
func NewServer(cfg Config) (*Server, error) {
	if cfg.Catalogs == nil {
		return nil, errors.New("lsp: no catalogs")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	grants, err := loadGrants(cfg.Dir)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, grants: grants, look: isFolder, seen: map[string]*seenRules{}, sessions: map[*session]struct{}{},
		subs: map[int]func(api.EditorEvent){}, openers: map[int]func(api.EditorOpen) bool{}, revision: 1}
	for _, g := range grants {
		g.revision = s.revision
	}
	s.stopWatch = cfg.Catalogs.Subscribe(func(event api.Event) {
		if event.Query == "" { // the progress of a query changes no names
			s.notifyAll("catalog")
		}
	})
	return s, nil
}

// Close ends every session and stops watching the core.
func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	sessions := make([]*session, 0, len(s.sessions))
	for sess := range s.sessions {
		sessions = append(sessions, sess)
	}
	s.mu.Unlock()
	s.stopWatch()
	for _, sess := range sessions {
		sess.close()
	}
}

// changed records a change to grants or requests: answers in progress are
// dropped, editors are told to ask again, and the window is told.
func (s *Server) changedLocked(root string) func() {
	s.revision++
	subs := make([]func(api.EditorEvent), 0, len(s.subs))
	for _, fn := range s.subs {
		subs = append(subs, fn)
	}
	sessions := s.sessionListLocked()
	return func() {
		for _, sess := range sessions {
			sess.cancelInflight()
			sess.notifyStatus("grants")
		}
		for _, fn := range subs {
			fn(api.EditorEvent{Root: root})
		}
	}
}

func (s *Server) sessionListLocked() []*session {
	out := make([]*session, 0, len(s.sessions))
	for sess := range s.sessions {
		out = append(out, sess)
	}
	return out
}

// openRoots says which editors have each root open now, each name once.
func (s *Server) openRoots() map[string][]string {
	s.mu.Lock()
	sessions := s.sessionListLocked()
	s.mu.Unlock()
	open := map[string][]string{}
	for _, sess := range sessions {
		client, roots := sess.openRoots()
		for _, root := range roots {
			if !slices.Contains(open[root], client) {
				open[root] = append(open[root], client)
			}
		}
	}
	for _, clients := range open {
		slices.Sort(clients)
	}
	return open
}

// editorsChanged tells the window that an editor came, went or opened other folders.
func (s *Server) editorsChanged() {
	s.mu.Lock()
	subs := make([]func(api.EditorEvent), 0, len(s.subs))
	for _, fn := range s.subs {
		subs = append(subs, fn)
	}
	s.mu.Unlock()
	for _, fn := range subs {
		fn(api.EditorEvent{})
	}
}

func (s *Server) notifyAll(reason string) {
	s.mu.Lock()
	sessions := s.sessionListLocked()
	s.mu.Unlock()
	for _, sess := range sessions {
		sess.notifyStatus(reason)
	}
}

func (s *Server) grantRevision() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision
}

// grantFor returns a copy of the grant of a root, or nil.
func (s *Server) grantFor(root string) *grant {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.grants[root]; g != nil {
		return g.clone()
	}
	return nil
}

// --- requests -------------------------------------------------------------

// expireLocked drops requests past their time.
func (s *Server) expireLocked() bool {
	now := s.cfg.Now()
	kept := s.requests[:0]
	for _, r := range s.requests {
		if now.Before(r.Expires) {
			kept = append(kept, r)
		}
	}
	dropped := len(kept) != len(s.requests)
	s.requests = kept
	return dropped
}

// ask records that an editor wants to use a root, or a target for some paths
// of it (none for the whole root). One request per root and set of paths; a
// new ask renews it. The oldest request gives way when there are too many. A
// root that is granted already needs no request for the whole of it.
func (s *Server) ask(id scope.RootIdentity, client string, paths []api.EditorPath) api.EditorRequestID {
	root := id.String()
	s.mu.Lock()
	if s.closed || (len(paths) == 0 && s.grants[root] != nil) {
		s.mu.Unlock()
		return ""
	}
	s.expireLocked()
	now := s.cfg.Now()
	for _, r := range s.requests {
		if r.Root == root && slices.Equal(r.Paths, paths) {
			r.Expires = now.Add(requestLife)
			if client != "" {
				r.Client = client
			}
			id := r.ID
			s.mu.Unlock()
			return id
		}
	}
	if len(s.requests) >= maxRequests {
		s.requests = s.requests[1:]
	}
	s.nextID++
	r := &request{api.EditorRequest{ID: api.EditorRequestID(fmt.Sprintf("r%d-%d", now.Unix(), s.nextID)), Root: root,
		RootLabel: rootLabel(id), Client: client, Paths: paths, At: now, Expires: now.Add(requestLife)}}
	s.requests = append(s.requests, r)
	after := s.changedLocked(root)
	s.mu.Unlock()
	after()
	return r.ID
}

// Ask records a request as an editor's troth/requestBinding would: for the
// root in the form of scope.RootIdentity, and for some paths of it or none. It
// approves nothing. The demo uses it to show a request without an editor.
func (s *Server) Ask(root, client string, paths ...api.EditorPath) (api.EditorRequestID, error) {
	id, ok := scope.ParseRootIdentity(root)
	if !ok {
		return "", errors.New("the root is not one Troth can place")
	}
	paths, err := checkPaths(paths)
	if err != nil {
		return "", err
	}
	return s.ask(id, client, paths), nil
}

// disconnect ends the grant of a root and drops its requests, as an editor
// asks with troth/disconnectFolder. Taking access away needs no approval. It
// reports whether there was anything to end.
func (s *Server) disconnect(root string) (bool, error) {
	s.mu.Lock()
	kept := s.requests[:0]
	for _, r := range s.requests {
		if r.Root != root {
			kept = append(kept, r)
		}
	}
	dropped := len(kept) != len(s.requests)
	s.requests = kept
	granted := s.grants[root] != nil
	if granted {
		if err := s.commitLocked(root, nil); err != nil {
			s.mu.Unlock()
			return false, err
		}
	}
	if !granted && !dropped {
		s.mu.Unlock()
		return false, nil
	}
	after := s.changedLocked(root)
	s.mu.Unlock()
	after()
	return true, nil
}

// pendingFor returns the request waiting for a root, if any.
func (s *Server) pendingFor(root string) api.EditorRequestID {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	for _, r := range s.requests {
		if r.Root == root {
			return r.ID
		}
	}
	return ""
}

// --- rules ----------------------------------------------------------------

// sawRules records the rule file an editor sent for a root, so the window
// can show what changed.
func (s *Server) sawRules(root string, rules *seenRules) {
	s.mu.Lock()
	before := s.seen[root]
	s.seen[root] = rules
	var after func()
	if before == nil || before.print != rules.print || before.problem != rules.problem {
		if g := s.grants[root]; g != nil && (rules.problem != "" || rules.print != g.print) {
			after = s.changedLocked(root)
		}
	}
	s.mu.Unlock()
	if after != nil {
		after()
	}
}

func (s *Server) changeOfLocked(g *grant) *api.EditorRulesChange {
	seen := s.seen[g.root]
	if seen == nil || (seen.problem == "" && seen.print == g.print) {
		return nil
	}
	change := &api.EditorRulesChange{Problem: seen.problem, Aliases: []string{}, Paths: []string{}}
	if seen.problem == "" {
		diff := scope.Diff(g.rules, seen.rules)
		change.Rules = api.EditorRules{Fingerprint: seen.print, Rules: rulesToAPI(seen.rules)}
		change.Aliases, change.Paths = append(change.Aliases, diff.Aliases...), append(change.Paths, diff.Paths...)
	}
	return change
}

// --- api.Editors ----------------------------------------------------------

func (s *Server) viewLocked(g *grant) api.EditorGrant {
	spec := g.spec()
	return api.EditorGrant{Root: g.root, RootLabel: rootLabel(g.id), Client: g.client, Approved: g.approved,
		Target: spec.Target, Aliases: spec.Aliases, Overrides: spec.Overrides,
		Folders: spec.Folders, Choices: spec.Choices, Rules: spec.Rules,
		Changed: s.changeOfLocked(g), Revision: g.revision}
}

func (s *Server) EditorGrants(ctx context.Context) []api.EditorGrant {
	open := s.openRoots()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []api.EditorGrant{}
	for _, g := range s.grants {
		view := s.viewLocked(g)
		view.Connected = append([]string{}, open[g.root]...)
		out = append(out, view)
	}
	slices.SortFunc(out, func(a, b api.EditorGrant) int { return compareStrings(a.Root, b.Root) })
	return out
}

func (s *Server) EditorRequests(ctx context.Context) []api.EditorRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	out := []api.EditorRequest{}
	for _, r := range s.requests {
		view := r.EditorRequest
		if seen := s.seen[r.Root]; seen != nil && seen.problem == "" {
			view.Rules = &api.EditorRules{Fingerprint: seen.print, Rules: rulesToAPI(seen.rules)}
		}
		out = append(out, view)
	}
	return out
}

func (s *Server) checkTargetExists(t api.EditorTarget) error {
	if problem := checkTarget(t); problem != "" {
		return errors.New(problem)
	}
	info := s.cfg.Catalogs.EditorInfo(api.EditorTarget{Profile: t.Profile, Database: t.Database})
	if info.Missing {
		return errors.New(info.Problem)
	}
	for _, id := range t.Also {
		if info := s.cfg.Catalogs.EditorInfo(api.EditorTarget{Profile: t.Profile, Database: id}); info.Missing {
			return errors.New("a further database: " + info.Problem)
		}
	}
	return nil
}

// errRulesChangedSinceShown refuses an approval of rules the user has not seen.
var errRulesChangedSinceShown = errors.New("the editor has sent another rule file since this request was shown; look at the rules and approve again")

func (s *Server) ApproveEditorRequest(ctx context.Context, id api.EditorRequestID, target api.EditorTarget, shownRules *string) (api.EditorGrant, error) {
	if err := s.checkTargetExists(target); err != nil {
		return api.EditorGrant{}, err
	}
	s.mu.Lock()
	s.expireLocked()
	i := slices.IndexFunc(s.requests, func(r *request) bool { return r.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return api.EditorGrant{}, errors.New("this request has expired or was answered")
	}
	r := s.requests[i]
	g := s.grants[r.Root]
	switch {
	case g != nil && len(r.Paths) == 0:
		s.mu.Unlock()
		return api.EditorGrant{}, errors.New("this folder is approved already")
	case g != nil:
		// Some paths of a granted root: only what they have of their own changes.
		g = g.clone()
	default:
		// The folder is granted with the chosen database as its default. For a
		// request about some paths, they also get it as their own, so that a
		// later rule does not move them.
		rootID, _ := scope.ParseRootIdentity(r.Root)
		g = &grant{root: r.Root, id: rootID, client: r.Client, approved: s.cfg.Now(), target: cloneTarget(target),
			aliases: map[string]api.EditorTarget{}, overrides: map[string]api.EditorTarget{}, folders: map[string]api.EditorTarget{}}
		sent := "" // the fingerprint EditorRequests shows for the root now
		if seen := s.seen[r.Root]; seen != nil && seen.problem == "" {
			g.rules = slices.Clone(seen.rules)
			sent = seen.print
		}
		if shownRules != nil && *shownRules != sent {
			s.mu.Unlock()
			return api.EditorGrant{}, errRulesChangedSinceShown
		}
		g.print = scope.Fingerprint(g.rules)
	}
	if err := g.setPaths(r.Paths, &target); err != nil {
		s.mu.Unlock()
		return api.EditorGrant{}, err
	}
	if err := s.commitLocked(r.Root, g); err != nil {
		s.mu.Unlock()
		return api.EditorGrant{}, err
	}
	s.requests = slices.Delete(s.requests, i, i+1)
	view := s.viewLocked(g)
	after := s.changedLocked(r.Root)
	s.mu.Unlock()
	after()
	return view, nil
}

// commitLocked puts g (nil: removes the root) and writes the file; on
// failure nothing changes.
func (s *Server) commitLocked(root string, g *grant) error {
	before := s.grants[root]
	if g == nil {
		delete(s.grants, root)
	} else {
		if before == nil && len(s.grants) >= maxGrants {
			return errors.New("too many folders are granted; revoke some first")
		}
		g.revision = s.revision + 1
		s.grants[root] = g
	}
	if err := saveGrants(s.cfg.Dir, s.grants); err != nil {
		if before == nil {
			delete(s.grants, root)
		} else {
			s.grants[root] = before
		}
		return fmt.Errorf("the editor grants could not be saved: %w", err)
	}
	return nil
}

func (s *Server) DismissEditorRequest(ctx context.Context, id api.EditorRequestID) error {
	s.mu.Lock()
	i := slices.IndexFunc(s.requests, func(r *request) bool { return r.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return nil
	}
	root := s.requests[i].Root
	s.requests = slices.Delete(s.requests, i, i+1)
	after := s.changedLocked(root)
	s.mu.Unlock()
	after()
	return nil
}

func (s *Server) RevokeEditorGrant(ctx context.Context, root string) error {
	s.mu.Lock()
	if s.grants[root] == nil {
		s.mu.Unlock()
		return nil
	}
	if err := s.commitLocked(root, nil); err != nil {
		s.mu.Unlock()
		return err
	}
	after := s.changedLocked(root)
	s.mu.Unlock()
	after()
	return nil
}

// edit changes a copy of a grant and commits it.
func (s *Server) edit(root string, change func(g *grant) error) (api.EditorGrant, error) {
	s.mu.Lock()
	current := s.grants[root]
	if current == nil {
		s.mu.Unlock()
		return api.EditorGrant{}, errors.New("this folder is not granted")
	}
	g := current.clone()
	if err := change(g); err != nil {
		s.mu.Unlock()
		return api.EditorGrant{}, err
	}
	if err := s.commitLocked(root, g); err != nil {
		s.mu.Unlock()
		return api.EditorGrant{}, err
	}
	view := s.viewLocked(g)
	after := s.changedLocked(root)
	s.mu.Unlock()
	after()
	return view, nil
}

func (s *Server) SetEditorTarget(ctx context.Context, root string, target api.EditorTarget) (api.EditorGrant, error) {
	if err := s.checkTargetExists(target); err != nil {
		return api.EditorGrant{}, err
	}
	return s.edit(root, func(g *grant) error {
		g.target = cloneTarget(target)
		return nil
	})
}

func (s *Server) SetEditorAlias(ctx context.Context, root, alias string, target *api.EditorTarget) (api.EditorGrant, error) {
	if !validAlias(alias) {
		return api.EditorGrant{}, errors.New("an alias has letters, digits, '-', '_' and '.' only")
	}
	if target != nil {
		if err := s.checkTargetExists(*target); err != nil {
			return api.EditorGrant{}, err
		}
	}
	return s.edit(root, func(g *grant) error {
		if target == nil {
			delete(g.aliases, alias)
		} else {
			g.aliases[alias] = cloneTarget(*target)
		}
		return nil
	})
}

func (s *Server) SetEditorPaths(ctx context.Context, root string, paths []api.EditorPath, target *api.EditorTarget) (api.EditorGrant, error) {
	paths, err := checkPaths(paths)
	if err != nil {
		return api.EditorGrant{}, err
	}
	if target != nil {
		if err := s.checkTargetExists(*target); err != nil {
			return api.EditorGrant{}, err
		}
	}
	return s.edit(root, func(g *grant) error { return g.setPaths(paths, target) })
}

func (s *Server) SetEditorChoices(ctx context.Context, root string, choices []api.EditorTarget) (api.EditorGrant, error) {
	for _, target := range choices {
		if err := s.checkTargetExists(target); err != nil {
			return api.EditorGrant{}, err
		}
	}
	return s.edit(root, func(g *grant) error {
		g.choices = nil
		return g.addChoices(choices)
	})
}

func (s *Server) ReviewEditorRules(ctx context.Context, root, fingerprint string) (api.EditorGrant, error) {
	return s.edit(root, func(g *grant) error {
		seen := s.seen[root]
		if seen == nil || seen.problem != "" || seen.print != fingerprint {
			return errors.New("the rule file has changed again; review the current one")
		}
		g.rules, g.print = slices.Clone(seen.rules), seen.print
		return nil
	})
}

func (s *Server) SubscribeEditors(fn func(api.EditorEvent)) (cancel func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.nextSub
	s.nextSub++
	s.subs[id] = fn
	return func() {
		s.mu.Lock()
		delete(s.subs, id)
		s.mu.Unlock()
	}
}

func (s *Server) OnEditorOpen(fn func(api.EditorOpen) bool) (cancel func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.nextSub
	s.nextSub++
	s.openers[id] = fn
	return func() {
		s.mu.Lock()
		delete(s.openers, id)
		s.mu.Unlock()
	}
}

// open passes a request to show something to the window. It reports whether
// the window will show it.
func (s *Server) open(o api.EditorOpen) bool {
	s.mu.Lock()
	fns := make([]func(api.EditorOpen) bool, 0, len(s.openers))
	for _, fn := range s.openers {
		fns = append(fns, fn)
	}
	s.mu.Unlock()
	isTaken := false
	for _, fn := range fns {
		isTaken = fn(o) || isTaken
	}
	return isTaken
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
