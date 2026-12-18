package query

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// shownChanges writes what a text changes, one "database.schema.name" each:
// "database.*" for the names alone, a + before an index or a trigger, a = after
// a name that compares as written.
func shownChanges(dialect Dialect, text, database string) string {
	var shown []string
	for _, statement := range dialect.Text().Statements(text) {
		if statement.First == "USE" {
			database = statement.Tokens[1].Name
			continue
		}
		for _, object := range dialect.Structure(statement, database) {
			word := object.Database + "." + object.Schema + "." + object.Name
			switch {
			case object.Name == "":
				word = object.Database + ".*"
			case object.Schema == "":
				word = object.Database + "." + object.Name
			}
			if object.Part {
				word = "+" + word
			}
			if object.Exact {
				word += "="
			}
			shown = append(shown, word)
		}
	}
	return strings.Join(shown, " ")
}

func TestStructureIsFoundInTheText(t *testing.T) {
	for _, test := range []struct {
		dialect Dialect
		text    string
		want    string
	}{
		// SQL Server.
		{tsqlDialect{}, "ALTER TABLE dbo.Orders ADD Note nvarchar(50)", "Sales.dbo.Orders"},
		{tsqlDialect{}, "alter table Orders add Note int", "Sales.dbo.Orders"},
		{tsqlDialect{}, "CREATE TABLE [sales].[Order Details] (Id int)", "Sales.sales.Order Details"},
		{tsqlDialect{}, "DROP TABLE IF EXISTS Archive.dbo.Orders, dbo.Lines", "Archive.dbo.Orders Sales.dbo.Lines"},
		{tsqlDialect{}, "DROP TABLE Archive..Orders", "Archive.dbo.Orders"},
		{tsqlDialect{}, "DROP TABLE Remote.Archive.dbo.Orders", ""},
		{tsqlDialect{}, "CREATE TABLE #work (Id int); DROP TABLE ##shared", ""},
		{tsqlDialect{}, "TRUNCATE TABLE dbo.Orders", ""},
		{tsqlDialect{}, "SELECT 'ALTER TABLE dbo.Orders ADD x int' AS text", ""},
		{tsqlDialect{}, "-- DROP TABLE dbo.Orders\nSELECT 1 /* CREATE TABLE dbo.T (a int) */", ""},
		{tsqlDialect{}, "IF OBJECT_ID('dbo.T') IS NOT NULL DROP TABLE dbo.T", "Sales.dbo.T"},
		{tsqlDialect{}, "CREATE OR ALTER VIEW dbo.Recent AS SELECT 1 AS One", "Sales.dbo.Recent"},
		{tsqlDialect{}, "CREATE UNIQUE NONCLUSTERED INDEX IX_Note ON dbo.Orders (Note)", "Sales.dbo.Orders"},
		{tsqlDialect{}, "DROP INDEX IF EXISTS IX_Note ON dbo.Orders", "Sales.dbo.Orders"},
		{tsqlDialect{}, "DROP INDEX dbo.Orders.IX_Note", "Sales.dbo.Orders"},
		{tsqlDialect{}, "CREATE TRIGGER dbo.Touch ON dbo.Orders AFTER INSERT AS PRINT 1", "+Sales.dbo.Touch Sales.dbo.Orders"},
		{tsqlDialect{}, "CREATE TRIGGER Audit ON DATABASE FOR CREATE_TABLE AS PRINT 1", "+Sales.dbo.Audit"},
		{tsqlDialect{}, "SELECT * INTO dbo.Copy FROM dbo.Orders", "Sales.dbo.Copy"},
		{tsqlDialect{}, "SELECT * INTO #copy FROM dbo.Orders", ""},
		{tsqlDialect{}, "INSERT INTO dbo.Orders (Id) VALUES (1)", ""},
		{tsqlDialect{}, "CREATE SCHEMA Reports", "Sales.*"},
		{tsqlDialect{}, "CREATE DATABASE Other; ALTER DATABASE Sales SET RECOVERY SIMPLE", ""},
		{tsqlDialect{}, "GRANT EXECUTE ON dbo.Archive TO app", ""},
		{tsqlDialect{}, "EXEC sp_rename 'dbo.Orders', 'Orders2'", "Sales.dbo.Orders Sales.dbo.Orders2"},
		{tsqlDialect{}, "EXEC sys.sp_rename @objname = N'[dbo].[Orders].[Note]', @newname = N'Remark', @objtype = 'COLUMN'", "Sales.dbo.Orders"},
		{tsqlDialect{}, "EXECUTE Archive.sys.sp_rename 'dbo.A', 'B'", "Archive.dbo.A Archive.dbo.B"},
		{tsqlDialect{}, "EXEC dbo.ArchiveOrders @before = '2026-01-01'", "Sales.*"},
		{tsqlDialect{}, "EXEC ('DROP TABLE dbo.Orders')", "Sales.*"},
		{tsqlDialect{}, "dbo.ArchiveOrders", "Sales.*"},
		{tsqlDialect{}, "EXEC sp_help 'dbo.Orders'", ""},
		{tsqlDialect{}, "USE Archive; ALTER TABLE Orders ADD Note int", "Archive.dbo.Orders"},

		// PostgreSQL: names without quotes are folded.
		{postgresDialect{}, "ALTER TABLE Orders ADD COLUMN note text", "Sales.public.orders="},
		{postgresDialect{}, `CREATE TABLE "Mixed"."Case" (a int)`, "Sales.Mixed.Case="},
		{postgresDialect{}, "DROP TABLE IF EXISTS a, shop.b CASCADE", "Sales.public.a= Sales.shop.b="},
		{postgresDialect{}, "ALTER TABLE IF EXISTS ONLY shop.a RENAME TO b", "Sales.shop.a= Sales.shop.b="},
		{postgresDialect{}, "ALTER TABLE a SET SCHEMA shop", "Sales.public.a= Sales.shop.a="},
		{postgresDialect{}, "ALTER TABLE a RENAME COLUMN x TO y", "Sales.public.a="},
		{postgresDialect{}, "CREATE INDEX ON orders (a)", "Sales.public.orders="},
		{postgresDialect{}, "CREATE INDEX CONCURRENTLY IF NOT EXISTS ix ON ONLY shop.orders (a)", "Sales.shop.orders="},
		{postgresDialect{}, "DROP INDEX shop.ix", "+Sales.shop.ix="},
		{postgresDialect{}, "CREATE TEMP TABLE t (a int); CREATE TABLE pg_temp.u (a int)", ""},
		{postgresDialect{}, "DO $$ BEGIN DROP TABLE orders; END $$", ""},
		{postgresDialect{}, "SELECT 'DROP TABLE orders'", ""},
		{postgresDialect{}, "CREATE OR REPLACE FUNCTION f(a int) RETURNS int AS $$ SELECT 1 $$ LANGUAGE sql", "Sales.public.f="},
		{postgresDialect{}, "DROP FUNCTION f(int), g(text)", "Sales.public.f= Sales.public.g="},
		{postgresDialect{}, "CREATE MATERIALIZED VIEW mv AS SELECT 1", "Sales.public.mv="},
		{postgresDialect{}, "SELECT * INTO copy FROM orders", "Sales.public.copy="},
		{postgresDialect{}, "SELECT * INTO TEMP copy FROM orders", ""},
		{postgresDialect{}, "TRUNCATE orders", ""},

		// MySQL: database.name, no schemas.
		{mysqlDialect{}, "ALTER TABLE shop.orders ADD note text", "shop.orders"},
		{mysqlDialect{}, "ALTER TABLE `Order Lines` ADD note text", "Sales.Order Lines"},
		{mysqlDialect{}, "RENAME TABLE a TO b, shop.c TO shop.d", "Sales.a Sales.b shop.c shop.d"},
		{mysqlDialect{}, "ALTER TABLE a RENAME TO b", "Sales.a Sales.b"},
		{mysqlDialect{}, "CREATE DEFINER=CURRENT_USER SQL SECURITY INVOKER VIEW v AS SELECT 1", "Sales.v"},
		{mysqlDialect{}, "CREATE TEMPORARY TABLE t (a int); DROP TEMPORARY TABLE t", ""},
		{mysqlDialect{}, "# DROP TABLE a\nSELECT \"DROP TABLE b\"", ""},
		{mysqlDialect{}, "DROP INDEX ix ON orders", "Sales.orders"},
		{mysqlDialect{}, "USE shop; DROP TABLE a", "shop.a"},

		// SQLite: main is the file itself, temp is no change of it.
		{sqliteDialect{}, "ALTER TABLE main.t ADD COLUMN c", "Sales.t"},
		{sqliteDialect{}, "CREATE TABLE temp.t (a); CREATE TEMP TABLE u (a)", ""},
		{sqliteDialect{}, "CREATE TABLE IF NOT EXISTS [my table] (a)", "Sales.my table"},
		{sqliteDialect{}, "DROP INDEX ix", "+Sales.ix"},
		{sqliteDialect{}, "CREATE TRIGGER trg AFTER INSERT ON t BEGIN DELETE FROM u; END", "+Sales.trg Sales.t"},
		{sqliteDialect{}, "CREATE VIRTUAL TABLE docs USING fts5(body)", "Sales.docs"},
		{sqliteDialect{}, "ALTER TABLE t RENAME TO u", "Sales.t Sales.u"},
	} {
		if got := shownChanges(test.dialect, test.text, "Sales"); got != test.want {
			t.Errorf("%T %q: %q, want %q", test.dialect, test.text, got, test.want)
		}
	}
}

