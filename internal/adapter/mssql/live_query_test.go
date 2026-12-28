package mssql

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// answer records what a batch said, one line for each thing, in order.
type answer struct {
	mu       sync.Mutex
	lines    []string
	rowLimit int // more rows than this are not wanted; 0 is no limit
}

func (a *answer) add(format string, args ...any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.lines = append(a.lines, fmt.Sprintf(format, args...))
}

func (a *answer) Columns(columns []model.QueryColumn) {
	var names []string
	for _, column := range columns {
		names = append(names, column.Name+" "+column.Type)
	}
	a.add("columns %s", strings.Join(names, ", "))
}

func (a *answer) Row(values []model.QueryValue) bool {
	var texts []string
	for _, value := range values {
		if value == nil {
			texts = append(texts, "NULL")
		} else {
			texts = append(texts, "<"+*value+">")
		}
	}
	a.add("row %s", strings.Join(texts, " "))
	rows := 0
	for _, line := range a.all() {
		if strings.HasPrefix(line, "row ") {
			rows++
		}
	}
	return a.rowLimit == 0 || rows < a.rowLimit
}

func (a *answer) Affected(rows int64)  { a.add("affected %d", rows) }
func (a *answer) Database(name string) { a.add("database %s", name) }
func (a *answer) Message(message model.QueryMessage) {
	kind := "notice"
	if message.Error {
		kind = "error"
	}
	a.add("%s %d line %d %s", kind, message.Number, message.Line, message.Procedure)
}

func (a *answer) all() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.lines)
}

// databaseWith makes a database and runs statements in it.
func databaseWith(t *testing.T, container *testkit.Container, statements ...string) string {
	t.Helper()
	name := newDB(t, container, "")
	adminExec(t, admin(t, container, name), statements...)
	return name
}

func openQuery(t *testing.T, container *testkit.Container, database string) model.QuerySession {
	t.Helper()
	return openQueryOn(t, openSA(t, container), database)
}

