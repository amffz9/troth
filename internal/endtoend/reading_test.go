package endtoend

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/model"
)

// C4, C5 and C6: a moved, renamed or recreated table appears once, where it is now.
func TestChangedTablesAfterRefresh(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_Moves",
		"CREATE SCHEMA sales",
		"CREATE TABLE dbo.Moved (Id int NOT NULL)",
		"CREATE TABLE dbo.Renamed (Id int NOT NULL)",
		"CREATE TABLE dbo.Recreated (Old int NOT NULL)")
	troth := startTool(t)
	profile := troth.addConnection("Moves", server.Port, "sa", server.Password)
	troth.connect(profile)
	before := troth.readNames(profile, "E2E_Moves")
	moved := objectIn(t, before, "dbo.Moved").Object.Key
	renamed := objectIn(t, before, "dbo.Renamed").Object.Key
	recreated := troth.readObject(profile, before, "dbo.Recreated").Key

	run(t, server, "E2E_Moves",
		"ALTER SCHEMA sales TRANSFER dbo.Moved",
		"EXEC sp_rename 'dbo.Renamed', 'NewName'",
		"DROP TABLE dbo.Recreated",
		"CREATE TABLE dbo.Recreated (New int NOT NULL)")

	// The held name list still says dbo.Moved, so nothing may attach there.
	early, err := troth.core.OpenObject(testContext(t), profile, moved)
	if err != nil {
		t.Fatal(err)
	}
	if early.Unit.State == api.UnitRead {
		t.Error("a table moved since the names were read is shown as read under its old name")
	}

	after := troth.readNames(profile, "E2E_Moves")
	if objectIn(t, after, "sales.Moved").Object.Key != moved {
		t.Error("the moved table has a new key")
	}
	if objectIn(t, after, "dbo.NewName").Object.Key != renamed {
		t.Error("the renamed table has a new key")
	}
	for _, row := range after.Objects {
		name := row.Object.Schema + "." + row.Object.Name
		if name == "dbo.Moved" || name == "dbo.Renamed" {
			t.Errorf("%s is still listed", name)
		}
		if row.Object.Key == recreated {
			t.Errorf("the dropped table is still listed as %s", row.State)
		}
	}
	current := objectIn(t, after, "dbo.Recreated")
	view, err := troth.core.OpenObject(testContext(t), profile, current.Object.Key)
	if err != nil || view.Detail == nil || columns(view) != "New int" {
		t.Errorf("the recreated table: %v, %+v", err, view.Detail)
	}
}

// Opened objects of every kind stay current when nothing on the server changed:
// the list and the detail describe columns and parameters in the same way.
func TestUnchangedObjectsStayCurrent(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_Unchanged",
		"CREATE TYPE dbo.Phone FROM nvarchar(20) NOT NULL",
		"CREATE TYPE dbo.Ids AS TABLE (Id int NOT NULL)",
		`CREATE TABLE dbo.Everything (
			Id int IDENTITY(1,1) NOT NULL PRIMARY KEY, Name sysname NOT NULL, Phone dbo.Phone,
			Amount decimal(10,2) NULL DEFAULT 0, Doubled AS Amount * 2, Notes nvarchar(max) NULL,
			At datetime2(3) NOT NULL, Extra xml NULL, Place geography NULL, Version rowversion)`,
		"ALTER TABLE dbo.Everything DROP COLUMN Notes",
		"ALTER TABLE dbo.Everything ADD Later varbinary(16) NULL",
		"CREATE VIEW dbo.Shown AS SELECT Id, Name, Doubled FROM dbo.Everything",
		"CREATE PROCEDURE dbo.Change @Ids dbo.Ids READONLY, @Phone dbo.Phone, @Count int OUTPUT AS SELECT @Count = 1",
		"CREATE FUNCTION dbo.Twice(@Amount decimal(10,2)) RETURNS decimal(12,2) AS BEGIN RETURN @Amount * 2 END",
		"CREATE FUNCTION dbo.Inline(@Id int) RETURNS TABLE AS RETURN SELECT Id, Name FROM dbo.Everything WHERE Id = @Id",
		"CREATE FUNCTION dbo.Filled() RETURNS @Rows TABLE (Id int NOT NULL, Name nvarchar(10)) AS BEGIN RETURN END",
		"CREATE SEQUENCE dbo.Numbers AS bigint START WITH 1",
		"CREATE SYNONYM dbo.Other FOR dbo.Everything")
	troth := startTool(t)
	profile := troth.addConnection("Unchanged", server.Port, "sa", server.Password)
	troth.connect(profile)
	names := troth.readNames(profile, "E2E_Unchanged")
	opened := []string{"Everything", "Shown", "Change", "Twice", "Inline", "Filled", "Numbers", "Other"}
	for _, name := range opened {
		troth.readObject(profile, names, "dbo."+name)
	}

	names = troth.readNames(profile, "E2E_Unchanged")

	if mark := names.Database.Names.Mark; mark.Kind == api.MarkStale {
		t.Errorf("the list is marked old: %v", mark.Reasons)
	}
	for _, name := range opened {
		if row := objectIn(t, names, "dbo."+name); row.Mark.Kind == api.MarkStale {
			t.Errorf("%s is marked old although nothing changed: %v", name, row.Mark.Reasons)
		}
	}
}

