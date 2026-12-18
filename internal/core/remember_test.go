package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/config"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// A database is remembered as soon as it is seen, with its full evidence, and
// can be read at once.
func TestFirstSightIsRemembered(t *testing.T) {
	e := newHarness(t)
	server := e.server("srv")
	server.AddDB("Shop", "g1", "c1").AddTable("dbo", "Orders", fake.Col{Name: "a", Type: "int"})
	profileID := e.profile("p", server)

	view := e.connect(profileID)

	if view.NeedsReview || view.Profile.PinnedCert == "" {
		t.Fatalf("nothing to review, and the certificate is remembered: %+v", view)
	}
	databaseID := e.databaseID(profileID, "Shop")
	if database := e.databaseView(profileID, databaseID); database.Identity != api.Matching || !database.Read.Allow || database.Availability != api.AvailOnline {
		t.Fatalf("ready to read: %+v", database)
	}
	if names := e.loadNames(profileID, databaseID); !contains(listedNames(names), "dbo.Orders") {
		t.Fatalf("names: %+v", names.Objects)
	}
	e.restart()
	stored := e.core.store.Databases(profileID)
	if len(stored) != 1 || stored[0].DB != databaseID || stored[0].Revision != 1 || *stored[0].Evidence.GUID != "g1" {
		t.Fatalf("stored: %+v", stored)
	}
}

// If what was seen cannot be stored, a later change could not be noticed: the
// database is not read, and the reason is given.
func TestNothingIsReadWhenItCannotBeRemembered(t *testing.T) {
	e := newHarness(t)
	server := e.server("srv")
	server.AddDB("Shop", "g1", "c1")
	profileID := e.profile("p", server)
	blockStateFile(t, e.configDir)

	e.connect(profileID)

	if database := e.databaseView(profileID, e.databaseID(profileID, "Shop")); database.Identity != api.Unknown || database.Read.Allow {
		t.Fatalf("not remembered, so not read: %+v", database)
	}
	if warnings := strings.Join(e.core.Warnings(e.ctx), "\n"); !strings.Contains(warnings, "could not be stored") {
		t.Fatalf("the reason must be given: %q", warnings)
	}
}

