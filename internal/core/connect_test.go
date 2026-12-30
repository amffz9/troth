package core

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// Host "localhost" is refused with 127.0.0.1 offered.
func TestLocalhostRefused(t *testing.T) {
	e := newHarness(t)
	for _, h := range []string{"localhost", "LOCALHOST", "localhost."} {
		_, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: m.Profile{Label: "x", Colour: "c", Glyph: "g", Host: h, Port: 1433, User: "sa"}})
		if !errors.Is(err, ErrLocalhost) || !strings.Contains(err.Error(), "127.0.0.1") {
			t.Fatalf("%q: %v", h, err)
		}
	}
	view, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: m.Profile{Label: "x", Colour: "c", Glyph: "g", Host: "127.0.0.1", Port: 1433, User: "sa"}})
	if err != nil || view.Profile.TLSPolicy != m.TLSPinFirstUse {
		t.Fatalf("loopback defaults to pin on first use: %v %+v", err, view.Profile)
	}
	view, err = e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: m.Profile{Label: "y", Colour: "d", Glyph: "g", Host: "db.example.com", Port: 1433, User: "app"}})
	if err != nil || view.Profile.TLSPolicy != m.TLSPinFirstUse || view.Profile.TLSName != "" {
		t.Fatalf("a remote server defaults to pin on first use too: %v %+v", err, view.Profile)
	}
	// Colour and letters are looks: several connections can share a mark. The
	// name and the address tell them apart.
	view, err = e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: m.Profile{Label: "z", Colour: "c", Glyph: "g", Host: "127.0.0.2", Port: 1, User: "sa"}})
	if err != nil || view.Profile.AllowChanges || view.Profile.RefreshMode != m.RefreshOnFocus {
		t.Fatalf("a new connection is read-only and refreshes its catalog: %v %+v", err, view.Profile)
	}
}

// Readiness comes from a session in the database, not from the login.
func TestReadinessNeedsProbeNotLogin(t *testing.T) {
	f := newFixture(t, writable)
	f.catalog.FailNext("probe@Billing", &m.Error{Kind: m.ErrOther, Message: "the session could not start"})
	f.connect(f.profileID)
	databaseView := f.databaseView(f.profileID, f.billingID)
	if f.connectionView(f.profileID).Transport != api.Connected || databaseView.Availability == api.AvailOnline {
		t.Fatalf("a login and a listed ONLINE state are not enough: %+v", databaseView)
	}
	if !strings.HasPrefix(databaseView.Read.Reason, "Retry only") {
		t.Fatalf("unknown readiness offers a retry: %q", databaseView.Read.Reason)
	}
}

// Review 1: Editing the route while a connection is being opened must not attach
// the old route's connection to the edited profile.
func TestRouteEditDuringOpenIsNotInstalled(t *testing.T) {
	e := newHarness(t)
	oldServer := e.server("old")
	oldServer.AddDB("Billing", "6f1d0000-0000-0000-0000-000000000001", "2026-12-01T10:00:00.000")
	profileID := e.profile("route", oldServer)
	newServer := e.server("new")
	nextPort++
	e.adapter.Route("127.0.0.1", nextPort, newServer)
	opening := oldServer.Pause("open:before")
	connecting := inBackground(func() api.ConnectionView { view, _ := e.core.Connect(e.ctx, profileID, ""); return view })
	waitReached(t, opening)

	edited := e.connectionView(profileID).Profile
	edited.Port = nextPort
	if _, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: edited}); err != nil {
		t.Fatal(err)
	}
	opening.Release()
	receive(t, connecting)

	if count := oldServer.OpenConns(); count != 0 {
		t.Fatalf("the old route's connection stayed open (%d)", count)
	}
	if view := e.connectionView(profileID); view.Transport == api.Connected {
		t.Fatalf("the edited profile shows a connection it never opened: %+v", view)
	}
}

