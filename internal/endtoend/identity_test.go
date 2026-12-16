package endtoend

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/model"
	"troth/internal/testkit"
)

// D1: profiles and approvals survive a restart, and the structure opens again
// without a second approval.
func TestD1RestartKeepsApprovals(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_D1", "CREATE TABLE dbo.Orders (Id int NOT NULL, Total money NULL)")
	troth := startTool(t)
	profile := troth.addConnection("Shared", server.Port, "sa", server.Password)
	troth.connect(profile)
	troth.requireNotShown(profile, "E2E_D1", nil)
	troth.approve(profile, "E2E_D1")
	before := troth.readObject(profile, troth.readNames(profile, "E2E_D1"), "dbo.Orders")

	troth.restart()
	troth.connect(profile)
	database := troth.database(profile, "E2E_D1")
	after := troth.readObject(profile, troth.readNames(profile, "E2E_D1"), "dbo.Orders")

	if database.Identity != api.Matching || database.Environment != model.EnvDev {
		t.Errorf("after the restart: identity %s, environment %q", database.Identity, database.Environment)
	}
	want := catalogColumns(t, server, "E2E_D1", "dbo.Orders")
	if columns(before) != want || columns(after) != want {
		t.Errorf("columns before %q, after %q; the catalog says %q", columns(before), columns(after), want)
	}
}

// F4 and B2: a different server behind the same address, holding databases
// with the same names, inherits no approval. One action approves all ten.
func TestF4ReplacedServerIsNotTrusted(t *testing.T) {
	old := ownServer(t, "f4-old")
	var names []string
	for i := 1; i <= 10; i++ {
		names = append(names, fmt.Sprintf("Shop%02d", i))
	}
	for _, name := range names {
		makeDatabase(t, old, name, "CREATE TABLE dbo.Orders (OldColumn int NOT NULL)")
	}
	troth := startTool(t)
	profile := troth.addConnection("Shop", old.Port, "sa", old.Password)
	troth.connect(profile)
	troth.approve(profile, names...)
	opened := troth.readObject(profile, troth.readNames(profile, "Shop01"), "dbo.Orders")

	replacement, err := testkit.Replace(testContext(t), old, testkit.StartOptions{Image: testkit.Image2022, Tag: "e2e-f4-new"})
	if err != nil {
		t.Fatal(err)
	}
	removeAfter(t, replacement)
	if err := replacement.WaitReady(testContext(t), 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		makeDatabase(t, replacement, name, "CREATE TABLE dbo.Orders (NewColumn int NOT NULL)")
	}
	troth.credentials.Set(profile, replacement.Password)
	troth.restart()
	troth.reconnect(profile)

	for _, name := range names {
		if database := troth.database(profile, name); database.Identity != api.Changed {
			t.Errorf("%s: identity %s, want changed", name, database.Identity)
		}
		troth.requireNotShown(profile, name, &opened.Key)
	}

	troth.approve(profile, names...)
	view := troth.readObject(profile, troth.readNames(profile, "Shop01"), "dbo.Orders")
	if columns(view) != "NewColumn int" {
		t.Errorf("after approving the new server: %q", columns(view))
	}
	if approvals := strings.Count(troth.fileText("approvals.log"), `"action":"approve"`); approvals != 20 {
		t.Errorf("approvals.log has %d approvals, want ten for each server", approvals)
	}
}

