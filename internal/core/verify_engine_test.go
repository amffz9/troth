package core

import (
	"strings"
	"testing"
	"time"

	m "troth/internal/model"
)

// On PostgreSQL information_schema leaves out what the login has no rights
// on, tables without columns and columns the login may not see. A healthy
// database must show no difference because of that, and real differences in
// what it does show are still found.
func TestPostgresSecondSourceLeavesOutWithoutDifferences(t *testing.T) {
	object := func(id, name string) m.Object {
		return m.Object{Key: m.ObjectKey{DB: "db", Class: m.ClassTable, ID: id}, Schema: "sales", Name: name}
	}
	hidden, empty, partly, seen := object("1", "secret"), object("2", "empty"), object("3", "partly"), object("4", "orders")
	names := m.NamesAndEdges{Objects: []m.Object{hidden, empty, partly, seen}, Outlines: map[m.ObjectKey]m.Outline{
		hidden.Key: {Columns: []m.OutlineColumn{{Name: "x", Type: "integer"}}},
		partly.Key: {Columns: []m.OutlineColumn{{Name: "a", Type: "integer"}, {Name: "b", Type: "text"}, {Name: "c", Type: "text"}}},
		seen.Key:   {Columns: []m.OutlineColumn{{Name: "id", Type: "integer"}}},
	}}
	second := []m.NamedColumn{
		{Schema: "sales", Object: "partly", Column: "a", Type: "integer", Ordinal: 1, ObjectType: "BASE TABLE"},
		{Schema: "sales", Object: "partly", Column: "c", Type: "text", Ordinal: 3, ObjectType: "BASE TABLE"},
		{Schema: "sales", Object: "orders", Column: "id", Type: "integer", Ordinal: 1, ObjectType: "BASE TABLE"},
	}
	postgres := verifyTermsOf(m.EnginePostgres)
	capture := verifyCapture{names: &names}

	differences, leftOut := v1(names, second, postgres)
	if len(differences) != 0 || leftOut != 2 {
		t.Errorf("V1: %v, %d left out", differences, leftOut)
	}
	var columns checkResult
	findings := verifyFindings{details: map[m.ObjectKey][]string{}}
	v4(capture, second, postgres, &columns, &findings)
	if len(columns.differs) != 0 || columns.checked != 2 || len(columns.notChecked) != 2 {
		t.Errorf("V4: %+v", columns)
	}

	// A column of another type is a difference all the same.
	second[2].Type = "bigint"
	columns = checkResult{}
	v4(capture, second, postgres, &columns, &findings)
	if len(columns.differs) != 1 || !strings.Contains(columns.differs[0], "in information_schema") {
		t.Errorf("V4 with a real difference: %+v", columns)
	}

	// SQL Server's INFORMATION_SCHEMA leaves nothing out: there the same is a difference.
	if differences, _ := v1(names, second, verifyTermsOf(m.EngineSQLServer)); len(differences) != 2 {
		t.Errorf("SQL Server V1: %v", differences)
	}
}

// Overloads share a name: neither V2 nor V3 takes that for a difference.
func TestOverloadsAreNoDifference(t *testing.T) {
	f1 := m.Object{Key: m.ObjectKey{DB: "db", Class: m.ClassFunction, ID: "10", Signature: "x integer"}, Schema: "s", Name: "f"}
	f2 := m.Object{Key: m.ObjectKey{DB: "db", Class: m.ClassFunction, ID: "11", Signature: "a text"}, Schema: "s", Name: "f"}
	table := m.Object{Key: m.ObjectKey{DB: "db", Class: m.ClassTable, ID: "12"}, Schema: "s", Name: "t"}
	function := m.Object{Key: m.ObjectKey{DB: "db", Class: m.ClassFunction, ID: "13"}, Schema: "s", Name: "t"}
	listed := []m.Object{f1, f2, table, function}
	resolved := []resolution{
		{object: f1, key: f1.Key, result: m.ResolvedFound},
		{object: f2, key: f2.Key, result: m.ResolvedFound},
		{object: table, result: m.ResolvedCannotTell},
		{object: function, result: m.ResolvedCannotTell},
	}
	var uniqueness, resolution checkResult
	checkUniqueness(listed, resolved, &uniqueness)
	checkResolution(resolved, sharedNames(listed), &resolution)
	if len(uniqueness.differs) != 0 || len(resolution.differs) != 0 || resolution.checked != 2 || len(resolution.notChecked) != 2 {
		t.Errorf("V2 %+v\nV3 %+v", uniqueness, resolution)
	}
	if view := resolution.view(checkV3, "V3"); view.Outcome != outAgrees {
		t.Errorf("V3 outcome %s", view.Outcome)
	}
}

// Every engine's checks are titled after its own second source.
func TestVerifyTitlesNameTheSecondSource(t *testing.T) {
	cases := map[string]string{
		m.EngineSQLServer: "INFORMATION_SCHEMA", m.EnginePostgres: "information_schema",
		m.EngineMySQL: "information_schema, read again", m.EngineSQLite: "statement compiler",
	}
	for engine, want := range cases {
		titles := verifyTermsOf(engine).titles()
		if !strings.Contains(titles[0], want) || !strings.Contains(titles[3], want) {
			t.Errorf("%s: %q", engine, titles)
		}
	}
	var results verifyResults
	if view := results.nothingChecked("shop", time.Time{}, "why", verifyTermsOf(m.EngineMySQL)); view.Checks[1].Title != "V2 Names the server treats as equal within the database and class" {
		t.Errorf("MySQL V2: %q", view.Checks[1].Title)
	}
}
