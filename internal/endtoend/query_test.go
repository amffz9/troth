package endtoend

import (
	"os"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/model"
)

// openQuery opens a query tab and waits until it may run, or until it is known
// why not.
func (troth *tool) openQuery(profile model.ProfileID, names api.NamesView) api.QueryView {
	troth.t.Helper()
	tab, err := troth.core.OpenQuery(testContext(troth.t), profile, names.Database.ID)
	if err != nil {
		troth.t.Fatal(err)
	}
	return troth.waitQuery(tab.ID, func(view api.QueryView) bool {
		return view.Right.Allow || view.Right.MayAllow || !strings.HasPrefix(view.Right.Reason, "Finding out")
	})
}

func (troth *tool) waitQuery(id api.QueryID, ok func(api.QueryView) bool) api.QueryView {
	troth.t.Helper()
	ctx := testContext(troth.t)
	for {
		view, err := troth.core.Query(ctx, id)
		if err != nil {
			troth.t.Fatal(err)
		}
		if ok(view) {
			return view
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// setAccess says what queries may do in a database, as the user does.
func (troth *tool) setAccess(profile model.ProfileID, database string, access model.Access) {
	troth.t.Helper()
	if err := troth.core.SetDatabaseSettings(testContext(troth.t), profile, troth.database(profile, database).ID, api.DatabaseSettings{Access: access}); err != nil {
		troth.t.Fatal(err)
	}
}

// runText runs a text and returns the tab afterwards.
func (troth *tool) runText(id api.QueryID, text string) api.QueryView {
	troth.t.Helper()
	if _, err := troth.core.RunQuery(testContext(troth.t), id, api.QueryInput{Text: text}); err != nil {
		troth.t.Fatalf("%s: %v", text, err)
	}
	return troth.waitQuery(id, func(view api.QueryView) bool { return view.Run.State != api.RunRunning })
}

// result writes the rows of a result as "a,b;c,d".
func (troth *tool) result(view api.QueryView, number int) string {
	troth.t.Helper()
	rows, err := troth.core.QueryRows(testContext(troth.t), view.ID, api.RowsWanted{Run: view.Run.Number, Result: number, Count: 100})
	if err != nil {
		troth.t.Fatal(err)
	}
	var lines []string
	for _, row := range rows.Rows {
		var values []string
		for _, value := range row {
			if value == nil {
				values = append(values, "NULL")
			} else {
				values = append(values, *value)
			}
		}
		lines = append(lines, strings.Join(values, ","))
	}
	return strings.Join(lines, ";")
}

func messages(view api.QueryView) string {
	var text []string
	for _, message := range view.Run.Messages {
		text = append(text, message.Text)
	}
	return strings.Join(text, " | ")
}

// A query reaches two databases by full names over one session, and each table
// is the one that was named, although both databases have it.
func TestQueryWithFullNames(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_HR", "CREATE TABLE dbo.People (Id int PRIMARY KEY, Name nvarchar(20))", "INSERT dbo.People VALUES (1, N'from HR')")
	makeDatabase(t, server, "E2E_CID", "CREATE TABLE dbo.People (Id int PRIMARY KEY, Phone nvarchar(20) NULL)", "INSERT dbo.People VALUES (1, N'from CID'), (2, NULL)")
	troth := startTool(t)
	profile := troth.addConnection("Full names", server.Port, "sa", server.Password)
	troth.connect(profile)
	for _, name := range []string{"E2E_HR", "E2E_CID"} {
		troth.setAccess(profile, name, model.AccessWritable)
	}
	hr := troth.readNames(profile, "E2E_HR")
	troth.readNames(profile, "E2E_CID")
	tab := troth.openQuery(profile, hr)

	text := "SELECT h.Name, c.Phone FROM E2E_HR.dbo.People AS h JOIN E2E_CID.dbo.People AS c ON c.Id = h.Id; SELECT COUNT(*) FROM E2E_CID..People"
	view := troth.runText(tab.ID, text)
	if view.Run.State != api.RunDone || len(view.Run.Results) != 2 {
		t.Fatalf("%s: %s", view.Run.State, messages(view))
	}
	if got := troth.result(view, 0) + " and " + troth.result(view, 1); got != "from HR,from CID and 2" {
		t.Errorf("results %q", got)
	}

	// Completion knows the two tables apart.
	for table, want := range map[string]string{"E2E_HR": "Id Name", "E2E_CID": "Id Phone"} {
		from := "SELECT p. FROM " + table + ".dbo.People AS p"
		completion, err := troth.core.CompleteQuery(testContext(t), tab.ID, api.CompletionWanted{Text: from, At: len("SELECT p.")})
		if err != nil {
			t.Fatal(err)
		}
		var labels []string
		for _, item := range completion.Items {
			labels = append(labels, item.Label)
		}
		if got := strings.Join(labels, " "); got != want {
			t.Errorf("columns of %s: %q, want %q", table, got, want)
		}
	}

	// A USE moves the tab to the database that the session is in.
	view = troth.runText(tab.ID, "USE E2E_CID; SELECT Phone FROM dbo.People ORDER BY Id")
	if view.DatabaseName != "E2E_CID" || troth.result(view, 0) != "from CID;NULL" {
		t.Errorf("after USE the tab is in %s and shows %q", view.DatabaseName, troth.result(view, 0))
	}
}

// A change is kept only after Commit, and everybody else sees it only then.
func TestQueryTransactions(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_Changes", "CREATE TABLE dbo.Stock (Id int PRIMARY KEY, Amount int NOT NULL)", "INSERT dbo.Stock VALUES (1, 10), (2, 20)")
	troth := startTool(t)
	profile := troth.addConnection("Changes", server.Port, "sa", server.Password)
	troth.connect(profile)
	troth.setAccess(profile, "E2E_Changes", model.AccessWritable)
	names := troth.readNames(profile, "E2E_Changes")
	tab, other := troth.openQuery(profile, names), troth.openQuery(profile, names)
	const look = "SELECT SUM(Amount) FROM dbo.Stock WITH (READPAST)"

	for _, commit := range []bool{false, true} {
		view := troth.runText(tab.ID, "UPDATE dbo.Stock SET Amount = Amount + 1")
		if !view.Transaction.Open || view.Transaction.Rows != 2 {
			t.Fatalf("after the change: %+v, %s", view.Transaction, messages(view))
		}
		if seen := troth.runText(other.ID, look); troth.result(seen, 0) != "NULL" {
			t.Errorf("another session sees %s before the change is kept", troth.result(seen, 0))
		}
		if _, err := troth.core.EndTransaction(testContext(t), tab.ID, commit); err != nil {
			t.Fatal(err)
		}
		troth.waitQuery(tab.ID, func(view api.QueryView) bool { return !view.Transaction.Open })
		want := map[bool]string{false: "30", true: "32"}[commit]
		if seen := troth.runText(other.ID, look); troth.result(seen, 0) != want {
			t.Errorf("commit %v: the sum is %s, want %s", commit, troth.result(seen, 0), want)
		}
	}
}

// However a text uses transactions itself, only what it or the user commits is
// kept. Each text runs, then the user rolls back what is still open.
func TestNothingIsKeptUnasked(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_Unasked", "CREATE TABLE dbo.Kept (Id int)")
	troth := startTool(t)
	profile := troth.addConnection("Unasked", server.Port, "sa", server.Password)
	troth.connect(profile)
	troth.setAccess(profile, "E2E_Unasked", model.AccessWritable)
	names := troth.readNames(profile, "E2E_Unasked")
	other := troth.openQuery(profile, names)
	if _, err := troth.core.SetTransactionMode(testContext(t), other.ID, api.KeepAtOnce); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct{ text, kept string }{
		{"INSERT dbo.Kept VALUES (1)", "0"},
		{"IF 1 = 0 BEGIN TRANSACTION; INSERT dbo.Kept VALUES (1)", "0"},
		{"INSERT dbo.Kept VALUES (1); COMMIT; INSERT dbo.Kept VALUES (2)", "0"}, // refused
		{"INSERT dbo.Kept VALUES (1); COMMIT\nGO\nINSERT dbo.Kept VALUES (2)", "1"},
		{"INSERT dbo.Kept VALUES (1); COMMIT\nGO 3", "3"},
		{"INSERT dbo.Kept VALUES (1)\nGO\nEXEC('COMMIT')\nGO\nINSERT dbo.Kept VALUES (2)", "1"},
		{"BEGIN TRAN; IF 1 = 1 INSERT dbo.Kept VALUES (1); COMMIT", "1"},
		{"WHILE (SELECT COUNT(*) FROM dbo.Kept) < 2 BEGIN BEGIN TRAN; INSERT dbo.Kept VALUES (1); COMMIT; END", "2"},
		{"WHILE (SELECT COUNT(*) FROM dbo.Kept) < 2 BEGIN INSERT dbo.Kept VALUES (1); COMMIT; END", "0"}, // refused
		{"BEGIN TRY BEGIN TRAN; INSERT dbo.Kept VALUES (1 / 0); COMMIT; END TRY BEGIN CATCH IF @@TRANCOUNT > 0 ROLLBACK; THROW; END CATCH", "0"},
	} {
		tab := troth.openQuery(profile, names)
		view := troth.runText(tab.ID, test.text)
		if view.Transaction.Open {
			if _, err := troth.core.EndTransaction(testContext(t), tab.ID, false); err != nil {
				t.Fatal(err)
			}
			troth.waitQuery(tab.ID, func(view api.QueryView) bool { return !view.Transaction.Open })
		}
		if kept := troth.result(troth.runText(other.ID, "SELECT COUNT(*) FROM dbo.Kept"), 0); kept != test.kept {
			t.Errorf("%s\nkept %s rows, want %s; %s", test.text, kept, test.kept, messages(view))
		}
		troth.runText(other.ID, "DELETE dbo.Kept")
	}
}

// EXECUTE AS outlives the run on the server, but not in Troth.
func TestQueryUnderAnotherLogin(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_Logins", "CREATE LOGIN E2E_Other WITH PASSWORD = '"+server.Password+"'", "CREATE USER E2E_Other")
	troth := startTool(t)
	profile := troth.addConnection("Logins", server.Port, "sa", server.Password)
	troth.connect(profile)
	troth.setAccess(profile, "E2E_Logins", model.AccessWritable)
	tab := troth.openQuery(profile, troth.readNames(profile, "E2E_Logins"))
	if _, err := troth.core.SetTransactionMode(testContext(t), tab.ID, api.KeepAtOnce); err != nil {
		t.Fatal(err)
	}

	view := troth.runText(tab.ID, "EXECUTE AS LOGIN = 'E2E_Other'; SELECT SUSER_SNAME()")
	if troth.result(view, 0) != "E2E_Other" || !strings.Contains(messages(view), "now acts as E2E_Other") {
		t.Errorf("the run itself: %s, %s", troth.result(view, 0), messages(view))
	}
	if view = troth.runText(tab.ID, "SELECT SUSER_SNAME()"); troth.result(view, 0) != "sa" {
		t.Errorf("the next run is sent as %s", troth.result(view, 0))
	}
}

// On live, nothing but reading is ever sent, and a login that could change
// something needs a permission first.
func TestQueryOnLive(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_Live", "CREATE TABLE dbo.Orders (Id int PRIMARY KEY)", "INSERT dbo.Orders VALUES (1), (2)")
	troth := startTool(t)
	profile := troth.addConnection("Live", server.Port, "sa", server.Password)
	troth.connect(profile)
	troth.setAccess(profile, "E2E_Live", model.AccessReadOnly)
	tab := troth.openQuery(profile, troth.readNames(profile, "E2E_Live"))
	if tab.Right.Allow || !tab.Right.MayAllow || len(tab.Right.Rights) == 0 {
		t.Fatalf("sa on live: %+v", tab.Right)
	}
	if _, err := troth.core.AllowQueries(testContext(t), tab.ID); err != nil {
		t.Fatal(err)
	}
	if view := troth.runText(tab.ID, "SELECT COUNT(*) FROM dbo.Orders"); troth.result(view, 0) != "2" {
		t.Errorf("reading: %s", messages(view))
	}
	for _, text := range []string{"DELETE dbo.Orders", "EXEC sp_executesql N'DELETE dbo.Orders'", "WITH x AS (SELECT * FROM dbo.Orders) DELETE x", "SELECT * INTO dbo.Copy FROM dbo.Orders"} {
		if view := troth.runText(tab.ID, text); view.Run.State != api.RunFailed || view.Transaction.Open {
			t.Errorf("%s: %s, %s", text, view.Run.State, messages(view))
		}
	}
	if view := troth.runText(tab.ID, "SELECT COUNT(*) FROM dbo.Orders"); troth.result(view, 0) != "2" {
		t.Errorf("rows are missing afterwards: %s", troth.result(view, 0))
	}
}

// editRow starts a change of a row and waits until it is done.
func (troth *tool) editRow(id api.QueryID, edit api.RowEdit) api.QueryView {
	troth.t.Helper()
	if _, err := troth.core.EditRow(testContext(troth.t), id, edit); err != nil {
		troth.t.Fatal(err)
	}
	return troth.waitQuery(id, func(view api.QueryView) bool { return view.Run.Editing == "" })
}

// Placeholders get their values as parameters, and a row of a result is
// changed, read back, kept or undone on the server itself. A trigger that
// writes elsewhere does not make one row look like two, and a key that is no
// longer unique is found out before anything is kept.
func TestQueryParametersAndRowEdits(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_Edits",
		"CREATE TABLE dbo.Customers (Id int IDENTITY PRIMARY KEY, Name nvarchar(50) NOT NULL, Code varchar(10) NULL, Born datetime NULL, Photo varbinary(10) NULL, Stamp rowversion)",
		"CREATE TABLE dbo.Audit (Id int IDENTITY, What nvarchar(50))",
		"CREATE TRIGGER dbo.Customers_Audit ON dbo.Customers AFTER INSERT, UPDATE AS INSERT dbo.Audit (What) SELECT N'changed' FROM inserted UNION ALL SELECT N'twice' FROM inserted",
		"INSERT dbo.Customers (Name, Code) VALUES (N'Ann', 'A1'), (N'Bob', 'B2')",
		"CREATE TABLE dbo.Pairs (K int NOT NULL CONSTRAINT PK_Pairs PRIMARY KEY, V int)",
		"INSERT dbo.Pairs VALUES (1, 10), (2, 20)")
	troth := startTool(t)
	profile := troth.addConnection("Edits", server.Port, "sa", server.Password)
	troth.connect(profile)
	troth.setAccess(profile, "E2E_Edits", model.AccessWritable)
	tab := troth.openQuery(profile, troth.readNames(profile, "E2E_Edits"))

	// Values for :code and ?, typed as SQL literals.
	text := "SELECT Name FROM dbo.Customers WHERE Code = :code OR Name = ?"
	if _, err := troth.core.RunQuery(testContext(t), tab.ID, api.QueryInput{Text: text}); err == nil {
		t.Error("it ran without values")
	}
	if _, err := troth.core.RunQuery(testContext(t), tab.ID, api.QueryInput{Text: text, Values: map[string]string{":code": "'A1'", "?1": "N'Bob'"}}); err != nil {
		t.Fatal(err)
	}
	view := troth.waitQuery(tab.ID, func(view api.QueryView) bool { return view.Run.State != api.RunRunning })
	if got := troth.result(view, 0); got != "Ann;Bob" {
		t.Errorf("with parameters: %q, %s", got, messages(view))
	}

	// A session whose language reads dates another way changes a datetime as
	// it was meant.
	troth.runText(tab.ID, "SET LANGUAGE German")
	view = troth.runText(tab.ID, "SELECT * FROM dbo.Customers ORDER BY Id")
	if source := view.Run.Results[0].Source; source == nil || source.Key == nil || source.Fixed != "" {
		t.Fatalf("no source: %s", view.Run.Results[0].NoSource)
	}
	number := view.Run.Number
	view = troth.editRow(tab.ID, api.RowEdit{RowWanted: api.RowWanted{Run: number, Row: 1}, Kind: api.EditUpdate, Values: []api.CellValue{
		{Column: 1, Text: "Bob's"}, {Column: 3, Text: "2026-01-31 08:00:00.000"}, {Column: 4, Text: "0x0A0B"}}})
	if !view.Transaction.Open || view.Transaction.Rows != 1 || !strings.Contains(messages(view), "1 row of dbo.Customers changed") {
		t.Fatalf("after the change: %+v, %s", view.Transaction, messages(view))
	}
	if got := troth.result(view, 0); !strings.HasPrefix(got, "1,Ann,A1,NULL,NULL,0x") || !strings.Contains(got, ";2,Bob's,B2,2026-01-31 08:00:00.000,0x0A0B,0x") {
		t.Errorf("the row was not read back: %s", got)
	}
	if _, err := troth.core.EndTransaction(testContext(t), tab.ID, true); err != nil {
		t.Fatal(err)
	}
	troth.waitQuery(tab.ID, func(view api.QueryView) bool { return !view.Transaction.Open })

	// Added and deleted at once.
	if _, err := troth.core.SetTransactionMode(testContext(t), tab.ID, api.KeepAtOnce); err != nil {
		t.Fatal(err)
	}
	view = troth.editRow(tab.ID, api.RowEdit{RowWanted: api.RowWanted{Run: number}, Kind: api.EditInsert, Values: []api.CellValue{{Column: 1, Text: "Cy"}, {Column: 2, Null: true}}})
	if view.Transaction.Open || view.Run.Results[0].Rows != 3 || !strings.Contains(troth.result(view, 0), ";3,Cy,NULL,") {
		t.Errorf("after the insert: %s; %s", troth.result(view, 0), messages(view))
	}
	// The insert changed the result, so a row is named with its new count.
	view = troth.editRow(tab.ID, api.RowEdit{RowWanted: api.RowWanted{Run: number, Row: 0, Changes: view.Run.Results[0].Changes}, Kind: api.EditDelete})
	if view.Run.Results[0].Rows != 2 || !strings.Contains(messages(view), "deleted and kept") {
		t.Errorf("after the delete: %s", messages(view))
	}
	if got := troth.result(troth.runText(tab.ID, "SELECT Name FROM dbo.Customers ORDER BY Id"), 0); got != "Bob's;Cy" {
		t.Errorf("on the server: %s", got)
	}

	// The names that were read say that K is a key; it is not any more.
	run(t, server, "E2E_Edits", "ALTER TABLE dbo.Pairs DROP CONSTRAINT PK_Pairs", "INSERT dbo.Pairs VALUES (1, 11)")
	view = troth.runText(tab.ID, "SELECT K, V FROM dbo.Pairs ORDER BY K, V")
	view = troth.editRow(tab.ID, api.RowEdit{RowWanted: api.RowWanted{Run: view.Run.Number, Row: 0}, Kind: api.EditUpdate, Values: []api.CellValue{{Column: 1, Text: "99"}}})
	if !strings.Contains(messages(view), "2 rows of dbo.Pairs have this key, not one, so Troth undid the change.") || view.Transaction.Open {
		t.Errorf("two rows: %s", messages(view))
	}
	if got := troth.result(troth.runText(tab.ID, "SELECT V FROM dbo.Pairs ORDER BY K, V"), 0); got != "10;11;20" {
		t.Errorf("the change of two rows was kept: %s", got)
	}

	// A result goes to a file as CSV.
	view = troth.runText(tab.ID, "SELECT Id, Name FROM dbo.Customers ORDER BY Id")
	path := t.TempDir() + "/customers.csv"
	done, err := troth.core.ExportResult(testContext(t), tab.ID, api.ExportWanted{Run: view.Run.Number, Format: api.ExportCSV, Path: path})
	if err != nil || done.Rows != 2 {
		t.Fatalf("%+v, %v", done, err)
	}
	if written, _ := os.ReadFile(path); string(written) != "Id,Name\r\n2,Bob's\r\n3,Cy\r\n" {
		t.Errorf("the file holds %q", written)
	}
}
