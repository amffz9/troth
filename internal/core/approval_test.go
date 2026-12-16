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

func groupsByName(approvals api.ApprovalView, e *harness, profileID m.ProfileID) map[string]api.ApprovalGroup {
	out := map[string]api.ApprovalGroup{}
	names := map[m.DatabaseID]string{}
	for _, databaseView := range e.connectionView(profileID).Databases {
		names[databaseView.ID] = databaseView.Name
	}
	for _, row := range approvals.Rows {
		out[names[row.ID]] = row.Group
	}
	return out
}

// Evidence for an unapproved database never becomes structure.
func TestUnapprovedEvidenceNeverBecomesStructure(t *testing.T) {
	e := newHarness(t)
	server := e.server("srv")
	server.AddDB("Shop", "g1", "c1").AddTable("dbo", "Secret", fake.Col{Name: "a", Type: "int"})
	profileID := e.profile("p", server)
	e.connect(profileID)
	databaseID := e.databaseID(profileID, "Shop")
	view := e.loadNames(profileID, databaseID)
	if len(view.Objects) != 0 || len(view.Schemas) != 0 || view.Database.Show.Allow || view.Database.Read.Allow {
		t.Fatalf("not approved: evidence only: %+v", view)
	}
	if countCalls(server, "names") != 0 || countCalls(server, "detail") != 0 {
		t.Fatal("no structure read may be sent for an unapproved database")
	}
	search := e.core.Search(e.ctx, "Secret", 0)
	if len(search.Hits) != 0 || !strings.Contains(search.Coverage, "Shop (not approved)") {
		t.Fatalf("search must exclude and say so: %+v", search)
	}
	key := m.ObjectKey{DB: databaseID, Class: m.ClassTable, ID: "101"}
	if objectView, _ := e.core.OpenObject(e.ctx, profileID, key); objectView.Detail != nil {
		t.Fatal("an object of an unapproved database was read")
	}
}

// Approval is refused if the evidence token no longer matches what is observed.
func TestApprovalRefusedWhenEvidenceMoved(t *testing.T) {
	e := newHarness(t)
	server := e.server("srv")
	database := server.AddDB("Shop", "g1", "c1")
	profileID := e.profile("p", server)
	e.connect(profileID)
	approvals, _ := e.core.Approval(e.ctx, profileID)
	token := approvals.Rows[0].EvidenceToken
	database.Recreate("g2", "c2")
	e.core.RefreshServer(e.ctx, profileID)
	_, err := e.core.Approve(e.ctx, profileID, []api.ApproveItem{{ID: approvals.Rows[0].ID, EvidenceToken: token, Environment: m.EnvDev}})
	if err == nil || !strings.Contains(err.Error(), "evidence changed") {
		t.Fatalf("approval with a stale token must be refused: %v", err)
	}
	if databaseView := e.databaseView(profileID, approvals.Rows[0].ID); databaseView.Identity != api.NotApproved {
		t.Fatal("nothing may be approved")
	}
	// All or nothing: one bad item refuses the batch.
	server.AddDB("Other", "g3", "c1")
	e.core.RefreshServer(e.ctx, profileID)
	approvals, _ = e.core.Approval(e.ctx, profileID)
	var items []api.ApproveItem
	for _, row := range approvals.Rows {
		items = append(items, api.ApproveItem{ID: row.ID, EvidenceToken: row.EvidenceToken})
	}
	items[0].EvidenceToken = "bogus"
	if _, err := e.core.Approve(e.ctx, profileID, items); err == nil {
		t.Fatal("a batch with one bad token must be refused")
	}
	for _, row := range approvals.Rows {
		if e.databaseView(profileID, row.ID).Identity != api.NotApproved {
			t.Fatal("a refused batch approved something")
		}
	}
}