func openQueryOn(t *testing.T, conn model.Conn, database string) model.QuerySession {
	t.Helper()
	session, err := conn.OpenQuery(withTimeout(t, 30*time.Second), dbRef(database), model.QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func runBatch(t *testing.T, session model.QuerySession, batch string) []string {
	t.Helper()
	heard := &answer{}
	if err := session.Run(withTimeout(t, time.Minute), batch, heard); err != nil {
		t.Fatalf("%s: %v", batch, err)
	}
	return heard.all()
}

func placeOf(t *testing.T, session model.QuerySession) model.QueryPlace {
	t.Helper()
	place, err := session.Place(withTimeout(t, 30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	return place
}

func wantLines(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
}

// Everything the server says arrives in order: results without rows and
// without names, NULL and empty text, counts, notices, errors after rows, and
// what follows them.
func TestQueryAnswers(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		name := newDB(t, container, "")
		session := openQuery(t, container, name)

		wantLines(t, runBatch(t, session, `CREATE TABLE dbo.T (Id int, Note nvarchar(20));
INSERT dbo.T VALUES (1, N''), (2, NULL), (3, N'NULL');
SELECT Id, Note FROM dbo.T ORDER BY Id;
SELECT Id FROM dbo.T WHERE 1 = 0;
SELECT 7, 8 AS x;`),
			"affected 3",
			"columns Id int, Note nvarchar(20)", "row <1> <>", "row <2> NULL", "row <3> <NULL>",
			"columns Id int",
			"columns  int, x int", "row <7> <8>")

		wantLines(t, runBatch(t, session, `PRINT 'hello';
SELECT 1 AS a;
SELECT 1 / 0 AS b;
SELECT 2 AS c;
RAISERROR('mine', 16, 1);`),
			"notice 0 line 1 ", "columns a int", "row <1>", "columns b int", "error 8134 line 3 ", "columns c int", "row <2>", "error 50000 line 5 ")

		runBatch(t, session, "CREATE PROCEDURE dbo.Fails AS\n\nSELECT 1 / 0 AS x;")
		wantLines(t, runBatch(t, session, "\nEXEC dbo.Fails;"), "columns x int", "error 8134 line 3 dbo.Fails")
		wantLines(t, runBatch(t, session, "SELECT * FROM dbo.Missing;"), "error 208 line 1 ")
		wantLines(t, runBatch(t, session, "SELECT FROM 1;"), "error 156 line 1 ")
		if place := placeOf(t, session); place.Stamp.Evidence.Name != name || place.Transactions != 0 {
			t.Errorf("place: %+v", place)
		}
	})
}

// Every digit, every fraction and every byte is kept.
func TestQueryValues(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		session := openQuery(t, container, "master")
		cases := []struct{ expression, columnType, want string }{
			{"CAST(9223372036854775807 AS bigint)", "bigint", "9223372036854775807"},
			{"CAST(12345678901234567890.123456789012345678 AS decimal(38,18))", "decimal(38,18)", "12345678901234567890.123456789012345678"},
			{"CAST(-0.10 AS decimal(5,2))", "decimal(5,2)", "-0.10"},
			{"CAST(922337203685477.5807 AS money)", "money", "922337203685477.5807"},
			{"CAST(0.1 AS float)", "float", "0.1"},
			{"CAST(0.1 AS real)", "real", "0.1"},
			{"CAST(1 AS bit)", "bit", "1"},
			{"CAST('2026-12-16 23:59:59.997' AS datetime)", "datetime", "2026-12-16 23:59:59.997"},
			{"CAST('2026-12-16 23:59:00' AS smalldatetime)", "smalldatetime", "2026-12-16 23:59:00"},
			{"CAST('0001-01-01 00:00:00.1234567' AS datetime2)", "datetime2", "0001-01-01 00:00:00.1234567"},
			{"CAST('2026-12-16 01:02:03.5 +05:30' AS datetimeoffset)", "datetimeoffset", "2026-12-16 01:02:03.5 +05:30"},
			{"CAST('9999-12-31' AS date)", "date", "9999-12-31"},
			{"CAST('23:59:59.9999999' AS time)", "time", "23:59:59.9999999"},
			{"CAST('01234567-89AB-CDEF-0123-456789ABCDEF' AS uniqueidentifier)", "uniqueidentifier", "01234567-89AB-CDEF-0123-456789ABCDEF"},
			{"0x00FF", "varbinary(2)", "0x00FF"},
			{"CAST(0x01 AS varbinary(max))", "varbinary(max)", "0x01"},
			{"N'Öl 😀'", "nvarchar(5)", "Öl 😀"},
			{"CAST('a' AS char(3))", "char(3)", "a  "},
			{"CAST(N'x' AS nvarchar(max))", "nvarchar(max)", "x"},
			{"CAST('<a/>' AS xml)", "xml", "<a/>"},
			{"CAST(5 AS sql_variant)", "sql_variant", "5"},
		}
		for _, c := range cases {
			got := runBatch(t, session, "SELECT "+c.expression+" AS v;")
			wantLines(t, got, "columns v "+c.columnType, "row <"+c.want+">")
		}
		// A type of its own is shown as the bytes it is sent as.
		got := runBatch(t, session, "SELECT CAST('/1/' AS hierarchyid) AS v;")
		if len(got) != 2 || got[1] != "row <0x58>" {
			t.Errorf("hierarchyid: %q", got)
		}
	})
}

// A cancel ends the statement on the server, and the session can be used again.
// The open transaction survives it.
func TestQueryCancel(t *testing.T) {
	container := sharedServer(t, "2022")
	name := databaseWith(t, container, "CREATE TABLE dbo.T (Id int); INSERT dbo.T VALUES (1);")
	session := openQuery(t, container, name)
	if err := session.Begin(withTimeout(t, 30*time.Second)); err != nil {
		t.Fatal(err)
	}
	wantLines(t, runBatch(t, session, "UPDATE dbo.T SET Id = 2;"), "affected 1")

	for _, batch := range []string{
		"WAITFOR DELAY '00:01:00';",
		"SELECT 1 AS a; WAITFOR DELAY '00:01:00';",
		"SELECT a.object_id FROM sys.all_columns a CROSS JOIN sys.all_columns b CROSS JOIN sys.all_columns c;",
	} {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(500*time.Millisecond, cancel)
		started := time.Now()
		err := session.Run(ctx, batch, &answer{rowLimit: 5})
		if err == nil {
			t.Errorf("%s: ended without an error", batch)
		}
		place := placeOf(t, session) // a session that answers has stopped the batch
		if took := time.Since(started); took > 5*time.Second {
			t.Errorf("%s: the cancel took %v", batch, took)
		}
		if place.Transactions != 1 {
			t.Errorf("%s: %d open transactions after the cancel", batch, place.Transactions)
		}
	}
	if err := session.Rollback(withTimeout(t, 30*time.Second)); err != nil {
		t.Fatal(err)
	}
	wantLines(t, runBatch(t, session, "SELECT Id FROM dbo.T;"), "columns Id int", "row <1>")
}

