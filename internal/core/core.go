package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
	"troth/internal/query"
)

// ErrClosed is returned after Close.
var ErrClosed = errors.New("troth core is closed")

// Core implements api.Core.
type Core struct {
	*query.Engine // the user's own SQL: the methods of api.Queries (queries.go)

	adapter m.Adapter
	creds   Credentials
	store   *config.Store
	clock   Clock
	limits  Limits

	root context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup

	// credentialMu orders the uses of the credential store, which can take long:
	// it may be waiting for the user to unlock it. It is taken before mu and
	// never while holding it, so nothing else waits for the store.
	credentialMu sync.Mutex

	mu             sync.Mutex
	closed         bool
	profiles       map[m.ProfileID]*profileState
	epochs         uint64
	subscribers    map[int]func(api.Event)
	nextSubscriber int
	pending        []api.Event
	warnings       []string // problems with the program's own files, found after opening
	// structure is what the user's statements changed and is waiting to be
	// read again, by database (structure.go).
	structure map[structureKey]*structureWork

	// Events are delivered by one dispatcher goroutine (review 26), outside
	// every lock, so a subscriber may call the core from its callback; it must
	// not call Close, which waits for the dispatcher.
	wake           chan struct{} // a buffered signal: events are pending
	stopDispatch   chan struct{} // closed by Close
	dispatchDone   chan struct{} // closed when the dispatcher returns
	closeDone      chan struct{} // closed when the first Close has finished
	beforeAutoRead func()        // test hook: runs before a queued automatic read starts
	afterAutoRead  func()        // test hook: runs when a queued automatic read has returned
	loadsNames     bool          // names are loaded after connecting; off in tests of single reads
}

var _ api.Core = (*Core)(nil)

// New builds the core. store is opened by the caller on the platform's config
// folder. A zero Limits field takes its default; a nil clock is the wall clock.
func New(adapter m.Adapter, creds Credentials, store *config.Store, clock Clock, limits Limits) (*Core, error) {
	if adapter == nil || creds == nil || store == nil {
		return nil, errors.New("core.New: adapter, credentials and store are required")
	}
	if clock == nil {
		clock = SystemClock
	}
	root, stop := context.WithCancel(context.Background())
	c := &Core{
		adapter:     adapter,
		creds:       creds,
		store:       store,
		clock:       clock,
		limits:      limits.withDefaults(),
		root:        root,
		stop:        stop,
		profiles:    map[m.ProfileID]*profileState{},
		subscribers: map[int]func(api.Event){},
		structure:   map[structureKey]*structureWork{},
		loadsNames:  true,

		wake:         make(chan struct{}, 1),
		stopDispatch: make(chan struct{}),
		dispatchDone: make(chan struct{}),
		closeDone:    make(chan struct{}),
	}
	c.Engine = query.NewEngine(queryHost{c})
	profiles := store.Profiles()
	for _, settings := range profiles {
		c.profiles[settings.ID] = newProfState(settings, c.clock.Now())
	}
	go c.dispatch()
	c.discoverStoredPasswords(profiles, creds)
	c.watchIdle()
	return c, nil
}

// Close cancels every read, waits for every goroutine the core started,
// including a subscriber's callback in progress, and closes the connections.
// Every caller of Close returns only after shutdown has finished (review 29).
// A subscriber's callback must not call Close (see Subscribe).
func (c *Core) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		<-c.closeDone
		return nil
	}
	c.closed = true
	c.mu.Unlock()
	c.stop()
	c.Engine.Close()
	c.wg.Wait()
	c.mu.Lock()
	var conns []m.Conn
	for _, profile := range c.profiles {
		if profile.conn != nil {
			conns = append(conns, profile.conn)
			profile.conn = nil
		}
		profile.session++
		profile.transport = api.Disconnected
		profile.password = ""
	}
	c.mu.Unlock()
	var first error
	for _, conn := range conns {
		if err := conn.Close(); err != nil && first == nil {
			first = err
		}
	}
	close(c.stopDispatch)
	<-c.dispatchDone
	close(c.closeDone)
	return first
}

// Warnings lists problems with the program's own files: what the store found
// when it opened them, then what went wrong since.
func (c *Core) Warnings(ctx context.Context) []string {
	warnings := c.store.Warnings()
	c.mu.Lock()
	defer c.mu.Unlock()
	return append(warnings, c.warnings...)
}

// logInBackgroundLocked writes entries to the log for a caller that holds c.mu.
func (c *Core) logInBackgroundLocked(change string, entries ...config.LogEntry) {
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		c.appendLog(change, entries...)
	}()
}

