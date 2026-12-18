package query

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/change"
	"troth/internal/dialect/pgsql"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// Queries, edits and plans on PostgreSQL, MySQL and SQLite.

func targetOf(engine string, readOnly bool) Target {
	return Target{Engine: engine, Ref: m.DatabaseRef{Profile: "p", ID: "sales", Name: "Sales"}, ReadOnly: readOnly,
		Neighbours: []Neighbour{{ID: "sales", Name: "Sales", ReadOnly: readOnly}, {ID: "prod", Name: "Prod", ReadOnly: true}}}
}

// The gate reads each engine's text with that engine's lexer (review B2),
// knows what each engine's names point at (B3), refuses what would undo the
// session's read-only setting (B4), and keeps SQLite from writing to a file
// that is read-only in Troth through another (S11).
func TestGateOnOtherEngines(t *testing.T) {
	dir := t.TempDir()
	locked, open := filepath.Join(dir, "locked.db"), filepath.Join(dir, "open.db")
	for _, file := range []string{locked, open} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files := []KnownFile{{Path: locked, ReadOnly: true}, {Path: open}}
	cases := []struct {
		engine   string
		readOnly bool
		text     string
		refused  bool
	}{
		// B2: a MySQL comment that the server runs, and a backtick name.
		{m.EngineMySQL, true, "SELECT 1 /*!50000 ; DELETE FROM t */", true},
		{m.EngineMySQL, true, "SELECT `a b` FROM `t`", false},
		{m.EnginePostgres, true, "SELECT $$ ; DELETE FROM t $$", false},
		{m.EnginePostgres, true, "SELECT 1; DELETE FROM t", true},
		// B3: MySQL's first part is a database.
		{m.EngineMySQL, false, "DELETE FROM Prod.users", true},
		{m.EngineMySQL, false, "DELETE FROM users", false},
		{m.EnginePostgres, false, "DELETE FROM prod.users", false}, // a schema of Sales
		// B4: settings that would undo the session's read-only state.
		{m.EngineMySQL, true, "SET @@session.transaction_read_only = 0", true},
		{m.EngineMySQL, true, "SET SESSION TRANSACTION READ WRITE", true},
		{m.EngineMySQL, true, "SET @x = 1", false},
		{m.EnginePostgres, true, "BEGIN READ WRITE", true},
		{m.EnginePostgres, true, "SELECT set_config('default_transaction_read_only', 'off', false)", true},
		{m.EnginePostgres, true, "RESET default_transaction_read_only", true},
		{m.EnginePostgres, true, "SET search_path = a", false},
		{m.EngineSQLite, true, "PRAGMA query_only = 0", true},
		// S11: files of other connections.
		{m.EngineSQLite, false, "ATTACH DATABASE '" + locked + "' AS l", true},
		{m.EngineSQLite, false, "ATTACH '" + open + "' AS o", false},
		{m.EngineSQLite, false, "VACUUM INTO '" + open + "'", true},
		{m.EngineSQLite, false, "VACUUM INTO '" + filepath.Join(dir, "new.db") + "'", false},
		{m.EngineSQLite, false, "ATTACH 'x' || 'y' AS z", true},
	}
	for _, c := range cases {
		target := targetOf(c.engine, c.readOnly)
		target.Files = files
		found := refusals(target, api.KeepAtOnce, false, c.text)
		if (len(found) > 0) != c.refused {
			t.Errorf("%s %s (read-only %v): refused %v, want %v: %+v", c.engine, c.text, c.readOnly, len(found) > 0, c.refused, found)
		}
	}
	// MySQL commits an open transaction before DDL: said before it runs.
	if found := refusals(targetOf(m.EngineMySQL, false), api.AskBeforeKeeping, true, "CREATE TABLE t (a int)"); len(found) == 0 || !strings.Contains(found[0].Message, "MySQL commits the open transaction") {
		t.Errorf("implicit commit: %+v", found)
	}
}

func TestMySQLRestart(t *testing.T) {
	target := targetOf(m.EngineMySQL, false)
	for _, start := range []string{"BEGIN", "START TRANSACTION"} {
		if len(refusals(target, api.AskBeforeKeeping, true, start)) == 0 ||
			len(refusals(target, api.AskBeforeKeeping, false, "INSERT INTO t VALUES (1); "+start)) == 0 ||
			len(refusals(target, api.AskBeforeKeeping, false, start)) != 0 {
			t.Errorf("unexpected transaction policy for %s", start)
		}
	}
}

func TestSQLitePartialBatch(t *testing.T) {
	b := sqltext.SQLite.Batches("CREATE TABLE t(id INT); SELECT * FROM missing;")[0]
	if ran := ranInBatch(b, true, nil, 1, len("CREATE TABLE t(id INT);")+1); len(ran) != 1 || ran[0].First != "CREATE" {
		t.Fatalf("ran %v", ran)
	}
}