// Closing a session under a running batch ends both at once, and the server
// undoes what was open.
func TestQueryClosedWhileRunning(t *testing.T) {
	container := sharedServer(t, "2022")
	name := databaseWith(t, container, "CREATE TABLE dbo.T (Id int); INSERT dbo.T VALUES (1);")
	for closing, end := range map[string]func(model.Conn, model.QuerySession){
		"the session":    func(_ model.Conn, session model.QuerySession) { session.Close() },
		"the connection": func(conn model.Conn, _ model.QuerySession) { conn.Close() },
	} {
		conn := openSA(t, container)
		session, err := conn.OpenQuery(withTimeout(t, 30*time.Second), dbRef(name), model.QueryOptions{})
		if err != nil {
			t.Fatal(err)
		}
		ended := make(chan error, 1)
		go func() {
			ended <- session.Run(t.Context(), "BEGIN TRAN; UPDATE dbo.T SET Id = 2; WAITFOR DELAY '00:01:00';", &answer{})
		}()
		waitUntilRunning(t, container, name)
		end(conn, session)
		select {
		case err := <-ended:
			var lost *model.Error
			if !errors.As(err, &lost) || lost.Kind != model.ErrInterrupted {
				t.Errorf("closing %s: %v", closing, err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("closing %s: the batch went on", closing)
		}
		other := openQuery(t, container, name)
		wantLines(t, runBatch(t, other, "SET LOCK_TIMEOUT 10000; SELECT Id FROM dbo.T;"), "columns Id int", "row <1>")
	}
}

// waitUntilRunning waits until a query session has a batch running in database.
func waitUntilRunning(t *testing.T, container *testkit.Container, database string) {
	t.Helper()
	pool := admin(t, container, "master")
	for range 100 {
		var running int
		if err := pool.QueryRow(`SELECT COUNT(*) FROM sys.dm_exec_requests AS r JOIN sys.dm_exec_sessions AS s ON s.session_id = r.session_id
WHERE s.program_name = N'troth' AND r.wait_type = N'WAITFOR' AND r.database_id = DB_ID(@p1)`, database).Scan(&running); err != nil {
			t.Fatal(err)
		}
		if running == 1 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the batch did not begin")
}

// The session keeps its database, its temporary tables and its transaction
// from one batch to the next, and tells what it holds.
func TestQuerySessionHolds(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		name, other := databaseWith(t, container, "CREATE TABLE dbo.T (Id int CHECK (Id < 5));"), newDB(t, container, "")
		session := openQuery(t, container, name)
		wantLines(t, runBatch(t, session, "SELECT 1 AS a INTO #kept; USE ["+other+"]; SELECT DB_NAME() AS n;"),
			"affected 1", "database "+other, "columns n nvarchar(128)", "row <"+other+">")
		wantLines(t, runBatch(t, session, "SELECT a FROM #kept;"), "columns a int", "row <1>")
		if place := placeOf(t, session); place.Stamp.Evidence.Name != other {
			t.Errorf("the session is in %s", place.Stamp.Evidence.Name)
		}
		if err := session.SetDatabase(withTimeout(t, 30*time.Second), name); err != nil {
			t.Fatal(err)
		}

		runBatch(t, session, "BEGIN TRAN; BEGIN TRAN; INSERT dbo.T VALUES (1);")
		if place := placeOf(t, session); place.Transactions != 2 || place.OnlyRollback {
			t.Errorf("two open: %+v", place)
		}
		if err := session.Commit(withTimeout(t, 30*time.Second)); err != nil {
			t.Fatal(err)
		}
		runBatch(t, session, "SET XACT_ABORT ON; BEGIN TRAN; BEGIN TRY INSERT dbo.T VALUES (9) END TRY BEGIN CATCH PRINT 'caught' END CATCH; SET XACT_ABORT OFF;")
		if place := placeOf(t, session); place.Transactions != 0 && !place.OnlyRollback {
			t.Errorf("after a failed insert: %+v", place)
		}
		if err := session.Rollback(withTimeout(t, 30*time.Second)); err != nil {
			t.Fatal(err)
		}
		runBatch(t, session, "SET IMPLICIT_TRANSACTIONS, XACT_ABORT ON;")
		if place := placeOf(t, session); place.Transactions != 0 || !place.CancelRollsBack {
			t.Errorf("with both settings on: %+v", place)
		}
		runBatch(t, session, "SET IMPLICIT_TRANSACTIONS, XACT_ABORT OFF;")
		if place := placeOf(t, session); place.CancelRollsBack {
			t.Errorf("with both settings off: %+v", place)
		}
		wantLines(t, runBatch(t, session, "SELECT Id FROM dbo.T;"), "columns Id int", "row <1>")

		runBatch(t, session, "SET NOEXEC ON;")
		if _, err := session.Place(withTimeout(t, 30*time.Second)); err == nil {
			t.Error("a session that runs nothing still told its place")
		}
	})
}

// What a login may do is found out wherever it was granted.
func TestQueryRights(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		name := databaseWith(t, container, "CREATE TABLE dbo.T (Id int);", "CREATE SCHEMA sales;",
			"CREATE PROCEDURE dbo.P AS DELETE dbo.T;", "CREATE FUNCTION dbo.F() RETURNS int AS BEGIN RETURN 1 END;", "CREATE SEQUENCE dbo.S AS int;")
		cases := []struct {
			grants    string
			mayChange bool
		}{
			{"ALTER ROLE db_datareader ADD MEMBER $U", false},
			{"GRANT SELECT ON dbo.T TO $U; GRANT EXECUTE ON dbo.F TO $U; GRANT VIEW DEFINITION TO $U; GRANT SHOWPLAN TO $U", false},
			{"ALTER ROLE db_datawriter ADD MEMBER $U", true},
			{"GRANT UPDATE ON dbo.T TO $U", true},
			{"GRANT UPDATE ON dbo.T (Id) TO $U", true},
			{"GRANT UPDATE ON dbo.S TO $U", true},
			{"GRANT EXECUTE ON dbo.P TO $U", true},
			{"GRANT INSERT ON SCHEMA::sales TO $U", true},
			{"ALTER ROLE db_ddladmin ADD MEMBER $U", true},
		}
		for _, c := range cases {
			user, password := login(t, container, name, c.grants)
			rights, err := openQueryOn(t, openAs(t, container, user, password, Options{}), name).Rights(withTimeout(t, 30*time.Second))
			if err != nil {
				t.Errorf("%s: %v", c.grants, err)
			}
			if (len(rights) > 0) != c.mayChange {
				t.Errorf("%s: rights %q", c.grants, rights)
			}
		}
		rights, err := openQuery(t, container, name).Rights(withTimeout(t, 30*time.Second))
		if err != nil || len(rights) == 0 {
			t.Errorf("sa: %q, %v", rights, err)
		}
	})
}

