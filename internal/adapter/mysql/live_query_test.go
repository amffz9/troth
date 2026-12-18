package mysql

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// recorder keeps what a run handed over, in order, as words.
type recorder struct {
	mu     sync.Mutex
	events []string
	rows   [][]*string
}

func (r *recorder) add(event string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
}

func (r *recorder) Columns(columns []model.QueryColumn) {
	var names []string
	for _, c := range columns {
		names = append(names, c.Name+":"+c.Type)
	}
	r.add("columns " + strings.Join(names, ","))
}

func (r *recorder) Row(values []model.QueryValue) bool {
	var texts []string
	row := make([]*string, len(values))
	for i, v := range values {
		row[i] = v
		if v == nil {
			texts = append(texts, "NULL")
		} else {
			texts = append(texts, *v)
		}
	}
	r.mu.Lock()
	r.rows = append(r.rows, row)
	r.mu.Unlock()
	r.add("row " + strings.Join(texts, ","))
	return true
}

func (r *recorder) Affected(rows int64)  { r.add(fmt.Sprintf("affected %d", rows)) }
func (r *recorder) Database(name string) { r.add("database " + name) }
func (r *recorder) Message(m model.QueryMessage) {
	kind := "message"
	if m.Error {
		kind = "error"
	}
	r.add(fmt.Sprintf("%s %d line %d: %s", kind, m.Number, m.Line, m.Text))
}

func (r *recorder) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

func openQuery(t *testing.T, conn model.Conn, database string, careful bool) *querySession {
	t.Helper()
	session, err := conn.OpenQuery(withTimeout(t, 30*time.Second), dbRef(database), model.QueryOptions{Careful: careful})
	if err != nil {
		t.Fatalf("open query: %v", err)
	}
	t.Cleanup(func() { session.Close() })
	return session.(*querySession)
}

func run(t *testing.T, session *querySession, text string) []string {
	t.Helper()
	var r recorder
	if err := session.Run(withTimeout(t, time.Minute), text, &r); err != nil {
		t.Fatalf("run %q: %v", text, err)
	}
	return r.all()
}

func place(t *testing.T, session *querySession) model.QueryPlace {
	t.Helper()
	place, err := session.Place(withTimeout(t, 30*time.Second))
	if err != nil {
		t.Fatalf("place: %v", err)
	}
	return place
}

// literalType is the type of a small whole number literal.
func literalType(mariaDB bool) string {
	if mariaDB {
		return "int"
	}
	return "bigint"
}

func expectEvents(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("events\n got  %q\n want %q", got, want)
	}
}

// Several statements: each one's row count, result and warnings, in order;
// an error stops the rest and says so; lines are counted in the whole text.
func TestLiveQueryStatements(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database := newDB(t, container)
		conn := openRoot(t, container)
		session := openQuery(t, conn, database, false)
		divideType := "decimal(5,4)"
		expectEvents(t, run(t, session, "CREATE TABLE q (a int);\nINSERT INTO q VALUES (1), (2);\n-- a comment only\nSELECT a FROM q ORDER BY a;\nSELECT 1/0 AS d"), []string{
			"affected 0", "affected 2", "columns a:int", "row 1", "row 2", "columns d:" + divideType, "row NULL", "message 1365 line 5: Division by 0",
		})
		expectEvents(t, run(t, session, "SELECT 1 AS one;\n\nSELECT * FROM nope;\nSELECT 2"), []string{
			"columns one:" + literalType(mariaDB), "row 1",
			"error 1146 line 3: Table '" + database + ".nope' doesn't exist",
			"message 0 line 0: 1 statement was not sent after the error.",
		})
		// A procedure whose body holds ";" needs DELIMITER, as in the mysql client.
		expectEvents(t, run(t, session, "DELIMITER //\nCREATE PROCEDURE pp() BEGIN SELECT 1 AS x; SELECT 'a;b' AS y; END //\nDELIMITER ;\nCALL pp();"), []string{
			"affected 0", "columns x:" + literalType(mariaDB), "row 1", "columns y:varchar", "row a;b",
		})
		// Notes are given too.
		events := run(t, session, "CREATE TABLE IF NOT EXISTS q (a int)")
		if len(events) != 2 || events[0] != "affected 0" || !strings.HasPrefix(events[1], "message 1050 line 1: Note: ") {
			t.Errorf("note: %q", events)
		}
		// ROW_COUNT() still reads the statement before it.
		expectEvents(t, run(t, session, "UPDATE q SET a = a + 10;\nSELECT ROW_COUNT() AS n"), []string{"affected 2", "columns n:bigint", "row 2"})
	})
}

