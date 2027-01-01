package complete

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// shop is a connection with three databases. Audit and Shop both have a table
// dbo.Customers, with other columns; "Sales" is a schema of Shop and a database.
func shop() Catalog {
	return Catalog{User: "reader", Databases: []Database{
		{Name: "Shop", Own: true, Names: database(map[string]string{
			"dbo.Customers":      "Id int key, Name nvarchar(100), Email nvarchar(200) null",
			"dbo.Orders":         "Id int key, CustomerId int, Placed datetime2",
			"dbo.Order Lines":    "Id int key, OrderId int, Text nvarchar(50)",
			"Sales.Targets":      "Year int, Amount money",
			"Sales.Orders":       "SalesId int",
			"dbo.Blind":          "",
			"view dbo.Recent":    "Id int, Placed datetime2",
			"function dbo.Split": "Value nvarchar(50)",
			"function dbo.Tax":   "",
			"procedure dbo.Ship": "@Order int, @When date",
		}, "Orders.CustomerId > Customers.Id", "Order Lines.OrderId > Orders.Id")},
		{Name: "Audit", Names: database(map[string]string{
			"dbo.Customers": "Id int key, ChangedBy nvarchar(50)",
			"log.Entries":   "At datetime2, Text nvarchar(max)",
		})},
		{Name: "Sales", Names: database(map[string]string{"dbo.Regions": "Code char(2)"})},
		{Name: "Live", Refused: "It is live.", Names: database(map[string]string{"dbo.Secret": "Id int"})},
		{Name: "Unread"},
	}}
}

// database builds the names of a database. Each object is written as
// [class ]schema.name and its columns; each key as Table.Column > Table.Column,
// within dbo.
func database(objects map[string]string, keys ...string) *m.NamesAndEdges {
	names := &m.NamesAndEdges{DefaultSchema: "dbo", Outlines: map[m.ObjectKey]m.Outline{}}
	var written []string
	for name := range objects {
		written = append(written, name)
	}
	slices.Sort(written)
	byName := map[string]m.ObjectKey{}
	for i, full := range written {
		class := m.ClassTable
		for _, other := range []m.Class{m.ClassView, m.ClassFunction, m.ClassProcedure} {
			if rest, ok := strings.CutPrefix(full, string(other)+" "); ok {
				class, full = other, rest
			}
		}
		schema, name, _ := strings.Cut(full, ".")
		key := m.ObjectKey{Class: class, ID: fmt.Sprint(i + 1)}
		names.Objects = append(names.Objects, m.Object{Key: key, Schema: schema, Name: name})
		names.Outlines[key] = outline(objects[written[i]])
		if schema == "dbo" {
			byName[name] = key
		}
		if !slices.ContainsFunc(names.Schemas, func(known m.Schema) bool { return known.Name == schema }) {
			names.Schemas = append(names.Schemas, m.Schema{Name: schema})
		}
	}
	for i, key := range keys {
		from, to, _ := strings.Cut(key, " > ")
		end := func(text string) m.EdgeEnd {
			table, column, _ := strings.Cut(text, ".")
			return m.EdgeEnd{State: m.EndResolved, Key: byName[table], Schema: "dbo", Name: table, Columns: []string{column}}
		}
		names.Edges = append(names.Edges, m.Edge{Name: fmt.Sprint("FK", i+1), From: end(from), To: end(to), Trusted: true})
	}
	return names
}

func outline(columns string) m.Outline {
	var out m.Outline
	for i, text := range strings.Split(columns, ", ") {
		words := strings.Fields(text)
		if len(words) < 2 {
			continue
		}
		if strings.HasPrefix(words[0], "@") {
			out.Parameters = append(out.Parameters, m.Parameter{Ordinal: i + 1, Name: words[0], Type: words[1]})
			continue
		}
		out.Columns = append(out.Columns, m.OutlineColumn{Name: words[0], Type: words[1], Nullable: slices.Contains(words, "null")})
		if slices.Contains(words, "key") {
			out.Keys = append(out.Keys, m.OutlineKey{Name: "PK", Primary: true, Unique: true, Columns: []string{words[0]}})
		}
	}
	return out
}

// at completes a text in which | marks the cursor.
func at(text string, catalog Catalog) api.Completion {
	before, after, _ := strings.Cut(text, "|")
	return At(api.CompletionWanted{Text: before + after, At: len(utf16.Encode([]rune(before)))}, catalog)
}

