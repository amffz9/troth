package sqlite

import (
	"context"
	"slices"
	"testing"

	"troth/internal/model"
)

func TestTokenize(t *testing.T) {
	tokens, err := tokenize("SELECT [a b], `c``d`, \"e\"\"f\", 'g''h', x'00', 1.5e3 -- note\n/* block */ FROM t;")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, token := range tokens {
		names = append(names, token.name())
	}
	want := []string{"SELECT", "a b", ",", "c`d", ",", `e"f`, ",", "g'h", ",", "x", "00", ",", "1.5e3", "FROM", "t", ";"}
	if !slices.Equal(names, want) && !slices.Equal(names, append(append([]string{}, want[:9]...), append([]string{"x'00'"}, want[11:]...)...)) {
		t.Fatalf("tokens: %q", names)
	}
	for _, text := range []string{"SELECT 'open", `SELECT "open`, "SELECT [open"} {
		if _, err := tokenize(text); err == nil {
			t.Fatalf("%s: no error", text)
		}
	}
}

func TestParseCreateTable(t *testing.T) {
	text, err := parseCreateTable(`CREATE TABLE "t"(
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT COLLATE NOCASE CONSTRAINT name_ok CHECK (length(name) > 0),
		total AS (id * 2) STORED,
		p REFERENCES other DEFERRABLE INITIALLY DEFERRED,
		CHECK (id > 0),
		UNIQUE (name) ON CONFLICT REPLACE
	)`)
	if err != nil {
		t.Fatal(err)
	}
	var columns []string
	for _, column := range text.columns {
		columns = append(columns, column.name+"|"+column.collation+"|"+column.generated)
	}
	if !slices.Equal(columns, []string{"id||", "name|NOCASE|", "total||(id * 2)", "p||"}) {
		t.Fatalf("columns: %q", columns)
	}
	if len(text.checks) != 2 || text.checks[0].name != "name_ok" || text.checks[0].definition != "(length(name) > 0)" || text.checks[1].name != "" || text.checks[1].definition != "(id > 0)" {
		t.Fatalf("checks: %+v", text.checks)
	}
	if !text.autoincrement || !text.deferred || !text.onConflict {
		t.Fatalf("flags: %+v", text)
	}
	if _, err := parseCreateTable("CREATE TABLE t AS SELECT 1"); err == nil {
		t.Fatal("CREATE TABLE AS has no column list")
	}
}

func TestParseCreateIndexAndTrigger(t *testing.T) {
	index, err := parseCreateIndex("CREATE UNIQUE INDEX i ON t (lower(a) COLLATE NOCASE DESC, b ASC) WHERE b IS NOT NULL")
	if err != nil {
		t.Fatal(err)
	}
	if len(index.parts) != 2 || index.parts[0].expression != "lower(a)" || index.parts[1].expression != "b" || index.where != "b IS NOT NULL" {
		t.Fatalf("index: %+v", index)
	}
	trigger, err := parseCreateTrigger("CREATE TEMP TRIGGER IF NOT EXISTS tr INSTEAD OF UPDATE OF a, b ON v FOR EACH ROW WHEN new.a > 0 BEGIN SELECT 1; END")
	if err != nil {
		t.Fatal(err)
	}
	if trigger.timing != "INSTEAD OF" || !slices.Equal(trigger.events, []string{"UPDATE OF a, b"}) || trigger.when != "new.a > 0" {
		t.Fatalf("trigger: %+v", trigger)
	}
	plain, err := parseCreateTrigger("CREATE TRIGGER tr DELETE ON t BEGIN SELECT 1; END")
	if err != nil || plain.timing != "BEFORE" || !slices.Equal(plain.events, []string{"DELETE"}) {
		t.Fatalf("trigger without timing: %+v %v", plain, err)
	}
}

func TestChangesRows(t *testing.T) {
	for text, want := range map[string]bool{
		"INSERT INTO t VALUES (1)":                true,
		"  replace into t values (1)":             true,
		"WITH a AS (SELECT 1) UPDATE t SET x = 1": true,
		"WITH a AS (DELETE FROM t) SELECT 1":      false,
		"WITH a(x) AS (VALUES (1)) DELETE FROM t": true,
		"SELECT 1":               false,
		"CREATE TABLE t(a)":      false,
		"-- note\nDELETE FROM t": true,
		"WITH RECURSIVE c(x) AS (SELECT 1) SELECT * FROM c": false,
	} {
		if got := changesRows(text); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
}

func TestErrorKinds(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		ctx  context.Context
		code int
		kind model.ErrorKind
	}{
		{context.Background(), 5, model.ErrLockTimeout},   // SQLITE_BUSY
		{context.Background(), 6, model.ErrLockTimeout},   // SQLITE_LOCKED
		{context.Background(), 517, model.ErrLockTimeout}, // SQLITE_BUSY_SNAPSHOT
		{context.Background(), 26, model.ErrEngineSilent}, // SQLITE_NOTADB
		{context.Background(), 11, model.ErrNotReady},     // SQLITE_CORRUPT
		{context.Background(), 14, model.ErrUnreachable},  // SQLITE_CANTOPEN
		{context.Background(), 8, model.ErrOther},         // SQLITE_READONLY
		{context.Background(), 9, model.ErrInterrupted},   // SQLITE_INTERRUPT
		{ended, 9, model.ErrDeadline},
		{context.Background(), 1, model.ErrOther}, // SQLITE_ERROR
	} {
		if got := classifyCode(tc.ctx, tc.code, "message"); got.Kind != tc.kind || got.Code != tc.code {
			t.Errorf("code %d: %+v", tc.code, got)
		}
	}
}

func TestFileDSN(t *testing.T) {
	got := fileDSN(`C:\a folder\x#y%z?.db`, "ro", "busy_timeout(5)")
	if got != "file:///C:/a%20folder/x%23y%25z%3F.db?_pragma=busy_timeout%285%29&mode=ro" {
		t.Fatalf("dsn: %s", got)
	}
}