// C11: Verify agrees with the server on a mixed database, and reports a table
// added after the names were read.
func TestC11Verify(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_Verify",
		"CREATE TABLE dbo.Customers (Id int NOT NULL PRIMARY KEY, Name nvarchar(50) NULL)",
		`CREATE TABLE dbo.Orders (
			Id int IDENTITY(1,1) NOT NULL PRIMARY KEY,
			CustomerId int NOT NULL CONSTRAINT FK_OC REFERENCES dbo.Customers (Id),
			Total decimal(10,2) NOT NULL DEFAULT 0 CHECK (Total >= 0))`,
		"CREATE INDEX IX_Orders ON dbo.Orders (CustomerId) INCLUDE (Total)",
		"CREATE VIEW dbo.OrderView AS SELECT Id, Total FROM dbo.Orders",
		"CREATE PROCEDURE dbo.DoNothing AS SELECT 1",
		"CREATE SEQUENCE dbo.Numbers AS int START WITH 1")
	troth := startTool(t)
	profile := troth.addConnection("Verify", server.Port, "sa", server.Password)
	troth.connect(profile)
	troth.readObject(profile, troth.readNames(profile, "E2E_Verify"), "dbo.Orders")
	database := troth.database(profile, "E2E_Verify").ID

	view, err := troth.core.Verify(testContext(t), profile, database)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Checks) != 6 {
		t.Errorf("%d checks, want 6", len(view.Checks))
	}
	for _, check := range view.Checks {
		if check.Outcome != "agrees" {
			t.Errorf("%s %s: %s %v", check.ID, check.Title, check.Outcome, check.Findings)
		}
	}

	run(t, server, "E2E_Verify", "CREATE TABLE dbo.AddedLater (Id int NOT NULL)")
	view, err = troth.core.Verify(testContext(t), profile, database)
	if err != nil {
		t.Fatal(err)
	}
	reported := false
	for _, check := range view.Checks {
		if check.Outcome == "differs" && strings.Contains(strings.Join(check.Findings, " "), "AddedLater") {
			reported = true
		}
	}
	if !reported {
		t.Errorf("the added table was not reported: %+v", view.Checks)
	}
}