// Row edits and following a key write each engine's SQL (review S2).
func TestEditsWriteEachEngine(t *testing.T) {
	for _, engine := range []string{m.EnginePostgres, m.EngineSQLite, m.EngineMySQL} {
		w, _, id := salesWorld(t)
		from := "dbo.Orders"
		w.set(func() {
			w.kind = engine
			if engine != m.EnginePostgres { // names without schemas
				w.names, from = inMain(w.names), "Orders"
			}
		})
		view := w.run(id, "SELECT * FROM "+from)
		run := view.Run.Number
		if len(view.Run.Results) == 0 {
			t.Fatalf("%s: no result: %s", engine, texts(view))
		}
		if source := view.Run.Results[0].Source; source == nil {
			t.Fatalf("%s: no source: %s", engine, view.Run.Results[0].NoSource)
		}
		followed, err := w.engine.FollowKey(t.Context(), id, api.FollowWanted{RowWanted: api.RowWanted{Run: run}, Link: 0})
		if err != nil {
			t.Fatalf("%s: %v", engine, err)
		}
		editRow(t, w, id, api.RowEdit{RowWanted: api.RowWanted{Run: run, Row: 1}, Kind: api.EditUpdate, Values: []api.CellValue{{Column: 2, Text: "99.95"}}})
		sent := strings.Join(w.userText(), "\n")
		want := map[string][]string{
			m.EnginePostgres: {`FROM "dbo"."Customers"`, `UPDATE "dbo"."Orders"`, `RETURNING`},
			m.EngineSQLite:   {`FROM "Customers"`, `UPDATE "Orders"`, `RETURNING`},
			m.EngineMySQL:    {"FROM `Customers`", "SELECT COUNT(*)", "FOR UPDATE", "UPDATE `Sales`.`Orders`"},
		}[engine]
		for _, part := range want {
			if !strings.Contains(followed.Text+"\n"+sent, part) {
				t.Errorf("%s: %q is missing from\n%s\n%s", engine, part, followed.Text, sent)
			}
		}
		if strings.Contains(sent, "[Total]") || strings.Contains(followed.Text, "[") {
			t.Errorf("%s: T-SQL names in\n%s\n%s", engine, followed.Text, sent)
		}
	}
}

// A savepoint or an undo that the server refuses is an error, not a success
// (review S1).
func TestEditSavepointErrors(t *testing.T) {
	w, server, id := salesWorld(t)
	refuse := ""
	w.set(func() {
		w.fails = func(text string) *m.QueryMessage {
			if refuse != "" && strings.HasPrefix(text, refuse) {
				return &m.QueryMessage{Error: true, Number: 3902, Text: "The server refused it."}
			}
			return nil
		}
	})
	view := w.run(id, "SELECT * FROM dbo.Orders")
	run := view.Run.Number
	editRow(t, w, id, api.RowEdit{RowWanted: api.RowWanted{Run: run, Row: 1}, Kind: api.EditUpdate, Values: []api.CellValue{{Column: 2, Text: "1"}}})

	w.set(func() { refuse = "SAVE TRANSACTION" })
	before := len(w.userText())
	view = editRow(t, w, id, api.RowEdit{RowWanted: api.RowWanted{Run: run, Row: 0, Changes: 1}, Kind: api.EditDelete})
	wantText(t, texts(view), "Nothing was changed.")
	for _, text := range w.userText()[before:] {
		if strings.Contains(text, "DELETE") {
			t.Errorf("the change was sent without its savepoint: %q", text)
		}
	}

	w.set(func() { refuse = "ROLLBACK TRANSACTION troth_edit" })
	server.changes = 2
	view = editRow(t, w, id, api.RowEdit{RowWanted: api.RowWanted{Run: run, Row: 0, Changes: 1}, Kind: api.EditDelete})
	wantText(t, texts(view), "Troth could not undo it")
	if view.Notice == nil || !view.Notice.Bad || !strings.Contains(view.Notice.Text, "could not be sure") {
		t.Errorf("no notice of the change that may stay: %+v", view.Notice)
	}
}

