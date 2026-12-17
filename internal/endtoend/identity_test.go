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

// D1: a new connection shows its databases without a question, and what is
// remembered of them survives a restart.
func TestD1RestartKeepsWhatIsRemembered(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_D1", "CREATE TABLE dbo.Orders (Id int NOT NULL, Total money NULL)")
	troth := startTool(t)
	profile := troth.addConnection("Shared", server.Port, "sa", server.Password)
	troth.connect(profile)
	if opened := troth.database(profile, "E2E_D1"); opened.Names.State != api.UnitRead || opened.Availability != api.AvailOnline {
		t.Errorf("after connecting: names %s, availability %s", opened.Names.State, opened.Availability)
	}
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
// with the same names, is not taken for the first. One action accepts all ten.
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

	troth.accept(profile, names...)
	view := troth.readObject(profile, troth.readNames(profile, "Shop01"), "dbo.Orders")
	if columns(view) != "NewColumn int" {
		t.Errorf("after accepting the new server: %q", columns(view))
	}
	if accepted := strings.Count(troth.fileText("approvals.log"), `"action":"accept"`); accepted != 10 {
		t.Errorf("the log has %d accepted databases, want ten", accepted)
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

	// For a moment after a start the server does not give the GUID. The name and
	// the creation date still match, so it is never taken for another one.
	if database := troth.database(profile, "Shop"); database.Identity != api.Matching {
		t.Fatalf("identity %s, want matching: %s", database.Identity, database.Read.Reason)
	}
	held, err := troth.core.Object(testContext(t), profile, key)
	if err != nil {
		t.Fatal(err)
	}
	if held.Unit.State == api.UnitRead {
		t.Error("the table read before the restart is shown as current")
	}
	// For another moment the server lists the database as online but does not
	// let anybody in. The user would press Retry.
	for deadline := time.Now().Add(time.Minute); troth.database(profile, "Shop").Availability != api.AvailOnline; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("still not open: %s", troth.database(profile, "Shop").Read.Reason)
		}
		if _, err := troth.core.LoadNames(testContext(t), profile, troth.database(profile, "Shop").ID); err != nil {
			t.Fatal(err)
		}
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

// B1: of three databases one is replaced and one disappears, and a fourth is
// new. The replaced one is not read, and the gone one is not listed.
func TestB1MixedChanges(t *testing.T) {
	const table = "CREATE TABLE dbo.T (Id int NOT NULL)"
	server := shared(t)
	for _, name := range []string{"B1_Same", "B1_Replaced", "B1_Gone"} {
		makeDatabase(t, server, name, table)
	}
	troth := startTool(t)
	profile := troth.addConnection("B1", server.Port, "sa", server.Password)
	troth.connect(profile)

	for _, name := range []string{"B1_Replaced", "B1_Gone"} {
		if err := dropDatabase(server, name); err != nil {
			t.Fatal(err)
		}
	}
	makeDatabase(t, server, "B1_Replaced", table)
	makeDatabase(t, server, "B1_New", table)
	troth.refresh(profile)

	troth.readNames(profile, "B1_Same")
	troth.readNames(profile, "B1_New")
	if database := troth.database(profile, "B1_Replaced"); database.Identity != api.Changed || database.Difference == nil {
		t.Errorf("the replaced database: %+v", database)
	}
	if database := troth.database(profile, "B1_Gone"); database.Identity != api.NotListed {
		t.Errorf("the dropped database, with names held: identity %s", database.Identity)
	}
	for _, name := range []string{"B1_Replaced", "B1_Gone"} {
		troth.requireNotShown(profile, name, nil)
	}
}

// B4: a renamed database is followed to its new name.
func TestB4RenamedDatabase(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "B4_Before", "CREATE TABLE dbo.T (Id int NOT NULL)")
	t.Cleanup(func() { dropDatabase(server, "B4_After") })
	troth := startTool(t)
	profile := troth.addConnection("B4", server.Port, "sa", server.Password)
	troth.connect(profile)
	before := troth.database(profile, "B4_Before").ID

	run(t, server, "master",
		"ALTER DATABASE [B4_Before] SET SINGLE_USER WITH ROLLBACK IMMEDIATE",
		"ALTER DATABASE [B4_Before] MODIFY NAME = [B4_After]",
		"ALTER DATABASE [B4_After] SET MULTI_USER")
	troth.refresh(profile)

	if database := troth.database(profile, "B4_After"); database.ID != before || database.Identity != api.Matching {
		t.Errorf("the renamed database: %+v", database)
	}
	objectIn(t, troth.readNames(profile, "B4_After"), "dbo.T")
}