// inserts lists what the suggestions would insert, without keywords.
func inserts(completion api.Completion) []string {
	var list []string
	for _, item := range completion.Items {
		if item.Kind != api.SuggestKeyword {
			list = append(list, item.Insert)
		}
	}
	return list
}

type expectation struct {
	has, hasNot string // what is inserted, separated by " ; "
}

func check(t *testing.T, cases map[string]expectation) {
	t.Helper()
	for text, want := range cases {
		completion := at(text, shop())
		got := inserts(completion)
		for _, one := range split(want.has) {
			if !slices.Contains(got, one) {
				t.Errorf("%s\n  %q is missing from %q (%s)", text, one, got, completion.Expected)
			}
		}
		for _, one := range split(want.hasNot) {
			if slices.Contains(got, one) {
				t.Errorf("%s\n  %q must not be offered", text, one)
			}
		}
	}
}

func split(list string) []string {
	if list == "" {
		return nil
	}
	return strings.Split(list, " ; ")
}

// only checks that nothing but these is offered, keywords aside.
func only(t *testing.T, cases map[string]string) {
	t.Helper()
	for text, want := range cases {
		completion := at(text, shop())
		if got := strings.Join(inserts(completion), " ; "); got != want {
			t.Errorf("%s\n  got  %q\n  want %q (%s)", text, got, want, completion.Expected)
		}
	}
}

// Names are offered level by level, as they are written: Database.schema.table.
func TestFullNames(t *testing.T) {
	check(t, map[string]expectation{
		"SELECT * FROM |":                          {has: "dbo.Customers ; dbo.[Order Lines] ; dbo.Recent ; dbo.Split( ; Sales.Targets ; Audit. ; Sales. ; dbo.", hasNot: "Live. ; dbo.Tax( ; dbo.Ship"},
		"SELECT * FROM Audit.|":                    {has: "dbo. ; log.", hasNot: "Entries ; Customers ; Audit."},
		"SELECT * FROM Audit.dbo.|":                {has: "Customers", hasNot: "Orders ; Entries"},
		"SELECT * FROM Audit..|":                   {has: "Customers", hasNot: "Orders ; Entries"},
		"SELECT * FROM Audit.log.En|":              {has: "Entries"},
		"SELECT * FROM [Audit].[dbo].[Cu|":         {has: "Customers"},
		"SELECT * FROM dbo.|":                      {has: "Customers ; [Order Lines]", hasNot: "Targets"},
		"SELECT * FROM Sales.|":                    {has: "Targets ; dbo."}, // a schema here, and also a database
		"SELECT * FROM Live.dbo.|":                 {hasNot: "Secret"},
		"SELECT * FROM Shop.dbo.|":                 {has: "Customers"},
		"UPDATE |":                                 {has: "dbo.Customers ; Audit."},
		"INSERT INTO Audit.dbo.|":                  {has: "Customers"},
		"SELECT * FROM Audit.dbo.Customers JOIN |": {has: "Shop.dbo.Orders", hasNot: "dbo.Orders"}, // follows the style of the query
	})
	if notes := at("SELECT * FROM Live.dbo.|", shop()).Notes; !slices.Contains(notes, "Nothing from Live. It is live.") {
		t.Errorf("notes %q do not say why", notes)
	}
	if notes := at("SELECT * FROM Unread.dbo.|", shop()).Notes; !slices.Contains(notes, "The names in Unread are not read yet.") {
		t.Errorf("notes %q do not say that names are missing", notes)
	}
	full := At(api.CompletionWanted{Text: "SELECT * FROM ", At: 14, FullNames: true}, shop())
	if got := inserts(full); !slices.Contains(got, "Shop.dbo.Orders") || slices.Contains(got, "dbo.Orders") {
		t.Errorf("with the setting for full names: %q", got)
	}
}

// A column behind a full name belongs to the table with exactly that name.
func TestColumnsByFullName(t *testing.T) {
	from := " FROM Shop.dbo.Customers JOIN Audit.dbo.Customers ON 1 = 1"
	only(t, map[string]string{
		"SELECT Audit.dbo.Customers.|" + from: "Id ; ChangedBy",
		"SELECT Shop.dbo.Customers.|" + from:  "Id ; Name ; Email",
		"SELECT Audit..Customers.|" + from:    "Id ; ChangedBy",
		"SELECT Live.dbo.Customers.|" + from:  "",
		"SELECT log.Customers.|" + from:       "",
	})
}

