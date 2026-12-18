package postgres

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/model"
)

// heard records what a query session handed over, one line each.
type heard struct {
	mu    sync.Mutex
	lines []string
}

func (h *heard) add(line string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines = append(h.lines, line)
}

func (h *heard) Columns(columns []model.QueryColumn) {
	var parts []string
	for _, column := range columns {
		part := column.Name + ":" + column.Type
		if column.Numeric {
			part += "#"
		}
		parts = append(parts, part)
	}
	h.add("columns " + strings.Join(parts, ","))
}

func (h *heard) Row(values []model.QueryValue) bool {
	var parts []string
	for _, value := range values {
		if value == nil {
			parts = append(parts, "NULL")
		} else {
			parts = append(parts, *value)
		}
	}
	h.add("row " + strings.Join(parts, "|"))
	return true
}

func (h *heard) Affected(rows int64)  { h.add(fmt.Sprintf("affected %d", rows)) }
func (h *heard) Database(name string) { h.add("database " + name) }
func (h *heard) Message(message model.QueryMessage) {
	kind := "message"
	if message.Error {
		kind = "error"
	}
	h.add(fmt.Sprintf("%s line %d proc %q: %s", kind, message.Line, message.Procedure, message.Text))
}

func (h *heard) has(prefix string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, line := range h.lines {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

func (h *heard) all() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.lines...)
}