// C20: access to one referencing table is revoked. It leaves the list, its page
// says "no longer listed", never "dropped", and "Referenced by" claims only what the login can see.
func TestC20RevokedAccess(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_Revoke",
		"CREATE TABLE dbo.Parent (Id int NOT NULL PRIMARY KEY)",
		"CREATE TABLE dbo.ChildA (P int NOT NULL CONSTRAINT FK_A REFERENCES dbo.Parent (Id))",
		"CREATE TABLE dbo.ChildB (P int NOT NULL CONSTRAINT FK_B REFERENCES dbo.Parent (Id))")
	password := makeLogin(t, "e2e_reader", server)
	run(t, server, "E2E_Revoke",
		"CREATE USER e2e_reader FOR LOGIN e2e_reader",
		"GRANT VIEW DEFINITION ON dbo.Parent TO e2e_reader",
		"GRANT VIEW DEFINITION ON dbo.ChildA TO e2e_reader",
		"GRANT VIEW DEFINITION ON dbo.ChildB TO e2e_reader")
	troth := startTool(t)
	profile := troth.addConnection("Reader", server.Port, "e2e_reader", password)
	troth.connect(profile)
	first := troth.readNames(profile, "E2E_Revoke")
	before := troth.readObject(profile, first, "dbo.Parent")
	revoked := troth.readObject(profile, first, "dbo.ChildB").Key
	if len(before.ReferencedBy) != 2 || !strings.Contains(before.ReferencedByWording, "visible to this login") {
		t.Errorf("before: %d references, worded %q", len(before.ReferencedBy), before.ReferencedByWording)
	}

	run(t, server, "E2E_Revoke", "REVOKE VIEW DEFINITION ON dbo.ChildB FROM e2e_reader")
	names := troth.readNames(profile, "E2E_Revoke")

	if names.Database.Coverage == model.CoverageFull {
		t.Error("coverage is claimed to be full")
	}
	for _, row := range names.Objects {
		if row.Object.Key == revoked {
			t.Errorf("the revoked table is still listed as %s", row.State)
		}
	}
	if page, err := troth.core.Object(testContext(t), profile, revoked); err != nil || page.Unit.State != api.UnitNoLongerListed {
		t.Errorf("the page of the revoked table: %v, %s, want no-longer-listed", err, page.Unit.State)
	}
	after := troth.readObject(profile, names, "dbo.Parent")
	if len(after.ReferencedBy) != 1 {
		t.Errorf("after: %d references, want 1", len(after.ReferencedBy))
	}
}

// F3: a database that is not ready says so in the engine's own word, and its
// siblings keep working.
func TestF3RestoringDatabase(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "F3_Stuck", "CREATE TABLE dbo.T (Id int NOT NULL)")
	makeDatabase(t, server, "F3_Fine", "CREATE TABLE dbo.T (Id int NOT NULL)")
	troth := startTool(t)
	profile := troth.addConnection("F3", server.Port, "sa", server.Password)
	troth.connect(profile)

	run(t, server, "master",
		"ALTER DATABASE F3_Stuck SET RECOVERY FULL",
		"BACKUP DATABASE F3_Stuck TO DISK = N'/tmp/f3.bak' WITH INIT",
		"ALTER DATABASE F3_Stuck SET SINGLE_USER WITH ROLLBACK IMMEDIATE",
		"BACKUP LOG F3_Stuck TO DISK = N'/tmp/f3.trn' WITH INIT, NORECOVERY")
	troth.refresh(profile)

	stuck := troth.database(profile, "F3_Stuck")
	if stuck.Availability != api.AvailNotReady || stuck.EngineState != "RESTORING" || !strings.Contains(stuck.Read.Reason, "RESTORING") {
		t.Errorf("stuck: %s %q, read %+v", stuck.Availability, stuck.EngineState, stuck.Read)
	}
	names, err := troth.core.LoadNames(testContext(t), profile, stuck.ID) // a retry is allowed, and fails visibly
	if err != nil || names.Database.Names.Mark.Kind != api.MarkStale {
		t.Errorf("stuck names: %v, state %s, mark %s; want the earlier ones, stale", err, names.Database.Names.State, names.Database.Names.Mark.Kind)
	}
	troth.readNames(profile, "F3_Fine")
}

