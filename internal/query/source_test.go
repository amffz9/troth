package query

import (
	"os"
	"strings"
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// sales is what is held of Sales in these tests: orders, their customers,
// and lines that belong to orders.
func sales() *m.NamesAndEdges {
	key := func(id string) m.ObjectKey { return m.ObjectKey{DB: "sales", Class: m.ClassTable, ID: id} }
	view := m.ObjectKey{DB: "sales", Class: m.ClassView, ID: "9"}
	return &m.NamesAndEdges{DefaultSchema: "dbo", Schemas: []m.Schema{{Name: "dbo"}},
		Objects: []m.Object{
			{Key: key("1"), Schema: "dbo", Name: "Orders"},
			{Key: key("2"), Schema: "dbo", Name: "Customers"},
			{Key: key("3"), Schema: "dbo", Name: "Lines"},
			{Key: view, Schema: "dbo", Name: "OpenOrders"},
		},
		Outlines: map[m.ObjectKey]m.Outline{
			key("1"): {Columns: []m.OutlineColumn{
				{Name: "Id", Type: "int", Identity: true}, {Name: "CustomerId", Type: "int", Nullable: true},
				{Name: "Total", Type: "decimal(12,2)", HasDefault: true}, {Name: "Stamp", Type: "rowversion"},
			}, Keys: []m.OutlineKey{{Name: "PK_Orders", Primary: true, Unique: true, Columns: []string{"Id"}}}},
			key("2"): {Columns: []m.OutlineColumn{{Name: "Id", Type: "int"}, {Name: "Name", Type: "nvarchar(50)"}},
				Keys: []m.OutlineKey{{Name: "PK_Customers", Primary: true, Unique: true, Columns: []string{"Id"}}}},
			key("3"): {Columns: []m.OutlineColumn{{Name: "OrderId", Type: "int"}, {Name: "LineNo", Type: "int"}},
				Keys: []m.OutlineKey{{Name: "PK_Lines", Primary: true, Unique: true, Columns: []string{"OrderId", "LineNo"}}}},
			view: {Columns: []m.OutlineColumn{{Name: "Id", Type: "int"}}},
		},
		Edges: []m.Edge{
			{Name: "FK_Orders_Customers", From: m.EdgeEnd{State: m.EndResolved, Key: key("1"), Schema: "dbo", Name: "Orders", Columns: []string{"CustomerId"}},
				To: m.EdgeEnd{State: m.EndResolved, Key: key("2"), Schema: "dbo", Name: "Customers", Columns: []string{"Id"}}},
			{Name: "FK_Lines_Orders", From: m.EdgeEnd{State: m.EndResolved, Key: key("3"), Schema: "dbo", Name: "Lines", Columns: []string{"OrderId"}},
				To: m.EdgeEnd{State: m.EndResolved, Key: key("1"), Schema: "dbo", Name: "Orders", Columns: []string{"Id"}}},
		},
	}
}

// ordersServer answers like a server with three orders. A change reports
// changed rows, as many as set; a SELECT with WHERE finds the order 1002 with
// the total that the last UPDATE wrote.
type ordersServer struct {
	// tableID, if set, is where the server says it read the columns of a
	// SELECT from, as PostgreSQL does (m.QueryColumn.TableID).
	tableID string
	changes int64
	total   string
	heard   []string
}

func (s *ordersServer) answer(database string, statement sqltext.Statement, text string, receive m.QueryReceiver) *m.QueryMessage {
	s.heard = append(s.heard, text)
	value := func(text string) m.QueryValue { return &text }
	columns := []m.QueryColumn{{Name: "Id", Type: "int"}, {Name: "CustomerId", Type: "int"}, {Name: "Total", Type: "decimal(12,2)"}, {Name: "Stamp", Type: "binary(8)"}}
	for i := range columns {
		columns[i].TableID = s.tableID
	}
	switch statement.First {
	case "SELECT":
		if strings.Contains(text, "@x =") {
			return nil // sets a variable, and gives no result
		}
		if strings.Contains(text, "WHERE [Id]") {
			receive.Columns(columns)
			receive.Row([]m.QueryValue{value("1002"), nil, value(s.total), value("0x0000000000000002")})
			return nil
		}
		if strings.Contains(text, "Total AS") {
			columns[2].Name = "t"
		}
		if !strings.Contains(text, "*") {
			columns = columns[:3]
		}
		if strings.Contains(text, "OpenOrders") {
			columns = columns[:1]
		}
		receive.Columns(columns)
		receive.Row([]m.QueryValue{value("1001"), value("7"), value("12.50"), value("0x0000000000000001")}[:len(columns)])
		receive.Row([]m.QueryValue{value("1002"), nil, value("3.00"), value("0x0000000000000002")}[:len(columns)])
	case "UPDATE":
		if _, after, ok := strings.Cut(text, "[Total] = N'"); ok {
			s.total, _, _ = strings.Cut(after, "'")
		}
		receive.Affected(s.changes)
	default:
		receive.Affected(s.changes)
	}
	return nil
}

func salesWorld(t *testing.T) (*world, *ordersServer, api.QueryID) {
	w := newWorld(t)
	server := &ordersServer{changes: 1}
	w.names, w.reply = sales(), server.answer
	return w, server, w.open("sales")
}

// Only a SELECT of one table with its own columns is traced to the table.
func TestResultsAreTracedToTheirTable(t *testing.T) {
	w, _, id := salesWorld(t)
	cases := map[string]string{
		"SELECT * FROM dbo.Orders":                                               "Id CustomerId Total Stamp",
		"SELECT TOP 5 o.Id, o.CustomerId, Total AS t FROM Orders AS o":           "Id CustomerId -",
		"SELECT Id, CustomerId, Total FROM Sales.dbo.Orders WHERE Id > 1":        "Id CustomerId Total",
		"SELECT * FROM dbo.Orders o JOIN dbo.Customers c ON c.Id = o.CustomerId": "The SELECT reads more than one table.",
		"SELECT Id, CustomerId, Total + 1 FROM dbo.Orders":                       "worked out",
		"SELECT DISTINCT Id, CustomerId, Total FROM dbo.Orders":                  "groups rows",
		"SELECT * FROM dbo.Missing":                                              "not among the names",
		"EXEC dbo.P; SELECT * FROM dbo.Orders":                                   "cannot tell which statement",
		"DECLARE @x int; SELECT @x = 1; SELECT * FROM dbo.Orders":                "Id CustomerId Total Stamp",
		"SELECT * FROM dbo.Orders WHERE Id IN (SELECT 1)":                        "subqueries",
	}
	for text, want := range cases {
		view := w.run(id, text)
		result := view.Run.Results[len(view.Run.Results)-1]
		got := result.NoSource
		if result.Source != nil {
			var names []string
			for _, column := range result.Source.Columns {
				names = append(names, map[bool]string{true: "-", false: column}[column == ""])
			}
			got = strings.Join(names, " ")
			if result.Source.Key == nil || result.Source.Key.Name != "PK_Orders" || len(result.Source.Links) != 2 {
				t.Errorf("%s: key %+v, links %+v", text, result.Source.Key, result.Source.Links)
			}
		}
		if !strings.Contains(got, want) {
			t.Errorf("%s\n got %q\nwant %q", text, got, want)
		}
	}
}

// From a row, a foreign key leads to the row it names and to the rows that
// name it; a NULL leads nowhere. Values that the server gives cannot be
// changed.
func TestRowActionsAndFollowingKeys(t *testing.T) {
	w, _, id := salesWorld(t)
	view := w.run(id, "SELECT * FROM dbo.Orders")
	source := view.Run.Results[0].Source
	if source.Links[0].Label != "Go to dbo.Customers (FK_Orders_Customers)" || source.Links[1].Label != "Rows of dbo.Lines that reference this" || source.Fixed != "" {
		t.Fatalf("source %+v", source)
	}
	row := api.RowWanted{Run: view.Run.Number, Row: 0}
	actions, err := w.engine.RowActions(t.Context(), id, row)
	if err != nil || actions.Links[0].Off != "" || actions.Change != "" || actions.Cells[2] != "" {
		t.Fatalf("%+v, %v", actions, err)
	}
	wantText(t, actions.Cells[0], "identity")
	wantText(t, actions.Cells[3], "changes by itself")
	if len(actions.New) != 2 || actions.New[0].Name != "CustomerId" || !actions.New[1].Default {
		t.Errorf("new row: %+v", actions.New)
	}
	followed, err := w.engine.FollowKey(t.Context(), id, api.FollowWanted{RowWanted: row, Link: 0})
	if err != nil || followed.Database != "sales" || !strings.Contains(followed.Text, "FROM [dbo].[Customers]\nWHERE [Id] = 7;") {
		t.Errorf("%+v, %v", followed, err)
	}
	followed, _ = w.engine.FollowKey(t.Context(), id, api.FollowWanted{RowWanted: row, Link: 1})
	wantText(t, followed.Text, "FROM [dbo].[Lines]\nWHERE [OrderId] = 1001;")

	// Without a row, only what the result allows: a row can be added.
	actions, err = w.engine.RowActions(t.Context(), id, api.RowWanted{Run: view.Run.Number, Row: -1})
	if err != nil || actions.Add != "" || len(actions.New) != 2 || len(actions.Links) != 0 {
		t.Errorf("without a row: %+v, %v", actions, err)
	}
	wantText(t, actions.Change, "No row is marked")

	row.Row = 1
	actions, _ = w.engine.RowActions(t.Context(), id, row)
	wantText(t, actions.Links[0].Off, "CustomerId is NULL")
	if _, err := w.engine.FollowKey(t.Context(), id, api.FollowWanted{RowWanted: row, Link: 0}); err == nil {
		t.Error("a NULL key was followed")
	}

	view = w.run(id, "SELECT Id FROM dbo.OpenOrders")
	actions, _ = w.engine.RowActions(t.Context(), id, api.RowWanted{Run: view.Run.Number})
	wantText(t, actions.Change, "is a view")
}

func editRow(t *testing.T, w *world, id api.QueryID, edit api.RowEdit) api.QueryView {
	t.Helper()
	if _, err := w.engine.EditRow(t.Context(), id, edit); err != nil {
		t.Fatal(err)
	}
	return w.until(id, "the change is done", func(view api.QueryView) bool { return view.Run.Editing == "" })
}

func rowsOf(t *testing.T, w *world, id api.QueryID, run int) string {
	t.Helper()
	rows, err := w.engine.QueryRows(t.Context(), id, api.RowsWanted{Run: run, Count: 10})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, row := range rows.Rows {
		var values []string
		for _, value := range row {
			values = append(values, map[bool]string{true: "NULL"}[value == nil]+deref(value))
		}
		lines = append(lines, strings.Join(values, ","))
	}
	return strings.Join(lines, ";")
}

func deref(value m.QueryValue) string {
	if value == nil {
		return ""
	}
	return *value
}

// A change of one row opens a transaction, is shown with its SQL, and the row
// is read back; the result stays.
func TestEditingARow(t *testing.T) {
	w, server, id := salesWorld(t)
	view := w.run(id, "SELECT * FROM dbo.Orders")
	run := view.Run.Number
	view = editRow(t, w, id, api.RowEdit{RowWanted: api.RowWanted{Run: run, Row: 1}, Kind: api.EditUpdate, Values: []api.CellValue{{Column: 2, Text: "99.95"}}})
	messages := texts(view)
	wantText(t, messages, "UPDATE [Sales].[dbo].[Orders]\nSET [Total] = @v1\nWHERE [Id] = @k1;\n-- @v1 = N'99.95', @k1 = N'1002'")
	wantText(t, messages, "1 row of dbo.Orders changed. Troth opened a transaction for it")
	if !view.Transaction.Open || view.Transaction.Rows != 1 || view.Run.Number != run || view.Run.Results[0].Changes != 1 {
		t.Errorf("transaction %+v, run %d, results %+v", view.Transaction, view.Run.Number, view.Run.Results)
	}
	if got := rowsOf(t, w, id, run); got != "1001,7,12.50,0x0000000000000001;1002,NULL,99.95,0x0000000000000002" {
		t.Errorf("rows %s", got)
	}

	// A row named under an old count of changes may stand at another index
	// now, so it is refused (review S12).
	if _, err := w.engine.EditRow(t.Context(), id, api.RowEdit{RowWanted: api.RowWanted{Run: run, Row: 0}, Kind: api.EditDelete}); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Errorf("a row named under a stale count: %v", err)
	}

	// Inside a transaction that is open, a change of two rows is undone back
	// to a savepoint, and the transaction stays.
	server.changes = 2
	view = editRow(t, w, id, api.RowEdit{RowWanted: api.RowWanted{Run: run, Row: 0, Changes: 1}, Kind: api.EditDelete})
	wantText(t, texts(view), "2 rows of dbo.Orders have this key, not one, so Troth undid the change.")
	if !view.Transaction.Open || view.Transaction.Rows != 1 || w.count("SAVE TRANSACTION troth_edit;") != 1 || w.count("ROLLBACK TRANSACTION troth_edit;") != 1 {
		t.Errorf("transaction %+v, sent %q", view.Transaction, w.userText())
	}
	if _, err := w.engine.EndTransaction(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	w.until(id, "the rollback", func(view api.QueryView) bool { return !view.Transaction.Open })

	// Without one, Troth's own transaction is rolled back.
	view = editRow(t, w, id, api.RowEdit{RowWanted: api.RowWanted{Run: run, Row: 0, Changes: 1}, Kind: api.EditDelete})
	if view.Transaction.Open || rowsOf(t, w, id, run) == "" || !strings.Contains(texts(view), "undid") {
		t.Errorf("after two rows: %+v, %s", view.Transaction, texts(view))
	}

	// Kept at once: a change of one row is committed, a deleted row leaves the
	// result, and an added row joins it with the identity it was given.
	server.changes = 1
	w.engine.SetTransactionMode(t.Context(), id, api.KeepAtOnce)
	view = editRow(t, w, id, api.RowEdit{RowWanted: api.RowWanted{Run: run, Row: 0, Changes: 1}, Kind: api.EditDelete})
	wantText(t, texts(view), "1 row of dbo.Orders deleted and kept.")
	view = editRow(t, w, id, api.RowEdit{RowWanted: api.RowWanted{Run: run}, Kind: api.EditInsert, Values: []api.CellValue{{Column: 1, Null: true}}})
	wantText(t, texts(view), "INSERT INTO [Sales].[dbo].[Orders] ([CustomerId])\nVALUES (NULL);")
	if view.Transaction.Open || view.Run.Results[0].Rows != 2 || view.Run.Results[0].Changes != 3 {
		t.Errorf("after the insert: %+v, %+v", view.Transaction, view.Run.Results[0])
	}
	if !strings.Contains(strings.Join(server.heard, "\n"), "WHERE [Id] = N'5001'") {
		t.Errorf("the new row was not read back by its identity: %q", server.heard)
	}

	// What the server gives cannot be set.
	if _, err := w.engine.EditRow(t.Context(), id, api.RowEdit{RowWanted: api.RowWanted{Run: run, Changes: 3}, Kind: api.EditUpdate, Values: []api.CellValue{{Column: 0, Text: "1"}}}); err == nil || !strings.Contains(err.Error(), "identity") {
		t.Error("an identity value was changed")
	}
}

// A change passes the gate like any text: nothing is sent where only reading
// is allowed.
func TestEditingPassesTheGate(t *testing.T) {
	w, _, id := salesWorld(t)
	view := w.run(id, "SELECT * FROM dbo.Orders")
	w.set(func() {
		for i := range w.databases {
			if w.databases[i].ID == "sales" {
				w.databases[i].ReadOnly = true
			}
		}
	})
	w.until(id, "the login is known to read only", func(view api.QueryView) bool { return view.Right.Allow })
	before := len(w.userText())
	if _, err := w.engine.EditRow(t.Context(), id, api.RowEdit{RowWanted: api.RowWanted{Run: view.Run.Number}, Kind: api.EditDelete}); err == nil || err.Error() != "Sales is read-only in Troth" {
		t.Errorf("the change was started: %v", err)
	}
	if sent := w.userText(); len(sent) != before {
		t.Errorf("sent %q", sent[before:])
	}
}

// The held rows are written in each format, with a note when more exist.
func TestExportFormats(t *testing.T) {
	w, _, id := salesWorld(t)
	w.set(func() {
		w.reply = func(_ string, _ sqltext.Statement, _ string, receive m.QueryReceiver) *m.QueryMessage {
			value := func(text string) m.QueryValue { return &text }
			receive.Columns([]m.QueryColumn{{Name: "Id", Type: "int", Numeric: true}, {Name: "Note", Type: "nvarchar(20)"}, {Name: "Id", Type: "decimal(5,2)", Numeric: true}})
			receive.Row([]m.QueryValue{value("1"), value("a,\"b\"\nc"), value("-0.10")})
			receive.Row([]m.QueryValue{value("2"), value(""), nil})
			receive.Row([]m.QueryValue{value("3"), nil, value("1.00")})
			return nil
		}
	})
	if _, err := w.engine.RunQuery(t.Context(), id, api.QueryInput{Text: "SELECT 1", Limit: 2}); err != nil {
		t.Fatal(err)
	}
	run := w.ended(id).Run.Number
	text := func(format api.ExportFormat, table string) (string, string) {
		t.Helper()
		done, err := w.engine.ResultText(t.Context(), id, api.ExportWanted{Run: run, Format: format, Table: table})
		if err != nil {
			t.Fatal(err)
		}
		return done.Text, done.Note
	}
	csv, note := text(api.ExportCSV, "")
	if csv != "Id,Note,Id\r\n1,\"a,\"\"b\"\"\nc\",-0.10\r\n2,\"\",\r\n" || note != "2 rows of more; run the query again with a higher limit for all." {
		t.Errorf("csv %q, note %q", csv, note)
	}
	if tsv, _ := text(api.ExportTSV, ""); tsv != "Id\tNote\tId\r\n1\t\"a,\"\"b\"\"\nc\"\t-0.10\r\n2\t\"\"\t\r\n" {
		t.Errorf("tsv %q", tsv)
	}
	if json, _ := text(api.ExportJSON, ""); json != "[\n  {\"Id\": 1, \"Note\": \"a,\\\"b\\\"\\nc\", \"Id (2)\": -0.10},\n  {\"Id\": 2, \"Note\": \"\", \"Id (2)\": null}\n]\n" {
		t.Errorf("json %q", json)
	}
	if sql, _ := text(api.ExportSQL, "dbo.[My Table]"); !strings.HasPrefix(sql, "INSERT INTO [dbo].[My Table] ([Id], [Note], [Id]) VALUES (1, N'a,\"b\"\nc', -0.10);\n") {
		t.Errorf("sql %q", sql)
	}
	if _, err := w.engine.ResultText(t.Context(), id, api.ExportWanted{Run: run, Format: api.ExportSQL, Table: "x; DROP"}); err == nil {
		t.Error("a table name that is not one was taken")
	}
}

// A file appears whole, where the user chose, and replaces another only when
// asked to.
func TestExportToAFile(t *testing.T) {
	w, _, id := salesWorld(t)
	run := w.run(id, "SELECT * FROM dbo.Orders").Run.Number
	path := t.TempDir() + "/orders.sql"
	wanted := api.ExportWanted{Run: run, Format: api.ExportSQL, Path: path}
	done, err := w.engine.ExportResult(t.Context(), id, wanted)
	if err != nil || done.Exists || done.Rows != 2 {
		t.Fatalf("%+v, %v", done, err)
	}
	written := readFile(t, path)
	if want := "SET IDENTITY_INSERT [dbo].[Orders] ON;\nINSERT INTO [dbo].[Orders] ([Id], [CustomerId], [Total]) VALUES (1001, 7, 12.50);\n"; !strings.HasPrefix(written, want) {
		t.Errorf("written %q", written)
	}
	wanted.Format = api.ExportCSV
	if done, err = w.engine.ExportResult(t.Context(), id, wanted); err != nil || !done.Exists || readFile(t, path) != written {
		t.Errorf("an existing file: %+v, %v", done, err)
	}
	wanted.Replace, wanted.BOM = true, true
	if done, err = w.engine.ExportResult(t.Context(), id, wanted); err != nil || !strings.HasPrefix(readFile(t, path), "\uFEFFId,CustomerId") {
		t.Errorf("replaced: %+v, %v", done, err)
	}
	if _, err := w.engine.ExportResult(t.Context(), id, api.ExportWanted{Run: run, Format: api.ExportCSV, Path: "relative.csv"}); err == nil {
		t.Error("a file went where nobody chose")
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(written)
}