// appendLog writes entries to the log after their change was
// committed. The change stands whatever happens here, so a failure is not
// returned to the caller as an error; it is kept for Warnings (review 11).
func (c *Core) appendLog(change string, entries ...config.LogEntry) {
	err := c.store.AppendLog(entries...)
	if err == nil {
		return
	}
	warning := fmt.Sprintf("%s at %s, but the log could not be written (%v). The change stands; the log does not record it.",
		change, timeText(c.clock.Now()), err)
	c.mu.Lock()
	c.warnings = append(c.warnings, warning)
	c.mu.Unlock()
}

// Credentials is the operating system's credential store, keyed by profile id.
// found is false when nothing is stored. Implementations live in the platform
// package; the core never writes a password anywhere else.
type Credentials interface {
	Get(profileID m.ProfileID) (password string, found bool, err error)
	Set(profileID m.ProfileID, password string) error
	Delete(profileID m.ProfileID) error
}

// Clock gives the current time. Tests use a deterministic one.
type Clock interface{ Now() time.Time }

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

// SystemClock is the wall clock.
var SystemClock Clock = systemClock{}

// Limits bound every adapter call and the memory held.
type Limits struct {
	OpenTimeout      time.Duration // adapter Open
	CallTimeout      time.Duration // every other adapter call
	MaxAttempts      int           // reads whose passes differ; the design says 3
	MaxHeldUnits     int           // detail and source units kept in memory, displayed ones excepted
	FocusRefreshAge  time.Duration // eligible names older than this are re-read on focus
	VerifyResolveMax int           // V3: names resolved per Verify
	// ReopenAfter holds the waits before a database that the server lists as
	// online but does not open yet is tried again. Empty, but not nil: never.
	ReopenAfter []time.Duration
}

// DefaultLimits are the values used when a field is zero.
func DefaultLimits() Limits {
	return Limits{
		OpenTimeout:      15 * time.Second,
		CallTimeout:      30 * time.Second,
		MaxAttempts:      3,
		MaxHeldUnits:     500,
		FocusRefreshAge:  5 * time.Minute,
		VerifyResolveMax: 500,
		ReopenAfter:      []time.Duration{time.Second, 3 * time.Second, 6 * time.Second, 10 * time.Second},
	}
}

func (l Limits) withDefaults() Limits {
	defaults := DefaultLimits()
	if l.OpenTimeout <= 0 {
		l.OpenTimeout = defaults.OpenTimeout
	}
	if l.CallTimeout <= 0 {
		l.CallTimeout = defaults.CallTimeout
	}
	if l.MaxAttempts <= 0 {
		l.MaxAttempts = defaults.MaxAttempts
	}
	if l.MaxHeldUnits <= 0 {
		l.MaxHeldUnits = defaults.MaxHeldUnits
	}
	if l.FocusRefreshAge < 0 {
		l.FocusRefreshAge = defaults.FocusRefreshAge
	}
	if l.VerifyResolveMax <= 0 {
		l.VerifyResolveMax = defaults.VerifyResolveMax
	}
	if l.ReopenAfter == nil {
		l.ReopenAfter = defaults.ReopenAfter
	}
	return l
}

// enter registers an operation that may do I/O, so Close can wait for it.
func (c *Core) enter() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	c.wg.Add(1)
	return nil
}

func (c *Core) leave() { c.wg.Done() }

// opCtx ends when the caller gives up or the core closes.
func (c *Core) opCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	callCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(c.root, cancel)
	return callCtx, func() { stop(); cancel() }
}

func (c *Core) callCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, c.limits.CallTimeout)
}

// errProfileGone is returned when a profile was deleted while an operation
// waited for its turn (review 27).
var errProfileGone = errors.New("the connection profile was deleted")

// stillCurrentLocked reports whether ps is still the registered profile, after
// waiting for opMu.
func (c *Core) stillCurrentLocked(profile *profileState) error {
	if c.closed {
		return ErrClosed
	}
	if c.profiles[profile.settings.ID] != profile {
		return errProfileGone
	}
	return nil
}

func (c *Core) profLocked(profileID m.ProfileID) (*profileState, error) {
	if c.closed {
		return nil, ErrClosed
	}
	profile, ok := c.profiles[profileID]
	if !ok {
		return nil, errors.New("no such connection profile")
	}
	return profile, nil
}

func (c *Core) dbLocked(profileID m.ProfileID, databaseID m.DatabaseID) (*profileState, *databaseState, error) {
	profile, err := c.profLocked(profileID)
	if err != nil {
		return nil, nil, err
	}
	database, ok := profile.databases[databaseID]
	if !ok {
		return profile, nil, errors.New("no such database under this connection")
	}
	return profile, database, nil
}

func (c *Core) nextEpochLocked() uint64 {
	c.epochs++
	return c.epochs
}

func newID(prefix string) string {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(random[:])
}