// runWith runs a batch with parameters.
func runWith(t *testing.T, session model.QuerySession, batch string, parameters ...model.QueryParameter) []string {
	t.Helper()
	heard := &answer{}
	runner, ok := session.(model.ParameterRunner)
	if !ok {
		t.Fatal("the session cannot send parameters")
	}
	if err := runner.RunWith(withTimeout(t, time.Minute), model.QueryBatch{Text: batch, Parameters: parameters}, heard); err != nil {
		t.Fatalf("%s: %v", batch, err)
	}
	return heard.all()
}

// Parameters arrive as values of their own kind, never as part of the text,
// and the server's line numbers still fit the batch.
func TestQueryParameters(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		name := databaseWith(t, container, "CREATE TABLE dbo.T (Code varchar(10) PRIMARY KEY, Note nvarchar(20));", "INSERT dbo.T VALUES ('a''b', N'Öl');")
		session := openQuery(t, container, name)
		wantLines(t, runWith(t, session, "SELECT @i AS i, @d AS d, @f AS f, @t AS t, @n AS n, @b AS b, @z AS z, SQL_VARIANT_PROPERTY(@t, 'BaseType') AS kind;",
			model.QueryParameter{Name: "i", Kind: model.ParamInteger, Text: "-42"},
			model.QueryParameter{Name: "d", Kind: model.ParamDecimal, Text: "12345678901234567890.123456789"},
			model.QueryParameter{Name: "f", Kind: model.ParamFloat, Text: "2.5e3"},
			model.QueryParameter{Name: "t", Kind: model.ParamText, Text: "it's; DROP TABLE dbo.T --"},
			model.QueryParameter{Name: "n", Kind: model.ParamNText, Text: "Öl 😀"},
			model.QueryParameter{Name: "b", Kind: model.ParamBytes, Text: "0A0B"},
			model.QueryParameter{Name: "z", Kind: model.ParamNull}),
			"columns i bigint, d nvarchar(30), f float, t varchar(25), n nvarchar(5), b varbinary(2), z nvarchar(1), kind sql_variant",
			"row <-42> <12345678901234567890.123456789> <2500> <it's; DROP TABLE dbo.T --> <Öl 😀> <0x0A0B> NULL <varchar>")
		wantLines(t, runWith(t, session, "SELECT Note FROM dbo.T WHERE Code = @code;\nSELECT 1 / 0 AS x;",
			model.QueryParameter{Name: "code", Kind: model.ParamText, Text: "a'b"}),
			"columns Note nvarchar(20)", "row <Öl>", "columns x int", "error 8134 line 2 ")
		wantLines(t, runBatch(t, session, "SELECT COUNT(*) AS n FROM dbo.T;"), "columns n int", "row <1>")
	})
}