// Review 27: A Connect queued behind another does nothing once its profile is deleted.
func TestQueuedConnectAfterDelete(t *testing.T) {
	e := newHarness(t)
	server := e.server("queued")
	server.AddDB("Billing", "6f1d0000-0000-0000-0000-000000000001", "2026-12-01T10:00:00.000")
	profileID := e.profile("queued", server)
	opening := server.Pause("open:before")
	first := inBackground(func() error { _, err := e.core.Connect(e.ctx, profileID, ""); return err })
	waitReached(t, opening)
	second := inBackground(func() error { _, err := e.core.Connect(e.ctx, profileID, ""); return err })

	if err := e.core.DeleteConnection(e.ctx, profileID); err != nil {
		t.Fatal(err)
	}
	opening.Release()
	receive(t, first)

	if err := receive(t, second); err == nil {
		t.Fatal("a Connect for a deleted profile must fail")
	}
	if count := server.OpenConns(); count != 0 {
		t.Fatalf("a connection was left open for a deleted profile (%d)", count)
	}
}

// A session that ends in one database says nothing about the others: the
// connection stays, the siblings stay readable, and a retry works.
func TestEndedSessionAffectsOneDatabase(t *testing.T) {
	for _, operation := range []string{"names", "probe"} {
		t.Run(operation, func(t *testing.T) {
			f := newFixture(t, writable)
			f.loadNames(f.profileID, f.billingID)
			f.loadNames(f.profileID, f.archiveID)
			f.catalog.FailNext(operation+"@Billing", &m.Error{Kind: m.ErrInterrupted, Message: "closed by the other side"})

			if operation == "names" {
				failed := f.loadNames(f.profileID, f.billingID)
				if failed.Database.Names.Mark.Kind != api.MarkStale || !strings.Contains(reasonsText(failed.Database.Names.Mark), "closed by the other side") {
					t.Fatalf("the failed read must be shown: %+v", failed.Database.Names)
				}
			} else {
				f.refresh(f.profileID)
			}

			if connection := f.connectionView(f.profileID); connection.Transport != api.Connected {
				t.Fatalf("the server still answers, so the connection is not lost: %s %q", connection.Transport, connection.Message)
			}
			if sibling := f.databaseView(f.profileID, f.archiveID); !sibling.Read.Allow || sibling.Names.Mark.Kind != api.MarkRead {
				t.Fatalf("the sibling is unaffected: %+v", sibling)
			}
			if retried := f.loadNames(f.profileID, f.billingID); retried.Database.Names.Mark.Kind != api.MarkRead {
				t.Fatalf("a retry works: %+v", retried.Database.Names)
			}
		})
	}
}

// One lost connection is given once as a reason, although it concerns the
// table, its foreign keys and the connection.
func TestLostConnectionIsOneReason(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, key)
	f.catalog.Cut()
	f.refresh(f.profileID)

	reasons := f.heldObject(f.profileID, key).Unit.Mark.Reasons

	if len(reasons) != 2 || !strings.HasPrefix(reasons[0], "Connection lost at ") || reasons[1] != "Not connected." {
		t.Fatalf("want the loss once and the present state: %q", reasons)
	}
}

func TestSelectedCatalogsRemainDiscoverable(t *testing.T) {
	e := newHarness(t)
	server := e.server("selected")
	server.AddDB("Billing", "6f1d0000-0000-0000-0000-000000000001", "2026-12-01T10:00:00.000")
	server.AddDB("Archive", "02bc0000-0000-0000-0000-000000000002", "2026-12-01T10:00:00.000")
	id := e.profile("selected", server)
	settings := e.connectionView(id).Profile
	settings.AllowChanges = true
	settings.OnlyLoadNamed = true
	settings.NamedDatabases = []string{"Billing"}
	if _, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: settings}); err != nil {
		t.Fatal(err)
	}
	e.connect(id)
	billing := e.databaseID(id, "Billing")
	archive := e.databaseID(id, "Archive")
	if e.databaseView(id, billing).Availability != api.AvailOnline || e.databaseView(id, archive).Availability != api.AvailUnknown {
		t.Fatal("only Billing should have been probed")
	}
	e.loadNames(id, archive)
	if e.databaseView(id, archive).Availability != api.AvailOnline {
		t.Fatal("manual loading should still work")
	}
	e.core.mu.Lock()
	defer e.core.mu.Unlock()
	profile := e.core.profiles[id]
	if automaticReadAllowedLocked(profile, profile.databases[archive]) {
		t.Fatal("a manual read must not enable automatic refresh")
	}
}

