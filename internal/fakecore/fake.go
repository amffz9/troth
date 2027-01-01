// The Fake type, its made-up state and the plumbing every method shares:
// lookups, events and the simulated read delay.

package fakecore

import (
	"context"
	"errors"
	"sync"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/query"
)

// New returns the demo data set.
func New() *Fake {
	f := &Fake{subs: map[int]func(api.Event){}, Delay: 250 * time.Millisecond, now: time.Now, saved: m.SavedQueries{Queries: []m.SavedQuery{}}}
	f.Engine = query.NewEngine(queryHost{f})
	build(f)
	return f
}

// Fake implements api.Core in memory.
type Fake struct {
	*query.Engine  // the query tabs
	mu             sync.Mutex
	conns          []*fakeConnection
	subs           map[int]func(api.Event)
	nextSubscriber int
	nextID         int
	saved          m.SavedQueries
	// Delay is how long a simulated read takes. Tests set it to zero.
	Delay time.Duration
	now   func() time.Time
}

type fakeConnection struct {
	profile       m.Profile
	transport     api.Transport
	since         time.Time
	message       string
	server        *m.ServerInfo
	needsPassword bool
	savedPassword bool
	refusedCert   string                                            // a certificate the server presented in place of the remembered one
	onConnect     func(f *Fake, c *fakeConnection, password string) // scripted outcome
	session       int                                               // advanced by every connect and disconnect; a connect of an earlier one changes nothing
	dbs           []*fakeDatabase
}

type fakeDatabase struct {
	id           m.DatabaseID
	name         string
	ownAccess    m.Access // empty: the connection's
	ownTag       string
	identity     api.IdentityState
	availability api.Availability
	engineState  string
	engineMsg    string
	coverage     m.Coverage
	known        *m.DatabaseEvidence // as remembered; nil before the first sight
	observed     *m.DatabaseEvidence
	differences  []string
	strength     string
	knownSince   time.Time
	revision     int

	generation uint64 // advances when everything held is thrown away
	names      api.Unit
	namesErr   string     // error a LoadNames attempt produces, if any
	loaded     bool       // names held (possibly stale)
	reading    *namesRead // the names read in progress, if any
	history    bool
	schemas    []m.Schema
	objects    []*fakeObject
	edges      []m.Edge
	notRead    []m.UnreadKind
	generate   func(f *Fake, d *fakeDatabase) // fills names on first LoadNames
	nextObjID  int

	detailsLoad *detailsLoad // the LoadDetails in progress, if any
}

type fakeObject struct {
	obj        m.Object
	state      api.UnitState
	mark       api.Mark
	attempt    int
	err        string
	outcome    string // what OpenObject finds: "", "stale", "failed", "loading", "inconsistent", "dropped", "no-longer-listed"
	detail     *m.ObjectDetail
	shown      bool // detail may be displayed
	def        m.Definition
	source     *api.Unit // the read of def, once the source was read
	incomplete []string
	readAt     time.Time
	open       bool
	unlisted   bool        // gone from the names, and only an open page still shows it
	reading    *objectRead // the read in progress, if any
}

// A read in progress, with the state from before it. A read publishes only
// while it is still the current one; cancelling it puts that state back.
type objectRead struct{ before fakeObject }
type namesRead struct{ before api.Unit }

// cancelRead ends a read in progress; its late result is then dropped.
func (o *fakeObject) cancelRead() {
	if o.reading == nil {
		return
	}
	stillOpen := o.open
	*o = o.reading.before
	o.open = stillOpen
}

// cancelRead ends a names read in progress; its late result is then dropped.
func (d *fakeDatabase) cancelRead() {
	if d.reading != nil {
		d.names = d.reading.before
		d.reading = nil
	}
}

var _ api.Core = (*Fake)(nil)

func (f *Fake) Subscribe(listener func(api.Event)) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextSubscriber++
	subscriberID := f.nextSubscriber
	f.subs[subscriberID] = listener
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.subs, subscriberID)
	}
}

func (f *Fake) Close() error {
	f.Engine.Close()
	return nil
}

func (f *Fake) conn(id m.ProfileID) (*fakeConnection, error) {
	for _, c := range f.conns {
		if c.profile.ID == id {
			return c, nil
		}
	}
	return nil, errors.New("no such connection")
}

func (c *fakeConnection) db(id m.DatabaseID) (*fakeDatabase, error) {
	for _, d := range c.dbs {
		if d.id == id {
			return d, nil
		}
	}
	return nil, errors.New("no such database under this connection")
}

func (d *fakeDatabase) object(k m.ObjectKey) *fakeObject {
	for _, o := range d.objects {
		if o.obj.Key == k {
			return o
		}
	}
	return nil
}

// emit sends an event to every subscriber, outside the lock.
func (f *Fake) emit(event api.Event) {
	subs := make([]func(api.Event), 0, len(f.subs))
	for _, listener := range f.subs {
		subs = append(subs, listener)
	}
	go func() {
		for _, fn := range subs {
			fn(event)
		}
	}()
}

// sleep waits n simulated read steps, so the window shows loading states.
func (f *Fake) sleep(ctx context.Context, n int) {
	sleepFor(ctx, time.Duration(n)*f.Delay)
}

func sleepFor(ctx context.Context, wait time.Duration) {
	if wait <= 0 {
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(wait):
	}
}

func timeAt(t time.Time) *time.Time { return &t }
