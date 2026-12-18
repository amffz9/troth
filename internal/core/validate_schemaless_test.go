package core

import (
	"testing"

	m "troth/internal/model"
)

// MySQL and SQLite have no schema level: their reads list no schemas and
// their objects name none. A read that does list schemas keeps the rule.
func TestObjectsOfAnEngineWithoutSchemas(t *testing.T) {
	ref := m.DatabaseRef{ID: "d"}
	table := m.Object{Key: m.ObjectKey{DB: "d", Class: m.ClassTable, ID: "Orders"}, Name: "Orders"}
	if _, err := checkObjects([]m.Object{table}, map[string]bool{}, ref, "names"); err != nil {
		t.Fatalf("an object without a schema was refused: %v", err)
	}
	if _, err := checkObjects([]m.Object{table}, map[string]bool{"dbo": true}, ref, "names"); err == nil {
		t.Fatal("an object without a schema was accepted beside listed schemas")
	}
	table.Schema = "dbo"
	if _, err := checkObjects([]m.Object{table}, map[string]bool{}, ref, "names"); err == nil {
		t.Fatal("an object named a schema that was not listed")
	}
}
