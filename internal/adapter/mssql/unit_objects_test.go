package mssql

import (
	"strings"
	"testing"

	"troth/internal/model"
)

// ownedSet is a result set of rows {owner, value}.
func ownedSet(rows ...[2]any) resultSet {
	set := resultSet{}
	for _, r := range rows {
		set.columns = []string{"owner_id", "value"}
		set.rows = append(set.rows, []any{r[0], r[1]})
	}
	return set
}

// An object that changed between the passes is a mismatch of that object
// alone, also when the change leaves a section without any rows.
func TestObjectsOfOneReadAreComparedApart(t *testing.T) {
	sections := []section{{name: "columns"}, {name: "checks"}}
	first, err := rowsByOwner(sections, []resultSet{
		ownedSet([2]any{int64(1), "a"}, [2]any{int64(2), "b"}),
		ownedSet([2]any{int64(2), "check"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := rowsByOwner(sections, []resultSet{
		ownedSet([2]any{int64(1), "a"}, [2]any{int64(2), "b"}),
		ownedSet(), // the only check was dropped
	})
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int32]bool{1: true, 2: false, 3: true} {
		matched, where := comparePasses(sections, first.of(id), second.of(id))
		if matched != want {
			t.Errorf("object %d: matched %v (%s), want %v", id, matched, where, want)
		}
	}
	if rows := first.of(1)[0].rows; len(rows) != 1 || rows[0][1] != "a" {
		t.Errorf("object 1 has rows %v", rows)
	}
}

func TestRowsWithoutAnOwnerAreRefused(t *testing.T) {
	sections := []section{{name: "columns"}}
	for name, set := range map[string]resultSet{
		"null owner":      ownedSet([2]any{nil, "a"}),
		"no owner column": {columns: []string{"value"}, rows: [][]any{{int64(1)}}},
		"owner as a text": ownedSet([2]any{"1", "a"}),
	} {
		_, err := rowsByOwner(sections, []resultSet{set})
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		expectKind(t, err, model.ErrInvalidRead)
	}
}

// Every section of an object read starts with the owner of the row and names
// the objects only through @ids.
func TestEverySectionNamesItsOwner(t *testing.T) {
	for _, s := range append(detailSections(everyFeature), sourceSections(nil)...) {
		if columns := selectColumns(s.sql); len(columns) == 0 || columns[0] != "owner_id" {
			t.Errorf("%s: columns %v", s.name, columns)
		}
		if !strings.Contains(s.sql, "IN (@ids)") {
			t.Errorf("%s does not take @ids", s.name)
		}
	}
}

func TestObjectReadSizes(t *testing.T) {
	for count, want := range map[int]int{1: 1, 2: model.MaxObjectsPerRead, model.MaxObjectsPerRead: model.MaxObjectsPerRead} {
		if got := len(objectArguments(make([]int32, count))); got != want {
			t.Errorf("%d objects are sent with %d parameters, want %d", count, got, want)
		}
	}
	if _, err := objectIDs(nil); err == nil {
		t.Error("a read of no objects was accepted")
	}
	if _, err := objectIDs(make([]model.ObjectKey, model.MaxObjectsPerRead+1)); err == nil {
		t.Error("a read of too many objects was accepted")
	}
}