// blockStateFile makes every further write of the state fail.
func blockStateFile(t *testing.T, directory string) {
	t.Helper()
	path := filepath.Join(directory, "state.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// Accepting is refused if the evidence is no longer the one that was shown.
func TestAcceptingIsRefusedWhenTheEvidenceMoved(t *testing.T) {
	f := newFixture(t, writable)
	f.billing.Recreate("g2", "c2")
	f.archive.Recreate("g3", "c2")
	f.refresh(f.profileID)
	shownBilling := f.databaseView(f.profileID, f.billingID).Difference
	f.billing.Recreate("g4", "c3")
	f.refresh(f.profileID)
	shownArchive := f.databaseView(f.profileID, f.archiveID).Difference

	// All or nothing: the item that is right is refused with the other.
	_, err := f.core.AcceptDatabases(f.ctx, f.profileID, []api.AcceptItem{
		{ID: f.archiveID, Token: shownArchive.Token}, {ID: f.billingID, Token: shownBilling.Token}})

	if err == nil || !strings.Contains(err.Error(), "evidence changed") {
		t.Fatalf("a stale token must be refused: %v", err)
	}
	for _, databaseID := range []m.DatabaseID{f.billingID, f.archiveID} {
		if identity := f.databaseView(f.profileID, databaseID).Identity; identity != api.Changed {
			t.Fatalf("nothing may be accepted: %s", identity)
		}
	}
}

// A database that is not different, or on a lost connection, cannot be accepted.
func TestOnlyADifferenceCanBeAccepted(t *testing.T) {
	f := newFixture(t, writable)
	if _, err := f.core.AcceptDatabases(f.ctx, f.profileID, []api.AcceptItem{{ID: f.billingID, Token: ""}}); err == nil {
		t.Fatal("accepted a database that did not change")
	}
	f.replaceBilling()
	f.refresh(f.profileID)
	token := f.databaseView(f.profileID, f.billingID).Difference.Token
	if err := f.core.Disconnect(f.ctx, f.profileID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.AcceptDatabases(f.ctx, f.profileID, []api.AcceptItem{{ID: f.billingID, Token: token}}); err == nil {
		t.Fatal("accepted evidence that no connection shows now")
	}
}

// B1: of three databases one is replaced and one hidden, and a fourth appears.
func TestB1_SiblingsKeepWorkingAndNothingCarriesOver(t *testing.T) {
	e := newHarness(t)
	server := e.server("srv")
	billing := server.AddDB("Billing", "g-billing", "c1")
	billing.AddTable("dbo", "Orders", fake.Col{Name: "Id", Type: "int"})
	archive := server.AddDB("Archive", "g-archive", "c1")
	archive.AddTable("dbo", "Orders", fake.Col{Name: "Old", Type: "int"})
	stock := server.AddDB("Stock", "g-stock", "c1")
	profileID := e.profile("p", server)
	e.connect(profileID)
	billingID, archiveID, stockID := e.databaseID(profileID, "Billing"), e.databaseID(profileID, "Archive"), e.databaseID(profileID, "Stock")
	e.loadNames(profileID, archiveID)
	e.loadNames(profileID, stockID)

	archive.Recreate("g-archive-2", "c2")
	stock.SetListed(false)
	server.AddDB("Shop", "g-shop", "c3")
	connection := e.refresh(profileID)

	if view := e.loadNames(profileID, billingID); view.Database.Names.Mark.Kind != api.MarkRead || !contains(listedNames(view), "dbo.Orders") {
		t.Fatalf("the unchanged database keeps working: %+v", view.Database)
	}
	if database := e.databaseView(profileID, archiveID); database.Identity != api.Changed || database.Read.Allow || database.Difference == nil || !connection.NeedsReview {
		t.Fatalf("the replaced database waits for the user: %+v", database)
	}
	if view := e.heldNames(profileID, archiveID); !view.History {
		t.Fatal("earlier data of a changed database is history only")
	}
	if database := e.databaseView(profileID, stockID); database.Identity != api.NotListed || database.Read.Allow || database.Difference != nil {
		t.Fatalf("hidden database: %+v", database)
	}
	if database := e.databaseView(profileID, e.databaseID(profileID, "Shop")); database.Identity != api.Matching || !database.Read.Allow {
		t.Fatalf("new database: %+v", database)
	}
	e.accept(profileID, "Archive")
	if database := e.databaseView(profileID, archiveID); database.Identity != api.Matching || database.Names.State == api.UnitRead {
		t.Fatalf("accepting must not carry over what was read from the other one: %+v", database)
	}
}

// A database that is gone and of which nothing is held has no row. It is still
// remembered, so another one under its name is noticed.
func TestAGoneDatabaseHasNoRowButIsRemembered(t *testing.T) {
	f := newFixture(t, writable)
	f.archive.SetListed(false)
	if view := f.refresh(f.profileID); len(view.Databases) != 1 || view.NeedsReview {
		t.Fatalf("only Billing is left: %+v", view.Databases)
	}
	f.archive.Recreate("another", "c9")
	f.archive.SetListed(true)
	f.refresh(f.profileID)
	if identity := f.databaseView(f.profileID, f.archiveID).Identity; identity != api.Changed {
		t.Fatalf("another database under the old name: %s", identity)
	}
}

// B2: recreate the container with ten databases: all ten are reported, accepted
// in one action, and logged one by one.
func TestB2_RecreatedContainerIsAcceptedAtOnceAndLogged(t *testing.T) {
	e := newHarness(t)
	server := e.server("srv")
	var databases []*fake.DB
	for i := 0; i < 10; i++ {
		databases = append(databases, server.AddDB(fmt.Sprintf("Db%02d", i), fmt.Sprintf("g%02d", i), "c1"))
	}
	profileID := e.profile("p", server)
	e.connect(profileID)
	for i, database := range databases {
		database.Recreate(fmt.Sprintf("g%02d-new", i), "c2")
	}
	changed := 0
	for _, database := range e.connect(profileID).Databases {
		if database.Identity == api.Changed && database.Difference != nil {
			changed++
		}
	}
	if changed != 10 {
		t.Fatalf("ten different databases expected, got %d", changed)
	}

	e.accept(profileID)

	entries, err := e.core.store.Log()
	if err != nil {
		t.Fatal(err)
	}
	logged := 0
	for _, entry := range entries {
		if entry.Action == config.ActionAccept && entry.Revision == 2 && len(entry.Differences) > 0 && strings.HasPrefix(entry.Differences[0], "GUID") {
			logged++
		}
	}
	if logged != 10 {
		t.Fatalf("ten log entries with the differences expected, got %d", logged)
	}
}

// B3: a login that cannot see the GUID: the name and the creation date decide,
// the GUID that was seen stays remembered, and a difference in the date counts.
func TestB3_HiddenGUID(t *testing.T) {
	f := newFixture(t, writable)
	guid := f.billing.GUID()
	f.billing.SetGUIDVisible(false)
	f.connect(f.profileID)
	if database := f.databaseView(f.profileID, f.billingID); database.Identity != api.Matching || !database.Read.Allow {
		t.Fatalf("same name and creation date: %+v", database)
	}
	if known := f.knownOf(f.billingID); known.Evidence.GUID == nil || *known.Evidence.GUID != guid {
		t.Fatalf("weaker evidence must not replace stronger: %+v", known.Evidence)
	}
	f.billing.Recreate("another", "2026-12-16T09:00:00.000")
	f.connect(f.profileID)
	if database := f.databaseView(f.profileID, f.billingID); database.Identity != api.Changed || database.Read.Allow {
		t.Fatalf("another creation date is another database: %+v", database)
	}
}

// A GUID that becomes visible is added to what is remembered.
func TestAGUIDThatBecomesVisibleIsRemembered(t *testing.T) {
	f := newFixture(t, writable)
	legacy := f.catalog.AddDB("Legacy", "g-legacy", "c1")
	legacy.SetGUIDVisible(false)
	f.refresh(f.profileID)
	legacyID := f.databaseID(f.profileID, "Legacy")
	if guid := f.knownOf(legacyID).Evidence.GUID; guid != nil {
		t.Fatalf("setup: the GUID is hidden: %q", *guid)
	}

	legacy.SetGUIDVisible(true)
	f.refresh(f.profileID)

	if known := f.knownOf(legacyID); known.Evidence.GUID == nil || *known.Evidence.GUID != "g-legacy" || known.Revision != 2 {
		t.Fatalf("the GUID must be remembered now: %+v", known)
	}
}

func (e *harness) knownOf(databaseID m.DatabaseID) config.KnownDatabase {
	e.t.Helper()
	for _, connection := range e.core.store.Profiles() {
		for _, known := range e.core.store.Databases(connection.ID) {
			if known.DB == databaseID {
				return known
			}
		}
	}
	e.t.Fatalf("nothing is remembered of %s", databaseID)
	return config.KnownDatabase{}
}

// B4: a renamed database is followed to its new name by its GUID. What was read
// under the old name is dropped, and its own settings stay.
func TestB4_RenamedDatabaseIsFollowed(t *testing.T) {
	f := newFixture(t, writable)
	if err := f.core.SetDatabaseSettings(f.ctx, f.profileID, f.billingID, api.DatabaseSettings{Access: readOnly, Tag: "staging"}); err != nil {
		t.Fatal(err)
	}
	f.loadNames(f.profileID, f.billingID)
	f.billing.Rename("Billing2", "2026-12-16T09:00:00.000")

	f.refresh(f.profileID)

	database := f.databaseView(f.profileID, f.billingID)
	if database.Name != "Billing2" || database.Identity != api.Matching || database.OwnAccess != readOnly || !database.ReadOnly || database.Tag != "staging" {
		t.Fatalf("the same entry under its new name: %+v", database)
	}
	if database.Names.State == api.UnitRead {
		t.Fatal("what was read under the old name must not be shown under the new one")
	}
	if view := f.loadNames(f.profileID, f.billingID); view.Database.Names.Mark.Kind != api.MarkRead {
		t.Fatalf("it reads under its new name: %+v", view.Database)
	}
	if known := f.knownOf(f.billingID); known.Evidence.Name != "Billing2" {
		t.Fatalf("the new name is remembered: %+v", known)
	}
}

// Version 0.1 could store two entries with one name. The newer one is used, and
// the database has one row.
func TestTwoStoredEntriesWithOneName(t *testing.T) {
	f := newFixture(t, writable)
	newer := f.knownOf(f.billingID)
	older := config.CloneDatabase(newer)
	older.DB, older.Revision, older.Since = "d-older", 1, newer.Since.Add(-time.Hour)
	otherGUID := "an-earlier-database"
	older.Evidence.GUID = &otherGUID
	if err := f.core.store.Commit(config.Change{Databases: []config.KnownDatabase{older}}); err != nil {
		t.Fatal(err)
	}
	f.restart()

	view := f.connect(f.profileID)

	if len(view.Databases) != 2 || view.NeedsReview || f.databaseID(f.profileID, "Billing") != f.billingID {
		t.Fatalf("want Billing once, as the newer entry: %+v", view.Databases)
	}
}

// Two databases trade names: each entry keeps its name, so each now has another
// database behind it. Nothing read from one is shown under the other.
func TestSwappedDatabasesAreBothDifferent(t *testing.T) {
	f := newFixture(t, writable)
	f.loadNames(f.profileID, f.billingID)
	f.loadNames(f.profileID, f.archiveID)

	f.catalog.SwapNames(f.billing, f.archive)
	f.refresh(f.profileID)

	for _, databaseID := range []m.DatabaseID{f.billingID, f.archiveID} {
		if database := f.databaseView(f.profileID, databaseID); database.Identity != api.Changed || database.Read.Allow {
			t.Fatalf("a swapped database: %+v", database)
		}
	}
	names := map[string]int{}
	for _, database := range f.connectionView(f.profileID).Databases {
		names[database.Name]++
	}
	if len(names) != 2 || names["Billing"] != 1 || names["Archive"] != 1 {
		t.Fatalf("every name once: %v", names)
	}
}

// Attaching a copy of a database's files gives two databases one GUID. Neither
// is taken for the other.
func TestTwoDatabasesWithOneGUIDStayApart(t *testing.T) {
	f := newFixture(t, writable)
	f.catalog.AddDB("BillingCopy", f.billing.GUID(), "2026-12-10T10:00:00.000").AddTable("dbo", "OnlyInCopy", fake.Col{Name: "Id", Type: "int"})

	f.refresh(f.profileID)

	copyID := f.databaseID(f.profileID, "BillingCopy")
	if copyID == f.billingID {
		t.Fatal("the copy took over the original's entry")
	}
	if names := listedNames(f.loadNames(f.profileID, f.billingID)); contains(names, "dbo.OnlyInCopy") {
		t.Fatalf("the original shows the copy's table: %v", names)
	}
	if names := listedNames(f.loadNames(f.profileID, copyID)); !contains(names, "dbo.OnlyInCopy") {
		t.Fatalf("the copy's table is missing: %v", names)
	}

	// With the original gone, the copy alone has the GUID, but it already has
	// its own entry, so nothing moves.
	f.billing.SetListed(false)
	f.refresh(f.profileID)
	if got := f.databaseID(f.profileID, "BillingCopy"); got != copyID {
		t.Fatalf("the copy changed its entry: %s, %s", got, copyID)
	}
}

// B5: start B from a copy of A's volume: treated as the same; the limit is stated.
func TestB5_ClonedVolumeIsTheSameWithStatedLimit(t *testing.T) {
	f := newFixture(t, writable)
	clone := f.server("srvA") // same server name, as a copied volume would give
	caseDB := clone.AddDB("Billing", f.billing.GUID(), "2026-12-01T10:00:00.000")
	caseDB.AddTable("dbo", "Orders", fake.Col{Name: "Id", Type: "bigint"})
	clone.AddDB("Archive", f.archive.GUID(), "2026-12-01T10:00:00.000")
	f.adapter.Route("127.0.0.1", f.port(f.profileID), clone)
	f.connect(f.profileID)
	if databaseView := f.databaseView(f.profileID, f.billingID); databaseView.Identity != api.Matching || databaseView.Availability != api.AvailOnline {
		t.Fatalf("an identical copy is indistinguishable: %+v", databaseView)
	}
	details, _ := f.core.Details(f.ctx, f.profileID, f.billingID, nil)
	if !strings.Contains(strings.Join(details.Limits, " "), "copy of a database's data volume cannot be told apart") {
		t.Fatalf("the limit must be stated: %v", details.Limits)
	}
}

// B6: with refresh by hand, nothing is read that nobody asked for. Whether
// queries may change data has nothing to do with it.
func TestB6_ManualRefreshReadsNothingUnasked(t *testing.T) {
	f := newFixture(t, asConnection)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, key)
	f.clock.Advance(time.Hour)
	f.catalog.ResetCalls()
	f.core.FocusGained(f.ctx)
	f.core.wg.Wait()
	if calls := f.catalog.Calls(); len(calls) != 0 {
		t.Fatalf("nothing automatic with refresh by hand, got %v", calls)
	}
	// An explicit refresh does not re-read the displayed object either.
	f.loadNames(f.profileID, f.billingID)
	if count := countCalls(f.catalog, "detail"); count != 0 {
		t.Fatalf("displayed objects are re-read on demand only: %d detail reads", count)
	}
	// For contrast: with refresh on, focus re-reads names and the displayed
	// object, in a database that stays read-only.
	f.setRefresh(f.profileID, m.RefreshOnFocus)
	f.clock.Advance(time.Hour)
	f.catalog.ResetCalls()
	f.core.FocusGained(f.ctx)
	f.core.wg.Wait()
	if countCalls(f.catalog, "names") != 1 || countCalls(f.catalog, "detail") != 1 {
		t.Fatalf("refresh on: focus should re-read names and the displayed object: %v", f.catalog.Calls())
	}
}

// The coordinator's rule: on SQL Server a different server name is shown but
// is not a changed identity (section 3.2).
func TestServerNameIsNotIdentityEvidence(t *testing.T) {
	f := newFixture(t, writable)
	f.catalog.SetName("srvA-recreated")

	f.refresh(f.profileID)

	if databaseView := f.databaseView(f.profileID, f.billingID); databaseView.Identity != api.Matching || !databaseView.Read.Allow {
		t.Fatalf("same GUID, name and creation date with a new server name stays matching: %+v", databaseView)
	}
	details, _ := f.core.Details(f.ctx, f.profileID, f.billingID, nil)
	shown := false
	for _, field := range details.Fields {
		if field.Label == "Evidence note" && strings.Contains(field.Value, "server name") {
			shown = true
		}
	}
	if !shown {
		t.Fatalf("the details panel shows the server name note: %+v", details.Fields)
	}
	if f.loadNames(f.profileID, f.billingID).Database.Names.Mark.Kind != api.MarkRead {
		t.Fatal("reads are accepted with the new server name")
	}
}

// Review 9: When a probe finds a different database, the evidence the probe saw is
// offered, not the older list's.
func TestProbeObservationIsWhatIsOffered(t *testing.T) {
	f := newFixture(t, writable)
	const newGUID = "99990000-0000-0000-0000-000000000009"
	probing := f.catalog.Pause("probe:before@Billing")
	if _, err := f.core.RefreshServer(f.ctx, f.profileID); err != nil {
		t.Fatal(err)
	}
	waitReached(t, probing)
	f.billing.Recreate(newGUID, "2026-12-16T09:00:00.000")
	probing.Release()
	f.waitOpened(f.profileID)

	difference := f.databaseView(f.profileID, f.billingID).Difference

	if difference == nil || difference.Now.GUID == nil || *difference.Now.GUID != newGUID {
		t.Fatalf("the evidence the probe saw must be offered: %+v", difference)
	}
	f.accept(f.profileID, "Billing")
	if known := f.knownOf(f.billingID); *known.Evidence.GUID != newGUID {
		t.Fatalf("what is remembered must be what was shown: %+v", known)
	}
}

// Review 16: Evidence without a creation date, or with an empty GUID, can never be
// accepted, is never strong and never passes in a read.
func TestIncompleteEvidenceIsNeverAccepted(t *testing.T) {
	empty := ""
	guid := "6f1d"
	cases := []m.DatabaseEvidence{
		{Name: "Billing", GUID: &guid},
		{Name: "Billing", GUID: &empty, CreateDate: "2026-12-01T10:00:00.000"},
		{GUID: &guid, CreateDate: "2026-12-01T10:00:00.000"},
	}
	known := m.DatabaseEvidence{Name: "Billing", GUID: &guid, CreateDate: "2026-12-01T10:00:00.000", State: "ONLINE"}
	for i, observed := range cases {
		observed := observed
		if comparison := compareEvidence(nil, &observed); comparison.canAccept {
			t.Errorf("case %d: incomplete new evidence can be accepted", i)
		}
		if comparison := compareEvidence(&known, &observed); comparison.canAccept || comparison.identity == api.Matching {
			t.Errorf("case %d: incomplete evidence matches or can be accepted: %+v", i, comparison)
		}
		if strings.HasPrefix(strength(m.EngineSQLServer, &observed), "strong") {
			t.Errorf("case %d: incomplete evidence is called strong", i)
		}
		stamp := m.Stamp{Evidence: observed, Principal: "sa", SessionID: 1}
		if checkStamp(stamp, &known, m.DatabaseRef{Name: "Billing"}, "sa") == nil {
			t.Errorf("case %d: a read with incomplete evidence is accepted", i)
		}
	}
}

// Review 10 and 11: The log is written after the commit; if it cannot be written,
// what was accepted stands and the failure is reported.
func TestAcceptingStandsWhenTheLogCannotBeWritten(t *testing.T) {
	f := newFixture(t, writable)
	f.core.wg.Wait()
	f.replaceBilling()
	f.refresh(f.profileID)
	logPath := filepath.Join(f.configDir, "approvals.log")
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(logPath, 0o700); err != nil {
		t.Fatal(err)
	}

	f.accept(f.profileID, "Billing")

	warnings := strings.Join(f.core.Warnings(f.ctx), "\n")
	if !strings.Contains(warnings, "Another database was accepted") || !strings.Contains(warnings, "the log could not be written") {
		t.Fatalf("the log failure is reported as a warning: %q", warnings)
	}
	os.Remove(logPath)
	f.restart()
	f.connect(f.profileID)
	if identity := f.databaseView(f.profileID, f.billingID).Identity; identity != api.Matching {
		t.Fatalf("what was accepted must survive a restart: %s", identity)
	}
}

// Review 40: The log holds the complete evidence of every database.
func TestLogHoldsCompleteEvidence(t *testing.T) {
	f := newFixture(t, writable)

	f.core.wg.Wait()
	entries, err := f.core.store.Log()

	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Action == config.ActionRemember && entry.NewEvidence != nil && entry.NewEvidence.Name == "Billing" {
			if entry.NewEvidence.GUID == nil || *entry.NewEvidence.GUID != f.billing.GUID() || entry.NewEvidence.CreateDate == "" {
				t.Fatalf("the full evidence is logged: %+v", entry.NewEvidence)
			}
			return
		}
	}
	t.Fatalf("no entry for Billing: %+v", entries)
}