// A name without its schema means what the server makes of it in this
// session: the table in dbo, or the one in the default schema of the user the
// session acts as. TableNamed gives the id that the names read have for it.
func TestTableNamedFollowsTheSession(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		database := databaseWith(t, container,
			"CREATE SCHEMA shadow",
			"CREATE TABLE dbo.Customers (Id int NOT NULL PRIMARY KEY)",
			"CREATE TABLE shadow.Customers (Id int NOT NULL PRIMARY KEY)",
			"CREATE TABLE dbo.[It's [odd]]] (Id int NOT NULL)",
			"CREATE USER shadow_user WITHOUT LOGIN WITH DEFAULT_SCHEMA = shadow",
			"GRANT SELECT ON SCHEMA::shadow TO shadow_user")
		listing, _ := readNames(t, openSA(t, container), database)
		session := openQuery(t, container, database)
		asker, ok := session.(model.NameAsker)
		if !ok {
			t.Fatal("the session cannot be asked what a name means")
		}
		means := func(name string) string {
			t.Helper()
			id, err := asker.TableNamed(withTimeout(t, 30*time.Second), name)
			if err != nil {
				t.Fatal(err)
			}
			return id
		}

		inDbo := mustFind(t, listing, "dbo", "Customers", model.ClassTable).Key.ID
		inShadow := mustFind(t, listing, "shadow", "Customers", model.ClassTable).Key.ID
		if got := means("Customers"); got != inDbo {
			t.Errorf("Customers means %s, want dbo.Customers %s", got, inDbo)
		}
		if got := means("It's [odd]"); got != mustFind(t, listing, "dbo", "It's [odd]", model.ClassTable).Key.ID {
			t.Errorf("a name with a quote and brackets means %q", got)
		}
		if got := means("Nowhere"); got != "" {
			t.Errorf("a name that means nothing: %q", got)
		}

		runBatch(t, session, "EXECUTE AS USER = 'shadow_user'")
		if got := means("Customers"); got != inShadow {
			t.Errorf("acting as shadow_user, Customers means %s, want shadow.Customers %s", got, inShadow)
		}
	})
}