// SQL Server's own databases are left out, unless the user named one.
func TestSystemDatabasesAreLeftOut(t *testing.T) {
	f := newFixture(t, writable)
	f.catalog.AddDB("msdb", "aaaa0000-0000-0000-0000-000000000001", "2026-12-01T10:00:00.000")
	if view := f.refresh(f.profileID); len(view.Databases) != 2 || view.NeedsReview {
		t.Fatalf("msdb must not be shown: %+v", view.Databases)
	}
	settings := f.connectionView(f.profileID).Profile
	settings.NamedDatabases = []string{"msdb"}
	if _, err := f.core.SaveConnection(f.ctx, api.ProfileInput{Profile: settings}); err != nil {
		t.Fatal(err)
	}
	f.refresh(f.profileID)
	if database := f.databaseView(f.profileID, f.databaseID(f.profileID, "msdb")); !database.Read.Allow {
		t.Fatalf("msdb was named by hand: %+v", database)
	}
}

// On loss of connection units stay but are stale; reconnecting alone does not clear that.
func TestConnectionLossLeavesStaleUntilReread(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	f.catalog.Cut()
	view := f.loadNames(f.profileID, f.billingID)
	if connection := f.connectionView(f.profileID); connection.Transport != api.Unreachable || !strings.Contains(connection.Message, "connection lost") {
		t.Fatalf("lost connection shown: %+v", connection)
	}
	if len(listedNames(view)) == 0 || view.Database.Names.Mark.Kind != api.MarkStale {
		t.Fatal("units stay, marked stale")
	}
	f.connect(f.profileID)
	if mark := f.databaseView(f.profileID, f.billingID).Names.Mark; mark.Kind != api.MarkStale || !strings.Contains(strings.Join(mark.Reasons, " "), "Connection lost") {
		t.Fatalf("reconnecting must not clear the stale mark: %+v", mark)
	}
	if mark := f.loadNames(f.profileID, f.billingID).Database.Names.Mark; mark.Kind != api.MarkRead {
		t.Fatalf("a new read clears it: %+v", mark)
	}
}

// Review 2: A principal change found by a server refresh makes everything held stale
// until it is read again under the new principal.
func TestPrincipalChangeMakesHeldStructureStale(t *testing.T) {
	f := newFixture(t, readOnly)
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, orders)

	f.catalog.SetPrincipal("app")
	f.refresh(f.profileID)

	names := f.databaseView(f.profileID, f.billingID).Names.Mark
	if names.Kind != api.MarkStale || !strings.Contains(reasonsText(names), "principal changed") {
		t.Fatalf("names must be stale after a principal change: %+v", names)
	}
	if mark := f.heldObject(f.profileID, orders).Unit.Mark; mark.Kind != api.MarkStale {
		t.Fatalf("the object must be stale after a principal change: %+v", mark)
	}
	if mark := f.loadNames(f.profileID, f.billingID).Database.Names.Mark; mark.Kind != api.MarkRead {
		t.Fatalf("a new read under the new principal is current again: %+v", mark)
	}
	if mark := f.heldObject(f.profileID, orders).Unit.Mark; mark.Kind != api.MarkStale {
		t.Fatalf("the object stays stale until it is read again: %+v", mark)
	}
}

// Review 25: Stale reasons from a lost principal survive a later successful probe.
func TestStaleSurvivesSuccessfulProbe(t *testing.T) {
	f := newFixture(t, readOnly)
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, orders)
	f.catalog.SetPrincipal("app")
	f.loadNames(f.profileID, f.billingID)

	f.catalog.SetPrincipal("sa")
	f.refresh(f.profileID)

	if databaseView := f.databaseView(f.profileID, f.billingID); databaseView.Availability != api.AvailOnline {
		t.Fatalf("setup: the probe succeeds: %+v", databaseView)
	}
	if mark := f.heldObject(f.profileID, orders).Unit.Mark; mark.Kind != api.MarkStale || !strings.Contains(reasonsText(mark), "Principal changed") {
		t.Fatalf("held structure stays stale until read again: %+v", mark)
	}
}

