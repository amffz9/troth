package sqlite

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"troth/internal/model"
)

func openSession(t *testing.T, c *conn, careful bool) model.QuerySession {
	t.Helper()
	session, err := c.OpenQuery(testContext(t), refOf(c), model.QueryOptions{Careful: careful})
	if err != nil {
		t.Fatalf("open query: %v", err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func run(t *testing.T, session model.QuerySession, text string, parameters ...model.QueryParameter) []string {
	t.Helper()
	r := &recorder{}
	if err := runWith(session, testContext(t), model.QueryBatch{Text: text, Parameters: parameters}, r); err != nil {
		t.Fatalf("run %q: %v", text, err)
	}
	return r.lines()
}

func wantLines(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// TestDriverInternals fails when a new version of modernc.org/sqlite no
// longer keeps its connection handle where query_handle.go reaches it.
func TestDriverInternals(t *testing.T) {
	db := openRaw(t, filepathFor(t, "pin.db"), "rwc")
	session, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	err = session.Raw(func(driverConn any) error {
		h, err := handleOf(driverConn)
		if err != nil {
			return err
		}
		if h.pointer() == 0 || h.inTransaction() {
			t.Fatalf("handle: %+v", h)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStatementsRunInOrder(t *testing.T) {
	c := openConn(t, newFile(t, "order.db"))
	session := openSession(t, c, false)
	wantLines(t, run(t, session, `CREATE TABLE q(a INTEGER, b TEXT);
CREATE TRIGGER tq AFTER INSERT ON q BEGIN
  UPDATE q SET b = 'x;y' WHERE a = new.a; -- a ; in a comment
END;
INSERT INTO q(a) VALUES (1), (2);
/* a comment; */ SELECT a, b FROM q ORDER BY a;
UPDATE q SET b = NULL WHERE a = 2;
WITH w AS (SELECT 1) DELETE FROM q WHERE a IN (SELECT * FROM w);
SELECT count(*) AS n FROM q`),
		"affected 2",
		"columns a INTEGER #, b TEXT",
		"row 1 | x;y",
		"row 2 | x;y",
		"affected 1",
		"affected 1",
		"columns n #",
		"row 1",
	)
}

type errorPosition struct {
	recorder
	failure model.QueryMessage
}

func (r *errorPosition) Message(msg model.QueryMessage) {
	if msg.Error {
		r.failure = msg
	}
	r.recorder.Message(msg)
}

func TestPartialDDLPosition(t *testing.T) {
	c := openConn(t, newFile(t, "partial.db", "CREATE TABLE t(a)"))
	session := openSession(t, c, false)
	const first = "ALTER TABLE t ADD COLUMN café TEXT;"
	r := &errorPosition{}
	if err := session.Run(testContext(t), first+" SELECT * FROM missing; DROP TABLE t;", r); err != nil {
		t.Fatal(err)
	}
	if r.failure.Line != 1 || r.failure.StatementStart != len(first)+1 {
		t.Fatalf("incorrect statement position: %+v", r.failure)
	}
	wantLines(t, run(t, session, "SELECT café FROM t"), "columns café TEXT")
}

func TestErrorInTheMiddleStopsTheBatch(t *testing.T) {
	c := openConn(t, newFile(t, "error.db", "CREATE TABLE t(a)"))
	session := openSession(t, c, false)
	got := run(t, session, "INSERT INTO t VALUES (1);\nSELECT nothere FROM t;\nINSERT INTO t VALUES (2)")
	if len(got) != 2 || got[0] != "affected 1" || !strings.HasPrefix(got[1], "error line 2: no such column: nothere") {
		t.Fatalf("lines: %v", got)
	}
	wantLines(t, run(t, session, "SELECT count(*) FROM t"), "columns count(*) #", "row 1")

	// An error while stepping, not while compiling.
	got = run(t, session, "SELECT 1;\n\nSELECT abs(-9223372036854775807 - 1);\nSELECT 2")
	if len(got) != 3 || got[1] != "row 1" || !strings.HasPrefix(got[2], "error line 3: integer overflow") {
		t.Fatalf("lines: %v", got)
	}
}

func TestValuesAreExactText(t *testing.T) {
	c := openConn(t, newFile(t, "values.db", "CREATE TABLE v(d DATETIME, n NUMERIC, b BLOB, x)",
		"INSERT INTO v VALUES ('2024-01-02 03:04:05', 2.0, X'00FF10', 9223372036854775807)"))
	session := openSession(t, c, false)
	wantLines(t, run(t, session, "SELECT d, n, b, x, NULL AS z, 0.1 AS r, 1e300 AS big, X'' AS e, 'a'||char(0)||'b' AS nul FROM v"),
		"columns d DATETIME #, n NUMERIC #, b BLOB, x #, z, r #, big #, e, nul",
		"row 2024-01-02 03:04:05 | 2 | 0x00FF10 | 9223372036854775807 | NULL | 0.1 | 1e+300 | 0x | a\x00b",
	)
	wantLines(t, run(t, session, "SELECT 2.5e0 * 2 AS f"), "columns f #", "row 5.0")
}

func TestParameters(t *testing.T) {
	c := openConn(t, newFile(t, "params.db", "CREATE TABLE p(a)"))
	session := openSession(t, c, false)
	wantLines(t, run(t, session, "SELECT :Id + 1 AS a, @Id AS b, $Name AS c, :Raw AS d, :Nothing AS e, :Exact AS f",
		model.QueryParameter{Name: "Id", Kind: model.ParamInteger, Text: "41"},
		model.QueryParameter{Name: "Name", Kind: model.ParamNText, Text: "Zoë"},
		model.QueryParameter{Name: "Raw", Kind: model.ParamBytes, Text: "00ff"},
		model.QueryParameter{Name: "Nothing", Kind: model.ParamNull},
		model.QueryParameter{Name: "Exact", Kind: model.ParamDecimal, Text: "12.50"},
	),
		"columns a #, b #, c, d, e, f",
		"row 42 | 41 | Zoë | 0x00FF | NULL | 12.50",
	)
	got := run(t, session, "SELECT 1;\nSELECT :Missing")
	if len(got) != 3 || !strings.HasPrefix(got[2], "error line 2: no value was given for the parameter :Missing") {
		t.Fatalf("lines: %v", got)
	}
	r := &recorder{}
	err := runWith(session, testContext(t), model.QueryBatch{Text: "SELECT :n", Parameters: []model.QueryParameter{{Name: "n", Kind: model.ParamInteger, Text: "x"}}}, r)
	wantKind(t, err, model.ErrOther)
}

func TestCancelALongStatement(t *testing.T) {
	c := openConn(t, newFile(t, "cancel.db", "CREATE TABLE t(a)"))
	session := openSession(t, c, false)
	for name, text := range map[string]string{
		"one long step": "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c) SELECT count(*) FROM c",
		"endless rows":  "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c) SELECT x FROM c",
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			started := time.Now()
			err := runWith(session, ctx, model.QueryBatch{Text: text}, &recorder{})
			if elapsed := time.Since(started); elapsed > 5*time.Second {
				t.Fatalf("the cancel took %v", elapsed)
			}
			wantKind(t, err, model.ErrDeadline)
			// The session goes on.
			wantLines(t, run(t, session, "SELECT 1 AS one"), "columns one #", "row 1")
		})
	}
}

func TestRowsAfterTheReceiverStops(t *testing.T) {
	c := openConn(t, newFile(t, "stop.db"))
	session := openSession(t, c, false)
	r := &recorder{stopAt: 2}
	if err := runWith(session, testContext(t), model.QueryBatch{Text: "SELECT value FROM generate_series(1, 5); SELECT 'next'"}, r); err != nil {
		if strings.Contains(err.Error(), "generate_series") {
			t.Skip("no generate_series in this build")
		}
		t.Fatal(err)
	}
	got := r.lines()
	if len(got) == 1 && strings.Contains(got[0], "generate_series") {
		r = &recorder{stopAt: 2}
		if err := runWith(session, testContext(t), model.QueryBatch{Text: "WITH RECURSIVE c(value) AS (SELECT 1 UNION ALL SELECT value + 1 FROM c WHERE value < 5) SELECT value FROM c; SELECT 'next'"}, r); err != nil {
			t.Fatal(err)
		}
		got = r.lines()
	}
	if len(got) != 5 || got[1] != "row 1" || got[2] != "row 2" || got[4] != "row next" {
		t.Fatalf("lines: %v", got)
	}
}

func TestTransactionState(t *testing.T) {
	path := newFile(t, "txn.db", "CREATE TABLE t(a)")
	c := openConn(t, path)
	session := openSession(t, c, false)
	place := func() model.QueryPlace {
		t.Helper()
		got, err := session.Place(testContext(t))
		if err != nil {
			t.Fatal(err)
		}
		if got.Stamp.Evidence.Name != "txn.db" || got.Stamp.Evidence.CreateDate == "" || got.Stamp.Principal == "" {
			t.Fatalf("stamp: %+v", got.Stamp)
		}
		return got
	}
	if got := place(); got.Transactions != 0 || got.CancelRollsBack {
		t.Fatalf("at the start: %+v", got)
	}
	run(t, session, "BEGIN; INSERT INTO t VALUES (1)")
	if got := place(); got.Transactions != 1 || !got.CancelRollsBack || got.OnlyRollback {
		t.Fatalf("in a transaction: %+v", got)
	}
	if err := session.Rollback(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if got := place(); got.Transactions != 0 {
		t.Fatalf("after rollback: %+v", got)
	}
	wantLines(t, run(t, session, "SELECT count(*) AS n FROM t"), "columns n #", "row 0")

	if err := session.Begin(testContext(t)); err != nil {
		t.Fatal(err)
	}
	run(t, session, "INSERT INTO t VALUES (2)")
	if err := session.Commit(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if err := session.Commit(testContext(t)); err != nil {
		t.Fatalf("a commit with nothing open: %v", err)
	}
	var n int
	if err := openRaw(t, path, "ro").QueryRow("SELECT count(*) FROM t").Scan(&n); err != nil || n != 1 {
		t.Fatalf("committed rows: %d %v", n, err)
	}
	if err := session.SetDatabase(testContext(t), "other"); err == nil {
		t.Fatal("SetDatabase moved a SQLite session")
	}

	// Closing the session rolls back what it holds.
	run(t, session, "BEGIN; INSERT INTO t VALUES (3)")
	session.Close()
	session.Close()
	if err := openRaw(t, path, "ro").QueryRow("SELECT count(*) FROM t").Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows after close: %d %v", n, err)
	}
	if _, err := session.Place(testContext(t)); err == nil {
		t.Fatal("a closed session answered")
	}
}

func TestCarefulSession(t *testing.T) {
	path := newFile(t, "careful.db", "CREATE TABLE t(a)", "INSERT INTO t VALUES (1)")
	c := openConn(t, path)
	session := openSession(t, c, true)
	wantLines(t, run(t, session, "SELECT a FROM t"), "columns a #", "row 1")

	other := filepath.Join(filepath.Dir(path), "other.db")
	for _, text := range []string{
		"INSERT INTO t VALUES (2)",
		"CREATE TABLE u(b)",
		"ATTACH '" + other + "' AS o",
		"ATTACH 'file:" + filepath.ToSlash(other) + "?mode=rwc' AS o",
		"PRAGMA query_only = 0",
	} {
		got := run(t, session, text)
		if len(got) != 1 || !strings.HasPrefix(got[0], "error") {
			t.Fatalf("%s: %v", text, got)
		}
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Fatalf("ATTACH made a file: %v", err)
	}
	var n int
	if err := openRaw(t, path, "ro").QueryRow("SELECT count(*) FROM t").Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows: %d %v", n, err)
	}
	// Temporary tables are the session's own, so they stay possible.
	wantLines(t, run(t, session, "PRAGMA query_only"), "columns query_only #", "row 1")
}

func TestWritableSessionAttaches(t *testing.T) {
	path := newFile(t, "main.db", "CREATE TABLE t(a)")
	other := newFile(t, "other.db", "CREATE TABLE o(b)")
	c := openConn(t, path)
	session := openSession(t, c, false)
	wantLines(t, run(t, session, "ATTACH '"+strings.ReplaceAll(other, "'", "''")+"' AS x; INSERT INTO x.o VALUES (5); SELECT b FROM x.o"),
		"affected 1", "columns b #", "row 5")
	// The catalog is the file alone.
	found := names(t, c)
	for _, object := range found.Objects {
		if object.Name == "o" {
			t.Fatalf("an attached file's table is in the catalog: %v", objectNames(found))
		}
	}
	// Foreign keys are on.
	wantLines(t, run(t, session, "PRAGMA foreign_keys"), "columns foreign_keys #", "row 1")
}

func TestCloseWhileRunning(t *testing.T) {
	c := openConn(t, newFile(t, "close.db"))
	session, err := c.OpenQuery(testContext(t), refOf(c), model.QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- runWith(session, context.Background(), model.QueryBatch{Text: "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c) SELECT count(*) FROM c"}, &recorder{})
	}()
	time.Sleep(100 * time.Millisecond)
	started := time.Now()
	go session.Close()
	session.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("the run ended without an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the run did not end after Close")
	}
	if time.Since(started) > 5*time.Second {
		t.Fatal("Close took too long")
	}
	// Closing the connection closes what is left.
	other, err := c.OpenQuery(testContext(t), refOf(c), model.QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if _, err := other.Place(testContext(t)); err == nil {
		t.Fatal("a session of a closed connection answered")
	}
	if _, err := c.OpenQuery(testContext(t), refOf(c), model.QueryOptions{}); err == nil {
		t.Fatal("a closed connection opened a session")
	}
}

func TestNoSessionHoldsTheFileAfterClose(t *testing.T) {
	path := newFile(t, "free.db", "CREATE TABLE t(a)")
	c := openConn(t, path)
	session := openSession(t, c, false)
	run(t, session, "SELECT * FROM t")
	session.Close()
	names(t, c)
	if err := os.Remove(path); err != nil {
		t.Fatalf("the file is still held: %v", err)
	}
}

var _ = sql.ErrNoRows

// A run that is told to stop just as it ends by itself must not let that stop
// reach the statement after it.
func TestAStopDoesNotReachTheNextStatement(t *testing.T) {
	c := openConn(t, newFile(t, "next.db", "CREATE TABLE t(a)"))
	session := openSession(t, c, false)
	const some = "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c LIMIT 30000) SELECT count(*) AS n FROM c"
	started := time.Now()
	wantLines(t, run(t, session, some), "columns n #", "row 30000")
	usual := time.Since(started)
	// The stop comes at every moment of the run in turn, also right at its end.
	const tries = 400
	for try := range tries {
		ctx, cancel := context.WithTimeout(context.Background(), usual*time.Duration(try)/tries*3/2)
		_ = runWith(session, ctx, model.QueryBatch{Text: some}, &recorder{})
		got := run(t, session, some)
		cancel()
		if len(got) != 2 || got[1] != "row 30000" {
			t.Fatalf("try %d: the statement after a stopped one gave %v", try, got)
		}
	}
}