// F1: while a server starts, every attempt shows its failure, and a database
// is called online only when it really answers.
func TestF1StartingServer(t *testing.T) {
	server := ownServer(t, "f1")
	makeDatabase(t, server, "Shop", "CREATE TABLE dbo.Orders (Id int NOT NULL)")
	troth := startTool(t)
	profile := troth.addConnection("F1", server.Port, "sa", server.Password)
	troth.connect(profile)
	if err := server.Stop(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if err := server.StartAgain(testContext(t)); err != nil {
		t.Fatal(err)
	}

	failures := map[string]int{}
	for deadline := time.Now().Add(3 * time.Minute); ; time.Sleep(100 * time.Millisecond) {
		view, err := troth.core.Connect(testContext(t), profile, "")
		if err != nil {
			t.Fatal(err)
		}
		troth.waitOpened(profile)
		database := troth.database(profile, "Shop")
		if view.Transport == api.Connected && database.Availability == api.AvailOnline {
			break
		}
		shown := string(view.Transport) + ": " + view.Message
		if view.Transport == api.Connected {
			shown = "connected, database " + string(database.Availability) + ": " + database.Read.Reason
		}
		failures[shown]++
		if change := view.CertificateChange; change != nil {
			if _, err := troth.core.AcceptCertificate(testContext(t), profile, change.Presented); err != nil {
				t.Fatal(err)
			}
		}
		if view.Transport == api.Connecting || strings.HasSuffix(shown, ": ") {
			t.Errorf("an attempt shows no failure: %q", shown)
		}
		if time.Now().After(deadline) {
			t.Fatalf("not online in time: %v", failures)
		}
	}
	// It is called online, so an independent login must get an answer now.
	if got := catalogColumns(t, server, "Shop", "dbo.Orders"); got != "Id int" {
		t.Errorf("the catalog says %q", got)
	}
	troth.readNames(profile, "Shop")
	if len(failures) == 0 {
		t.Error("no attempt failed, so this run proved nothing about a starting server")
	}
	for shown, count := range failures {
		t.Logf("%d times: %s", count, shown)
	}
}

// M2: a server that stops answering does not affect another connection.
func TestM2OtherConnectionUnaffected(t *testing.T) {
	good, bad := shared(t), ownServer(t, "m2")
	makeDatabase(t, good, "M2", "CREATE TABLE dbo.T (Id int NOT NULL)")
	makeDatabase(t, bad, "M2", "CREATE TABLE dbo.T (Id int NOT NULL)")
	troth := startTool(t)
	goodProfile := troth.addConnection("Good", good.Port, "sa", good.Password)
	badProfile := troth.addConnection("Bad", bad.Port, "sa", bad.Password)
	for _, profile := range []model.ProfileID{goodProfile, badProfile} {
		troth.connect(profile)
		troth.readNames(profile, "M2")
	}
	badDatabase := troth.database(badProfile, "M2").ID
	if err := bad.Pause(testContext(t)); err != nil {
		t.Fatal(err)
	}
	defer bad.Unpause(testContext(t))

	badResult := make(chan api.NamesView, 1)
	go func() {
		view, _ := troth.core.LoadNames(testContext(t), badProfile, badDatabase)
		badResult <- view
	}()
	started := time.Now()
	troth.readNames(goodProfile, "M2")
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("the healthy connection took %v", took)
	}

	if view := <-badResult; view.Database.Names.Mark.Kind == api.MarkRead {
		t.Error("the paused server's names are shown as current")
	}
}

// M4, without the race detector: many reads at once on two servers with equal
// names never put one server's columns under the other.
func TestM4ReadsTogether(t *testing.T) {
	first, second := shared(t), ownServer(t, "m4")
	makeDatabase(t, first, "Same", "CREATE TABLE dbo.Orders (FirstColumn int NOT NULL)")
	makeDatabase(t, second, "Same", "CREATE TABLE dbo.Orders (SecondColumn int NOT NULL)")
	troth := startTool(t)
	want := map[model.ProfileID]string{
		troth.addConnection("First", first.Port, "sa", first.Password):    "FirstColumn int",
		troth.addConnection("Second", second.Port, "sa", second.Password): "SecondColumn int",
	}
	ctx := testContext(t)
	var readers sync.WaitGroup
	for profile, expected := range want {
		troth.connect(profile)
		names := troth.readNames(profile, "Same")
		key := objectIn(t, names, "dbo.Orders").Object.Key
		for range 4 {
			readers.Go(func() {
				for range 15 {
					if _, err := troth.core.LoadNames(ctx, profile, names.Database.ID); err != nil {
						t.Errorf("names: %v", err)
					}
					view, err := troth.core.OpenObject(ctx, profile, key)
					if err != nil {
						t.Errorf("open: %v", err)
					} else if view.Detail != nil && columns(view) != expected {
						t.Errorf("columns %q, want %q", columns(view), expected)
					}
				}
			})
		}
	}
	readers.Wait()
	for profile := range want {
		troth.readNames(profile, "Same") // everything settles in a clean state
	}
}

