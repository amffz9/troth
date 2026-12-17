package fakecore

import (
	"context"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// Tests here read as set up, act, expect.

// newFake returns the demo core with its delays turned off.
func newFake() *Fake {
	fake := New()
	fake.Delay = 0
	return fake
}

// TestCoversEveryState checks that the demo data shows every state of section
// 6 at least once, so the window's tests and screenshots can reach them all.
func TestCoversEveryState(t *testing.T) {
	// Set up: walk every connection, database and object,
	// noting each state seen.
	fake := New()
	fake.Delay = 0
	ctx := context.Background()
	seen := map[string]bool{}
	mark := func(kind string) { seen[kind] = true }

	for _, conn := range fake.Connections(ctx) {
		mark("transport:" + string(conn.Transport))
		if conn.CertificateChange != nil {
			mark("certificate-change")
		}
		if conn.Profile.Environment == m.EnvUnset {
			mark("env:unset")
		}
		if conn.NeedsPassword {
			mark("needs-password")
		}
		for _, db := range conn.Databases {
			mark("identity:" + string(db.Identity))
			mark("availability:" + string(db.Availability))
			mark("coverage:" + string(db.Coverage))
			mark("names:" + string(db.Names.State))
			mark("mark:" + string(db.Names.Mark.Kind))
			if db.OwnEnvironment != m.EnvUnset {
				mark("env:own")
			}
			if db.Difference != nil {
				mark("difference")
			}
			names, err := fake.Names(ctx, conn.Profile.ID, db.ID)
			if err != nil {
				t.Fatal(err)
			}
			if names.History {
				mark("history")
			}
			for _, row := range names.Objects {
				mark("unit:" + string(row.State))
				mark("mark:" + string(row.Mark.Kind))
			}
			if !db.Read.Allow && db.Show.Allow {
				mark("decision:held")
			}
		}
	}
	// What was removed shows only on a page that is open.
	for _, gone := range []struct{ profile, name string }{{"p-billing", "Shipments"}, {"p-live", "OldSales"}} {
		view := openByName(t, fake, m.ProfileID(gone.profile), gone.name)
		mark("unit:" + string(view.Unit.State))
	}
	// Ends and hidden definitions are in object views.
	for _, held := range fake.conns {
		for _, heldDB := range held.dbs {
			for _, edge := range heldDB.edges {
				mark("end:" + string(edge.To.State))
			}
			for _, heldObject := range heldDB.objects {
				if heldObject.def.State == m.DefHidden {
					mark("hidden-definition")
				}
				if heldObject.detail != nil && len(heldObject.detail.Properties) > 0 {
					mark("properties")
				}
				if heldObject.detail != nil && len(heldObject.detail.NotShown) > 0 {
					mark("not-shown")
				}
				if heldObject.detail != nil {
					for _, col := range heldObject.detail.Columns {
						if col.Default.State == m.DefHidden {
							mark("hidden-default")
						}
					}
				}
				if strings.ContainsRune(heldObject.obj.Name, '\u202E') {
					mark("hostile:rlo")
				}
				if strings.Contains(heldObject.obj.Name, "<script>") {
					mark("hostile:html")
				}
			}
		}
	}

	// Expect: every state is shown somewhere.
	want := []string{
		"transport:disconnected", "transport:connecting", "transport:engine-silent", "transport:login-refused",
		"transport:connected", "transport:unreachable", "transport:certificate-refused", "certificate-change", "needs-password",
		"identity:unknown", "identity:matching", "identity:changed", "identity:not-listed", "difference",
		"availability:online", "availability:not-ready", "availability:blocked", "availability:unknown",
		"coverage:full", "coverage:unproven", "env:unset", "env:own", "history", "decision:held",
		"names:not-loaded", "names:read", "names:stale",
		"unit:not-loaded", "unit:loading", "unit:read", "unit:stale", "unit:failed", "unit:no-longer-listed", "unit:dropped",
		"mark:read", "mark:stale", "mark:partial", "mark:inconsistent",
		"end:resolved", "end:not-accessible", "end:outside-scope", "end:unknown",
		"hidden-definition", "hidden-default", "hostile:rlo", "hostile:html",
		"properties", "not-shown",
	}
	for _, state := range want {
		if !seen[state] {
			t.Errorf("demo data never shows %s", state)
		}
	}
}

// openByName opens the first object that search finds by its name.
func openByName(t *testing.T, fake *Fake, profile m.ProfileID, name string) api.ObjectView {
	t.Helper()
	for _, hit := range fake.Search(context.Background(), name, 10).Hits {
		if hit.Profile == profile && hit.Object.Name == name {
			view, err := fake.OpenObject(context.Background(), profile, hit.Object.Key)
			if err != nil {
				t.Fatal(err)
			}
			return view
		}
	}
	t.Fatalf("no object %s on %s", name, profile)
	return api.ObjectView{}
}

// A dropped table is in no list any more, and neither are its constraints. The
// page that found it gone still shows it.
func TestDroppedTableLeavesTheNames(t *testing.T) {
	fake := newFake()
	opened := openByName(t, fake, "p-billing", "Shipments")
	names, err := fake.Names(context.Background(), "p-billing", opened.Key.DB)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range names.Objects {
		if row.Object.Key.ID == opened.Key.ID || row.Object.Key.Parent == opened.Key.ID {
			t.Errorf("still listed: %s", row.Object.Name)
		}
	}
	if held, err := fake.Object(context.Background(), "p-billing", opened.Key); err != nil || held.Unit.State != api.UnitDropped {
		t.Errorf("the open page: %v %v", held.Unit, err)
	}
}

// The keyboard walk-through at the core level: connect, find, open, follow.
func TestStagingWalkThrough(t *testing.T) {
	fake := newFake()
	ctx := context.Background()
	const profile = m.ProfileID("p-staging")

	// Connect: first without the password, which is refused, then with it.
	if _, err := fake.Connect(ctx, profile, ""); err == nil {
		t.Fatal("connect without a password should ask for one")
	}
	connected, err := fake.Connect(ctx, profile, "secret")
	if err != nil || connected.Transport != api.Connected || connected.NeedsReview || len(connected.Databases) != 2 {
		t.Fatalf("connect: %+v %v", connected.Transport, err)
	}

	// The names are there. Find a table, open it and follow its foreign key.
	names, err := fake.Names(ctx, profile, connected.Databases[0].ID)
	if err != nil || names.Database.Names.State != api.UnitRead {
		t.Fatalf("names: %v %v", names.Database.Names, err)
	}
	search := fake.Search(ctx, "contacts", 10)
	if len(search.Hits) == 0 || search.Coverage == "" {
		t.Fatalf("search: %+v", search)
	}
	opened, err := fake.OpenObject(ctx, profile, search.Hits[0].Object.Key)
	if err != nil || opened.Detail == nil || len(opened.ForeignKeys) != 1 {
		t.Fatalf("open: %+v %v", opened.Unit, err)
	}
	target, err := fake.OpenObject(ctx, profile, opened.ForeignKeys[0].To.Key)
	if err != nil || target.Detail == nil || target.Detail.Object.Name != "Accounts" {
		t.Fatalf("follow: %v", err)
	}
	if len(target.ReferencedBy) != 1 {
		t.Fatalf("referenced by: %d", len(target.ReferencedBy))
	}
}

// openSlowly starts OpenObject with a delay long enough to act during the
// read, waits until the read shows as loading, and returns a function that
// waits for the call to return.
func openSlowly(t *testing.T, fake *Fake, profileID m.ProfileID, key m.ObjectKey) (finish func()) {
	t.Helper()
	fake.Delay = 300 * time.Millisecond
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = fake.OpenObject(context.Background(), profileID, key)
	}()
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if view, _ := fake.Object(context.Background(), profileID, key); view.Unit.State == api.UnitLoading {
			return func() { <-done }
		}
		if time.Now().After(deadline) {
			t.Fatal("the read did not start")
		}
	}
}

