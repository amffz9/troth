package core

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/config"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// reasonsText joins a mark's reasons for a message or a search.
func reasonsText(mark api.Mark) string { return strings.Join(mark.Reasons, " | ") }

// waitIdle waits until no read is in flight anywhere.
func waitIdle(t *testing.T, c *Core) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		busy := false
		for _, profile := range c.profiles {
			for _, database := range profile.databases {
				for _, unit := range database.allUnits() {
					if len(unit.flights) > 0 {
						busy = true
					}
				}
			}
		}
		c.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("reads still in flight")
}

// memoryCredentials is the credential store of tests; failDelete makes Delete fail.
type memoryCredentials struct {
	mu         sync.Mutex
	passwords  map[m.ProfileID]string
	down       bool
	failDelete bool
}

func (c *memoryCredentials) Get(profileID m.ProfileID) (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down {
		return "", false, errFakeStore
	}
	p, ok := c.passwords[profileID]
	return p, ok, nil
}

func (c *memoryCredentials) Set(profileID m.ProfileID, password string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down {
		return errFakeStore
	}
	c.passwords[profileID] = password
	return nil
}

func (c *memoryCredentials) Delete(profileID m.ProfileID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failDelete {
		return errFakeStore
	}
	delete(c.passwords, profileID)
	return nil
}

type credentialStoreError struct{}

func (credentialStoreError) Error() string { return "no credential store" }

var errFakeStore = credentialStoreError{}

// harness is a core on a fake adapter, with its own config folder and clock.
type harness struct {
	t         *testing.T
	clock     *fake.TickClock
	adapter   *fake.Adapter
	configDir string
	creds     *memoryCredentials
	limits    Limits
	core      *Core
	ctx       context.Context
	// loadsNames turns on loading after connecting. Tests of single reads
	// leave it off.
	loadsNames bool
}

// newHarness starts a core; the test fails if Close leaves a goroutine running.
func newHarness(t *testing.T) *harness {
	t.Helper()
	e := &harness{t: t, clock: fake.NewTickClock(), adapter: fake.NewAdapter(), configDir: t.TempDir(), creds: &memoryCredentials{passwords: map[m.ProfileID]string{}},
		limits: Limits{CallTimeout: 5 * time.Second, OpenTimeout: 5 * time.Second, FocusRefreshAge: time.Second, ReopenAfter: []time.Duration{}}, ctx: context.Background()}
	e.start()
	t.Cleanup(func() {
		done := make(chan struct{})
		go func() { e.core.Close(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Errorf("Close did not return: a goroutine of the core is still running")
		}
	})
	return e
}

// start opens the config folder and starts a core on it.
func (e *harness) start() {
	store, err := config.Open(e.configDir)
	if err != nil {
		e.t.Fatal(err)
	}
	c, err := New(e.adapter, e.creds, store, e.clock, e.limits)
	if err != nil {
		e.t.Fatal(err)
	}
	c.loadsNames = e.loadsNames
	e.core = c
}

// restart models closing and starting the tool: same config folder, nothing in memory.
func (e *harness) restart() {
	e.core.Close()
	e.start()
}

// server adds a fake SQL Server to the adapter.
func (e *harness) server(name string) *fake.Server {
	return fake.NewServer(e.clock, name, "sa", "pw")
}

var nextPort = 14330

// profile routes a new address to s and saves a profile with a stored password.
func (e *harness) profile(label string, server *fake.Server) m.ProfileID {
	e.t.Helper()
	nextPort++
	port := nextPort
	e.adapter.Route("127.0.0.1", port, server)
	view, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: m.Profile{Label: label, Colour: label, Glyph: "g", Host: "127.0.0.1", Port: port, User: "sa"},
		Password: "pw", SavePassword: true})
	if err != nil {
		e.t.Fatal(err)
	}
	return view.Profile.ID
}

// port is the route of a saved profile.
func (e *harness) port(profileID m.ProfileID) int {
	e.core.mu.Lock()
	defer e.core.mu.Unlock()
	return e.core.profiles[profileID].settings.Port
}

// connect connects a profile, expects that to succeed, and waits until its
// databases were checked.
func (e *harness) connect(profileID m.ProfileID) api.ConnectionView {
	e.t.Helper()
	if _, err := e.core.Connect(e.ctx, profileID, ""); err != nil {
		e.t.Fatal(err)
	}
	e.waitOpened(profileID)
	return e.connectionView(profileID)
}

// refresh reads the server again and waits until its databases were checked.
func (e *harness) refresh(profileID m.ProfileID) api.ConnectionView {
	e.t.Helper()
	if _, err := e.core.RefreshServer(e.ctx, profileID); err != nil {
		e.t.Fatal(err)
	}
	e.waitOpened(profileID)
	return e.connectionView(profileID)
}

