package core

import (
	"testing"

	m "troth/internal/model"
)

// Review 14: A resolved end whose labels are not those of its key is refused.
func TestEdgeLabelsMustMatchKeys(t *testing.T) {
	ref := m.DatabaseRef{ID: "d", Name: "Billing"}
	key := func(id string) m.ObjectKey { return m.ObjectKey{DB: "d", Class: m.ClassTable, ID: id} }
	base := func() m.NamesAndEdges {
		return m.NamesAndEdges{
			Schemas: []m.Schema{{Key: m.ObjectKey{DB: "d", Class: m.ClassSchema, ID: "1"}, Name: "dbo"}},
			Objects: []m.Object{{Key: key("10"), Schema: "dbo", Name: "Orders"}, {Key: key("11"), Schema: "dbo", Name: "Customers"}},
			Edges: []m.Edge{{Key: m.ObjectKey{DB: "d", Class: m.ClassConstraint, ID: "20", Parent: "10"}, Name: "FK",
				From: m.EdgeEnd{State: m.EndResolved, ObjectID: "10", Key: key("10"), Schema: "dbo", Name: "Orders", Columns: []string{"C"}},
				To:   m.EdgeEnd{State: m.EndResolved, ObjectID: "11", Key: key("11"), Schema: "dbo", Name: "Customers", Columns: []string{"Id"}}}},
		}
	}
	if _, _, err := validateNames(base(), ref, m.CoverageFull, "q"); err != nil {
		t.Fatalf("setup: a consistent list is accepted: %v", err)
	}
	cases := map[string]func(*m.NamesAndEdges){
		"referenced labels":  func(names *m.NamesAndEdges) { names.Edges[0].To.Schema, names.Edges[0].To.Name = "sales", "Other" },
		"referencing labels": func(names *m.NamesAndEdges) { names.Edges[0].From.Name = "Other" },
		"referenced id":      func(names *m.NamesAndEdges) { names.Edges[0].To.ObjectID = "99" },
		"edge database":      func(names *m.NamesAndEdges) { names.Edges[0].Key.DB = "other" },
		"edge class":         func(names *m.NamesAndEdges) { names.Edges[0].Key.Class = m.ClassIndex },
		"edge parent":        func(names *m.NamesAndEdges) { names.Edges[0].Key.Parent = "11" },
		"unresolved with key": func(names *m.NamesAndEdges) {
			names.Edges[0].To.State = m.EndOutsideScope
		},
	}
	for name, change := range cases {
		names := base()
		change(&names)
		if _, _, err := validateNames(names, ref, m.CoverageUnproven, "q"); err == nil {
			t.Errorf("%s: an inconsistent edge was accepted", name)
		}
	}
}

// Review 15: Every child of a detail is keyed under this database and object, and
// every index part names one of its columns once.
func TestDetailChildrenAreValidated(t *testing.T) {
	ref := m.DatabaseRef{ID: "d", Name: "Billing"}
	object := m.ObjectKey{DB: "d", Class: m.ClassTable, ID: "10"}
	child := func(class m.Class, id string) m.ObjectKey {
		return m.ObjectKey{DB: "d", Class: class, ID: id, Parent: "10"}
	}
	absent := m.Definition{State: m.DefAbsent}
	base := func() m.ObjectDetail {
		return m.ObjectDetail{
			Object:   m.Object{Key: object, Schema: "dbo", Name: "Orders"},
			Columns:  []m.Column{{Key: child(m.ClassColumn, "1"), Ordinal: 1, Name: "Id", Default: absent, Computed: absent}, {Key: child(m.ClassColumn, "2"), Ordinal: 2, Name: "Total", Default: absent, Computed: absent}},
			Indexes:  []m.Index{{Key: child(m.ClassIndex, "1"), Name: "PK", Type: "CLUSTERED", Parts: []m.IndexPart{{Kind: m.PartColumn, Text: "Id"}}, Filter: absent}},
			Checks:   []m.Check{{Key: child(m.ClassConstraint, "30"), Name: "CK", Definition: absent}},
			Triggers: []m.Trigger{{Key: child(m.ClassTrigger, "40"), Name: "TR"}},
		}
	}
	if err := validateDetail(base(), ref, sqlServer, "q"); err != nil {
		t.Fatalf("setup: a consistent detail is accepted: %v", err)
	}
	cases := map[string]func(*m.ObjectDetail){
		"column in another database": func(detail *m.ObjectDetail) { detail.Columns[0].Key.DB = "other" },
		"column of another object":   func(detail *m.ObjectDetail) { detail.Columns[0].Key.Parent = "11" },
		"column with no parent":      func(detail *m.ObjectDetail) { detail.Columns[0].Key.Parent = "" },
		"column of another class":    func(detail *m.ObjectDetail) { detail.Columns[0].Key.Class = m.ClassIndex },
		"column name repeated":       func(detail *m.ObjectDetail) { detail.Columns[1].Name = "Id" },
		"index of another object":    func(detail *m.ObjectDetail) { detail.Indexes[0].Key.Parent = "11" },
		"index part not a column":    func(detail *m.ObjectDetail) { detail.Indexes[0].Parts[0].Text = "Missing" },
		"index part repeated": func(detail *m.ObjectDetail) {
			detail.Indexes[0].Parts = append(detail.Indexes[0].Parts, m.IndexPart{Kind: m.PartColumn, Text: "Id", Included: true})
		},
		"index with no parts":       func(detail *m.ObjectDetail) { detail.Indexes[0].Parts = nil },
		"check of another object":   func(detail *m.ObjectDetail) { detail.Checks[0].Key.Parent = "11" },
		"check in another database": func(detail *m.ObjectDetail) { detail.Checks[0].Key.DB = "other" },
		"trigger of another object": func(detail *m.ObjectDetail) { detail.Triggers[0].Key.Parent = "11" },
		"trigger of another class":  func(detail *m.ObjectDetail) { detail.Triggers[0].Key.Class = m.ClassConstraint },
	}
	for name, change := range cases {
		detail := base()
		change(&detail)
		if err := validateDetail(detail, ref, sqlServer, "q"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

var sqlServer, _ = m.EngineOf(m.EngineSQLServer)

// A table without columns is legal only where the engine says so: PostgreSQL
// has CREATE TABLE t (). Elsewhere it is a read that went wrong.
func TestTableWithoutColumnsOnlyWhereLegal(t *testing.T) {
	ref := m.DatabaseRef{Profile: "p", ID: "db"}
	for _, class := range []m.Class{m.ClassTable, m.ClassView} {
		empty := m.ObjectDetail{Object: m.Object{Key: m.ObjectKey{DB: "db", Class: class, ID: "10"}, Schema: "s", Name: "t"}}
		for _, engine := range m.Engines() {
			err := validateDetail(empty, ref, engine, "q")
			if engine.EmptyTables != (err == nil) {
				t.Errorf("%s %s without columns: %v", engine.ID, class, err)
			}
		}
	}
	if postgres, _ := m.EngineOf(m.EnginePostgres); !postgres.EmptyTables {
		t.Error("PostgreSQL must accept CREATE TABLE t ()")
	}
}