// Review 24: A probe that started earlier than one already finished changes nothing.
func TestOlderProbeResultIsDiscarded(t *testing.T) {
	f := newFixture(t, writable)
	f.catalog.FailNext("probe@Billing", &m.Error{Kind: m.ErrOther, Message: "the session could not start"})
	f.connect(f.profileID)
	olderProbe := f.catalog.Pause("probe:before@Billing")
	f.catalog.FailAt("probe:before@Billing", &m.Error{Kind: m.ErrLockTimeout, Message: "Lock request time out period exceeded."})
	older := inBackground(func() error { _, err := f.core.LoadNames(f.ctx, f.profileID, f.billingID); return err })
	waitReached(t, olderProbe)

	f.loadNames(f.profileID, f.billingID) // its own probe succeeds and the database is online
	olderProbe.Release()
	receive(t, older)

	if databaseView := f.databaseView(f.profileID, f.billingID); databaseView.Availability != api.AvailOnline {
		t.Fatalf("an older probe's failure replaced a newer probe's success: %+v", databaseView)
	}
}

// Review 44: A server list that names a database twice is not used.
func TestDuplicateServerRowsAreNotUsed(t *testing.T) {
	f := newFixture(t, writable)
	f.catalog.AddDB("Billing", "77770000-0000-0000-0000-000000000007", "2026-12-02T10:00:00.000")

	view := f.refresh(f.profileID)

	if len(view.Databases) != 2 || !strings.Contains(view.Message, "twice") || !view.NeedsReview {
		t.Fatalf("the list is refused and the registry unchanged: %d databases, %q", len(view.Databases), view.Message)
	}
}

// Review 42: A credential the store could not remove is reported.
func TestCredentialDeleteFailureIsReported(t *testing.T) {
	e := newHarness(t)
	server := e.server("srvA")
	profileID := e.profile("creds", server)
	e.creds.failDelete = true
	profile := e.connectionView(profileID).Profile

	_, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: profile, Password: "pw", SavePassword: false})
	if err == nil || !strings.Contains(err.Error(), "may still be stored") {
		t.Fatalf("session-only storage must report a password left in the store: %v", err)
	}
	err = e.core.DeleteConnection(e.ctx, profileID)
	if err == nil || !strings.Contains(err.Error(), "may still be stored") {
		t.Fatalf("deleting must report a password left in the store: %v", err)
	}
}

// Review 41: The text of an error of unknown type is never shown.
func TestForeignErrorTextIsNotShown(t *testing.T) {
	e := newHarness(t)
	server := e.server("srvA")
	profileID := e.profile("secret", server)
	server.SetOpenFailure(errors.New("dial failed: Server=db;Password=Planted-41"))

	view, _ := e.core.Connect(e.ctx, profileID, "")

	if strings.Contains(view.Message, "Planted-41") || !strings.Contains(view.Message, "*errors.errorString") {
		t.Fatalf("a fixed sentence and the error's type are shown, never its text: %q", view.Message)
	}
	assertNoSecretInDir(t, e.configDir, "Planted-41")
}