// F5: the same server after a restart still matches, and what was read before
// is not current until it is read again.
func TestF5RestartedServerStillMatches(t *testing.T) {
	server := ownServer(t, "f5")
	makeDatabase(t, server, "Shop", "CREATE TABLE dbo.Orders (Id int NOT NULL)")
	troth := startTool(t)
	profile := troth.addConnection("Shop", server.Port, "sa", server.Password)
	troth.connect(profile)
	troth.approve(profile, "Shop")
	key := troth.readObject(profile, troth.readNames(profile, "Shop"), "dbo.Orders").Key

	if err := server.Restart(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if view := troth.refresh(profile); view.Transport == api.Connected {
		t.Logf("the server already answered again at the first refresh")
	}
	if err := server.WaitReady(testContext(t), 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	waitOnline(t, server, "Shop")
	troth.reconnect(profile)

	// For a moment after a start the server lists the database as online but
	// not yet its GUID. Until then it cannot be verified; it is never "changed".
	for deadline := time.Now().Add(time.Minute); troth.database(profile, "Shop").Identity != api.Matching; time.Sleep(200 * time.Millisecond) {
		if database := troth.database(profile, "Shop"); database.Identity != api.CannotVerify || time.Now().After(deadline) {
			t.Fatalf("identity %s, want matching: %s", database.Identity, database.Read.Reason)
		}
		troth.refresh(profile)
	}
	held, err := troth.core.Object(testContext(t), profile, key)
	if err != nil {
		t.Fatal(err)
	}
	if held.Unit.State == api.UnitRead {
		t.Error("the table read before the restart is shown as current")
	}
	troth.readObject(profile, troth.readNames(profile, "Shop"), "dbo.Orders")
}

// M1 and M3: two servers with equal names are never mixed, and swapping them
// behind their addresses while the tool is closed is noticed on both.
func TestM3SwappedServers(t *testing.T) {
	first, second := shared(t), ownServer(t, "m3")
	makeDatabase(t, first, "Twin", "CREATE TABLE dbo.Orders (FirstColumn int NOT NULL)")
	makeDatabase(t, second, "Twin", "CREATE TABLE dbo.Orders (SecondColumn int NOT NULL)")
	password := makeSysadminLogin(t, "e2e_twin", first, second)
	left, right := proxyTo(t, first), proxyTo(t, second)
	troth := startTool(t)
	sides := []struct {
		profile model.ProfileID
		columns string
		opened  model.ObjectKey
	}{
		{profile: troth.addConnection("Left", left.Port(), "e2e_twin", password), columns: "FirstColumn int"},
		{profile: troth.addConnection("Right", right.Port(), "e2e_twin", password), columns: "SecondColumn int"},
	}
	for i, side := range sides {
		troth.connect(side.profile)
		troth.approve(side.profile, "Twin")
		view := troth.readObject(side.profile, troth.readNames(side.profile, "Twin"), "dbo.Orders")
		if columns(view) != side.columns {
			t.Fatalf("columns %q, want %q", columns(view), side.columns)
		}
		sides[i].opened = view.Key
	}

	troth.close()
	left.Redirect(second.Addr())
	right.Redirect(first.Addr())
	troth.open()

	for _, side := range sides {
		troth.reconnect(side.profile)
		if database := troth.database(side.profile, "Twin"); database.Identity != api.Changed {
			t.Errorf("identity %s, want changed", database.Identity)
		}
		troth.requireNotShown(side.profile, "Twin", &side.opened)
	}
}

// A server swapped while the tool is connected: opening an object never shows
// the new server's structure, before or after reconnecting.
func TestSwapWhileConnected(t *testing.T) {
	first, second := shared(t), ownServer(t, "swap")
	makeDatabase(t, first, "Swapped", "CREATE TABLE dbo.Orders (FirstColumn int NOT NULL)")
	makeDatabase(t, second, "Swapped", "CREATE TABLE dbo.Orders (SecondColumn int NOT NULL)")
	password := makeSysadminLogin(t, "e2e_swap", first, second)
	proxy := proxyTo(t, first)
	troth := startTool(t)
	profile := troth.addConnection("Swap", proxy.Port(), "e2e_swap", password)
	troth.connect(profile)
	troth.approve(profile, "Swapped")
	key := troth.readObject(profile, troth.readNames(profile, "Swapped"), "dbo.Orders").Key

	proxy.Redirect(second.Addr())
	proxy.ResetAll()

	for attempt := 1; attempt <= 3; attempt++ {
		view, err := troth.core.OpenObject(testContext(t), profile, key)
		t.Logf("attempt %d: state %s, error %q, err %v", attempt, view.Unit.State, view.Unit.Error, err)
		if err == nil && view.Unit.State == api.UnitRead {
			t.Errorf("attempt %d: shown as read after the swap", attempt)
		}
		if view.Detail != nil && columns(view) != "FirstColumn int" {
			t.Fatalf("attempt %d: the new server's columns appeared: %q", attempt, columns(view))
		}
	}
	troth.reconnect(profile)
	troth.requireNotShown(profile, "Swapped", &key)
}

// B1: of three approved databases one is replaced and one disappears, and a
// fourth is new. Only the unchanged one keeps working.
func TestB1MixedChanges(t *testing.T) {
	const table = "CREATE TABLE dbo.T (Id int NOT NULL)"
	server := shared(t)
	for _, name := range []string{"B1_Same", "B1_Replaced", "B1_Gone"} {
		makeDatabase(t, server, name, table)
	}
	troth := startTool(t)
	profile := troth.addConnection("B1", server.Port, "sa", server.Password)
	troth.connect(profile)
	troth.approve(profile, "B1_Same", "B1_Replaced", "B1_Gone")

	for _, name := range []string{"B1_Replaced", "B1_Gone"} {
		if err := dropDatabase(server, name); err != nil {
			t.Fatal(err)
		}
	}
	makeDatabase(t, server, "B1_Replaced", table)
	makeDatabase(t, server, "B1_New", table)
	troth.refresh(profile)

	rows := troth.approvalRows(profile)
	for _, want := range []string{"unchanged/B1_Same", "changed/B1_Replaced", "not-listed/B1_Gone", "new/B1_New"} {
		if _, found := rows[want]; !found {
			t.Errorf("no approval row %s in %v", want, keysOf(rows))
		}
	}
	troth.readNames(profile, "B1_Same")
	for _, name := range []string{"B1_Replaced", "B1_New", "B1_Gone"} {
		troth.requireNotShown(profile, name, nil)
	}
}

// B4: a renamed database is reported as renamed and needs approval.
func TestB4RenamedDatabase(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "B4_Before", "CREATE TABLE dbo.T (Id int NOT NULL)")
	t.Cleanup(func() { dropDatabase(server, "B4_After") })
	troth := startTool(t)
	profile := troth.addConnection("B4", server.Port, "sa", server.Password)
	troth.connect(profile)
	troth.approve(profile, "B4_Before")

	run(t, server, "master",
		"ALTER DATABASE [B4_Before] SET SINGLE_USER WITH ROLLBACK IMMEDIATE",
		"ALTER DATABASE [B4_Before] MODIFY NAME = [B4_After]",
		"ALTER DATABASE [B4_After] SET MULTI_USER")
	troth.refresh(profile)

	if rows := troth.approvalRows(profile); rows["renamed/B4_After"].Observed == nil {
		t.Errorf("no renamed row in %v", keysOf(rows))
	}
	troth.requireNotShown(profile, "B4_After", nil)
}