// B1: approve three, replace one, hide one, add one, refresh.
func TestB1_SiblingsKeepWorkingAndNoApprovalCarriesOver(t *testing.T) {
	e := newHarness(t)
	server := e.server("srv")
	billing := server.AddDB("Billing", "g-billing", "c1")
	billing.AddTable("dbo", "Orders", fake.Col{Name: "Id", Type: "int"})
	archive := server.AddDB("Archive", "g-archive", "c1")
	archive.AddTable("dbo", "Orders", fake.Col{Name: "Old", Type: "int"})
	stock := server.AddDB("Stock", "g-stock", "c1")
	profileID := e.profile("p", server)
	e.connect(profileID)
	e.approve(profileID, m.EnvDev)
	bID, aID, sID := e.databaseID(profileID, "Billing"), e.databaseID(profileID, "Archive"), e.databaseID(profileID, "Stock")
	e.loadNames(profileID, aID)

	archive.Recreate("g-archive-2", "c2")
	stock.SetListed(false)
	server.AddDB("Shop", "g-shop", "c3")
	if _, err := e.core.RefreshServer(e.ctx, profileID); err != nil {
		t.Fatal(err)
	}
	approvals, _ := e.core.Approval(e.ctx, profileID)
	groups := groupsByName(approvals, e, profileID)
	if groups["Billing"] != api.GroupUnchanged || groups["Archive"] != api.GroupChanged || groups["Stock"] != api.GroupNotListed || groups["Shop"] != api.GroupNew {
		t.Fatalf("groups: %v", groups)
	}
	if view := e.loadNames(profileID, bID); view.Database.Names.Mark.Kind != api.MarkRead || !contains(currentRows(view), "dbo.Orders") {
		t.Fatalf("the unchanged database keeps working: %+v", view.Database)
	}
	if databaseView := e.databaseView(profileID, aID); databaseView.Identity != api.Changed || databaseView.Read.Allow {
		t.Fatalf("replaced database must not carry its approval: %+v", databaseView)
	}
	if view := e.heldNames(profileID, aID); !view.History {
		t.Fatal("earlier data of a changed database is history only")
	}
	if databaseView := e.databaseView(profileID, sID); databaseView.Identity != api.NotListed || databaseView.Read.Allow {
		t.Fatalf("hidden database: %+v", databaseView)
	}
	shop := e.databaseID(profileID, "Shop")
	if databaseView := e.databaseView(profileID, shop); databaseView.Identity != api.NotApproved || databaseView.Show.Allow || databaseView.Environment != m.EnvUnset {
		t.Fatalf("new database: %+v", databaseView)
	}
	for _, row := range approvals.Rows {
		if row.ID == sID && row.CanApprove {
			t.Fatal("a database that is not listed cannot be approved")
		}
	}
}

// B2: recreate the container with ten databases: one panel, one bulk action,
// ten separate approvals in the log.
func TestB2_RecreatedContainerOnePanelTenLoggedApprovals(t *testing.T) {
	e := newHarness(t)
	server := e.server("srv")
	var dbs []*fake.DB
	for i := 0; i < 10; i++ {
		dbs = append(dbs, server.AddDB(fmt.Sprintf("Db%02d", i), fmt.Sprintf("g%02d", i), "c1"))
	}
	profileID := e.profile("p", server)
	e.connect(profileID)
	e.approve(profileID, m.EnvDev)
	for i, database := range dbs {
		database.Recreate(fmt.Sprintf("g%02d-new", i), "c2")
	}
	e.connect(profileID)
	approvals, _ := e.core.Approval(e.ctx, profileID)
	changed := 0
	for _, row := range approvals.Rows {
		if row.Group == api.GroupChanged && row.CanApprove {
			changed++
		}
	}
	if changed != 10 {
		t.Fatalf("ten changed rows in one panel expected, got %d", changed)
	}
	store, _ := config.Open(e.configDir)
	before, _ := store.Log()
	e.approve(profileID, m.EnvDev) // one bulk action
	store, _ = config.Open(e.configDir)
	after, _ := store.Log()
	count := 0
	for _, entry := range after[len(before):] {
		if entry.Action == config.ActionApprove && entry.Revision == 2 && len(entry.Differences) > 0 && strings.HasPrefix(entry.Differences[0], "GUID") {
			count++
		}
	}
	if count != 10 {
		t.Fatalf("ten logged approvals with field differences expected, got %d", count)
	}
}

// B3: reconnect with a login that cannot see the GUID: cannot verify.
func TestB3_HiddenGUIDCannotVerify(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	f.billing.SetGUIDVisible(false)
	f.connect(f.profileID)
	databaseView := f.databaseView(f.profileID, f.billingID)
	if databaseView.Identity != api.CannotVerify || databaseView.Read.Allow || databaseView.Show.Allow {
		t.Fatalf("cannot verify expected: %+v", databaseView)
	}
	before := countCalls(f.catalog, "names")
	view := f.loadNames(f.profileID, f.billingID)
	if countCalls(f.catalog, "names") != before {
		t.Fatal("no read may be sent for a database that cannot be verified")
	}
	if !view.History {
		t.Fatal("structure is shown only as history")
	}
	for _, row := range view.Objects {
		if row.Mark.Kind != api.MarkStale && row.State != api.UnitDropped {
			t.Fatalf("history rows must be marked stale: %+v", row)
		}
	}
	approvals, _ := f.core.Approval(f.ctx, f.profileID)
	for _, row := range approvals.Rows {
		if row.ID == f.billingID && (row.CanApprove || row.Group != api.GroupCannotVerify) {
			t.Fatalf("a weaker observation never replaces a stronger approval: %+v", row)
		}
	}
}