func openQuery(t *testing.T, conn model.Conn, database string, options model.QueryOptions) model.QuerySession {
	t.Helper()
	session, err := conn.OpenQuery(withTimeout(t, time.Minute), dbRef(database), options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func run(t *testing.T, session model.QuerySession, text string) *heard {
	t.Helper()
	h := &heard{}
	if err := session.Run(withTimeout(t, time.Minute), text, h); err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return h
}

func place(t *testing.T, session model.QuerySession) model.QueryPlace {
	t.Helper()
	where, err := session.Place(withTimeout(t, time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	return where
}

func TestLiveQueryStatements(t *testing.T) {
	forVersions(t, func(t *testing.T, server *liveServer) {
		database := newDB(t, server)
		execAll(t, admin(t, server, database), `CREATE TYPE mood AS ENUM ('sad', 'happy')`)
		conn := openAs(t, server, "", "", Options{})
		session := openQuery(t, conn, database, model.QueryOptions{})

		h := run(t, session, "SELECT 1 AS a, 'x'::varchar(5) AS b, NULL::numeric(6,2) AS c;\n"+
			"CREATE TEMP TABLE x (i integer, m mood);\n"+
			"INSERT INTO x VALUES (1, 'sad'), (2, 'happy');\n"+
			"UPDATE x SET i = i + 10;\n"+
			"SELECT i, m FROM x ORDER BY i;\n"+
			"SELECT 1 WHERE false;")
		want := []string{
			"columns a:integer#,b:character varying(5),c:numeric(6,2)#",
			"row 1|x|NULL",
			"affected 2",
			"affected 2",
			"columns i:integer#,m:public.mood",
			"row 11|sad",
			"row 12|happy",
			"columns ?column?:integer#",
		}
		if got := h.all(); !reflect.DeepEqual(got, want) {
			t.Errorf("heard\n%q\nwant\n%q", got, want)
		}

		// An error in the middle stops the batch, with the line it is on.
		h = run(t, session, "SELECT 1 AS first;\nSELECT 1/0;\nSELECT 3 AS never;")
		if got := h.all(); len(got) != 3 || !strings.HasPrefix(got[2], `error line 2 proc "": division by zero`) || h.has("columns never") {
			t.Errorf("error in the middle: %q", got)
		}
		h = run(t, session, "SELECT 1;\n\nSELEC 2;")
		if !h.has(`error line 3 proc "": syntax error`) {
			t.Errorf("syntax error: %q", h.all())
		}
		h = run(t, session, "SELECT no_such_column\nFROM pg_class;")
		if !h.has(`error line 1 proc "": column "no_such_column" does not exist`) {
			t.Errorf("unknown column: %q", h.all())
		}
		h = run(t, session, "CREATE FUNCTION pg_temp.fails(n integer) RETURNS integer LANGUAGE plpgsql AS $$\nBEGIN\n  RETURN n / 0;\nEND $$;\nSELECT pg_temp.fails(1);")
		if got := h.all(); len(got) != 2 || !strings.HasPrefix(got[1], "error line 3 proc \"pg_temp_") || !strings.Contains(got[1], ".fails(integer)\": division by zero") {
			t.Errorf("error in a function: %q", h.all())
		}
		h = run(t, session, "DO $$BEGIN RAISE NOTICE 'hello %', 42; RAISE WARNING 'careful'; END$$;")
		if !h.has(`message line 1 proc "inline_code_block": hello 42`) || !h.has(`message line 1 proc "inline_code_block": WARNING: careful`) {
			t.Errorf("notices: %q", h.all())
		}

		// COPY to the client is read as rows; COPY from the client is refused
		// without waiting for data.
		h = run(t, session, "COPY (SELECT 1 AS a, 'b' AS b) TO STDOUT;")
		if got := h.all(); len(got) != 2 || got[1] != "row 1\tb" {
			t.Errorf("copy out: %q", got)
		}
		h = run(t, session, "COPY x FROM STDIN;")
		if !h.has("error") {
			t.Errorf("copy in: %q", h.all())
		}

		// The session cannot move to another database.
		if err := session.SetDatabase(withTimeout(t, time.Minute), "postgres"); err == nil {
			t.Error("SetDatabase succeeded")
		}

		// Its stamp is the database's.
		stamp, err := conn.Probe(withTimeout(t, time.Minute), dbRef(database))
		if err != nil {
			t.Fatal(err)
		}
		if where := place(t, session); *where.Stamp.Evidence.GUID != *stamp.Evidence.GUID || where.Stamp.Evidence.ServerName != stamp.Evidence.ServerName ||
			where.Stamp.Principal != "postgres" || where.Transactions != 0 {
			t.Errorf("place %+v, probe %+v", where, stamp)
		}

		// A SET ROLE shows in the principal.
		run(t, session, "SET ROLE pg_monitor")
		if where := place(t, session); where.Stamp.Principal != "pg_monitor" {
			t.Errorf("after SET ROLE the principal is %q", where.Stamp.Principal)
		}
		run(t, session, "RESET ROLE")

		// A changed client encoding is set back.
		h = run(t, session, "SET client_encoding = 'LATIN1'; SELECT 'é' AS e;")
		if !h.has("message line 0 proc \"\": Troth set client_encoding back to UTF8") {
			t.Errorf("encoding: %q", h.all())
		}
		if h := run(t, session, "SELECT 'é' AS e"); !h.has("row é") {
			t.Errorf("after the encoding was set back: %q", h.all())
		}
	})
}

func TestLiveQueryTransactions(t *testing.T) {
	forVersions(t, func(t *testing.T, server *liveServer) {
		database := newDB(t, server)
		execAll(t, admin(t, server, database), `CREATE TABLE kept (i integer)`)
		conn := openAs(t, server, "", "", Options{})
		session := openQuery(t, conn, database, model.QueryOptions{})
		ctx := withTimeout(t, time.Minute)

		if err := session.Begin(ctx); err != nil {
			t.Fatal(err)
		}
		if where := place(t, session); where.Transactions != 1 || where.OnlyRollback || !where.CancelRollsBack {
			t.Errorf("in a transaction: %+v", where)
		}
		run(t, session, "INSERT INTO kept VALUES (1)")
		if err := session.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		if h := run(t, session, "SELECT count(*) FROM kept"); !h.has("row 0") {
			t.Errorf("rolled back: %q", h.all())
		}

		if err := session.Begin(ctx); err != nil {
			t.Fatal(err)
		}
		run(t, session, "INSERT INTO kept VALUES (2)")
		run(t, session, "SELECT 1/0")
		where := place(t, session)
		if where.Transactions != 1 || !where.OnlyRollback || where.Stamp.Evidence.Name != database {
			t.Errorf("failed transaction: %+v", where)
		}
		if _, err := session.Rights(ctx); err == nil {
			t.Error("rights were read in a failed transaction")
		}
		if err := session.Commit(ctx); err == nil {
			t.Error("a failed transaction was committed")
		}
		if where := place(t, session); where.Transactions != 0 || where.OnlyRollback {
			t.Errorf("after the commit: %+v", where)
		}
		if h := run(t, session, "SELECT count(*) FROM kept"); !h.has("row 0") {
			t.Errorf("the failed transaction kept rows: %q", h.all())
		}

		if err := session.Begin(ctx); err != nil {
			t.Fatal(err)
		}
		run(t, session, "INSERT INTO kept VALUES (3)")
		if err := session.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if h := run(t, session, "SELECT count(*) FROM kept"); !h.has("row 1") {
			t.Errorf("committed: %q", h.all())
		}
		if rights, err := session.Rights(ctx); err != nil || len(rights) != 1 || !strings.HasPrefix(rights[0], "is a superuser") {
			t.Errorf("superuser rights %q %v", rights, err)
		}
	})
}

// Cancel: the statement is stopped by a cancel request, the receiver hears
// the server's error, and the session stays usable.
func TestLiveQueryCancel(t *testing.T) {
	forVersions(t, func(t *testing.T, server *liveServer) {
		database := newDB(t, server)
		conn := openAs(t, server, "", "", Options{})
		session := openQuery(t, conn, database, model.QueryOptions{})
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		h := &heard{}
		started := time.Now()
		err := session.Run(ctx, "SELECT 1 AS before;\nSELECT pg_sleep(60);", h)
		if errorKind(err) != model.ErrDeadline || time.Since(started) > 10*time.Second {
			t.Fatalf("after %v: %v", time.Since(started), err)
		}
		if !h.has(`error line 2 proc "": canceling statement due to user request`) {
			t.Errorf("heard %q", h.all())
		}
		if h := run(t, session, "SELECT 2 AS after"); !h.has("row 2") {
			t.Errorf("after the cancel: %q", h.all())
		}

		// Inside a transaction the cancel leaves it failed.
		if err := session.Begin(withTimeout(t, time.Minute)); err != nil {
			t.Fatal(err)
		}
		ctx, cancel = context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		session.Run(ctx, "SELECT pg_sleep(60)", &heard{})
		if where := place(t, session); !where.OnlyRollback {
			t.Errorf("after a cancel in a transaction: %+v", where)
		}
		if err := session.Rollback(withTimeout(t, time.Minute)); err != nil {
			t.Fatal(err)
		}

		// Close under a running statement ends it at once.
		done := make(chan error, 1)
		go func() { done <- session.Run(context.Background(), "SELECT pg_sleep(60)", &heard{}) }()
		time.Sleep(300 * time.Millisecond)
		session.Close()
		select {
		case err := <-done:
			if errorKind(err) != model.ErrInterrupted {
				t.Errorf("run under close: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("Close did not end the running statement")
		}
		session.Close()
	})
}

// A careful session refuses writes unless asked for, and gives up on a lock
// instead of waiting; a role's rights are listed in words.
func TestLiveQueryCarefulAndRights(t *testing.T) {
	forVersions(t, func(t *testing.T, server *liveServer) {
		database := newDB(t, server)
		oracle := admin(t, server, database)
		execAll(t, oracle, `CREATE TABLE open_table (i integer)`, `CREATE TABLE closed_table (i integer)`)
		role, password := newRole(t, server, "")
		execAll(t, oracle, "REVOKE CREATE ON SCHEMA public FROM PUBLIC", "GRANT USAGE ON SCHEMA public TO "+role)

		owner := openAs(t, server, "", "", Options{})
		careful := openQuery(t, owner, database, model.QueryOptions{Careful: true})
		h := run(t, careful, "CREATE TABLE refused (i integer);")
		if !h.has(`error line 1 proc "": cannot execute CREATE TABLE in a read-only transaction`) {
			t.Errorf("careful write: %q", h.all())
		}
		if rights, err := careful.Rights(withTimeout(t, time.Minute)); err != nil || len(rights) != 0 {
			t.Errorf("careful rights %q %v", rights, err)
		}
		if h := run(t, careful, "BEGIN READ WRITE; INSERT INTO open_table VALUES (1); COMMIT;"); h.has("error") {
			t.Errorf("an asked-for write: %q", h.all())
		}
		execAll(t, oracle, `BEGIN`, `LOCK TABLE closed_table IN ACCESS EXCLUSIVE MODE`)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		started := time.Now()
		h = &heard{}
		if err := careful.Run(ctx, "SELECT * FROM closed_table", h); err != nil {
			t.Fatal(err)
		}
		if !h.has(`error line 1 proc "": canceling statement due to lock timeout`) && !h.has(`error line 1 proc "": could not obtain lock`) &&
			!strings.Contains(strings.Join(h.all(), "\n"), "55P03") || time.Since(started) > 20*time.Second {
			t.Errorf("careful lock wait after %v: %q", time.Since(started), h.all())
		}
		execAll(t, oracle, `ROLLBACK`)

		reader := openAs(t, server, role, password, Options{})
		session := openQuery(t, reader, database, model.QueryOptions{})
		if rights, err := session.Rights(withTimeout(t, time.Minute)); err != nil || len(rights) != 0 {
			t.Errorf("a role without rights: %q %v", rights, err)
		}
		execAll(t, oracle, "GRANT INSERT, UPDATE ON open_table TO "+role)
		rights, err := session.Rights(withTimeout(t, time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(rights, "\n")
		if !strings.Contains(joined, "may insert into tables: public.open_table") || !strings.Contains(joined, "may update rows in tables: public.open_table") ||
			strings.Contains(joined, "delete") {
			t.Errorf("granted rights %q", rights)
		}
		if h := run(t, session, "DELETE FROM open_table"); !h.has(`error line 1 proc "": permission denied`) {
			t.Errorf("a refused delete: %q", h.all())
		}
	})
}