// keyOf finds an object of the demo data by name.
func keyOf(t *testing.T, fake *Fake, profileID m.ProfileID, databaseID m.DatabaseID, name string) m.ObjectKey {
	t.Helper()
	names, err := fake.Names(context.Background(), profileID, databaseID)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range names.Objects {
		if row.Object.Name == name {
			return row.Object.Key
		}
	}
	t.Fatalf("no object %q", name)
	return m.ObjectKey{}
}

// Like the real core, the demo drops a read that ends after its object was
// closed: the object is as it was before the read, not freshly read.
func TestClosedObjectPublishesNothing(t *testing.T) {
	fake := newFake()
	key := keyOf(t, fake, "p-billing", "p-billing/billing", "ChangeLog")
	before, _ := fake.Object(context.Background(), "p-billing", key)

	finish := openSlowly(t, fake, "p-billing", key)
	fake.CloseObject(context.Background(), "p-billing", key)
	finish()

	after, _ := fake.Object(context.Background(), "p-billing", key)
	if after.Unit.State != before.Unit.State || after.Detail != nil {
		t.Fatalf("published after closing: state %q (was %q), detail %v", after.Unit.State, before.Unit.State, after.Detail)
	}
}

// Like the real core, the demo makes everything stale on disconnect. It stays
// stale after connecting again, until it is read again, and a read that was
// running publishes nothing.
func TestDisconnectMakesHeldDataStale(t *testing.T) {
	// Set up: a read table, and a read of another in progress.
	fake := newFake()
	ctx := context.Background()
	orders := keyOf(t, fake, "p-billing", "p-billing/billing", "Customers")
	running := keyOf(t, fake, "p-billing", "p-billing/billing", "ChangeLog")
	finish := openSlowly(t, fake, "p-billing", running)

	// Act: disconnect, let the read end, connect again.
	if err := fake.Disconnect(ctx, "p-billing"); err != nil {
		t.Fatal(err)
	}
	finish()
	fake.Delay = 0
	if _, err := fake.Connect(ctx, "p-billing", "pw"); err != nil {
		t.Fatal(err)
	}

	// Expect: the names were read again, the table is stale, and the interrupted read is not shown.
	names, _ := fake.Names(ctx, "p-billing", "p-billing/billing")
	if names.Database.Names.State != api.UnitRead {
		t.Errorf("names after reconnecting: %+v, want them read again", names.Database.Names)
	}
	view, _ := fake.Object(ctx, "p-billing", orders)
	if view.Unit.State != api.UnitStale {
		t.Errorf("a held table after reconnecting: %q, want stale", view.Unit.State)
	}
	if interrupted, _ := fake.Object(ctx, "p-billing", running); interrupted.Detail != nil {
		t.Errorf("the interrupted read was published: %+v", interrupted.Unit)
	}

	// Reading again clears it.
	if _, err := fake.OpenObject(ctx, "p-billing", orders); err != nil {
		t.Fatal(err)
	}
	if view, _ = fake.Object(ctx, "p-billing", orders); view.Unit.State != api.UnitRead {
		t.Errorf("after reading again: %q", view.Unit.State)
	}
}