// The table of section 10.2: what AS means at each place.
func TestAliases(t *testing.T) {
	only(t, map[string]string{
		"SELECT o.| FROM dbo.Orders AS o":                                      "Id ; CustomerId ; Placed",
		"SELECT o.Pl| FROM dbo.Orders o":                                       "Placed",
		"SELECT Orders.| FROM dbo.Orders AS o":                                 "", // the alias is the only name
		"SELECT x.| FROM (SELECT Id, Placed AS Day FROM dbo.Orders) x":         "Id ; Day",
		"SELECT x.| FROM (SELECT * FROM dbo.Orders) AS x (A, B, C)":            "A ; B ; C",
		"WITH r AS (SELECT Id, Name FROM dbo.Customers) SELECT r.| FROM r":     "Id ; Name",
		"WITH r (X) AS (SELECT Id FROM dbo.Customers) SELECT y.| FROM r y":     "X",
		"SELECT x.| FROM (SELECT Id AS 'OrderNo', No2 = Id FROM dbo.Orders) x": "OrderNo ; No2",
		"SELECT Id AS |":                         "",
		"SELECT * FROM dbo.Orders AS |":          "",
		"SELECT Id AS Cu| FROM dbo.Orders":       "",
		"WITH x (|":                              "",
		"UPDATE o SET o.| FROM dbo.Orders AS o":  "Id ; CustomerId ; Placed",
		"DELETE o FROM dbo.Orders o WHERE o.Cu|": "CustomerId",
		"SELECT v.| FROM dbo.Split('a') AS v":    "Value",
	})
	check(t, map[string]expectation{
		"SELECT CAST(Id AS |":                                                      {has: "int ; nvarchar(max)", hasNot: "dbo.Orders"},
		"SELECT Id AS No FROM dbo.Orders ORDER BY |":                               {has: "No ; Id"},
		"SELECT Id AS No FROM dbo.Orders WHERE |":                                  {has: "Id", hasNot: "No"},
		"WITH r AS (SELECT 1 AS One) SELECT * FROM |":                              {has: "r"},
		"SELECT * FROM dbo.Orders o CROSS APPLY (SELECT o.| FROM dbo.Customers) x": {has: "Placed"},
	})
}

// A bare name is offered only when it can mean one thing (X13).
func TestBareNames(t *testing.T) {
	check(t, map[string]expectation{
		"SELECT | FROM dbo.Orders":                                 {has: "Id ; Placed ; Id, CustomerId, Placed"},
		"SELECT | FROM dbo.Orders o JOIN dbo.Customers c ON 1 = 1": {has: "o.Id ; c.Id ; c.Name", hasNot: "Id ; Name"},
		"SELECT | FROM dbo.Orders o JOIN #t ON 1 = 1":              {has: "o.Id", hasNot: "Id"},
		"SELECT | FROM dbo.Orders o JOIN Unread.dbo.T t ON 1 = 1":  {has: "o.Id ; t.", hasNot: "Id"},
		"SELECT | FROM dbo.Blind":                                  {hasNot: "Id"},
	})
}

// An inner query sees the outer one's tables, but not before it has its own.
func TestInnerQueries(t *testing.T) {
	check(t, map[string]expectation{
		"SELECT * FROM dbo.Orders o WHERE EXISTS (SELECT | FROM dbo.Customers c)":    {has: "c.Id ; o.Placed"},
		"SELECT * FROM dbo.Orders o WHERE EXISTS (SELECT |)":                         {hasNot: "Placed ; o.Placed"},
		"SELECT * FROM dbo.Orders o WHERE EXISTS (SELECT o.|)":                       {hasNot: "Placed"},
		"SELECT * FROM dbo.Orders o JOIN (SELECT | FROM dbo.Customers c) x ON 1 = 1": {has: "Name", hasNot: "o.Placed ; Placed"},
		"SELECT Id FROM dbo.Orders UNION SELECT | FROM dbo.Customers":                {has: "Name", hasNot: "Placed ; Orders.Placed"},
	})
	inner := at("SELECT * FROM dbo.Orders o WHERE EXISTS (SELECT |)", shop())
	if len(inner.Left) == 0 || inner.Left[0].What != "o" {
		t.Errorf("left out %v, want the outer query's o", inner.Left)
	}
}