// Values come as the server writes them: compared with CAST(... AS CHAR) for
// numbers of every size, and written as hex for bytes.
func TestLiveQueryValues(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database := newDB(t, container)
		adminExec(t, admin(t, container, database),
			"CREATE TABLE v (id int AUTO_INCREMENT PRIMARY KEY, d double, f float, n decimal(30,10), z int(6) unsigned zerofill, bits bit(9), b varbinary(8), dt datetime(6), j json, s varchar(20))",
			"INSERT INTO v (d, f, n, z, bits, b, dt, j, s) VALUES (0.1+0.2, 1.1, 12345678901234567890.0123456789, 42, b'101000001', x'00ff10', '2026-01-02 03:04:05.123456', '{\"a\": [1, 2]}', 'tab\there')",
			"INSERT INTO v (d, f) VALUES (-0.0, -0.0), (1e15, 1e15), (1.5e-7, 1.5e-7), (123456789012345678, 3.4e38), (5e-324, 1e-30), (-2.5e-5, 16777217)",
		)
		for i := 0; i < 8; i++ {
			adminExec(t, admin(t, container, database), "INSERT INTO v (d, f) SELECT RAND() * POW(10, FLOOR(RAND() * 60) - 30), RAND() * POW(10, FLOOR(RAND() * 60) - 30) FROM v LIMIT 50")
		}
		conn := openRoot(t, container)
		session := openQuery(t, conn, database, false)
		var r recorder
		if err := session.Run(withTimeout(t, time.Minute), "SELECT d, CAST(d AS CHAR) AS dc, f, CAST(f AS CHAR) AS fc, n, z, bits, b, dt, j, s FROM v ORDER BY id", &r); err != nil {
			t.Fatal(err)
		}
		if len(r.rows) < 50 {
			t.Fatalf("only %d rows", len(r.rows))
		}
		text := func(v *string) string {
			if v == nil {
				return "NULL"
			}
			return *v
		}
		// The oracle is the server's own client, which prints what the server
		// sent. CAST(... AS CHAR) writes the same number, sometimes in another
		// notation, so it is compared by value.
		client := "mysql"
		if mariaDB {
			client = "mariadb"
		}
		printed, err := container.Exec(withTimeout(t, time.Minute), "sh", "-c",
			client+` -uroot -p"$MYSQL_ROOT_PASSWORD$MARIADB_ROOT_PASSWORD" -N -B -e 'SELECT d, f FROM `+"`"+database+"`"+`.v ORDER BY id' 2>/dev/null`)
		if err != nil {
			t.Fatalf("client: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(printed), "\n")
		if len(lines) != len(r.rows) {
			t.Fatalf("the client printed %d rows, the run gave %d", len(lines), len(r.rows))
		}
		for i, row := range r.rows {
			want := strings.ReplaceAll(lines[i], "\r", "")
			if got := text(row[0]) + "\t" + text(row[2]); got != want {
				t.Errorf("row %d: %q, the client printed %q", i, got, want)
			}
			for _, pair := range [][2]int{{0, 1}, {2, 3}} {
				a, errA := strconv.ParseFloat(text(row[pair[0]]), 64)
				b, errB := strconv.ParseFloat(text(row[pair[1]]), 64)
				if errA != nil || errB != nil || a != b {
					t.Errorf("row %d: %s is not %s", i, text(row[pair[0]]), text(row[pair[1]]))
				}
			}
		}
		first := r.rows[0]
		jsonText := `{"a": [1, 2]}`
		if mariaDB {
			jsonText = `{"a": [1, 2]}`
		}
		for i, want := range map[int]string{4: "12345678901234567890.0123456789", 5: "000042", 6: "0x0141", 7: "0x00FF10", 8: "2026-01-02 03:04:05.123456", 9: jsonText, 10: "tab\there"} {
			if text(first[i]) != want {
				t.Errorf("column %d: %q, want %q", i, text(first[i]), want)
			}
		}
		// Parameters are user variables, set with the driver's parameters.
		var p recorder
		err = session.RunWith(withTimeout(t, time.Minute), model.QueryBatch{Text: "SELECT @Id + 1 AS n, @Name AS s, @Nothing IS NULL AS none, HEX(@Bytes) AS h, @Price * 2 AS p", Parameters: []model.QueryParameter{
			{Name: "Id", Kind: model.ParamInteger, Text: "41"}, {Name: "Name", Kind: model.ParamNText, Text: "it's ü"},
			{Name: "Nothing", Kind: model.ParamNull}, {Name: "Bytes", Kind: model.ParamBytes, Text: "00ff"},
			{Name: "Price", Kind: model.ParamDecimal, Text: "1.25"},
		}}, &p)
		if err != nil || len(p.rows) != 1 || text(p.rows[0][0]) != "42" || text(p.rows[0][1]) != "it's ü" || text(p.rows[0][2]) != "1" || text(p.rows[0][3]) != "00FF" || text(p.rows[0][4]) != "2.5" {
			t.Errorf("parameters: %v %q", err, p.all())
		}
		// A text parameter compared with a column of the database's own
		// collation: with the driver's collation it would fail with 1267.
		var c recorder
		err = session.RunWith(withTimeout(t, time.Minute), model.QueryBatch{Text: "SELECT COUNT(*) FROM v WHERE s = @S OR s = @T", Parameters: []model.QueryParameter{
			{Name: "S", Kind: model.ParamText, Text: "tab\there"}, {Name: "T", Kind: model.ParamNText, Text: "ü"},
		}}, &c)
		if err != nil || len(c.rows) != 1 || text(c.rows[0][0]) != "1" || strings.Contains(strings.Join(c.all(), " "), "error") {
			t.Errorf("a text parameter against a column: %v %q", err, c.all())
		}
	})
}