func (e *harness) waitOpened(profileID m.ProfileID) {
	e.t.Helper()
	waitUntil(e.t, "the databases were checked", func() bool {
		for _, database := range e.connectionView(profileID).Databases {
			if database.Opening {
				return false
			}
		}
		return true
	})
}

// acceptCertificate accepts the changed certificate that a refused connect showed.
func (e *harness) acceptCertificate(profileID m.ProfileID, refused api.ConnectionView) {
	e.t.Helper()
	if refused.CertificateChange == nil {
		e.t.Fatalf("no certificate change to accept: %s %q", refused.Transport, refused.Message)
	}
	if _, err := e.core.AcceptCertificate(e.ctx, profileID, refused.CertificateChange.Presented); err != nil {
		e.t.Fatal(err)
	}
}

// accept accepts every different database whose name is in names (all when empty).
func (e *harness) accept(profileID m.ProfileID, names ...string) api.ConnectionView {
	e.t.Helper()
	var items []api.AcceptItem
	for _, database := range e.connectionView(profileID).Databases {
		if database.Difference != nil && (len(names) == 0 || contains(names, database.Name)) {
			items = append(items, api.AcceptItem{ID: database.ID, Token: database.Difference.Token})
		}
	}
	if _, err := e.core.AcceptDatabases(e.ctx, profileID, items); err != nil {
		e.t.Fatal(err)
	}
	e.waitOpened(profileID)
	return e.connectionView(profileID)
}

// What a database's queries may do, as the tests say it.
const (
	writable     = m.AccessWritable
	readOnly     = m.AccessReadOnly
	asConnection = m.AccessInherit
)

// setRefresh chooses whether the connection's catalogs are read again by
// themselves.
func (e *harness) setRefresh(profileID m.ProfileID, mode m.RefreshMode) {
	e.t.Helper()
	settings := e.connectionView(profileID).Profile
	settings.RefreshMode = mode
	if _, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: settings}); err != nil {
		e.t.Fatal(err)
	}
}

// setAccess gives the named databases a setting of their own (all when empty).
func (e *harness) setAccess(profileID m.ProfileID, environment m.Access, names ...string) {
	e.t.Helper()
	for _, database := range e.connectionView(profileID).Databases {
		if len(names) == 0 || contains(names, database.Name) {
			if err := e.core.SetDatabaseSettings(e.ctx, profileID, database.ID, api.DatabaseSettings{Access: environment}); err != nil {
				e.t.Fatal(err)
			}
		}
	}
}

// databaseID finds a database's registry id by name.
func (e *harness) databaseID(profileID m.ProfileID, name string) m.DatabaseID {
	e.t.Helper()
	for _, connection := range e.core.Connections(e.ctx) {
		if connection.Profile.ID != profileID {
			continue
		}
		for _, databaseView := range connection.Databases {
			if databaseView.Name == name {
				return databaseView.ID
			}
		}
	}
	e.t.Fatalf("no database %q", name)
	return ""
}

// databaseView is the held view of one database, without I/O.
func (e *harness) databaseView(profileID m.ProfileID, databaseID m.DatabaseID) api.DatabaseView {
	e.t.Helper()
	for _, connection := range e.core.Connections(e.ctx) {
		if connection.Profile.ID != profileID {
			continue
		}
		for _, databaseView := range connection.Databases {
			if databaseView.ID == databaseID {
				return databaseView
			}
		}
	}
	e.t.Fatalf("no database %q", databaseID)
	return api.DatabaseView{}
}

// connectionView is the held view of one connection, without I/O.
func (e *harness) connectionView(profileID m.ProfileID) api.ConnectionView {
	for _, connection := range e.core.Connections(e.ctx) {
		if connection.Profile.ID == profileID {
			return connection
		}
	}
	e.t.Fatalf("no profile %s", profileID)
	return api.ConnectionView{}
}

// heldNames is the held tree, without I/O.
func (e *harness) heldNames(profileID m.ProfileID, databaseID m.DatabaseID) api.NamesView {
	e.t.Helper()
	view, err := e.core.Names(e.ctx, profileID, databaseID)
	if err != nil {
		e.t.Fatal(err)
	}
	return view
}

// loadNames reads the names now, as the user does.
func (e *harness) loadNames(profileID m.ProfileID, databaseID m.DatabaseID) api.NamesView {
	e.t.Helper()
	view, err := e.core.LoadNames(e.ctx, profileID, databaseID)
	if err != nil {
		e.t.Fatal(err)
	}
	return view
}

// keyOf finds a listed object by schema and name.
func (e *harness) keyOf(profileID m.ProfileID, databaseID m.DatabaseID, schema, name string) m.ObjectKey {
	e.t.Helper()
	for _, row := range e.heldNames(profileID, databaseID).Objects {
		if row.Object.Schema == schema && row.Object.Name == name {
			return row.Object.Key
		}
	}
	e.t.Fatalf("no %s.%s in the held names", schema, name)
	return m.ObjectKey{}
}

