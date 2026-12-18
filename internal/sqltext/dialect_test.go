package sqltext

import (
	"strings"
	"testing"
)

// The gate of each dialect, with the texts of the review (B2, B4): what
// hides a change in a string or comment that T-SQL would read otherwise, and
// what switches a careful session's read-only off.
func TestDialectGates(t *testing.T) {
	refused := map[*Dialect][]string{
		PostgreSQL: {
			`SELECT $$'$$; DELETE FROM t; --'`,
			`SELECT E'\''; SET default_transaction_read_only=off; DELETE FROM t; --'`,
			`SELECT $$'$$; BEGIN READ WRITE; DELETE FROM t; COMMIT; SELECT $$'$$`,
			`SELECT $tag$ x $tag$; DELETE FROM t`,
			`SELECT 'a\'; DELETE FROM t; -- '`,
			`BEGIN READ WRITE`, `START TRANSACTION READ WRITE`, `END`, `ABORT`, `COMMIT`,
			`SELECT set_config('default_transaction_read_only', 'off', false)`,
			`SET default_transaction_read_only = off`, `SET SESSION transaction_read_only = off`,
			`SET SESSION CHARACTERISTICS AS TRANSACTION READ WRITE`, `RESET ALL`, `RESET transaction_read_only`,
			`SET lock_timeout = 0`, `SET ROLE postgres`,
			`WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d`, `SELECT * INTO copy FROM t`, `COPY t TO STDOUT`,
			`DO $$ BEGIN DELETE FROM t; END $$`, `CALL p()`, `EXPLAIN ANALYZE DELETE FROM t`, `EXPLAIN (ANALYZE) UPDATE t SET a = 1`,
			`SELECT nextval('s')`, `SELECT pg_terminate_backend(1)`, `SELECT pg_advisory_lock(1)`, `SELECT dblink_exec('x', 'y')`,
			`SELECT * FROM t FOR UPDATE`, `LOCK TABLE t`, `VACUUM t`, `NOTIFY x`,
		},
		MySQL: {
			`SELECT 'x\''; DELETE FROM t; -- '`,
			`SELECT 1; /*! SET SESSION TRANSACTION READ WRITE */; /*! DELETE FROM t */`,
			`SELECT 1 /*!50000 , (DELETE) */`, `SELECT 1 /*M! x */`,
			`SELECT 1 --1; DELETE FROM t`,
			`SELECT 1 /* /* */; DELETE FROM t; -- */`,
			"SELECT 1 # x\n; DELETE FROM t",
			`SELECT "a\"; DELETE FROM t; -- "`,
			`SET @@session.transaction_read_only = 0`, `SET @@transaction_read_only = 0`, `SET SESSION TRANSACTION READ WRITE`,
			`SET TRANSACTION READ WRITE`, `SET @@session.max_execution_time = 0`, `SET max_execution_time = 0`, `SET lock_wait_timeout = 100`,
			`SET @a = 1, @@session.transaction_read_only = 0`, `SET sql_mode = ''`, `SET NAMES latin1`, `SET autocommit = 0`,
			`SELECT * FROM t INTO OUTFILE '/tmp/x'`, `SELECT 1 INTO @a`, `HANDLER t OPEN`, `CALL p()`, `DO SLEEP(1)`,
			`START TRANSACTION READ WRITE`, `BEGIN`, `LOCK TABLES t READ`, `SELECT GET_LOCK('x', 1)`, `SELECT * FROM t FOR UPDATE`,
			`SELECT * FROM t LOCK IN SHARE MODE`, `EXPLAIN ANALYZE DELETE FROM t`, `LOAD DATA INFILE 'x' INTO TABLE t`, `REPLACE INTO t VALUES (1)`,
		},
		SQLite: {
			`SELECT 1 /* /* */ ; DELETE FROM t; -- */`,
			`PRAGMA query_only = 0`, `PRAGMA query_only(0)`, `PRAGMA main.journal_mode = WAL`, `PRAGMA optimize`, `PRAGMA wal_checkpoint`,
			`ATTACH 'x.db' AS x`, `DETACH x`, `VACUUM INTO 'copy.db'`, `VACUUM`, `REINDEX`, `BEGIN`, `SELECT load_extension('x')`,
			`INSERT INTO t VALUES (1) RETURNING *`, `REPLACE INTO t VALUES (1)`,
		},
	}
	for d, texts := range refused {
		for _, text := range texts {
			if len(d.OnlyReads(text)) == 0 {
				t.Errorf("%s passed the gate: %s", d.Engine, text)
			}
		}
	}
	allowed := map[*Dialect][]string{
		PostgreSQL: {
			`SELECT 'it''s', E'a\'b', $$ DELETE $$, $x$ ; DROP $x$ FROM t`, `SELECT * FROM t WHERE a ILIKE 'x%' LIMIT 5 OFFSET 2`,
			`SELECT data->>'name', data ? 'k', a::text FROM t`, `WITH x AS (SELECT 1) SELECT * FROM x`, `VALUES (1)`, `TABLE t`,
			`SHOW search_path`, `EXPLAIN SELECT * FROM t`, `EXPLAIN DELETE FROM t`, `SET search_path = app, public`,
			`SET statement_timeout = '5s'`, `SET TIME ZONE 'UTC'`, `SELECT "Weird""Name" FROM "Table"`, `SELECT 1 -- DELETE`,
			// Comments nest in PostgreSQL, so this is one SELECT and a comment.
			`SELECT 1 /* /* */ ; DELETE FROM t; -- */`,
		},
		MySQL: {
			"SELECT `select`, `a``b` FROM `t` LIMIT 3", `SELECT 'a''b', "c" FROM t`, "SELECT 1 # comment\n", `SHOW TABLES`, `DESCRIBE t`,
			`EXPLAIN SELECT 1`, `USE shop`, `SET @a = 1`, `SET @a := 2, @b = 'x'`, `SET time_zone = '+00:00'`, `HELP 'select'`,
			`SELECT 1 /* a plain comment */`, `SELECT a FROM t WHERE b REGEXP 'x'`, `SELECT @a`,
		},
		SQLite: {
			`SELECT * FROM t LIMIT 1`, `PRAGMA table_info(t)`, `PRAGMA main.table_info('t')`, `PRAGMA foreign_keys`, `PRAGMA journal_mode`,
			`EXPLAIN QUERY PLAN SELECT 1`, `EXPLAIN DELETE FROM t`, "SELECT `a`, [b], \"c\" FROM t", `WITH x AS (SELECT 1) SELECT * FROM x`,
		},
	}
	for d, texts := range allowed {
		for _, text := range texts {
			if found := d.OnlyReads(text); len(found) > 0 {
				t.Errorf("%s refused %s: %s", d.Engine, text, found[0].Message)
			}
		}
	}
}