func TestJoins(t *testing.T) {
	check(t, map[string]expectation{
		"SELECT * FROM dbo.Customers c JOIN |":                       {has: "dbo.Orders AS o ON o.CustomerId = c.Id", hasNot: "dbo.Orders AS o ON o.Id = c.CustomerId"},
		"select * from dbo.Customers c join |":                       {has: "dbo.Orders as o on o.CustomerId = c.Id"},
		"SELECT * FROM dbo.Customers o JOIN |":                       {has: "dbo.Orders AS o2 ON o2.CustomerId = o.Id"},
		"SELECT * FROM dbo.Customers c JOIN dbo.Orders o ON |":       {has: "o.CustomerId = c.Id ; o.Id"},
		"SELECT * FROM dbo.Orders o JOIN dbo.Customers c ON |":       {has: "c.Id = o.CustomerId"},
		"SELECT * FROM dbo.Orders o JOIN dbo.[Order Lines] l ON |":   {has: "l.OrderId = o.Id"},
		"SELECT * FROM dbo.Orders o JOIN Audit.dbo.Customers c ON |": {has: "c.ChangedBy", hasNot: "c.Id = o.CustomerId"}, // a key never leaves its database
	})
}

// Where the text cannot be placed, only keywords are offered (X15).
func TestUnplacedText(t *testing.T) {
	for _, text := range []string{"SELECT a) FROM |", "CREATE TABLE x (|", "GRANT |", "SELECT * FROM dbo.Orders o WHERE o..|"} {
		completion := at(text, shop())
		if got := inserts(completion); len(got) > 0 {
			t.Errorf("%s offers %q", text, got)
		}
	}
	only(t, map[string]string{"SELECT 'dbo.|'": "", "-- FROM |": "", "SELECT /* dbo.| */ 1": "", "SELECT @x|": "", "SELECT 12|": ""})
}

func TestInsertUseAndExec(t *testing.T) {
	catalog := shop()
	names := catalog.Databases[0].Names
	for key, known := range names.Outlines {
		if len(known.Columns) > 0 && known.Columns[0].Name == "Id" {
			known.Columns[0].Identity = true
			names.Outlines[key] = known
		}
	}
	insert := at("INSERT INTO dbo.Orders (|", catalog)
	if got := strings.Join(inserts(insert), " ; "); got != "CustomerId ; Placed" || len(insert.Left) != 1 {
		t.Errorf("insert offers %q and leaves out %v", got, insert.Left)
	}
	only(t, map[string]string{
		"USE |":         "Shop; ; Audit; ; Sales; ; Unread;",
		"EXEC |":        "dbo.Ship @Order = , @When =",
		"EXEC dbo.|":    "Ship @Order = , @When =",
		"EXEC Audit..|": "",
	})
}

// Only the statement at the cursor counts, and what is typed decides the order.
func TestPlaceAndOrder(t *testing.T) {
	only(t, map[string]string{
		"SELECT * FROM dbo.Customers; SELECT cu| FROM dbo.Orders":             "CustomerId",
		"SELECT Text FROM dbo.[Order Lines]\nGO\nSELECT Pla| FROM dbo.Orders": "Placed",
		"SELECT '😀', o.Pla| FROM dbo.Orders o":                                "Placed",
	})
	completion := at("SELECT * FROM dbo.Orders o WHERE o.id|X", shop())
	if completion.From != 35 || completion.To != 38 {
		t.Errorf("replaces %d to %d, want 35 to 38", completion.From, completion.To)
	}
	if got := inserts(at("SELECT o.id| FROM dbo.Orders o", shop())); strings.Join(got, " ; ") != "Id ; CustomerId" {
		t.Errorf("the exact name must come first: %q", got)
	}
	start := at("sel|", shop())
	if len(start.Items) == 0 || start.Items[0].Insert != "SELECT " {
		t.Errorf("the start of a statement offers %v", start.Items)
	}
}

// Below a USE, a name without its database could be in either one (X14).
func TestBelowUse(t *testing.T) {
	check(t, map[string]expectation{
		"USE Audit; SELECT * FROM |":                  {has: "Shop.dbo.Customers ; Audit.", hasNot: "dbo.Customers ; dbo."},
		"USE Audit; SELECT * FROM dbo.|":              {hasNot: "Customers ; Orders"},
		"USE Audit; SELECT | FROM dbo.Customers":      {hasNot: "Id ; Name ; ChangedBy ; Customers.Id"},
		"USE Audit; SELECT | FROM Shop.dbo.Customers": {has: "Name", hasNot: "ChangedBy"},
		"USE Shop; SELECT | FROM dbo.Customers":       {has: "Name"},
		"SELECT | FROM dbo.Customers; USE Audit":      {has: "Name"},
		"USE Audit; USE Shop; SELECT * FROM dbo.|":    {has: "Customers"},
	})
}