// openObject reads an object now and shows it.
func (e *harness) openObject(profileID m.ProfileID, key m.ObjectKey) api.ObjectView {
	e.t.Helper()
	view, err := e.core.OpenObject(e.ctx, profileID, key)
	if err != nil {
		e.t.Fatal(err)
	}
	return view
}

// heldObject is the held object view, without I/O.
func (e *harness) heldObject(profileID m.ProfileID, key m.ObjectKey) api.ObjectView {
	e.t.Helper()
	view, err := e.core.Object(e.ctx, profileID, key)
	if err != nil {
		e.t.Fatal(err)
	}
	return view
}

// listedNames returns every row of a list as "schema.name".
func listedNames(view api.NamesView) []string {
	var out []string
	for _, row := range view.Objects {
		out = append(out, row.Object.Schema+"."+row.Object.Name)
	}
	return out
}

// contains reports whether a list has an exact entry.
func contains(list []string, text string) bool {
	for _, x := range list {
		if x == text {
			return true
		}
	}
	return false
}

// occurrences counts exact entries in a list.
func occurrences(list []string, text string) int {
	n := 0
	for _, x := range list {
		if x == text {
			n++
		}
	}
	return n
}

// countCalls counts adapter calls to a server whose name starts with prefix.
func countCalls(server *fake.Server, prefix string) int {
	count := 0
	for _, c := range server.Calls() {
		if strings.HasPrefix(c, prefix) {
			count++
		}
	}
	return count
}

// waitReached waits until a read has reached a pause point.
func waitReached(t *testing.T, paused *fake.Pause) {
	t.Helper()
	select {
	case <-paused.Reached():
	case <-time.After(5 * time.Second):
		t.Fatal("the read never reached the pause point")
	}
}

// inBackground runs a blocking call and returns its result on a channel.
func inBackground[T any](f func() T) <-chan T {
	ch := make(chan T, 1)
	go func() { ch <- f() }()
	return ch
}

// receive waits for a result, and fails the test if none comes.
func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("call did not return")
	}
	var z T
	return z
}

// fixture is one server with Billing (dbo.Orders, dbo.Customers, dbo.OrderLines
// and two foreign keys) and Archive (dbo.Orders with other columns).
type fixture struct {
	*harness
	catalog                               *fake.Server
	billing, archive                      *fake.DB
	orders, customers, orderLines         int
	ordersToCustomers, orderLinesToOrders int
	profileID                             m.ProfileID
	billingID, archiveID                  m.DatabaseID
}

// newFixture connects to a server with two databases. Writable ones refresh
// by themselves and the others do not, which keeps the two kinds of test
// apart: neither setting depends on the other in the program.
func newFixture(t *testing.T, environment m.Access) *fixture {
	e := newHarness(t)
	f := &fixture{harness: e, catalog: e.server("srvA")}
	f.billing = f.catalog.AddDB("Billing", "6f1d0000-0000-0000-0000-000000000001", "2026-12-01T10:00:00.000")
	f.archive = f.catalog.AddDB("Archive", "02bc0000-0000-0000-0000-000000000002", "2026-12-01T10:00:00.000")
	f.billing.AddSchema("sales")
	f.customers = f.billing.AddTable("dbo", "Customers", fake.Col{Name: "Id", Type: "int"})
	f.orders = f.billing.AddTable("dbo", "Orders", fake.Col{Name: "Id", Type: "bigint"}, fake.Col{Name: "CustomerId", Type: "int"}, fake.Col{Name: "Total", Type: "decimal(12,2)"})
	f.orderLines = f.billing.AddTable("dbo", "OrderLines", fake.Col{Name: "Id", Type: "int"}, fake.Col{Name: "OrderId", Type: "bigint"})
	f.ordersToCustomers = f.billing.AddFK("FK_Orders_Customers", f.orders, []string{"CustomerId"}, f.customers, []string{"Id"})
	f.orderLinesToOrders = f.billing.AddFK("FK_OrderLines_Orders", f.orderLines, []string{"OrderId"}, f.orders, []string{"Id"})
	f.archive.AddTable("dbo", "Orders", fake.Col{Name: "ArchivedId", Type: "int"})
	f.profileID = e.profile("billing-dev", f.catalog)
	if environment != writable {
		e.setRefresh(f.profileID, m.RefreshManual)
	}
	e.connect(f.profileID)
	if environment != asConnection {
		e.setAccess(f.profileID, environment)
	}
	f.billingID = e.databaseID(f.profileID, "Billing")
	f.archiveID = e.databaseID(f.profileID, "Archive")
	return f
}