// The demo lists constraints, triggers and built-in schemas as a real server
// does, so that the window's tests see what real name lists look like.
func TestNamesListWhatARealServerLists(t *testing.T) {
	fake := newFake()
	names, err := fake.Names(context.Background(), "p-billing", "p-billing/billing")
	if err != nil {
		t.Fatal(err)
	}
	tables := map[string]bool{}
	for _, row := range names.Objects {
		if row.Object.Key.Class == m.ClassTable {
			tables[row.Object.Key.ID] = true
		}
	}
	listed := map[string]int{}
	for _, row := range names.Objects {
		class := row.Object.Key.Class
		if class != m.ClassConstraint && class != m.ClassTrigger {
			continue
		}
		listed[row.Object.Name]++
		if !tables[row.Object.Key.Parent] {
			t.Errorf("%s %q has the parent %q, which is no listed table", class, row.Object.Name, row.Object.Key.Parent)
		}
	}
	for _, name := range []string{"PK_Orders", "UQ_Orders_Number", "CK_Orders_Total", "DF_Orders_Total", "FK_Orders_Customers", "trg_Orders_Audit", "PK_OrderLines"} {
		if listed[name] != 1 {
			t.Errorf("%s is listed %d times, want once", name, listed[name])
		}
	}
	if len(names.Schemas) < len(builtInSchemas) {
		t.Errorf("%d schemas listed, want the built-in ones too", len(names.Schemas))
	}
}