// X3: passwords and definitions do not reach the tool's files.
func TestX3SecretsStayOutOfFiles(t *testing.T) {
	const inDefinition, wrongPassword = "S3cret-in-definition", "Wr0ng!S3cret-typed"
	server := shared(t)
	makeDatabase(t, server, "E2E_Secret", "CREATE PROCEDURE dbo.Hidden AS PRINT '"+inDefinition+"'")
	troth := startTool(t)
	profile := troth.addConnection("X3", server.Port, "sa", server.Password)
	troth.connect(profile)
	key := objectIn(t, troth.readNames(profile, "E2E_Secret"), "dbo.Hidden").Object.Key
	source, err := troth.core.Source(testContext(t), profile, key)
	if err != nil || !strings.Contains(source.Definition.Text, inDefinition) {
		t.Fatalf("source: %v %+v", err, source.Unit)
	}
	refused, _ := troth.core.Connect(testContext(t), profile, wrongPassword)
	if refused.Transport != api.LoginRefused {
		t.Errorf("wrong password: %s %q", refused.Transport, refused.Message)
	}
	troth.close()

	checked := 0
	err = filepath.WalkDir(troth.configDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checked++
		for _, secret := range []string{server.Password, inDefinition, wrongPassword} {
			if strings.Contains(string(content), secret) {
				t.Errorf("%s holds a planted secret", entry.Name())
			}
		}
		return nil
	})
	if err != nil || checked < 2 {
		t.Errorf("only %d files were checked: %v", checked, err)
	}
}

// A database-level trigger belongs to no schema. It must not keep the names of
// the whole database from being read.
func TestDatabaseWithItsOwnTrigger(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_Trigger",
		"CREATE TABLE dbo.T (Id int NOT NULL)",
		"CREATE TRIGGER NoDrops ON DATABASE FOR DROP_VIEW AS PRINT 'kept'")
	troth := startTool(t)
	profile := troth.addConnection("Trigger", server.Port, "sa", server.Password)
	troth.connect(profile)

	names := troth.readNames(profile, "E2E_Trigger")

	found := map[model.Class]string{}
	for _, row := range names.Objects {
		found[row.Object.Key.Class] = row.Object.Name
	}
	if found[model.ClassTable] != "T" || found[model.ClassDBTrigger] != "NoDrops" {
		t.Errorf("objects %v", found)
	}
}

// Losing access to one database is not losing the server.
func TestOneDatabaseClosedToTheLogin(t *testing.T) {
	server := shared(t)
	password := makeLogin(t, "e2e_closed", server)
	for _, name := range []string{"E2E_Closed", "E2E_Open"} {
		makeDatabase(t, server, name, "CREATE TABLE dbo.T (Id int NOT NULL)",
			"CREATE USER e2e_closed FOR LOGIN e2e_closed", "GRANT VIEW DEFINITION TO e2e_closed")
	}
	troth := startTool(t)
	profile := troth.addConnection("Closed", server.Port, "e2e_closed", password)
	troth.connect(profile)
	troth.readNames(profile, "E2E_Closed")
	troth.readNames(profile, "E2E_Open")

	// The user goes, and with it the session Troth keeps in that database.
	run(t, server, "E2E_Closed", "DROP USER e2e_closed")
	run(t, server, "master",
		"ALTER DATABASE E2E_Closed SET SINGLE_USER WITH ROLLBACK IMMEDIATE",
		"ALTER DATABASE E2E_Closed SET MULTI_USER")
	closed := troth.database(profile, "E2E_Closed")
	if _, err := troth.core.LoadNames(testContext(t), profile, closed.ID); err != nil {
		t.Fatal(err)
	}

	for _, connection := range troth.core.Connections(testContext(t)) {
		if connection.Transport != api.Connected {
			t.Errorf("the whole connection is %s: %s", connection.Transport, connection.Message)
		}
	}
	if state := troth.database(profile, "E2E_Closed").Names.State; state == api.UnitRead {
		t.Error("the closed database still looks current")
	}
	troth.readNames(profile, "E2E_Open")
}