// B4: rename a database: reported as renamed; needs approval.
func TestB4_RenamedDatabaseNeedsApproval(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	f.billing.Rename("Billing2", "2026-12-16T09:00:00.000")
	f.connect(f.profileID)
	approvals, _ := f.core.Approval(f.ctx, f.profileID)
	var row api.ApprovalRow
	for _, r := range approvals.Rows {
		if r.ID == f.billingID {
			row = r
		}
	}
	if row.Group != api.GroupRenamed || !row.CanApprove || !strings.Contains(strings.Join(row.Differences, " "), "name Billing -> Billing2") {
		t.Fatalf("renamed row expected under the same entry: %+v", row)
	}
	if databaseView := f.databaseView(f.profileID, f.billingID); databaseView.Read.Allow {
		t.Fatal("a renamed database needs approval before reading")
	}
	f.approve(f.profileID, m.EnvDev, "Billing2")
	view := f.loadNames(f.profileID, f.billingID)
	if view.Database.Name != "Billing2" || view.Database.Names.Mark.Kind != api.MarkRead {
		t.Fatalf("after approval the database reads under its new name: %+v", view.Database)
	}
}

// B5: start B from a copy of A's volume: treated as the same; the limit is stated.
func TestB5_ClonedVolumeIsTheSameWithStatedLimit(t *testing.T) {
	f := newFixture(t, m.EnvDev)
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

// B6: leave the environment unset: treated as live, nothing automatic.
func TestB6_UnsetEnvironmentIsLive(t *testing.T) {
	f := newFixture(t, m.EnvUnset)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, key)
	f.clock.Advance(time.Hour)
	f.catalog.ResetCalls()
	f.core.FocusGained(f.ctx)
	f.core.wg.Wait()
	if calls := f.catalog.Calls(); len(calls) != 0 {
		t.Fatalf("nothing automatic on a live or unset database, got %v", calls)
	}
	// An explicit refresh does not re-read the displayed object either.
	f.loadNames(f.profileID, f.billingID)
	if count := countCalls(f.catalog, "detail"); count != 0 {
		t.Fatalf("displayed objects are re-read on demand only: %d detail reads", count)
	}
	// Dev, for contrast: focus re-reads names and the displayed object.
	if err := f.core.SetEnvironment(f.ctx, f.profileID, f.billingID, m.EnvDev); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Hour)
	f.catalog.ResetCalls()
	f.core.FocusGained(f.ctx)
	f.core.wg.Wait()
	if countCalls(f.catalog, "names") != 1 || countCalls(f.catalog, "detail") != 1 {
		t.Fatalf("dev: focus should re-read names and the displayed object: %v", f.catalog.Calls())
	}
}