// A statement that only reads does not change anything; the walk of
// transactions counts on that.
func TestDialectMayChange(t *testing.T) {
	cases := []struct {
		d     *Dialect
		text  string
		write bool
	}{
		{PostgreSQL, "SELECT * FROM t", false},
		{PostgreSQL, "EXPLAIN DELETE FROM t", false},
		{PostgreSQL, "EXPLAIN ANALYZE DELETE FROM t", true},
		{PostgreSQL, "WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d", true},
		{PostgreSQL, "SELECT * FROM t FOR UPDATE", false},
		{PostgreSQL, "VACUUM", true},
		{MySQL, "SHOW TABLES", false},
		{MySQL, "SELECT * FROM t INTO OUTFILE 'x'", true},
		{MySQL, "CREATE TABLE t (a int)", true},
		{SQLite, "PRAGMA table_info(t)", false},
		{SQLite, "PRAGMA journal_mode = WAL", true},
		{SQLite, "INSERT INTO t VALUES (1)", true},
	}
	for _, c := range cases {
		statements := c.d.Statements(c.text)
		if len(statements) != 1 || statements[0].MayChange() != c.write {
			t.Errorf("%s %q: may change %v, want %v", c.d.Engine, c.text, len(statements) == 1 && statements[0].MayChange(), c.write)
		}
	}
}

// Statements are divided as the engine divides them: never at a semicolon
// in a string, a dollar quote, a comment or a body; GO only in T-SQL; at
// MySQL's DELIMITER.
func TestDialectStatements(t *testing.T) {
	cases := []struct {
		d     *Dialect
		text  string
		first []string
	}{
		{PostgreSQL, "SELECT ';'; SELECT $$;$$; SELECT 1 /* ; /* ; */ ; */", []string{"SELECT", "SELECT", "SELECT"}},
		{PostgreSQL, "CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; SELECT 2; END; SELECT 3", []string{"CREATE", "SELECT"}},
		{PostgreSQL, "SELECT 1\nGO\nSELECT 2", []string{"SELECT"}},
		{MySQL, "SELECT 'a\\';b'; SELECT 2 # ;\n; SELECT 3", []string{"SELECT", "SELECT", "SELECT"}},
		{MySQL, "DELIMITER //\nCREATE PROCEDURE p() BEGIN SELECT 1; SELECT 2; END//\nDELIMITER ;\nCALL p();", []string{"CREATE", "CALL"}},
		{SQLite, "CREATE TRIGGER x AFTER INSERT ON t BEGIN UPDATE t SET a = CASE WHEN 1 THEN 2 END; DELETE FROM u; END; SELECT 1", []string{"CREATE", "SELECT"}},
		{TSQL, "SELECT 1\nGO\nSELECT 2", []string{"SELECT", "SELECT"}},
	}
	for _, c := range cases {
		var first []string
		for _, statement := range c.d.Statements(c.text) {
			first = append(first, statement.First)
		}
		if strings.Join(first, " ") != strings.Join(c.first, " ") {
			t.Errorf("%s %q: %v, want %v", c.d.Engine, c.text, first, c.first)
		}
	}
	if batches := PostgreSQL.Batches("SELECT 1\nGO\nSELECT 2"); len(batches) != 1 {
		t.Errorf("GO divided a PostgreSQL text into %d batches", len(batches))
	}
}