// M1: two connections with identical names and different columns: never mixed.
func TestM1_IdenticalNamesNeverMixed(t *testing.T) {
	e := newHarness(t)
	type side struct {
		s   *fake.Server
		pid m.ProfileID
		db  m.DatabaseID
		col string
	}
	var sides []side
	for i, col := range []string{"FromA", "FromB"} {
		server := e.server(fmt.Sprintf("srv%d", i))
		database := server.AddDB("Billing", fmt.Sprintf("g%d", i), "c1")
		database.AddTable("dbo", "Orders", fake.Col{Name: col, Type: "int"})
		profileID := e.profile(fmt.Sprintf("p%d", i), server)
		e.connect(profileID)
		sides = append(sides, side{server, profileID, e.databaseID(profileID, "Billing"), col})
	}
	for _, end := range sides {
		e.loadNames(end.pid, end.db)
	}
	for _, end := range sides {
		view := e.openObject(end.pid, e.keyOf(end.pid, end.db, "dbo", "Orders"))
		if view.Detail == nil || len(view.Detail.Columns) != 1 || view.Detail.Columns[0].Name != end.col || view.Detail.Object.Key.DB != end.db {
			t.Fatalf("mixed: %+v", view.Detail)
		}
	}
	search := e.core.Search(e.ctx, "Orders", 0)
	if len(search.Hits) != 2 || search.Hits[0].Connection == search.Hits[1].Connection {
		t.Fatalf("each hit names its connection: %+v", search.Hits)
	}
}

// M2: one connection fails; the other is unaffected.
func TestM2_OneConnectionFailingLeavesTheOther(t *testing.T) {
	e := newHarness(t)
	var profileIDs []m.ProfileID
	var servers []*fake.Server
	for i := 0; i < 2; i++ {
		server := e.server(fmt.Sprintf("srv%d", i))
		server.AddDB("Billing", fmt.Sprintf("g%d", i), "c1").AddTable("dbo", "T", fake.Col{Name: "a", Type: "int"})
		profileID := e.profile(fmt.Sprintf("p%d", i), server)
		e.connect(profileID)
		profileIDs, servers = append(profileIDs, profileID), append(servers, server)
	}
	e.loadNames(profileIDs[0], e.databaseID(profileIDs[0], "Billing"))
	servers[0].Cut()
	servers[0].SetOpenError(&m.Error{Kind: m.ErrUnreachable, Message: "connection refused"})
	e.loadNames(profileIDs[0], e.databaseID(profileIDs[0], "Billing"))
	e.connect(profileIDs[0])
	if connection := e.connectionView(profileIDs[0]); connection.Transport != api.Unreachable {
		t.Fatalf("first connection should be unreachable: %s", connection.Transport)
	}
	view := e.loadNames(profileIDs[1], e.databaseID(profileIDs[1], "Billing"))
	if e.connectionView(profileIDs[1]).Transport != api.Connected || view.Database.Names.Mark.Kind != api.MarkRead {
		t.Fatalf("the other connection is unaffected: %+v", view.Database)
	}
}

// M3: swap the containers behind two connections, with a tool restart.
func TestM3_SwappedContainersBothReportChanged(t *testing.T) {
	e := newHarness(t)
	var profileIDs []m.ProfileID
	var servers []*fake.Server
	for i := 0; i < 2; i++ {
		server := e.server(fmt.Sprintf("srv%d", i))
		server.AddDB("Billing", fmt.Sprintf("g%d", i), "c1")
		profileID := e.profile(fmt.Sprintf("p%d", i), server)
		e.connect(profileID)
		profileIDs, servers = append(profileIDs, profileID), append(servers, server)
	}
	firstPort, secondPort := e.port(profileIDs[0]), e.port(profileIDs[1])
	e.restart()
	e.adapter.Route("127.0.0.1", firstPort, servers[1])
	e.adapter.Route("127.0.0.1", secondPort, servers[0])
	for _, profileID := range profileIDs {
		e.acceptCertificate(profileID, e.connect(profileID))
		e.connect(profileID)
		databaseView := e.databaseView(profileID, e.databaseID(profileID, "Billing"))
		if databaseView.Identity != api.Changed || databaseView.Read.Allow {
			t.Fatalf("swapped container must report changed identity: %+v", databaseView)
		}
	}
}