// The coordinator's rule: on SQL Server a different server name is shown but
// is not a changed identity (section 3.2).
func TestServerNameIsNotIdentityEvidence(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.catalog.SetName("srvA-recreated")

	if _, err := f.core.RefreshServer(f.ctx, f.profileID); err != nil {
		t.Fatal(err)
	}

	if databaseView := f.databaseView(f.profileID, f.billingID); databaseView.Identity != api.Matching || !databaseView.Read.Allow {
		t.Fatalf("same GUID, name and creation date with a new server name stays matching: %+v", databaseView)
	}
	row := approvalRow(t, f.harness, f.profileID, "Billing")
	if !strings.Contains(strings.Join(row.Differences, " "), "server name srvA -> srvA-recreated") {
		t.Fatalf("the server name difference is shown for information: %v", row.Differences)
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

// Review 9: When a probe finds a different database, the approval panel offers the
// evidence the probe saw, not the older list's.
func TestProbeObservationIsWhatApprovalOffers(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	probing := f.catalog.Pause("probe:before@Billing")
	refreshed := inBackground(func() error { _, err := f.core.RefreshServer(f.ctx, f.profileID); return err })
	waitReached(t, probing)
	f.billing.Recreate("99990000-0000-0000-0000-000000000009", "2026-12-16T09:00:00.000")
	probing.Release()
	if err := receive(t, refreshed); err != nil {
		t.Fatal(err)
	}

	row := approvalRow(t, f.harness, f.profileID, "Billing")

	if row.Observed == nil || row.Observed.GUID == nil || *row.Observed.GUID != "99990000-0000-0000-0000-000000000009" {
		t.Fatalf("the row must offer the evidence the probe saw: %+v", row.Observed)
	}
	if !row.CanApprove {
		t.Fatalf("a changed database can be approved: %+v", row)
	}
	f.core.Approve(f.ctx, f.profileID, []api.ApproveItem{{ID: row.ID, EvidenceToken: row.EvidenceToken, Environment: m.EnvDev}})
	if got := approvalRow(t, f.harness, f.profileID, "Billing").Approved; got == nil || *got.GUID != "99990000-0000-0000-0000-000000000009" {
		t.Fatalf("the stored approval must be the evidence shown: %+v", got)
	}
}

// Review 16: Evidence without a creation date, or with an empty GUID, is never
// approvable, never strong and never accepted in a read.
func TestIncompleteEvidenceIsNeverApproved(t *testing.T) {
	empty := ""
	guid := "6f1d"
	cases := []m.DatabaseEvidence{
		{Name: "Billing", GUID: &guid},
		{Name: "Billing", GUID: &empty, CreateDate: "2026-12-01T10:00:00.000"},
		{GUID: &guid, CreateDate: "2026-12-01T10:00:00.000"},
	}
	approved := m.DatabaseEvidence{Name: "Billing", GUID: &guid, CreateDate: "2026-12-01T10:00:00.000", State: "ONLINE"}
	for i, observed := range cases {
		observed := observed
		if comparison := compareEvidence(nil, &observed); comparison.canApprove {
			t.Errorf("case %d: incomplete new evidence is approvable", i)
		}
		if comparison := compareEvidence(&approved, &observed); comparison.canApprove || comparison.identity == api.Matching {
			t.Errorf("case %d: incomplete evidence matches or is approvable: %+v", i, comparison)
		}
		if strings.HasPrefix(strength(&observed), "strong") {
			t.Errorf("case %d: incomplete evidence is called strong", i)
		}
		stamp := m.Stamp{Evidence: observed, Principal: "sa", SessionID: 1}
		readEvidence := m.ReadEvidence{Header: stamp, Trailer: stamp, PassesMatched: true}
		if checkStamps(readEvidence, &approved, m.DatabaseRef{Name: "Billing"}, "sa") == nil {
			t.Errorf("case %d: a read with incomplete evidence is accepted", i)
		}
	}
}

// Review 10 and 11: The log is written after the commit; if it cannot be written,
// the approval stands and the failure is returned.
func TestApprovalStandsWhenLogCannotBeWritten(t *testing.T) {
	e := newHarness(t)
	server := e.server("srvA")
	server.AddDB("Billing", "6f1d0000-0000-0000-0000-000000000001", "2026-12-01T10:00:00.000")
	profileID := e.profile("billing", server)
	e.connect(profileID)
	logPath := filepath.Join(e.configDir, "approvals.log")
	if err := os.Mkdir(logPath, 0o700); err != nil {
		t.Fatal(err)
	}
	row := approvalRow(t, e, profileID, "Billing")

	view, err := e.core.Approve(e.ctx, profileID, []api.ApproveItem{{ID: row.ID, EvidenceToken: row.EvidenceToken, Environment: m.EnvDev}})

	if err != nil || len(view.Rows) == 0 {
		t.Fatalf("the approval stands, so Approve succeeds and returns the view: %v", err)
	}
	warnings := strings.Join(e.core.Warnings(e.ctx), "\n")
	if !strings.Contains(warnings, "An approval was made") || !strings.Contains(warnings, "the approval log could not be written") {
		t.Fatalf("the log failure is reported as a warning: %q", warnings)
	}
	if got := approvalRow(t, e, profileID, "Billing"); got.Approved == nil {
		t.Fatal("the approval must stand")
	}
	os.Remove(logPath)
	e.restart()
	e.connect(profileID)
	if got := approvalRow(t, e, profileID, "Billing"); got.Approved == nil {
		t.Fatal("the approval must survive a restart")
	}
}

// Review 40: The log holds the complete evidence of every approval.
func TestLogHoldsCompleteEvidence(t *testing.T) {
	f := newFixture(t, m.EnvDev)

	entries, err := f.core.store.Log()

	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Action == "approve" && entry.NewEvidence != nil && entry.NewEvidence.Name == "Billing" {
			if entry.NewEvidence.GUID == nil || *entry.NewEvidence.GUID != f.billing.GUID() || entry.NewEvidence.CreateDate == "" {
				t.Fatalf("the full evidence is logged: %+v", entry.NewEvidence)
			}
			return
		}
	}
	t.Fatalf("no approval entry for Billing: %+v", entries)
}