// Names are quoted the engine's way, and only where they need it.
func TestDialectQuoting(t *testing.T) {
	cases := []struct {
		d          *Dialect
		name, want string
	}{
		{TSQL, "Orders", "Orders"}, {TSQL, "Order Lines", "[Order Lines]"}, {TSQL, "a]b", "[a]]b]"}, {TSQL, "select", "[select]"},
		{PostgreSQL, "orders", "orders"}, {PostgreSQL, "Orders", `"Orders"`}, {PostgreSQL, `a"b`, `"a""b"`}, {PostgreSQL, "limit", `"limit"`},
		{MySQL, "Orders", "Orders"}, {MySQL, "a`b", "`a``b`"}, {MySQL, "order", "`order`"}, {MySQL, "two words", "`two words`"},
		{SQLite, "Orders", "Orders"}, {SQLite, "two words", `"two words"`}, {SQLite, "group", `"group"`},
	}
	for _, c := range cases {
		if got := c.d.QuoteName(c.name); got != c.want {
			t.Errorf("%s QuoteName(%q) = %s, want %s", c.d.Engine, c.name, got, c.want)
		}
	}
	texts := []struct {
		d          *Dialect
		text, want string
	}{
		{TSQL, "it's", "N'it''s'"}, {PostgreSQL, "it's", "'it''s'"}, {PostgreSQL, `a\b`, `E'a\\b'`},
		{MySQL, "it's", "'it''s'"}, {MySQL, `a\b`, "_utf8mb4 X'615C62'"}, {SQLite, `a\b'`, `'a\b'''`},
	}
	for _, c := range texts {
		if got := c.d.Text(c.text); got != c.want {
			t.Errorf("%s Text(%q) = %s, want %s", c.d.Engine, c.text, got, c.want)
		}
	}
}

// Placeholders: ? and :name everywhere they are valid, $1 in PostgreSQL;
// never PostgreSQL's ? operator, a :: cast, := or an array slice; MySQL's
// @name is a user variable.
func TestDialectPlaceholders(t *testing.T) {
	cases := []struct {
		d    *Dialect
		text string
		want []string
	}{
		{PostgreSQL, "SELECT * FROM t WHERE a = $1 AND b = ? AND c = :name", []string{"$1", "?", ":name"}},
		{PostgreSQL, "SELECT data ? 'k', data ?| array['a'], a::text, b[1:2] FROM t WHERE x = :id", []string{":id"}},
		{PostgreSQL, "SELECT 1 WHERE a IN (?, ?)", []string{"?", "?"}},
		{PostgreSQL, "SELECT '$1 ?', $$ :x $$ -- ? :y", nil},
		{MySQL, "SELECT * FROM t WHERE a = ? AND b = :b AND c = @c", []string{"?", ":b"}},
		{MySQL, "SET @x := 1; SELECT '?'", nil},
		{SQLite, "SELECT ?, ?2, :a, @b, $c FROM t", []string{"?", "?2", ":a", "@b", "$c"}},
	}
	for _, c := range cases {
		var got []string
		for _, place := range c.d.Placeholders(c.text) {
			got = append(got, place.Name)
		}
		if strings.Join(got, " ") != strings.Join(c.want, " ") {
			t.Errorf("%s %q: %v, want %v", c.d.Engine, c.text, got, c.want)
		}
	}
}

// Names of other databases: in MySQL the first of two parts is one (B3); in
// PostgreSQL and SQLite no text names another database.
func TestDialectDatabaseNames(t *testing.T) {
	names := func(d *Dialect, text string) string {
		var found []string
		for _, name := range d.DatabaseNames(text) {
			found = append(found, name.Name)
		}
		return strings.Join(found, " ")
	}
	cases := []struct {
		d          *Dialect
		text, want string
	}{
		{MySQL, "DELETE FROM prod.users WHERE id = 1", "prod"},
		{MySQL, "INSERT INTO `prod`.`users` VALUES (1)", "prod"},
		{MySQL, "SELECT u.id FROM users AS u", ""},
		{MySQL, "SELECT prod.users.id FROM prod.users", "prod prod"},
		{MySQL, "USE prod", "prod"},
		{MySQL, "SELECT COUNT(*) FROM t", ""},
		{PostgreSQL, "SELECT * FROM other.public.t", ""},
		{TSQL, "SELECT * FROM Other.dbo.t", "Other"},
	}
	for _, c := range cases {
		if got := names(c.d, c.text); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.d.Engine, c.text, got, c.want)
		}
	}
}