// USE moves the session and says so; DDL commits an open transaction, which
// Place shows; Begin, Commit and Rollback work.
func TestLiveQueryPlace(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database, other := newDB(t, container), newDB(t, container)
		adminExec(t, admin(t, container, database), "CREATE TABLE q (a int)")
		conn := openRoot(t, container)
		session := openQuery(t, conn, database, false)
		at := place(t, session)
		if at.Stamp.Evidence.Name != database || at.Transactions != 0 || at.Stamp.Principal != "root@%" || at.Stamp.SessionID == 0 {
			t.Errorf("place at start %+v", at)
		}
		expectEvents(t, run(t, session, "USE `"+other+"`;\nSELECT DATABASE() AS d"), []string{"affected 0", "database " + other, "columns d:varchar", "row " + other})
		if at := place(t, session); at.Stamp.Evidence.Name != other {
			t.Errorf("place after USE %+v", at)
		}
		if err := session.SetDatabase(withTimeout(t, 30*time.Second), database); err != nil || place(t, session).Stamp.Evidence.Name != database {
			t.Errorf("set database: %v", err)
		}
		if err := session.Begin(withTimeout(t, 30*time.Second)); err != nil {
			t.Fatal(err)
		}
		run(t, session, "INSERT INTO q VALUES (1)")
		if at := place(t, session); at.Transactions != 1 {
			t.Errorf("transaction not seen: %+v", at)
		}
		run(t, session, "CREATE TABLE q2 (a int)") // commits the INSERT
		if at := place(t, session); at.Transactions != 0 {
			t.Errorf("implicit commit not seen: %+v", at)
		}
		if err := session.Rollback(withTimeout(t, 30*time.Second)); err != nil {
			t.Fatal(err)
		}
		expectEvents(t, run(t, session, "SELECT COUNT(*) AS n FROM q"), []string{"columns n:bigint", "row 1"})
		if err := session.Begin(withTimeout(t, 30*time.Second)); err != nil {
			t.Fatal(err)
		}
		run(t, session, "INSERT INTO q VALUES (2)")
		if err := session.Rollback(withTimeout(t, 30*time.Second)); err != nil {
			t.Fatal(err)
		}
		expectEvents(t, run(t, session, "SELECT COUNT(*) AS n FROM q"), []string{"columns n:bigint", "row 1"})
		if err := session.Begin(withTimeout(t, 30*time.Second)); err != nil {
			t.Fatal(err)
		}
		run(t, session, "INSERT INTO q VALUES (3)")
		if err := session.Commit(withTimeout(t, 30*time.Second)); err != nil {
			t.Fatal(err)
		}
		expectEvents(t, run(t, session, "SELECT COUNT(*) AS n FROM q"), []string{"columns n:bigint", "row 2"})
		// Dropping the database the session is in leaves it in none.
		expectEvents(t, run(t, session, "USE `"+other+"`; DROP DATABASE `"+other+"`"), []string{"affected 0", "database " + other, "affected 0", "database "})
		if at := place(t, session); at.Stamp.Evidence.Name != "" || at.Stamp.Evidence.GUID != nil {
			t.Errorf("place in no database %+v", at)
		}
	})
}