// Accepting a new certificate takes exactly the one that was shown, connects
// nothing and accepts no database: the databases are compared after connecting.
func TestAcceptCertificate(t *testing.T) {
	fake := newFake()
	ctx := context.Background()
	connection := func() api.ConnectionView {
		for _, view := range fake.Connections(ctx) {
			if view.Profile.ID == "p-restarted" {
				return view
			}
		}
		t.Fatal("restarted-dev is missing")
		return api.ConnectionView{}
	}
	before := connection()
	if before.Transport != api.CertificateRefused || before.CertificateChange == nil {
		t.Fatalf("set up: %q with change %v", before.Transport, before.CertificateChange)
	}
	shown := *before.CertificateChange

	// Anything else than the presented certificate is refused and changes nothing.
	for _, other := range []string{"", shown.Remembered, "00"} {
		if _, err := fake.AcceptCertificate(ctx, "p-restarted", other); err == nil {
			t.Errorf("accepted %q, which the server did not present", other)
		}
	}
	if now := connection(); now.Profile.PinnedCert != shown.Remembered || now.CertificateChange == nil {
		t.Fatalf("a refused accept changed the connection: %+v", now)
	}

	// The shown one is remembered; the connection is still not connected.
	view, err := fake.AcceptCertificate(ctx, "p-restarted", shown.Presented)
	if err != nil {
		t.Fatal(err)
	}
	if view.Transport != api.Disconnected || view.CertificateChange != nil || view.Profile.PinnedCert != shown.Presented {
		t.Fatalf("after accepting: %+v", view)
	}

	// Connecting then compares the databases: one is the same, one is not.
	view, err = fake.Connect(ctx, "p-restarted", "pw")
	if err != nil || view.Transport != api.Connected {
		t.Fatalf("connect: %q, %v", view.Transport, err)
	}
	if view.Databases[0].Identity != api.Matching || view.Databases[1].Identity != api.Changed || !view.NeedsReview {
		t.Fatalf("databases after accepting: %q and %q, review %v", view.Databases[0].Identity, view.Databases[1].Identity, view.NeedsReview)
	}
}

// The window's tests prove something about the real core only where the demo
// core does the same. These are places where it once did not.

func TestAcceptingIsAllOrNothing(t *testing.T) {
	fake := newFake()
	ctx := context.Background()
	billing := fake.Connections(ctx)[0]
	var items []api.AcceptItem
	for _, database := range billing.Databases {
		if database.Difference != nil {
			items = append(items, api.AcceptItem{ID: database.ID, Token: database.Difference.Token})
		}
	}
	if len(items) < 2 {
		t.Fatal("the demo needs two databases that changed")
	}
	right := items[1].Token
	items[1].Token = "stale-token"

	after, err := fake.AcceptDatabases(ctx, billing.Profile.ID, items)

	if err == nil || !after.NeedsReview || fake.Connections(ctx)[0].Databases[0].Identity != billing.Databases[0].Identity {
		t.Fatalf("a stale token was accepted: %v", err)
	}
	items[1].Token = right
	if after, err = fake.AcceptDatabases(ctx, billing.Profile.ID, items); err != nil || after.NeedsReview {
		t.Fatalf("accepting both: %v, review %v", err, after.NeedsReview)
	}
}

