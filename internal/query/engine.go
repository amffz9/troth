package query

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// Host is what the engine needs to know of connections.
type Host interface {
	// Target describes a database as it is now. An error means that there is
	// no such database any more.
	Target(id m.ProfileID, db m.DatabaseID) (Target, error)
	// OpenSession logs in to the target's database, checks that it is the one
	// expected, and fails if the connection is no longer target.Session.
	OpenSession(ctx context.Context, target Target, options m.QueryOptions) (m.QuerySession, m.QueryPlace, error)
	// CheckPlace returns an error if a session is not in the target's database
	// itself, but in another one that has its name.
	CheckPlace(target Target, place m.QueryPlace) error
	// Held returns what is known of the databases of a connection, for
	// completion. It sends nothing.
	Held(id m.ProfileID) map[m.DatabaseID]Held
	// SessionLost says that a query session ended by itself, which can mean
	// that the server is gone.
	SessionLost(target Target)
	// QueryChanged says that a tab's view has changed.
	QueryChanged(id m.ProfileID, query api.QueryID)
	// StructureChanged says that statements run from target have changed
	// these objects, and that the change can be seen from other sessions now
	// (structure.go). It returns at once; what is read again is the host's.
	StructureChanged(target Target, objects []ChangedObject)
	Now() time.Time
}

// Target is a tab's database and what surrounds it.
type Target struct {
	Connection string // its label, for messages
	Ref        m.DatabaseRef
	// ReadOnly is set when only statements that read may be sent: the
	// database's own setting, or else the connection's.
	ReadOnly  bool
	User      string
	Principal string
	// Session counts the connection's logins, and Generation the databases
	// that had this name. What is known of the login's rights ends when either
	// changes.
	Session    uint64
	Generation uint64
	Unusable   string      // why nothing can run there now, as a sentence, or empty
	Neighbours []Neighbour // every database of the connection, also this one
	// Engine is the connection's engine (model.EngineSQLServer and so on),
	// which chooses the dialect; empty is SQL Server.
	Engine string
	// Files are the files of every SQLite connection Troth knows, for a
	// SQLite target: a text may not ATTACH one that is read-only in Troth,
	// nor VACUUM INTO one (refuse_files.go).
	Files []KnownFile
}

// KnownFile is the file of a SQLite connection.
type KnownFile struct {
	Path     string
	ReadOnly bool // the connection or its database is read-only in Troth
}

// Neighbour is a database that a query can name.
type Neighbour struct {
	ID       m.DatabaseID
	Name     string
	ReadOnly bool
	Unusable string
}

// Held is what completion can use of a database.
type Held struct {
	Names       *m.NamesAndEdges // never changed; nil if not read
	Old         string           // why it may no longer be true, as a sentence
	OnlyVisible bool             // the login may not see everything
}

// Engine holds the query tabs.
type Engine struct {
	host Host
	root context.Context // ends when the engine closes
	stop context.CancelFunc
	work sync.WaitGroup // goroutines that use a session

	mu     sync.Mutex
	closed bool
	tabs   map[api.QueryID]*tab
	order  []api.QueryID
	// What is known of a login's rights in a read-only database, and what the
	// user allowed there. Every tab of the database shares it, so the server is
	// asked once for each login to a connection, not once for each tab.
	rights  map[rightsKey]*rightsChecked
	allowed map[rightsKey]bool
	plans   map[api.PlanID]*KeptPlan // changes of structure waiting to run (plans.go)
}

// tab is one query tab. At most one goroutine uses its session at a time; busy
// says what for.
type tab struct {
	id       api.QueryID
	profile  m.ProfileID
	database m.DatabaseID

	session *openSession // nil until something has to run
	busy    busyWith
	cancel  context.CancelFunc // of what it is busy with

	mode        api.TransactionMode
	transaction *transaction // nil while none is open
	run         *run
	runs        int
	notice      *api.QueryNotice
	// released are changes of structure that can be seen now and that the
	// host has not been told of yet (structure.go).
	released []pendingStructure
}

type busyWith int

const (
	idle busyWith = iota
	checkingRights
	running
	endingTransaction
	editing // a row of a result (edit.go)
)

// openSession is a login, with the target as it was when last checked and the
// state it was last seen in.
type openSession struct {
	m.QuerySession
	target  Target
	place   m.QueryPlace
	login   string // whom it acted as when it was opened
	careful bool   // it was opened to give way to others
}

// actsAsAnother reports a session in which the text ran EXECUTE AS.
func (s *openSession) actsAsAnother() bool { return s.place.Stamp.Principal != s.login }

// NewEngine returns an engine without tabs.
func NewEngine(host Host) *Engine {
	root, stop := context.WithCancel(context.Background())
	return &Engine{host: host, root: root, stop: stop, tabs: map[api.QueryID]*tab{}, rights: map[rightsKey]*rightsChecked{}, allowed: map[rightsKey]bool{}}
}