// M4: two connections refreshed together; no unit appears under the wrong
// connection. (The race detector needs cgo, which this toolchain lacks; the
// row's "no race" part stays unproven here.)
func TestM4_TwoConnectionsRefreshedTogether(t *testing.T) {
	e := newHarness(t)
	var profileIDs [2]m.ProfileID
	var dbIDs [2]m.DatabaseID
	for i, name := range []string{"Alpha", "Beta"} {
		server := e.server("srv" + name)
		database := server.AddDB("Shop", fmt.Sprintf("%d0000000-0000-0000-0000-00000000000%d", i+1, i+1), "2026-12-01T10:00:00.000")
		for j := 0; j < 20; j++ {
			database.AddTable("dbo", fmt.Sprintf("%s%02d", name, j), fake.Col{Name: "Id", Type: "int"})
		}
		profileIDs[i] = e.profile(name, server)
		e.connect(profileIDs[i])
		dbIDs[i] = e.databaseID(profileIDs[i], "Shop")
	}

	var running sync.WaitGroup
	views := make([]api.NamesView, 2)
	for round := 0; round < 5; round++ {
		for i := range profileIDs {
			running.Add(1)
			go func(i int) {
				defer running.Done()
				views[i], _ = e.core.LoadNames(e.ctx, profileIDs[i], dbIDs[i])
			}(i)
		}
		running.Wait()
		for i, prefix := range []string{"Alpha", "Beta"} {
			for _, row := range views[i].Objects {
				if !strings.HasPrefix(row.Object.Name, prefix) || row.Object.Key.DB != dbIDs[i] {
					t.Fatalf("%s shows %s under the wrong connection", prefix, row.Object.Name)
				}
			}
			if len(views[i].Objects) != 20 {
				t.Fatalf("%s: %d objects", prefix, len(views[i].Objects))
			}
		}
	}
}

// What was typed is saved or refused, never replaced by something else.
func TestPortOutOfRangeIsRefused(t *testing.T) {
	f := newFixture(t, writable)
	for _, port := range []int{-1, 0, 65536} {
		edited := f.connect(f.profileID).Profile
		edited.Port = port
		if _, err := f.core.SaveConnection(f.ctx, api.ProfileInput{Profile: edited}); err == nil {
			t.Errorf("port %d was accepted", port)
		}
	}
}

// A SQL Server name can contain commas and spaces.
func TestNamedDatabasesAreKeptAsTyped(t *testing.T) {
	f := newFixture(t, writable)
	edited := f.connect(f.profileID).Profile
	edited.NamedDatabases = []string{"Sales,Archive", "", " Two words ", "Sales,Archive"}

	view, err := f.core.SaveConnection(f.ctx, api.ProfileInput{Profile: edited})

	if want := []string{"Sales,Archive", " Two words "}; err != nil || !slices.Equal(view.Profile.NamedDatabases, want) {
		t.Errorf("want %q, got %q (%v)", want, view.Profile.NamedDatabases, err)
	}
}

// A connection to a file has no address, login or certificate, and its path
// must not depend on the folder the program was started in.
func TestFileConnectionsNeedOnlyAWholePath(t *testing.T) {
	e := newHarness(t)
	file := filepath.Join(t.TempDir(), "shop.db")
	input := m.Profile{Label: "shop", Colour: "c", Glyph: "g", Engine: m.EngineSQLite, File: file,
		Host: "left over", Port: 1433, User: "sa", TLSPolicy: m.TLSVerify, PinnedCert: "00"}
	view, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: input})
	if err != nil {
		t.Fatal(err)
	}
	saved := view.Profile
	if saved.File != file || saved.Host != "" || saved.Port != 0 || saved.User != "" || saved.TLSPolicy != "" || saved.PinnedCert != "" {
		t.Fatalf("what belongs to a server was kept: %+v", saved)
	}
	for _, bad := range []string{"", "shop.db", "./shop.db"} {
		input.File = bad
		if _, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: input}); err == nil {
			t.Errorf("the path %q was accepted", bad)
		}
	}
	input.Engine = "oracle"
	if _, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: input}); err == nil {
		t.Error("an engine nobody knows was accepted")
	}
}