func TestRouteChangeEndsTheSession(t *testing.T) {
	fake := newFake()
	ctx := context.Background()
	profile := fake.Connections(ctx)[0].Profile
	profile.Port++

	view, err := fake.SaveConnection(ctx, api.ProfileInput{Profile: profile})

	if err != nil || view.Transport != api.Disconnected {
		t.Fatalf("transport %s after another port was saved, %v", view.Transport, err)
	}
	for _, database := range view.Databases {
		if database.Names.State == api.UnitRead {
			t.Fatalf("%s still looks read", database.Name)
		}
	}
}

func TestDisconnectWhileConnectingStays(t *testing.T) {
	fake := newFake()
	fake.Delay = 30 * time.Millisecond
	ctx := context.Background()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = fake.Connect(ctx, "p-billing", "demo")
	}()
	for fake.Connections(ctx)[0].Transport != api.Connecting {
		time.Sleep(time.Millisecond)
	}
	if err := fake.Disconnect(ctx, "p-billing"); err != nil {
		t.Fatal(err)
	}
	<-done
	if transport := fake.Connections(ctx)[0].Transport; transport != api.Disconnected {
		t.Fatalf("the earlier connect undid the disconnect: %s", transport)
	}
}

// The demo's query tabs follow the rules of the real ones; only the rows are
// invented.
func TestQueriesInTheDemo(t *testing.T) {
	f := New()
	f.Delay = 0
	defer f.Close()
	run := func(id m.ProfileID, db m.DatabaseID, text string) (api.QueryID, api.QueryView) {
		t.Helper()
		tab, err := f.OpenQuery(t.Context(), id, db)
		if err != nil {
			t.Fatal(err)
		}
		for range 500 { // on live, the login's rights are looked up first
			if tab, _ = f.Query(t.Context(), tab.ID); tab.Right.Allow {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if _, err := f.RunQuery(t.Context(), tab.ID, api.QueryInput{Text: text}); err != nil {
			t.Fatal(err)
		}
		for range 500 {
			view, err := f.Query(t.Context(), tab.ID)
			if err != nil {
				t.Fatal(err)
			}
			if view.Run.State != api.RunRunning {
				return tab.ID, view
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("the run does not end")
		return "", api.QueryView{}
	}
	var dev, live *fakeConnection
	for _, conn := range f.conns {
		switch conn.profile.ID {
		case "p-billing":
			dev = conn
		case "p-live":
			live = conn
		}
	}
	table := ""
	for _, object := range dev.dbs[0].objects {
		if object.obj.Key.Class == m.ClassTable && table == "" {
			table = "[" + object.obj.Schema + "].[" + object.obj.Name + "]"
		}
	}
	id, view := run(dev.profile.ID, dev.dbs[0].id, "SELECT * FROM "+table+"; SELECT 1 AS One, 'a' AS Letter")
	if view.Run.State != api.RunDone || len(view.Run.Results) != 2 {
		t.Fatalf("on dev: %+v", view.Run)
	}
	rows, err := f.QueryRows(t.Context(), id, api.RowsWanted{Run: view.Run.Number, Result: 1, Count: 10})
	if err != nil || len(rows.Rows) != 1 || *rows.Rows[0][0] != "1" || *rows.Rows[0][1] != "a" {
		t.Errorf("rows %+v, %v", rows, err)
	}
	if _, view = run(dev.profile.ID, dev.dbs[0].id, "SELECT * FROM dbo.NoSuchTable"); view.Run.State != api.RunFailed {
		t.Errorf("a table that does not exist: %+v", view.Run)
	}
	if _, view = run(dev.profile.ID, dev.dbs[0].id, "DELETE "+table); !view.Transaction.Open {
		t.Errorf("after a change no transaction is open: %+v", view)
	}
	if _, view = run(live.profile.ID, live.dbs[0].id, "DELETE dbo.Orders"); view.Run.State != api.RunFailed {
		t.Errorf("a change on live: %+v", view.Run)
	}
}