var _ api.Queries = (*Engine)(nil)

var (
	errClosed     = errors.New("the program is closing")
	errNoQuery    = errors.New("this query is no longer open")
	errBusy       = errors.New("a statement is running; stop it first")
	errEnding     = errors.New("the transaction is being ended")
	errOpenChange = errors.New("commit or roll back the open transaction first")
	errEditing    = errors.New("a row is being changed; wait until that is done")
)

// Close ends every session and waits for the work on them.
func (e *Engine) Close() {
	e.mu.Lock()
	e.closed = true
	var sessions []m.QuerySession
	for _, tab := range e.tabs {
		if tab.session != nil {
			sessions = append(sessions, tab.session)
		}
	}
	e.mu.Unlock()
	e.stop()
	for _, session := range sessions {
		session.Close()
	}
	e.work.Wait()
}

func (e *Engine) OpenQuery(ctx context.Context, id m.ProfileID, db m.DatabaseID) (api.QueryView, error) {
	if _, err := e.host.Target(id, db); err != nil {
		return api.QueryView{}, err
	}
	opened := &tab{id: newID(), profile: id, database: db, mode: api.AskBeforeKeeping}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return api.QueryView{}, errClosed
	}
	e.tabs[opened.id] = opened
	e.order = append(e.order, opened.id)
	e.mu.Unlock()
	return e.Query(ctx, opened.id)
}

func newID() api.QueryID {
	var random [8]byte
	rand.Read(random[:]) // never fails
	return api.QueryID("q" + hex.EncodeToString(random[:]))
}

func (e *Engine) Queries(ctx context.Context) []api.QueryView {
	e.mu.Lock()
	order := slices.Clone(e.order)
	e.mu.Unlock()
	views := []api.QueryView{}
	for _, id := range order {
		if view, err := e.Query(ctx, id); err == nil {
			views = append(views, view)
		}
	}
	return views
}

// Query returns the tab's view. If the database is read-only and nothing is known
// of the login's rights there, finding out begins now.
func (e *Engine) Query(ctx context.Context, id api.QueryID) (api.QueryView, error) {
	target, tab, err := e.find(id)
	if err != nil {
		return api.QueryView{}, err
	}
	defer e.mu.Unlock()
	e.checkRightsLocked(tab, target)
	return tab.view(e, target), nil
}

// find returns a tab with its target. On success the caller holds e.mu.
func (e *Engine) find(id api.QueryID) (Target, *tab, error) {
	for {
		e.mu.Lock()
		found, ok := e.tabs[id]
		if !ok || e.closed {
			e.mu.Unlock()
			return Target{}, nil, errNoQuery
		}
		profile, database := found.profile, found.database
		e.mu.Unlock()

		target, err := e.host.Target(profile, database)
		if err != nil {
			target = Target{Ref: m.DatabaseRef{Profile: profile, ID: database}, Unusable: "This database is no longer in the list: " + err.Error() + "."}
		}
		e.mu.Lock()
		if e.tabs[id] == found && found.profile == profile && found.database == database {
			return target, found, nil
		}
		e.mu.Unlock() // it was moved or closed meanwhile
	}
}

// changed tells the window about a tab. The caller does not hold e.mu.
func (e *Engine) changed(tab *tab) {
	e.mu.Lock()
	profile := tab.profile
	e.mu.Unlock()
	e.host.QueryChanged(profile, tab.id)
}

func (e *Engine) CloseQuery(ctx context.Context, id api.QueryID, discard bool) error {
	e.mu.Lock()
	found, ok := e.tabs[id]
	if !ok {
		e.mu.Unlock()
		return nil
	}
	if found.transaction != nil && !discard {
		e.mu.Unlock()
		return errOpenChange
	}
	delete(e.tabs, id)
	e.order = slices.DeleteFunc(e.order, func(other api.QueryID) bool { return other == id })
	session := found.session
	found.session = nil
	if found.cancel != nil {
		found.cancel()
	}
	e.mu.Unlock()
	if session != nil {
		session.Close()
	}
	return nil
}

func (e *Engine) MoveQuery(ctx context.Context, id api.QueryID, profile m.ProfileID, db m.DatabaseID) (api.QueryView, error) {
	if _, err := e.host.Target(profile, db); err != nil {
		return api.QueryView{}, err
	}
	_, tab, err := e.find(id)
	if err != nil {
		return api.QueryView{}, err
	}
	if err := tab.mustBeFree(); err != nil {
		e.mu.Unlock()
		return api.QueryView{}, err
	}
	if tab.transaction != nil {
		e.mu.Unlock()
		return api.QueryView{}, errOpenChange
	}
	session := tab.session
	tab.profile, tab.database = profile, db
	tab.session, tab.notice = nil, nil
	if tab.busy == checkingRights {
		tab.cancel()
		tab.busy, tab.cancel = idle, nil
	}
	e.mu.Unlock()
	if session != nil {
		session.Close()
	}
	return e.Query(ctx, id)
}