// A server that refuses only the re-read of its list still answers: the
// connection and its databases stay, and the refusal is shown. A server that
// does not answer at all is a lost connection as before.
func TestRefusedServerListKeepsTheConnection(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	f.catalog.FailNext("server", &m.Error{Kind: m.ErrOther, Code: 229, Message: "The SELECT permission was denied."})

	view := f.refresh(f.profileID)

	if view.Transport != api.Connected || len(view.Databases) != 2 || !strings.Contains(view.Message, "permission was denied") {
		t.Fatalf("the connection is kept and the refusal shown: %s, %d databases, %q", view.Transport, len(view.Databases), view.Message)
	}
	if names := f.loadNames(f.profileID, f.billingID); names.Database.Names.Mark.Kind != api.MarkRead {
		t.Fatalf("a database still reads: %+v", names.Database.Names)
	}
	if view := f.refresh(f.profileID); strings.Contains(view.Message, "permission was denied") {
		t.Fatalf("a list that reads again clears the refusal: %q", view.Message)
	}

	f.catalog.FailNext("server", &m.Error{Kind: m.ErrUnreachable, Message: "connection refused"})
	if view := f.refresh(f.profileID); view.Transport == api.Connected {
		t.Fatalf("a server that does not answer is a lost connection: %s", view.Transport)
	}
}

// A database the login cannot list, typed by hand in other capitals than the
// server's: the server opens it all the same, and the entry takes the name
// the database gives itself, or no read from it would ever be accepted.
func TestTypedNameTakesTheServersSpelling(t *testing.T) {
	e := newHarness(t)
	server := e.server("typed")
	server.AddDB("Billing", "6f1d0000-0000-0000-0000-000000000001", "2026-12-01T10:00:00.000")
	ledger := server.AddDB("Ledger", "02bc0000-0000-0000-0000-000000000002", "2026-12-01T10:00:00.000")
	ledger.SetListed(false)
	id := e.profile("typed", server)
	settings := e.connectionView(id).Profile
	settings.NamedDatabases = []string{"ledger"}
	if _, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: settings}); err != nil {
		t.Fatal(err)
	}

	e.connect(id)
	e.refresh(id) // a second look at the list must not add the typed name again

	view := e.connectionView(id)
	if len(view.Databases) != 2 {
		t.Fatalf("want Billing and Ledger, got %+v", view.Databases)
	}
	ledgerID := e.databaseID(id, "Ledger")
	if names := e.loadNames(id, ledgerID); names.Database.Names.Mark.Kind != api.MarkRead {
		t.Fatalf("the typed database reads: %+v", names.Database)
	}
}

// A caller that gives up on a refresh has learned nothing about the server:
// the connection is not lost by it.
func TestAbandonedRefreshKeepsTheConnection(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	gaveUp, cancel := context.WithCancel(f.ctx)
	cancel()

	_, _ = f.core.RefreshServer(gaveUp, f.profileID)

	if view := f.connectionView(f.profileID); view.Transport != api.Connected {
		t.Fatalf("giving up looked like a lost connection: %s %q", view.Transport, view.Message)
	}
	if names := f.loadNames(f.profileID, f.billingID); names.Database.Names.Mark.Kind != api.MarkRead {
		t.Fatalf("the database still reads: %+v", names.Database.Names)
	}
}

// Only what the user chose connects by itself when Troth starts.
func TestConnectAtStart(t *testing.T) {
	e := newHarness(t)
	chosen, other := e.profile("chosen", e.server("chosen")), e.profile("other", e.server("other"))
	settings := e.connectionView(chosen).Profile
	settings.ConnectAtStart = true
	if _, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: settings}); err != nil {
		t.Fatal(err)
	}
	if count := e.core.ConnectAtStart(e.ctx); count != 1 {
		t.Fatalf("connects %d, want the one chosen", count)
	}
	for deadline := time.Now().Add(5 * time.Second); e.connectionView(chosen).Transport != api.Connected; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("did not connect: %+v", e.connectionView(chosen))
		}
	}
	if view := e.connectionView(other); view.Transport != api.Disconnected {
		t.Errorf("connected without being chosen: %s", view.Transport)
	}
}
