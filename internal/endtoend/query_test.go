package endtoend

import (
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

// setEnvironment declares what a database is, as the user does.
func (troth *tool) setEnvironment(profile model.ProfileID, database string, environment model.Environment) {
	troth.t.Helper()
	if err := troth.core.SetEnvironment(testContext(troth.t), profile, troth.database(profile, database).ID, environment); err != nil {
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
		troth.setEnvironment(profile, name, model.EnvDev)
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
	troth.setEnvironment(profile, "E2E_Changes", model.EnvDev)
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

// On live, nothing but reading is ever sent, and a login that could change
// something needs a permission first.
func TestQueryOnLive(t *testing.T) {
	server := shared(t)
	makeDatabase(t, server, "E2E_Live", "CREATE TABLE dbo.Orders (Id int PRIMARY KEY)", "INSERT dbo.Orders VALUES (1), (2)")
	troth := startTool(t)
	profile := troth.addConnection("Live", server.Port, "sa", server.Password)
	troth.connect(profile)
	troth.setEnvironment(profile, "E2E_Live", model.EnvLive)
	tab := troth.openQuery(profile, troth.readNames(profile, "E2E_Live"))
	if tab.Right.Allow || !tab.Right.MayAllow || len(tab.Right.Rights) == 0 {
		t.Fatalf("sa on live: %+v", tab.Right)
	}
	if _, err := troth.core.AllowOnLive(testContext(t), tab.ID); err != nil {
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