// What is held can be old. That is said wherever it is used.
func TestOldNames(t *testing.T) {
	catalog := shop()
	catalog.Databases[0].Old = "Names in Shop are from 9:00 and may have changed."
	for _, text := range []string{"SELECT * FROM |", "SELECT | FROM dbo.Orders", "SELECT o.| FROM dbo.Orders o"} {
		if notes := at(text, catalog).Notes; !slices.Contains(notes, catalog.Databases[0].Old) {
			t.Errorf("%s: notes %q do not say that the names are old", text, notes)
		}
	}
}

func TestNeverFails(t *testing.T) {
	text := "WITH x (A) AS (SELECT TOP (5) a.[b c] FROM Audit..Customers a CROSS APPLY dbo.Split(1) g) UPDATE t SET a = 1 FROM x t JOIN dbo.Orders ON x.A = 1; INSERT INTO dbo.Orders (Id) EXEC dbo.Ship"
	catalog := shop()
	for from := range len(text) {
		for end := from; end <= len(text); end += 3 {
			At(api.CompletionWanted{Text: text[from:end], At: (end - from) / 2}, catalog)
			At(api.CompletionWanted{Text: text[from:end], At: end - from}, catalog)
		}
	}
	At(api.CompletionWanted{Text: "SELECT ", At: 900}, catalog)
	At(api.CompletionWanted{Text: "SELECT ", At: -1}, Catalog{})
}

func TestOutputOf(t *testing.T) {
	cases := map[string]string{
		"SELECT * FROM dbo.Orders": "Id int, CustomerId int, Placed datetime2",
		"SELECT o.Id AS No, c.*, 1 + 1 FROM dbo.Orders o, Audit..Customers c": "No int, Id int, ChangedBy nvarchar(50),  ",
		"WITH x AS (SELECT Placed FROM dbo.Orders) SELECT * FROM x":           "Placed datetime2",
		"SELECT COUNT(*) AS Many FROM dbo.Nothing":                            "Many , unknown dbo.Nothing",
	}
	for text, want := range cases {
		out := OutputOf(sqltext.Statements(text)[0], shop())
		var parts []string
		for _, column := range out.Columns {
			parts = append(parts, column.Name+" "+column.Type)
		}
		if out.Unknown != "" {
			parts = append(parts, "unknown "+out.Unknown)
		}
		if got := strings.Join(parts, ", "); got != want {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
}

// The engine's own functions are offered where a value stands, by the engine
// and from the first letter, and need no database.
func TestBuiltInFunctions(t *testing.T) {
	labels := func(d *sqltext.Dialect, text string) []string {
		at := strings.Index(text, "|")
		got := At(api.CompletionWanted{Text: strings.Replace(text, "|", "", 1), At: at}, WithoutNames(d))
		var out []string
		for _, item := range got.Items {
			if item.BuiltIn {
				out = append(out, item.Insert)
			}
		}
		return out
	}
	for _, c := range []struct {
		d    *sqltext.Dialect
		text string
		want []string
	}{
		{sqltext.TSQL, "SELECT dated| FROM t", []string{"DATEDIFF("}},
		{sqltext.TSQL, "SELECT * FROM t WHERE x = getu|", []string{"GETUTCDATE("}},
		{sqltext.MySQL, "select group_c| from t", []string{"group_concat("}}, // written as the keywords are
		{sqltext.PostgreSQL, "SELECT date_t| FROM t", []string{"date_trunc("}},
		{sqltext.SQLite, "SELECT strf| FROM t", []string{"strftime("}},
		{sqltext.PostgreSQL, "SELECT dated| FROM t", nil},            // SQL Server's, not PostgreSQL's
		{sqltext.TSQL, "SELECT cou| FROM t", []string{"COUNT_BIG("}}, // COUNT is offered as a keyword already
		{sqltext.TSQL, "SELECT | FROM t", nil},                       // nothing typed yet
		{sqltext.TSQL, "SELECT * FROM dat|", nil},                    // a table stands here
	} {
		if got := labels(c.d, c.text); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.text, got, c.want)
		}
	}
	// Keywords and types come without a database too.
	got := At(api.CompletionWanted{Text: "SEL", At: 3}, WithoutNames(sqltext.TSQL))
	if len(got.Items) == 0 || got.Items[0].Label != "SELECT" {
		t.Errorf("keywords without a database: %+v", got.Items)
	}
}