// mustBeFree returns an error while the tab's session does the user's work.
func (t *tab) mustBeFree() error {
	switch t.busy {
	case running:
		return errBusy
	case endingTransaction:
		return errEnding
	case editing:
		return errEditing
	}
	return nil
}

func (e *Engine) DismissNotice(ctx context.Context, id api.QueryID) (api.QueryView, error) {
	target, tab, err := e.find(id)
	if err != nil {
		return api.QueryView{}, err
	}
	defer e.mu.Unlock()
	tab.notice = nil
	return tab.view(e, target), nil
}

// ConnectionEnded says that a connection's sessions are gone. The host may hold
// its own lock: this does not call the host. It returns the tabs concerned, for
// the host to announce.
func (e *Engine) ConnectionEnded(profile m.ProfileID) []api.QueryID {
	e.mu.Lock()
	defer e.mu.Unlock()
	var concerned []api.QueryID
	for _, id := range e.order {
		if tab := e.tabs[id]; tab.profile == profile {
			tab.loseSession()
			concerned = append(concerned, id)
		}
	}
	// The next login may be another one, with other rights.
	for key := range e.rights {
		if key.profile == profile {
			delete(e.rights, key)
		}
	}
	for key := range e.allowed {
		if key.profile == profile {
			delete(e.allowed, key)
		}
	}
	return concerned
}

// loseSession records that the tab's session has ended, and with it a
// transaction. The caller holds e.mu and closes the session if that is still
// to be done.
func (t *tab) loseSession() {
	if t.session == nil {
		return
	}
	t.session = nil
	if t.transaction != nil {
		t.notice = t.transactionLost(t.transaction.ending == "commit")
		t.transaction = nil
		t.run.outdate()
	}
}

// dropSession closes a session that can no longer be trusted.
func (e *Engine) dropSession(tab *tab, session *openSession) {
	e.mu.Lock()
	if tab.session == session {
		tab.loseSession()
	}
	e.mu.Unlock()
	session.Close()
}

// acquire returns the tab's session for target, opening it when there is none
// or when the one there does not fit. The caller has made the tab busy.
func (e *Engine) acquire(ctx context.Context, tab *tab, target Target) (*openSession, error) {
	e.mu.Lock()
	session := tab.session
	if session != nil && session.fits(target, tab.transaction != nil) {
		session.target = target // its settings, for one, may be other ones now
		e.mu.Unlock()
		return session, nil
	}
	e.mu.Unlock()
	if session != nil {
		e.dropSession(tab, session)
	}
	careful := target.ReadOnly
	opened, place, err := e.host.OpenSession(ctx, target, m.QueryOptions{Careful: careful})
	if err != nil {
		return nil, err
	}
	session = &openSession{QuerySession: opened, target: target, place: place, login: place.Stamp.Principal, careful: careful}
	e.mu.Lock()
	current := e.tabs[tab.id] == tab && !e.closed && ctx.Err() == nil && tab.database == target.Ref.ID
	if current {
		tab.session = session
	}
	e.mu.Unlock()
	if !current {
		session.Close()
		return nil, context.Canceled
	}
	return session, nil
}

// fits reports whether the session can go on being used for target. It cannot
// when it belongs to an earlier connection. A read-only session gives way to
// others, so one opened for the other kind is replaced too, and so is one that
// acts as another login; unless it holds a transaction: only the user ends that.
func (s *openSession) fits(target Target, holdsTransaction bool) bool {
	sameLogin := s.target.Session == target.Session && s.target.Principal == target.Principal
	asOpened := s.careful == target.ReadOnly && !s.actsAsAnother()
	return sameLogin && (asOpened || holdsTransaction)
}

// isLost reports an error after which the session is of no use.
func isLost(err error) bool {
	var known *m.Error
	if !errors.As(err, &known) {
		return false
	}
	switch known.Kind {
	case m.ErrInterrupted, m.ErrUnreachable, m.ErrEngineSilent:
		return true
	}
	return false
}

// wordsOf is an error's text for the window, without the program's own label.
func wordsOf(err error) string {
	var known *m.Error
	if errors.As(err, &known) {
		return sentence(known.Message)
	}
	return sentence(err.Error())
}

func sentence(text string) string {
	if text == "" {
		return text
	}
	text = strings.ToUpper(text[:1]) + text[1:]
	if !strings.ContainsAny(text[len(text)-1:], ".!?)") {
		text += "."
	}
	return text
}
