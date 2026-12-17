package mssql

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"troth/internal/model"
)

const someDate = "2026-12-16T10:00:00.000"

func TestFormatType(t *testing.T) {
	cases := []struct {
		name                     string
		length, precision, scale int64
		want                     string
	}{
		{"nvarchar", 20, 0, 0, "nvarchar(20)"},
		{"nvarchar", -1, 0, 0, "nvarchar(max)"},
		{"varbinary", -1, 0, 0, "varbinary(max)"},
		{"decimal", 9, 12, 2, "decimal(12,2)"},
		{"datetime2", 8, 27, 3, "datetime2(3)"},
		{"int", 4, 10, 0, "int"},
		{"float", 8, 53, 0, "float"},
		{"geography", -1, 0, 0, "geography"},
	}
	for _, c := range cases {
		if got := formatType(c.name, c.length, c.precision, c.scale); got != c.want {
			t.Errorf("formatType(%s) = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestComparePassesTyped(t *testing.T) {
	sections := []section{{name: "a"}, {name: "b"}}
	pass := func(first, second [][]any) []resultSet {
		return []resultSet{{columns: []string{"id", "name", "note"}, rows: first}, {columns: []string{"id"}, rows: second}}
	}
	reference := pass([][]any{{int64(1), "x", nil}}, nil)

	t.Run("equal passes match", func(t *testing.T) {
		if ok, where := comparePasses(sections, reference, pass([][]any{{int64(1), "x", nil}}, nil)); !ok {
			t.Fatalf("reported different: %s", where)
		}
	})
	t.Run("NULL and empty text differ", func(t *testing.T) {
		ok, where := comparePasses(sections, reference, pass([][]any{{int64(1), "x", ""}}, nil))
		if ok || where != "a: row 1, note differs between passes" {
			t.Fatalf("got %v %q", ok, where)
		}
	})
	t.Run("same digits of another type differ", func(t *testing.T) {
		if ok, _ := comparePasses(sections, reference, pass([][]any{{"1", "x", nil}}, nil)); ok {
			t.Fatal("int64 and text compared equal")
		}
	})
	t.Run("row count in a later section", func(t *testing.T) {
		ok, where := comparePasses(sections, reference, pass([][]any{{int64(1), "x", nil}}, [][]any{{int64(2)}}))
		if ok || !strings.HasPrefix(where, "b:") {
			t.Fatalf("got %v %q", ok, where)
		}
	})
}

// C7d (adapter half, stubbed): a content difference is found even when the
// modify_date hint is the same in both passes.
func TestC7dContentDiffersWithEqualModifyDate(t *testing.T) {
	sections := namesSections(map[string]bool{})
	passWithTable := func(tableName string) []resultSet {
		pass := make([]resultSet, len(sections))
		pass[2] = setFor(t, namesObjectsSQL, row{
			"object_id": int64(10), "schema_id": int64(1), "schema_name": "dbo", "name": tableName, "type": "U",
			"parent_object_id": int64(0), "create_date": someDate, "modify_date": someDate,
		})
		return pass
	}

	ok, where := comparePasses(sections, passWithTable("Orders"), passWithTable("Orders2"))

	if ok || !strings.HasPrefix(where, "objects:") {
		t.Fatalf("difference with equal modify_date not found: %v %q", ok, where)
	}
}

// namesPass is a names read in which dbo.Orders has a foreign key to the
// object referencedID, whose column name this login cannot read.
func namesPass(t *testing.T, referencedID int64) sectionSets {
	return sectionSets{
		"context": setFor(t, namesContextSQL, row{"default_schema": "dbo"}),
		"schemas": setFor(t, namesSchemasSQL, row{"schema_id": int64(1), "name": "dbo"}),
		"objects": setFor(t, namesObjectsSQL,
			row{"object_id": int64(100), "schema_id": int64(1), "schema_name": "dbo", "name": "Orders", "type": "U", "parent_object_id": int64(0), "create_date": someDate, "modify_date": someDate},
			row{"object_id": int64(101), "schema_id": int64(1), "schema_name": "dbo", "name": "FK_Orders_Region", "type": "F", "parent_object_id": int64(100), "create_date": someDate, "modify_date": someDate},
		),
		"database_triggers": setFor(t, namesDatabaseTriggersSQL),
		"foreign_keys": setFor(t, namesForeignKeysSQL, row{
			"object_id": int64(101), "name": "FK_Orders_Region", "parent_object_id": int64(100), "referenced_object_id": referencedID,
			"create_date": someDate, "on_delete": "NO_ACTION", "on_update": "NO_ACTION", "is_disabled": false, "is_not_trusted": false,
		}),
		"foreign_key_columns": setFor(t, namesForeignKeyColumnsSQL, row{
			"foreign_key_id": int64(101), "ordinal": int64(1), "from_column_id": int64(2), "from_column": "RegionId", "to_column_id": int64(1), "to_column": nil,
		}),
		"not_read": setFor(t, namesNotReadSQL(nil), row{"kind": "user-defined data types", "n": int64(2)}, row{"kind": "plan guides", "n": int64(0)}),
	}
}

// C19 (adapter half): a foreign key to a table this login cannot see.
func TestFKEndHiddenTarget(t *testing.T) {
	presentViews := map[string]bool{"plan_guides": true}

	t.Run("coverage unproven: the end is not accessible", func(t *testing.T) {
		names, mismatch, err := decodeNames("db1", presentViews, namesPass(t, 555), false)
		if err != nil || mismatch != "" {
			t.Fatalf("err=%v mismatch=%q", err, mismatch)
		}
		if len(names.Edges) != 1 {
			t.Fatalf("edges: %+v", names.Edges)
		}
		edge := names.Edges[0]
		if edge.From.State != model.EndResolved || edge.From.Name != "Orders" {
			t.Errorf("from end: %+v", edge.From)
		}
		if edge.To.State != model.EndNotAccessible || edge.To.ObjectID != "555" || edge.To.Columns[0] != "" {
			t.Errorf("to end: %+v", edge.To)
		}
	})
	t.Run("coverage full: the same rows are an inconsistent read", func(t *testing.T) {
		_, mismatch, err := decodeNames("db1", presentViews, namesPass(t, 555), true)
		if err != nil || mismatch == "" {
			t.Fatalf("err=%v mismatch=%q", err, mismatch)
		}
	})
}

func TestNotReadKinds(t *testing.T) {
	names, _, err := decodeNames("db1", map[string]bool{"plan_guides": true}, namesPass(t, 100), false)
	if err != nil {
		t.Fatal(err)
	}

	counts := map[string]int{}
	for _, kind := range names.NotRead {
		counts[kind.Kind] = kind.Count
	}
	if counts["user-defined data types"] != 2 {
		t.Errorf("counted kind missing: %+v", names.NotRead)
	}
	if counts["XML schema collections"] != -1 {
		t.Errorf("missing view not noted: %+v", names.NotRead)
	}
	if _, listed := counts["plan guides"]; listed {
		t.Errorf("kind with zero count listed: %+v", names.NotRead)
	}
}

func TestNamesDuplicateKeyFails(t *testing.T) {
	pass := namesPass(t, 100)
	objects := pass["objects"]
	objects.rows = append(objects.rows, objects.rows[0])
	pass["objects"] = objects

	_, _, err := decodeNames("db1", nil, pass, true)

	expectKind(t, err, model.ErrInvalidRead)
}

func TestMissingColumnIsInvalidRead(t *testing.T) {
	pass := namesPass(t, 100)
	schemas := pass["schemas"]
	schemas.columns = []string{"schema_id", "schema_name"} // as if the SELECT had changed
	pass["schemas"] = schemas

	_, _, err := decodeNames("db1", nil, pass, true)

	expectKind(t, err, model.ErrInvalidRead)
}

// everyFeature is a server on which every optional view and column exists.
var everyFeature = func() map[string]bool {
	features := map[string]bool{featureXMLSchemaCollections: true}
	for _, feature := range optionalColumns {
		features[feature] = true
	}
	return features
}()

// detailPass is a detail read of an object of objectType with these
// columns; every other section is empty unless extra fills it.
func detailPass(t *testing.T, objectType string, columns []row, extra map[string][]row) sectionSets {
	t.Helper()
	sets := sectionSets{}
	for _, s := range detailSections(everyFeature) {
		sets[s.name] = setFor(t, s.sql, extra[s.name]...)
	}
	sets["object"] = setFor(t, objectSQL, row{"object_id": int64(100), "schema_name": "dbo", "name": "Orders", "type": objectType, "parent_object_id": int64(0), "create_date": someDate, "modify_date": someDate})
	sets["columns"] = setFor(t, detailColumnsSQL(everyFeature), columns...)
	return sets
}

func intColumn(id int64, name string) row {
	return row{
		"column_id": id, "name": name, "type_name": "int", "type_schema": "sys", "type_user_defined": false, "type_is_table": false,
		"type_name_fallback": "int", "system_type_id": int64(56), "user_type_id": int64(56),
		"max_length": int64(4), "num_precision": int64(10), "scale": int64(0),
		"is_nullable": false, "is_identity": false, "is_computed": false, "default_object_id": int64(0),
		"rule_object_id": int64(0), "xml_collection_id": int64(0), "is_ansi_padded": true,
	}
}

func withDefault(column row, defaultID int64, definition any) row {
	column["default_object_id"] = defaultID
	column["default_name"] = "DF_x"
	column["default_definition"] = definition
	return column
}

// C14 (adapter half, stubbed): a table listed with no columns returned is a
// failed read, never an empty table.
func TestC14ZeroColumnTable(t *testing.T) {
	_, err := decodeDetail("db1", detailPass(t, "U", nil, nil))
	expectKind(t, err, model.ErrInvalidRead)

	if _, err := decodeDetail("db1", detailPass(t, "P", nil, nil)); err != nil {
		t.Fatalf("a procedure without columns was refused: %v", err)
	}
}

func TestDefaultAbsentHiddenPresent(t *testing.T) {
	detail, err := decodeDetail("db1", detailPass(t, "U", []row{
		intColumn(1, "NoDefault"),
		withDefault(intColumn(2, "HiddenDefault"), 77, nil),
		withDefault(intColumn(3, "VisibleDefault"), 78, "((0))"),
	}, nil))
	if err != nil {
		t.Fatal(err)
	}

	want := []model.DefinitionState{model.DefAbsent, model.DefHidden, model.DefPresent}
	for i, column := range detail.Columns {
		if column.Default.State != want[i] {
			t.Errorf("column %s default %v, want %v", column.Name, column.Default.State, want[i])
		}
	}
	if detail.Columns[1].Default.Text != "" {
		t.Errorf("hidden default has text")
	}
	if detail.Columns[0].Type != "int" {
		t.Errorf("type %q", detail.Columns[0].Type)
	}
}

func TestSourceHiddenNeverEmpty(t *testing.T) {
	view := setFor(t, objectSQL, row{"object_id": int64(5), "schema_name": "dbo", "name": "v", "type": "V", "parent_object_id": int64(0), "create_date": someDate, "modify_date": someDate})
	table := setFor(t, objectSQL, row{"object_id": int64(5), "schema_name": "dbo", "name": "t", "type": "U", "parent_object_id": int64(0), "create_date": someDate, "modify_date": someDate})
	module := func(rows ...row) resultSet { return setFor(t, sourceModuleSQL, rows...) }
	sourcePass := func(object, module resultSet) sectionSets {
		return sectionSets{"object": object, "module": module, "check": setFor(t, sourceCheckSQL), "default": setFor(t, sourceDefaultSQL)}
	}

	cases := []struct {
		scenario string
		pass     sectionSets
		want     model.DefinitionState
	}{
		{"module row withheld", sourcePass(view, module()), model.DefHidden},
		{"module definition NULL", sourcePass(view, module(row{"definition": nil, "is_encrypted": int64(0)})), model.DefHidden},
		{"empty text is present", sourcePass(view, module(row{"definition": "", "is_encrypted": int64(0)})), model.DefPresent},
		{"a table has no stored definition", sourcePass(table, module()), model.DefAbsent},
	}
	for _, c := range cases {
		source, err := decodeSource("db1", c.pass)
		if err != nil || source.Definition.State != c.want {
			t.Errorf("%s: got %+v, %v; want %v", c.scenario, source.Definition, err, c.want)
		}
	}
}

func TestIndexParts(t *testing.T) {
	const nonclusteredRowstore = 2
	parts, err := buildIndexParts(nonclusteredRowstore, []indexPartRow{
		{indexColumnID: 1, keyOrdinal: 2, columnName: stringPointer("CreatedAt"), descending: true},
		{indexColumnID: 2, keyOrdinal: 1, columnName: stringPointer("CustomerId")},
		{indexColumnID: 3, included: true, columnName: stringPointer("Total")},
		{indexColumnID: 4, partitionOrdinal: 1, columnName: stringPointer("PartitionOnly")},
		{indexColumnID: 5, keyOrdinal: 3, columnName: nil},
	})
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, part := range parts {
		got = append(got, string(part.Kind)+":"+part.Text)
	}
	want := "column:CustomerId column:CreatedAt not-accessible: column:Total"
	if strings.Join(got, " ") != want {
		t.Fatalf("parts %v, want %s", got, want)
	}
	if !parts[1].Descending || !parts[3].Included {
		t.Fatalf("flags: %+v", parts)
	}
}

// Finding 4: an XML or spatial index has its column with key ordinal 0 (seen
// on 2019 and 2022); it is a part, not dropped, and is not marked included.
func TestXMLAndSpatialIndexKeepTheirColumn(t *testing.T) {
	for _, indexType := range []int64{indexTypeXML, indexTypeSpatial} {
		parts, err := buildIndexParts(indexType, []indexPartRow{{indexColumnID: 1, columnName: stringPointer("Doc")}})
		if err != nil {
			t.Fatal(err)
		}
		if len(parts) != 1 || parts[0].Text != "Doc" || parts[0].Included {
			t.Errorf("index type %d: parts %+v, want the column Doc", indexType, parts)
		}
	}
}

// The pause hook is reachable only from this package's tests, and batches
// built without it contain nothing but the fixed statements.
func TestStatementsFixed(t *testing.T) {
	if (&conn{}).activeHook() != nil {
		t.Fatal("hook active without being set")
	}
	for _, statement := range allStatements(5000) {
		if strings.Contains(statement, "applock") {
			t.Fatal("a production statement contains the test hook")
		}
	}
	first := buildReadBatch(detailSections(everyFeature), 2, nil)
	second := buildReadBatch(detailSections(everyFeature), 2, nil)
	if first != second || !strings.Contains(first, "@id") {
		t.Fatal("the detail batch is not one fixed parameterised text")
	}
}

func expectKind(t *testing.T, err error, want model.ErrorKind) {
	t.Helper()
	var modelErr *model.Error
	if !errors.As(err, &modelErr) || modelErr.Kind != want {
		t.Fatalf("got %v, want an error of kind %s", err, want)
	}
}

// A session in another database: the read is refused, and which database it was
// is passed on, so that nothing else held of the database keeps looking current.
func TestReadFromAnotherDatabaseKeepsItsStamp(t *testing.T) {
	stamp := setFor(t, stampSQL, row{"database_name": "CID", "create_date": someDate, "state": "ONLINE", "principal": "sa", "session_id": int64(51), "full_coverage": true})
	var result readResult

	err := splitRead("HR", []resultSet{stamp, stamp}, &result)

	if err == nil || result.header.Evidence.Name != "CID" || result.trailer.Evidence.Name != "CID" {
		t.Errorf("error %v, header %+v, trailer %+v", err, result.header, result.trailer)
	}
}

// The type's text goes into generated DDL as it is.
func TestUserDefinedTypeNamesAreQuotedWhereNeeded(t *testing.T) {
	cases := []struct{ schema, name, want string }{
		{"dbo", "PhoneNumber", "dbo.PhoneNumber"},
		{"a.b", "c", "[a.b].c"},
		{"a", "b.c", "a.[b.c]"},
		{"dbo", "Phone ]Number", "dbo.[Phone ]]Number]"},
	}
	for _, c := range cases {
		column := intColumn(1, "X")
		column["type_schema"], column["type_name"], column["type_user_defined"] = c.schema, c.name, true
		var columns []string
		err := each("columns", setFor(t, detailColumnsSQL(everyFeature), column), func(f *fields) error {
			display, _ := typeDisplay(f)
			columns = append(columns, display)
			return nil
		})
		if err != nil || len(columns) != 1 || columns[0] != c.want {
			t.Errorf("%q.%q: got %v, want %s (%v)", c.schema, c.name, columns, c.want, err)
		}
	}
}

// An outline is filed under the object that its own rows name. Rows of an object
// that is not in the list mean that something changed during the read.
func TestOutlineIsFiledUnderItsOwner(t *testing.T) {
	column := func(owner int64, name string) row {
		described := intColumn(0, name)
		delete(described, "column_id")
		for _, notInOutline := range []string{"default_object_id", "rule_object_id", "xml_collection_id", "is_ansi_padded", "type_is_table"} {
			delete(described, notInOutline)
		}
		described["owner_id"], described["has_default"] = owner, false
		return described
	}
	pass := namesPass(t, 100)
	pass["outline_columns"] = setFor(t, outlineColumnsSQL, column(100, "Id"), column(100, "RegionId"))
	key := func(index int64, name, columnName string) row {
		return row{"owner_id": int64(100), "index_id": index, "name": name, "is_unique": true, "is_primary_key": index == 1, "column_name": columnName}
	}
	pass["outline_keys"] = setFor(t, outlineKeysSQL, key(1, "PK_Orders", "Id"), key(2, "UQ_Orders", "RegionId"), key(2, "UQ_Orders", "Id"))

	names, mismatch, err := decodeNames("db1", nil, pass, true)

	if err != nil || mismatch != "" {
		t.Fatalf("error %v, mismatch %q", err, mismatch)
	}
	want := model.Outline{
		Columns: []model.OutlineColumn{{Name: "Id", Type: "int"}, {Name: "RegionId", Type: "int"}},
		Keys: []model.OutlineKey{
			{Name: "PK_Orders", Primary: true, Unique: true, Columns: []string{"Id"}},
			{Name: "UQ_Orders", Unique: true, Columns: []string{"RegionId", "Id"}},
		},
	}
	if got := names.Outlines[names.Objects[0].Key]; !reflect.DeepEqual(got, want) || len(names.Outlines) != 1 {
		t.Errorf("outlines %+v", names.Outlines)
	}

	pass["outline_columns"] = setFor(t, outlineColumnsSQL, column(999, "Id"))
	if _, mismatch, _ := decodeNames("db1", nil, pass, true); !strings.Contains(mismatch, "object 999") {
		t.Errorf("a column of an unlisted object was accepted: %q", mismatch)
	}
}