// Plans run on the other engines, with each engine's check that the table is
// unchanged and MySQL's statements that each keep themselves.
func TestPlansOnOtherEngines(t *testing.T) {
	table := &m.ObjectKey{DB: "sales", Class: m.ClassTable, ID: "1"}
	keepWith := func(w *world, plan change.Plan, check func(context.Context) string) *KeptPlan {
		id, err := w.engine.KeepPlan("p", "sales", change.Change{Kind: change.AddColumn, Table: table}, plan, "", check)
		if err != nil {
			t.Fatal(err)
		}
		kept, err := w.engine.TakePlan(id)
		if err != nil {
			t.Fatal(err)
		}
		return kept
	}
	alone := func(sql ...string) change.Plan {
		plan := change.Plan{Title: "Change t", Mark: change.Direct}
		for _, text := range sql {
			plan.Steps = append(plan.Steps, change.Step{Role: change.RoleChange, About: text, SQL: text})
		}
		return plan
	}
	inTransaction := func(begin, step string) change.Plan {
		return change.Plan{Title: "Change t", Mark: change.Direct, Steps: []change.Step{
			{Role: change.RoleBegin, About: "Begin", SQL: begin, InTransaction: true},
			{Role: change.RoleChange, About: "Change", SQL: step, InTransaction: true},
			{Role: change.RoleCommit, About: "Commit", SQL: "COMMIT;", InTransaction: true},
		}}
	}

	// MySQL: each statement keeps itself; a later failure is partly kept.
	w := newWorld(t)
	w.kind = m.EngineMySQL
	outcome := w.engine.RunKeptPlan(t.Context(), keepWith(w, alone("ALTER TABLE t ADD a int;", "ALTER TABLE Bad ADD b int;"), nil))
	if outcome.State != api.OutcomePartly || states(outcome) != "done failed" {
		t.Errorf("MySQL, second step failed: %+v", outcome)
	}
	outcome = w.engine.RunKeptPlan(t.Context(), keepWith(w, alone("ALTER TABLE Bad ADD b int;"), nil))
	if outcome.State != api.OutcomeRolledBack || !strings.Contains(outcome.Summary, "Nothing was changed.") {
		t.Errorf("MySQL, first step failed: %+v", outcome)
	}
	before := len(w.userText())
	changed := func(context.Context) string { return "t has changed since the plan was made." }
	outcome = w.engine.RunKeptPlan(t.Context(), keepWith(w, alone("ALTER TABLE t ADD a int;"), changed))
	if outcome.State != api.OutcomeRefused || !outcome.Replan || len(w.userText()) != before {
		t.Errorf("MySQL, table changed: %+v, sent %q", outcome, w.userText()[before:])
	}

	// PostgreSQL: the check in the first step fails with the guard's state.
	w = newWorld(t)
	w.kind = m.EnginePostgres
	w.reply = func(database string, statement sqltext.Statement, text string, receive m.QueryReceiver) *m.QueryMessage {
		if strings.Contains(text, "pg_class") {
			return &m.QueryMessage{Error: true, State: pgsql.GuardState, Text: "t has changed since the plan was made"}
		}
		return answer(database, statement, text, receive)
	}
	outcome = w.engine.RunKeptPlan(t.Context(), keepWith(w, inTransaction("BEGIN;\nLOCK TABLE t IN ACCESS EXCLUSIVE MODE;\nDO $troth$ BEGIN PERFORM 1 FROM pg_class; END $troth$;", "ALTER TABLE t ADD a int;"), nil))
	if outcome.State != api.OutcomeRefused || !outcome.Replan || strings.Contains(strings.Join(w.userText(), "\n"), "ADD a") {
		t.Errorf("PostgreSQL guard: %+v", outcome)
	}

	// SQLite: the table is read again once the write lock is held.
	w = newWorld(t)
	w.kind = m.EngineSQLite
	outcome = w.engine.RunKeptPlan(t.Context(), keepWith(w, inTransaction("BEGIN IMMEDIATE;", "ALTER TABLE t ADD a int;"), changed))
	if outcome.State != api.OutcomeRefused || !outcome.Replan || strings.Contains(strings.Join(w.userText(), "\n"), "ADD a") || !strings.Contains(strings.Join(w.userText(), "\n"), "BEGIN IMMEDIATE") {
		t.Errorf("SQLite, table changed: %+v, sent %q", outcome, w.userText())
	}
	outcome = w.engine.RunKeptPlan(t.Context(), keepWith(w, inTransaction("BEGIN IMMEDIATE;", "ALTER TABLE t ADD a int;"), func(context.Context) string { return "" }))
	if outcome.State != api.OutcomeCommitted {
		t.Errorf("SQLite: %+v", outcome)
	}
}

// inMain makes held names as the SQLite adapter reads them: without schemas.
func inMain(names *m.NamesAndEdges) *m.NamesAndEdges {
	names.DefaultSchema, names.Schemas = "", nil
	for i := range names.Objects {
		names.Objects[i].Schema = ""
	}
	for i := range names.Edges {
		names.Edges[i].From.Schema, names.Edges[i].To.Schema = "", ""
	}
	return names
}