// changesIn returns what the host was told so far, call by call.
func (w *world) changesIn() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var calls []string
	for _, objects := range w.structure {
		var shown []string
		for _, object := range objects {
			shown = append(shown, fmt.Sprintf("%s.%s.%s", object.Database, object.Schema, object.Name))
		}
		calls = append(calls, strings.Join(shown, " "))
	}
	return calls
}

func (w *world) wantChanges(t *testing.T, what string, want ...string) {
	t.Helper()
	for range 500 {
		if got := w.changesIn(); slices.Equal(got, want) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Errorf("%s: told %q, want %q", what, w.changesIn(), want)
}

func TestStructureIsToldAtOnceWithoutATransaction(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	if _, err := w.engine.SetTransactionMode(t.Context(), id, api.KeepAtOnce); err != nil {
		t.Fatal(err)
	}
	wantState(t, w.run(id, "ALTER TABLE dbo.Orders ADD Note nvarchar(50)"), api.RunDone)
	w.wantChanges(t, "autocommit", "Sales.dbo.Orders")

	// A script of many statements is told of once, after it.
	var script []string
	for i := range 50 {
		script = append(script, fmt.Sprintf("ALTER TABLE dbo.Orders ADD C%d int;", i))
	}
	w.run(id, strings.Join(script, "\n")+"\nGO\nCREATE TABLE dbo.Lines (Id int)")
	w.wantChanges(t, "a script", "Sales.dbo.Orders", "Sales.dbo.Orders Sales.dbo.Lines")

	// A run that reads tells nothing.
	w.run(id, "SELECT * FROM dbo.Orders")
	w.wantChanges(t, "a read", "Sales.dbo.Orders", "Sales.dbo.Orders Sales.dbo.Lines")
}

func TestOnlyStatementsThatRanAreTold(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	if _, err := w.engine.SetTransactionMode(t.Context(), id, api.KeepAtOnce); err != nil {
		t.Fatal(err)
	}
	// The second statement fails, and the server stops there.
	view := w.run(id, "ALTER TABLE dbo.A ADD x int;\nALTER TABLE dbo.Bad ADD y int;\nALTER TABLE dbo.C ADD z int;")
	wantState(t, view, api.RunFailed)
	w.wantChanges(t, "a failed statement", "Sales.dbo.A")

	// A batch that is not sent after a failed one counts for nothing.
	w.run(id, "ALTER TABLE dbo.Bad ADD y int\nGO\nCREATE TABLE dbo.D (a int)")
	w.wantChanges(t, "a batch not sent", "Sales.dbo.A")

	// A USE moves what follows it.
	w.run(id, "USE Archive;\nDROP TABLE dbo.Old")
	w.wantChanges(t, "after USE", "Sales.dbo.A", "Archive.dbo.Old")
}

func TestStructureWaitsForTheCommit(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	// The tab's mode opens a transaction for a change.
	view := w.run(id, "ALTER TABLE dbo.Orders ADD Note int")
	if !view.Transaction.Open {
		t.Fatalf("no transaction: %+v", view)
	}
	w.run(id, "CREATE TABLE dbo.Lines (Id int)")
	w.wantChanges(t, "inside the transaction")
	if _, err := w.engine.EndTransaction(t.Context(), id, true); err != nil {
		t.Fatal(err)
	}
	w.wantChanges(t, "after the commit", "Sales.dbo.Orders", "Sales.dbo.Lines")

	// A rollback drops them.
	w.run(id, "DROP TABLE dbo.Orders")
	if _, err := w.engine.EndTransaction(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	w.until(id, "the rollback ends", func(view api.QueryView) bool { return !view.Transaction.Open })
	w.wantChanges(t, "after the rollback", "Sales.dbo.Orders", "Sales.dbo.Lines")

	// A COMMIT in the text tells of what the transaction held.
	w.run(id, "DROP TABLE dbo.Lines")
	w.run(id, "COMMIT")
	w.wantChanges(t, "after COMMIT in the text", "Sales.dbo.Orders", "Sales.dbo.Lines", "Sales.dbo.Lines")
}

// MySQL keeps a change of structure at once, also when the text then leaves a
// transaction open; Troth refuses one while a transaction is open already.
func TestMySQLStructureIsToldAtOnce(t *testing.T) {
	w := newWorld(t)
	w.kind = m.EngineMySQL
	id := w.open("sales")
	if _, err := w.engine.SetTransactionMode(t.Context(), id, api.KeepAtOnce); err != nil {
		t.Fatal(err)
	}
	view := w.run(id, "ALTER TABLE orders ADD note text;\nBEGIN;\nUPDATE orders SET a = 1;")
	wantState(t, view, api.RunDone)
	if !view.Transaction.Open {
		t.Fatalf("no transaction: %+v", view.Run)
	}
	w.wantChanges(t, "MySQL", "Sales..orders")
}

// A run whose end is not known tells of what it may have done.
func TestStructureAfterAnUnknownEnd(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	w.set(func() {
		w.before = func(ctx context.Context, text string) error {
			if strings.HasPrefix(text, "ALTER") {
				return &m.Error{Kind: m.ErrInterrupted, Message: "the connection was cut"}
			}
			return nil
		}
	})
	if view := w.run(id, "ALTER TABLE dbo.Orders ADD Note int"); view.Run.State != api.RunUnknown {
		t.Fatalf("state %s", view.Run.State)
	}
	w.wantChanges(t, "an unknown end", "Sales.dbo.Orders")
}
