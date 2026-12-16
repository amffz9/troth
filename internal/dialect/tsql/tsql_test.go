package tsql

import (
	"strconv"
	"strings"
	"testing"

	m "troth/internal/model"
)

func TestQuoteIdent(t *testing.T) {
	cases := map[string]string{
		"Orders":     "[Orders]",
		"a]b":        "[a]]b]",
		"]]":         "[]]]]]",
		"with space": "[with space]",
		"x[y":        "[x[y]",
	}
	for in, want := range cases {
		if got := QuoteIdent(in); got != want {
			t.Errorf("QuoteIdent(%q) = %q, want %q", in, got, want)
		}
	}
	if got := QuoteString("it's"); got != "N'it''s'" {
		t.Errorf("QuoteString: %q", got)
	}
	if got := Qualified("dbo", "a]b"); got != "[dbo].[a]]b]" {
		t.Errorf("Qualified: %q", got)
	}
}

func orders() m.ObjectDetail {
	k := m.ObjectKey{DB: "d", Class: m.ClassTable, ID: "100", Created: "c"}
	col := func(id, ord int, name, typ string, null bool) m.Column {
		return m.Column{Key: m.ObjectKey{DB: "d", Class: m.ClassColumn, ID: itoa(id), Parent: "100"}, Ordinal: ord, Name: name, Type: typ, Nullable: null,
			Default: m.Definition{State: m.DefAbsent}, Computed: m.Definition{State: m.DefAbsent}}
	}
	id := col(1, 1, "Id", "bigint", false)
	id.Identity = &m.Identity{Seed: "1", Increment: "1"}
	num := col(2, 2, "Number", "nvarchar(20)", false)
	cust := col(3, 3, "CustomerId", "int", false)
	created := col(4, 4, "CreatedAt", "datetime2(3)", false)
	created.DefaultName = "DF_Orders_CreatedAt"
	created.Default = m.Definition{State: m.DefPresent, Text: "(sysutcdatetime())"}
	total := col(6, 5, "Total", "decimal(12,2)", false)
	total.Default = m.Definition{State: m.DefHidden}
	return m.ObjectDetail{
		Object:  m.Object{Key: k, Schema: "dbo", Name: "Orders"},
		Columns: []m.Column{total, num, id, cust, created},
		Indexes: []m.Index{
			{Key: m.ObjectKey{Class: m.ClassIndex, ID: "1", Parent: "100"}, Name: "PK_Orders", Type: "CLUSTERED", Unique: true, PrimaryKey: true, Parts: []m.IndexPart{{Kind: m.PartColumn, Text: "Id"}}},
			{Key: m.ObjectKey{Class: m.ClassIndex, ID: "3", Parent: "100"}, Name: "IX_Orders_Customer", Type: "NONCLUSTERED", Parts: []m.IndexPart{{Kind: m.PartColumn, Text: "CustomerId"}, {Kind: m.PartColumn, Text: "CreatedAt", Descending: true}, {Kind: m.PartColumn, Text: "Total", Included: true}}, Filter: m.Definition{State: m.DefPresent, Text: "([CreatedAt] IS NOT NULL)"}},
		},
		Checks:   []m.Check{{Name: "CK_Orders_Total", Definition: m.Definition{State: m.DefPresent, Text: "([Total]>=(0))"}}},
		Triggers: []m.Trigger{{Name: "trg"}},
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func trustedKey() m.Edge {
	return m.Edge{Name: "FK_Orders_Customers", From: m.EdgeEnd{State: m.EndResolved, Columns: []string{"CustomerId"}},
		To: m.EdgeEnd{State: m.EndResolved, Schema: "dbo", Name: "Customers", Columns: []string{"Id"}}, OnDelete: "CASCADE", OnUpdate: "NO_ACTION", Trusted: true}
}

func TestCreateTableSupportedSubset(t *testing.T) {
	d := orders()
	d.Columns[0].Default = m.Definition{State: m.DefAbsent}
	d.Triggers = nil

	r := CreateTable(Input{Detail: d, ForeignKeys: []m.Edge{trustedKey()}, Coverage: m.CoverageFull})

	wantIncomplete := []string{Subset, "whether the server trusts check [CK_Orders_Total] is not read; it is created as trusted, which checks existing rows"}
	if strings.Join(r.Incomplete, "|") != strings.Join(wantIncomplete, "|") {
		t.Fatalf("incomplete:\n%v", r.Incomplete)
	}
	want := []string{
		"-- " + Subset + "\n",
		"CREATE TABLE [dbo].[Orders] (",
		"    [Id] bigint IDENTITY(1,1) NOT NULL,",
		"    [CreatedAt] datetime2(3) NOT NULL CONSTRAINT [DF_Orders_CreatedAt] DEFAULT (sysutcdatetime()),",
		"    CONSTRAINT [PK_Orders] PRIMARY KEY CLUSTERED ([Id] ASC),",
		"    CONSTRAINT [CK_Orders_Total] CHECK ([Total]>=(0)),",
		"    CONSTRAINT [FK_Orders_Customers] FOREIGN KEY ([CustomerId]) REFERENCES [dbo].[Customers] ([Id]) ON DELETE CASCADE\n);",
		"CREATE NONCLUSTERED INDEX [IX_Orders_Customer] ON [dbo].[Orders] ([CustomerId] ASC, [CreatedAt] DESC) INCLUDE ([Total]) WHERE ([CreatedAt] IS NOT NULL);",
	}
	for _, w := range want {
		if !strings.Contains(r.SQL, w) {
			t.Errorf("missing %q in:\n%s", w, r.SQL)
		}
	}
	// Columns are in ordinal order.
	if strings.Index(r.SQL, "[Id]") > strings.Index(r.SQL, "[Number]") {
		t.Errorf("columns not in ordinal order:\n%s", r.SQL)
	}
}

func TestCreateTableReportsWhyIncomplete(t *testing.T) {
	d := orders()
	d.Indexes = append(d.Indexes, m.Index{Key: m.ObjectKey{ID: "9"}, Name: "IX_x", Type: "NONCLUSTERED", Parts: []m.IndexPart{{Kind: m.PartNotAccessible}}, Filter: m.Definition{State: m.DefHidden}})
	d.Checks = append(d.Checks, m.Check{Name: "CK_hidden", Definition: m.Definition{State: m.DefHidden}})
	fks := []m.Edge{
		{Name: "FK_Region", From: m.EdgeEnd{State: m.EndResolved, Columns: []string{"RegionId"}}, To: m.EdgeEnd{State: m.EndNotAccessible, ObjectID: "77"}},
		{Name: "FK_Other", From: m.EdgeEnd{State: m.EndResolved, Columns: []string{"X"}}, To: m.EdgeEnd{State: m.EndOutsideScope}},
		{Name: "FK_Odd", From: m.EdgeEnd{State: m.EndResolved, Columns: []string{"X"}}, To: m.EdgeEnd{State: m.EndResolved, Schema: "dbo", Name: "T", Columns: []string{"Y"}}, OnDelete: "WEIRD"},
	}
	r := CreateTable(Input{Detail: d, ForeignKeys: fks, Coverage: m.CoverageFull})
	joined := strings.Join(r.Incomplete, "\n")
	for _, w := range []string{
		"default of column [Total] is hidden",
		"filter of index [IX_x] is hidden",
		"part of index [IX_x] is not accessible",
		"check [CK_hidden] is hidden",
		"[FK_Region] references a table this login cannot see",
		"[FK_Other] references a table in another database",
		"ON DELETE action \"WEIRD\"",
		"1 trigger(s)",
	} {
		if !strings.Contains(joined, w) {
			t.Errorf("incomplete reasons lack %q:\n%s", w, joined)
		}
	}
	if strings.Contains(r.SQL, "FOREIGN KEY ([RegionId])") {
		t.Errorf("an inaccessible foreign key must not be generated as if resolved:\n%s", r.SQL)
	}
	if strings.Contains(r.SQL, "DEFAULT ''") || strings.Contains(r.SQL, "DEFAULT ()") {
		t.Errorf("hidden default turned into empty text:\n%s", r.SQL)
	}
	// The last real line takes no comma even when comments follow it.
	if strings.Contains(r.SQL, ",\n);") {
		t.Errorf("trailing comma before closing parenthesis:\n%s", r.SQL)
	}
}

func TestCreateTableRefusesNonTables(t *testing.T) {
	r := CreateTable(Input{Detail: m.ObjectDetail{Object: m.Object{Key: m.ObjectKey{Class: m.ClassView}, Schema: "dbo", Name: "V"}}})
	if r.SQL != "" || len(r.Incomplete) != 2 {
		t.Fatalf("a view must not produce a table statement: %+v", r)
	}
}

// Review 23: every result states the subset it reproduces.
func TestSubsetAlwaysStated(t *testing.T) {
	d := orders()
	d.Checks, d.Triggers = nil, nil
	d.Columns[0].Default = m.Definition{State: m.DefAbsent}

	r := CreateTable(Input{Detail: d, Coverage: m.CoverageFull})

	if len(r.Incomplete) != 1 || r.Incomplete[0] != Subset {
		t.Fatalf("want only the subset statement, got %v", r.Incomplete)
	}
	if !strings.HasPrefix(r.SQL, "-- Generated from the catalog.") {
		t.Fatalf("the text must open with the subset statement:\n%s", r.SQL)
	}
}

// Review 7: unproven coverage is listed.
func TestUnprovenCoverageIsIncomplete(t *testing.T) {
	r := CreateTable(Input{Detail: orders(), ForeignKeys: []m.Edge{trustedKey()}, Coverage: m.CoverageUnproven})

	if !strings.Contains(strings.Join(r.Incomplete, "\n"), "coverage unproven") {
		t.Fatalf("unproven coverage must be listed: %v", r.Incomplete)
	}
}

// Review 22: an enabled but untrusted key is added WITH NOCHECK and listed.
func TestUntrustedForeignKeyKeepsItsState(t *testing.T) {
	untrusted := trustedKey()
	untrusted.Trusted = false

	r := CreateTable(Input{Detail: orders(), ForeignKeys: []m.Edge{untrusted}, Coverage: m.CoverageFull})

	if !strings.Contains(r.SQL, "ALTER TABLE [dbo].[Orders] WITH NOCHECK ADD CONSTRAINT [FK_Orders_Customers] FOREIGN KEY") {
		t.Fatalf("an untrusted key must be added WITH NOCHECK:\n%s", r.SQL)
	}
	if strings.Contains(r.SQL, "    CONSTRAINT [FK_Orders_Customers]") {
		t.Fatalf("an untrusted key must not be created inline as trusted:\n%s", r.SQL)
	}
	if !strings.Contains(strings.Join(r.Incomplete, "\n"), "[FK_Orders_Customers] is not trusted") {
		t.Fatalf("the trust state must be listed: %v", r.Incomplete)
	}
}

// Review 43: a line break in an identifier or reason cannot end a comment.
func TestCommentsCannotBeEscaped(t *testing.T) {
	d := orders()
	d.Checks = []m.Check{{Name: "CK\nDROP TABLE x --", Definition: m.Definition{State: m.DefHidden}}}
	edge := m.Edge{Name: "FK\r\nEXEC evil", From: m.EdgeEnd{State: m.EndResolved, Columns: []string{"X"}},
		To: m.EdgeEnd{State: m.EndUnknown, Reason: "line one\u2028line two"}}

	r := CreateTable(Input{Detail: d, ForeignKeys: []m.Edge{edge}, Coverage: m.CoverageFull})

	for _, line := range strings.Split(r.SQL, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "DROP") || strings.HasPrefix(trimmed, "EXEC") || strings.HasPrefix(trimmed, "line two") {
			t.Fatalf("comment text escaped onto its own line:\n%s", r.SQL)
		}
	}
	if strings.ContainsAny(r.SQL, "\r\u2028") {
		t.Fatalf("line separators left in the text: %q", r.SQL)
	}
}

// Every feature the read found but could not describe is listed as missing,
// in the list and in the text (model.ObjectDetail.NotShown).
func TestCreateTableListsEveryNotShownFeature(t *testing.T) {
	detail := m.ObjectDetail{
		Object:  m.Object{Key: m.ObjectKey{Class: m.ClassTable, ID: "1"}, Schema: "dbo", Name: "Prices"},
		Columns: []m.Column{{Name: "Id", Type: "int", Default: m.Definition{State: m.DefAbsent}, Computed: m.Definition{State: m.DefAbsent}}},
		NotShown: []string{
			"Column ValidFrom is GENERATED ALWAYS AS ROW START.",
			"System versioning is on, with history table dbo.PricesHistory.",
		},
	}

	result := CreateTable(Input{Detail: detail, Coverage: m.CoverageFull})

	incomplete := strings.Join(result.Incomplete, "\n")
	for _, sentence := range detail.NotShown {
		if !strings.Contains(incomplete, "Not included: "+sentence) {
			t.Errorf("not listed as missing: %q in %v", sentence, result.Incomplete)
		}
		if !strings.Contains(result.SQL, "-- Not included: "+sentence) {
			t.Errorf("the text does not say %q is missing:\n%s", sentence, result.SQL)
		}
	}
}