// A careful session's server refuses changes; its rights say what is left.
func TestLiveQueryCareful(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database := newDB(t, container)
		adminExec(t, admin(t, container, database), "CREATE TABLE q (a int)")
		conn := openRoot(t, container)
		careful := openQuery(t, conn, database, true)
		events := run(t, careful, "INSERT INTO q VALUES (1)")
		if len(events) == 0 || !strings.HasPrefix(events[0], "error 1792 line 1:") {
			t.Errorf("careful insert: %q", events)
		}
		events = run(t, careful, "CREATE TABLE q3 (a int)")
		if len(events) == 0 || !strings.HasPrefix(events[0], "error 1792 line 1:") {
			t.Errorf("careful create: %q", events)
		}
		// The careful session's own read-only transactions say nothing of what
		// the login could do: root's rights are listed there too (review B1).
		rights, err := careful.Rights(withTimeout(t, 30*time.Second))
		if err != nil || !slices.Contains(rights, "INSERT on every database") && !slices.Contains(rights, "ALL PRIVILEGES on every database") {
			t.Errorf("careful session's rights: %v %q", err, rights)
		}
		normal := openQuery(t, conn, database, false)
		rights, err = normal.Rights(withTimeout(t, 30*time.Second))
		if err != nil || !slices.Contains(rights, "INSERT on every database") && !slices.Contains(rights, "ALL PRIVILEGES on every database") {
			t.Errorf("root's rights: %v %v", err, rights)
		}
		user, password := newUser(t, container, "GRANT SELECT, INSERT ON `"+database+"`.q TO %s")
		restricted := openQuery(t, openAs(t, container, user, password, Options{}), database, false)
		rights, err = restricted.Rights(withTimeout(t, 30*time.Second))
		if err != nil || !slices.Equal(rights, []string{"INSERT on table q"}) {
			t.Errorf("restricted rights: %v %q", err, rights)
		}
	})
}

// Stopping: KILL QUERY ends the running statement and the rest is not sent;
// the session stays usable.
func TestLiveQueryCancel(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database := newDB(t, container)
		adminExec(t, admin(t, container, database), "CREATE TABLE q (a int)", "INSERT INTO q VALUES (1), (2), (3)")
		conn := openRoot(t, container)
		session := openQuery(t, conn, database, false)
		for _, text := range []string{"SELECT SLEEP(10) FROM q; SELECT 2", "DO SLEEP(10); SELECT 2"} {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(time.Second, cancel)
			var r recorder
			started := time.Now()
			err := session.Run(ctx, text, &r)
			took := time.Since(started)
			if err == nil || kindOf(err) == model.ErrInterrupted || took > 8*time.Second {
				t.Errorf("%q: stopped after %v with %v; %q", text, took, err, r.all())
			}
			if events := r.all(); len(events) == 0 || !strings.Contains(events[len(events)-1], "1 statement was not sent") {
				t.Errorf("%q: %q", text, events)
			}
			expectEvents(t, run(t, session, "SELECT 3 AS x"), []string{"columns x:" + literalType(mariaDB), "row 3"})
		}
	})
}
