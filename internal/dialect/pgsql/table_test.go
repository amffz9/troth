package pgsql

import (
	"strings"
	"testing"

	m "troth/internal/model"
)

// A PostgreSQL table is written in PostgreSQL's own words, never T-SQL's.
func TestCreateTableInPostgresWords(t *testing.T) {
	absent := m.Definition{State: m.DefAbsent}
	table := m.ObjectKey{DB: "db", Class: m.ClassTable, ID: "10"}
	detail := m.ObjectDetail{
		Object: m.Object{Key: table, Schema: "sales", Name: "Orders"},
		Columns: []m.Column{
			{Ordinal: 1, Name: "id", Type: "bigint", Identity: &m.Identity{Seed: "1", Increment: "1", Always: true}, Default: absent, Computed: absent},
			{Ordinal: 2, Name: "name", Type: "text", Collation: `"C"`, Nullable: true, Default: absent, Computed: absent},
			{Ordinal: 3, Name: "total", Type: "numeric(12,2)", Default: m.Definition{State: m.DefPresent, Text: "0"}, Computed: absent},
			{Ordinal: 4, Name: "twice", Type: "numeric", Nullable: true, Default: absent, Computed: m.Definition{State: m.DefPresent, Text: "(total * 2)"}, Persisted: true},
			{Ordinal: 5, Name: "half", Type: "numeric", Default: absent, Computed: m.Definition{State: m.DefPresent, Text: "(total / 2)"}, Persisted: true},
		},
		Indexes: []m.Index{
			{Name: "orders_pkey", Type: "btree", Unique: true, PrimaryKey: true, Parts: []m.IndexPart{{Kind: m.PartColumn, Text: "id"}}},
			{Name: "orders_name", Type: "btree", Parts: []m.IndexPart{{Kind: m.PartColumn, Text: "name", Collation: `"C"`, Descending: true}},
				Filter: m.Definition{State: m.DefPresent, Text: "(total > (0)::numeric)"}},
			{Name: "orders_one_name", Type: "btree", Unique: true, UniqueConstraint: true,
				Parts: []m.IndexPart{{Kind: m.PartColumn, Text: "name"}, {Kind: m.PartColumn, Text: "total", Included: true}}},
			{Name: "orders_by_total", Type: "btree", Unique: true,
				Parts: []m.IndexPart{{Kind: m.PartColumn, Text: "total"}, {Kind: m.PartColumn, Text: "name", Included: true}}},
		},
		Checks:   []m.Check{{Name: "positive", Definition: m.Definition{State: m.DefPresent, Text: "((total >= (0)::numeric))"}}},
		NotShown: []string{"The table is UNLOGGED."},
	}
	edge := m.Edge{Name: "orders_customer", OnDelete: "CASCADE",
		From: m.EdgeEnd{State: m.EndResolved, Columns: []string{"id"}},
		To:   m.EdgeEnd{State: m.EndResolved, Schema: "sales", Name: "customers", Columns: []string{"id"}}}
	text, incomplete := CreateTable(TableInput{Detail: detail, ForeignKeys: []m.Edge{edge}, Coverage: m.CoverageFull})
	for _, want := range []string{
		`CREATE TABLE "sales"."Orders" (`,
		`"id" bigint GENERATED ALWAYS AS IDENTITY (START WITH 1 INCREMENT BY 1) NOT NULL`,
		`"name" text COLLATE "C",`,
		`"total" numeric(12,2) NOT NULL DEFAULT 0`,
		`"twice" numeric GENERATED ALWAYS AS ((total * 2)) STORED,`,
		`"half" numeric GENERATED ALWAYS AS ((total / 2)) STORED NOT NULL`,
		`CONSTRAINT "orders_one_name" UNIQUE ("name") INCLUDE ("total")`,
		`CREATE UNIQUE INDEX "orders_by_total" ON "sales"."Orders" USING btree ("total") INCLUDE ("name");`,
		`CONSTRAINT "orders_pkey" PRIMARY KEY ("id")`,
		`CONSTRAINT "positive" CHECK ((total >= (0)::numeric))`,
		`CONSTRAINT "orders_customer" FOREIGN KEY ("id") REFERENCES "sales"."customers" ("id") ON DELETE CASCADE`,
		`CREATE INDEX "orders_name" ON "sales"."Orders" USING btree ("name" COLLATE "C" DESC) WHERE (total > (0)::numeric);`,
		`-- Not included: The table is UNLOGGED.`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	for _, tsql := range []string{"IDENTITY(", "[", "CLUSTERED", "NOCHECK"} {
		if strings.Contains(text, tsql) {
			t.Errorf("T-SQL %q in\n%s", tsql, text)
		}
	}
	if incomplete[0] != TableSubset || !strings.Contains(strings.Join(incomplete, " "), "UNLOGGED") {
		t.Errorf("reasons %v", incomplete)
	}
}

// A table without columns, which PostgreSQL allows, is written too.
func TestCreateTableWithoutColumns(t *testing.T) {
	detail := m.ObjectDetail{Object: m.Object{Key: m.ObjectKey{Class: m.ClassTable}, Schema: "s", Name: "empty"}}
	if text, _ := CreateTable(TableInput{Detail: detail, Coverage: m.CoverageFull}); !strings.Contains(text, "CREATE TABLE \"s\".\"empty\" (\n);") {
		t.Errorf("%s", text)
	}
}