// Right after a * that stands for columns, the names it stands for are
// offered in its place, as an editor's "expand column list" does.
func TestStarIsWrittenOut(t *testing.T) {
	only(t, map[string]string{
		"SELECT *| FROM dbo.Orders":                 "Id, CustomerId, Placed",
		"select *| from dbo.Orders o":               "Id, CustomerId, Placed",
		"SELECT o.*| FROM dbo.Orders o":             "o.Id, o.CustomerId, o.Placed",
		"SELECT DISTINCT *| FROM dbo.Orders":        "Id, CustomerId, Placed",
		"SELECT TOP 5 *| FROM dbo.Orders":           "Id, CustomerId, Placed",
		"SELECT TOP (5) PERCENT *| FROM dbo.Orders": "Id, CustomerId, Placed",
		"SELECT o.Id, *| FROM dbo.Orders o":         "Id, CustomerId, Placed",
		"SELECT *| FROM dbo.[Order Lines]":          "Id, OrderId, Text",
		// Every table of the query, in the order of FROM, each column with its table.
		"SELECT *| FROM dbo.Orders o JOIN dbo.Customers c ON c.Id = o.CustomerId":   "o.Id, o.CustomerId, o.Placed, c.Id, c.Name, c.Email",
		"SELECT c.*| FROM dbo.Orders o JOIN dbo.Customers c ON c.Id = o.CustomerId": "c.Id, c.Name, c.Email",
		// An inner query has its own tables.
		"SELECT Id FROM dbo.Orders WHERE CustomerId IN (SELECT *| FROM Sales.Targets)": "Year, Amount",
		// NATURAL and USING give the shared columns once; only table.* is certain there.
		"SELECT *| FROM dbo.Orders o JOIN dbo.Customers c USING (Id)":                     "",
		"SELECT *| FROM dbo.Orders o NATURAL JOIN dbo.Customers c":                        "",
		"SELECT c.*| FROM dbo.Orders o JOIN dbo.Customers c USING (Id)":                   "c.Id, c.Name, c.Email",
		"SELECT d.*| FROM (SELECT * FROM dbo.Orders o JOIN dbo.Customers c USING (Id)) d": "",
		// A query without a name has columns too, and no name to write before them.
		"SELECT *| FROM (SELECT Id, Placed FROM dbo.Orders)":              "Id, Placed",
		"SELECT *| FROM dbo.Customers c, (SELECT Placed FROM dbo.Orders)": "",
		// Columns that are not known are not made up.
		"SELECT *| FROM dbo.Blind":      "",
		"SELECT x.*| FROM dbo.Orders o": "",
		"SELECT *|":                     "",
	})
	// The whole of table.* is replaced, and nothing else.
	whole := at("SELECT o.Id,  o.*| FROM dbo.Orders o", shop())
	if whole.From != 14 || whole.To != 17 || whole.Expected != "the columns that * stands for" {
		t.Errorf("replaces %d to %d (%s), want 14 to 17", whole.From, whole.To, whole.Expected)
	}
	// A * that multiplies or counts is left as it is: columns are offered after it, not instead of it.
	for _, text := range []string{
		"SELECT Id *| FROM dbo.Orders", "SELECT DISTINCT Id *| FROM dbo.Orders", "SELECT TOP 5 Id *| FROM dbo.Orders",
		"SELECT COUNT(*|) FROM dbo.Orders", "SELECT (Id) *| FROM dbo.Orders", "SELECT 2 *| FROM dbo.Orders",
		"SELECT Id FROM dbo.Orders WHERE Id = 2 *|",
	} {
		completion := at(text, shop())
		if completion.From != completion.To || slices.Contains(inserts(completion), "Id, CustomerId, Placed") {
			t.Errorf("%s\n  the * was taken for columns: %d to %d, %q", text, completion.From, completion.To, inserts(completion))
		}
	}
	if notes := at("SELECT *| FROM dbo.Blind", shop()).Notes; len(notes) == 0 || !strings.Contains(strings.Join(notes, " "), "cannot be written out") {
		t.Errorf("an unknown table says why not: %q", notes)
	}
}
