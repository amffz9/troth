package postgres

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"troth/internal/model"
)

// set builds a result set; nil in a row is NULL.
func set(columns []string, rows ...[]any) resultSet {
	out := resultSet{columns: columns}
	for _, row := range rows {
		values := make([]*string, len(row))
		for i, value := range row {
			if value != nil {
				text := value.(string)
				values[i] = &text
			}
		}
		out.rows = append(out.rows, values)
	}
	return out
}

var objectColumns = []string{"owner_id", "object_id", "class", "schema_name", "name", "signature", "parent_id", "modified_hint"}

func TestDecodeObjectsKeysAndOverloads(t *testing.T) {
	objects := set(objectColumns,
		[]any{"r10", "10", "table", "public", "t", "", nil, "700"},
		[]any{"p20", "20", "function", "public", "f", "integer", nil, "701"},
		[]any{"p21", "21", "function", "public", "f", "text, text", nil, "702"},
		[]any{"t30", "30", "trigger", "public", "tr", "", "10", "703"},
		[]any{"k40", "40", "constraint", "public", "t_pkey", "", "10", "704"},
	)
	visible, list, mismatch, err := decodeObjects("db", objects)
	if err != nil || mismatch != "" {
		t.Fatal(err, mismatch)
	}
	if len(list) != 5 || len(visible) != 5 {
		t.Fatalf("%d objects", len(list))
	}
	f := visible["p21"]
	if f.Name != "f" || f.Key.Signature != "text, text" || f.Key.Class != model.ClassFunction || f.Key.ID != "21" {
		t.Errorf("overload %+v", f)
	}
	if visible["t30"].Key.Parent != "10" || visible["k40"].Key.Parent != "10" || visible["r10"].Key.Parent != "" {
		t.Errorf("parents %+v %+v", visible["t30"].Key, visible["r10"].Key)
	}
	if visible["r10"].ModifiedHint != "700" || visible["r10"].Key.Created != "" {
		t.Errorf("table %+v", visible["r10"])
	}
}

// A routine dropped after the snapshot was taken has no arguments to show:
// the read is a mismatch, never a routine without a signature.
func TestDecodeObjectsDroppedRoutine(t *testing.T) {
	objects := set(objectColumns, []any{"p20", "20", "function", "public", "f", nil, nil, "701"})
	_, _, mismatch, err := decodeObjects("db", objects)
	if err != nil || !strings.Contains(mismatch, "dropped") {
		t.Fatalf("%v %q", err, mismatch)
	}
}

func TestDecodeObjectsRepeatIsInvalid(t *testing.T) {
	objects := set(objectColumns, []any{"r10", "10", "table", "public", "t", "", nil, "1"}, []any{"r10", "10", "table", "public", "t", "", nil, "1"})
	if _, _, _, err := decodeObjects("db", objects); err == nil {
		t.Fatal("a repeated object was accepted")
	}
}

func TestDecodeEdges(t *testing.T) {
	visible := map[string]model.Object{
		"r1": {Key: model.ObjectKey{DB: "db", Class: model.ClassTable, ID: "1"}, Schema: "public", Name: "orders"},
		"r2": {Key: model.ObjectKey{DB: "db", Class: model.ClassTable, ID: "2"}, Schema: "public", Name: "customers"},
	}
	keys := set([]string{"object_id", "name", "from_id", "to_id", "on_delete", "on_update", "is_validated"},
		[]any{"9", "fk", "1", "2", "c", "a", "f"})
	columns := set([]string{"foreign_key_id", "from_column", "to_column"}, []any{"9", "customer_id", "id"}, []any{"9", "region", "region"})
	edges, mismatch, err := decodeEdges("db", keys, columns, visible)
	if err != nil || mismatch != "" {
		t.Fatal(err, mismatch)
	}
	edge := edges[0]
	if edge.OnDelete != "CASCADE" || edge.OnUpdate != "NO_ACTION" || edge.Trusted || edge.Disabled {
		t.Errorf("edge %+v", edge)
	}
	if edge.Key.Parent != "1" || edge.From.State != model.EndResolved || edge.To.Name != "customers" ||
		!reflect.DeepEqual(edge.From.Columns, []string{"customer_id", "region"}) || !reflect.DeepEqual(edge.To.Columns, []string{"id", "region"}) {
		t.Errorf("edge %+v", edge)
	}
	keys = set(keys.columns, []any{"9", "fk", "1", "3", "c", "a", "t"})
	if _, mismatch, _ := decodeEdges("db", keys, columns, visible); mismatch == "" {
		t.Error("an end outside the list is not a mismatch")
	}
}

func TestDecodeOutlines(t *testing.T) {
	visible := map[string]model.Object{
		"r1": {Key: model.ObjectKey{Class: model.ClassTable, ID: "1"}},
		"p2": {Key: model.ObjectKey{Class: model.ClassFunction, ID: "2", Signature: "integer"}},
	}
	columns := set([]string{"owner_id", "name", "type", "is_nullable", "is_identity", "is_computed", "has_default"},
		[]any{"r1", "id", "bigint", "f", "t", "f", "f"}, []any{"r1", "total", "numeric(12,2)", "t", "f", "t", "f"})
	keys := set([]string{"owner_id", "index_id", "name", "is_primary_key", "is_unique", "column_name"},
		[]any{"r1", "5", "t_pkey", "t", "t", "id"}, []any{"r1", "6", "t_expr", "f", "f", "lower(name)"}, []any{"r1", "6", "t_expr", "f", "f", "id"})
	parameters := set([]string{"owner_id", "ordinal", "name", "type", "mode"},
		[]any{"p2", "0", "", "integer", "r"}, []any{"p2", "1", "x", "integer", "i"})
	outlines, mismatch, err := decodeOutlines(columns, keys, parameters, visible)
	if err != nil || mismatch != "" {
		t.Fatal(err, mismatch)
	}
	table := outlines[visible["r1"].Key]
	if len(table.Columns) != 2 || !table.Columns[0].Identity || !table.Columns[1].Computed || len(table.Keys) != 2 ||
		!reflect.DeepEqual(table.Keys[1].Columns, []string{"lower(name)", "id"}) {
		t.Errorf("table outline %+v", table)
	}
	function := outlines[visible["p2"].Key]
	if len(function.Parameters) != 2 || !function.Parameters[0].Output || function.Parameters[1].Output {
		t.Errorf("function outline %+v", function)
	}
	columns = set(columns.columns, []any{"r9", "id", "bigint", "f", "f", "f", "f"})
	if _, mismatch, _ := decodeOutlines(columns, resultSet{}, resultSet{}, visible); mismatch == "" {
		t.Error("columns of an unlisted object are not a mismatch")
	}
}

func TestInfoSchemaType(t *testing.T) {
	cases := map[string]typeParts{
		"character varying(50)":       {dataType: "character varying", charLength: 50},
		"character varying":           {dataType: "character varying"},
		"character(1)":                {dataType: "character", charLength: 1},
		"numeric(12,2)":               {dataType: "numeric", precision: 12, scale: 2, hasPrecision: true},
		"numeric":                     {dataType: "numeric"},
		"timestamp without time zone": {dataType: "timestamp without time zone", datetimePrecision: 6, hasDatetimePrecision: true},
		"timestamp(3) with time zone": {dataType: "timestamp with time zone", datetimePrecision: 3, hasDatetimePrecision: true},
		"interval day to second(2)":   {dataType: "interval", intervalType: "DAY TO SECOND", datetimePrecision: 2, hasDatetimePrecision: true},
		"interval":                    {dataType: "interval", datetimePrecision: 6, hasDatetimePrecision: true},
		"public.mood":                 {dataType: "USER-DEFINED", udtQualified: "public.mood"},
		"integer":                     {dataType: "integer", precision: 32, hasPrecision: true},
		"bit(3)":                      {dataType: "bit", charLength: 3},
		"time(0) without time zone":   {dataType: "time without time zone", hasDatetimePrecision: true},
		"double precision":            {dataType: "double precision", precision: 53, hasPrecision: true},
		"jsonb":                       {dataType: "jsonb"},
		"interval year to month":      {dataType: "interval", intervalType: "YEAR TO MONTH", datetimePrecision: 6, hasDatetimePrecision: true},
		"date":                        {dataType: "date", datetimePrecision: 0, hasDatetimePrecision: true},
	}
	for want, parts := range cases {
		if got := infoSchemaType(parts); got != want {
			t.Errorf("%+v: %q, want %q", parts, got, want)
		}
	}
}

func TestBuiltinTypeNames(t *testing.T) {
	cases := []struct {
		oid      uint32
		modifier int32
		want     string
		numeric  bool
	}{
		{1043, 54, "character varying(50)", false},
		{1043, -1, "character varying", false},
		{1700, (12<<16 | 2) + 4, "numeric(12,2)", true},
		{1700, -1, "numeric", true},
		{1114, 3, "timestamp(3) without time zone", false},
		{1184, -1, "timestamp with time zone", false},
		{1007, -1, "integer[]", false},
		{1015, 14, "character varying(10)[]", false},
		{20, -1, "bigint", true},
		{1560, 4, "bit(4)", false},
	}
	for _, c := range cases {
		name, numeric, ok := builtinName(c.oid, c.modifier)
		if !ok || name != c.want || numeric != c.numeric {
			t.Errorf("%d/%d: %q %v %v", c.oid, c.modifier, name, numeric, ok)
		}
	}
	if _, _, ok := builtinName(1186, 0x7fff0000); ok {
		t.Error("an interval with fields was written without format_type")
	}
	if _, _, ok := builtinName(99999, -1); ok {
		t.Error("an unknown oid was named")
	}
}

func TestRowCount(t *testing.T) {
	cases := map[string]int64{"INSERT 0 3": 3, "UPDATE 2": 2, "DELETE 0": 0, "SELECT 5": 5, "MERGE 1": 1, "COPY 9": 9}
	for tag, want := range cases {
		if got, ok := rowCount(tag); !ok || got != want {
			t.Errorf("%s: %d %v", tag, got, ok)
		}
	}
	for _, tag := range []string{"CREATE TABLE", "BEGIN", "SET", "ALTER TABLE"} {
		if _, ok := rowCount(tag); ok {
			t.Errorf("%s has a count", tag)
		}
	}
}

func TestStatementStarts(t *testing.T) {
	batch := "SELECT 1;\n-- a comment; with a semicolon\nSELECT ';' AS a;\n/* nested /* ; */ ; */ SELECT $$ ; $$;\n\n;  ;\nSELECT E'\\';', $tag$ $$ ; $tag$, \"a;b\"\n"
	starts := statementStarts(batch)
	var firstWords []string
	for _, start := range starts {
		end := start + 6
		firstWords = append(firstWords, batch[start:min(end, len(batch))])
	}
	want := []string{"SELECT", "SELECT", "SELECT", "SELECT"}
	if !reflect.DeepEqual(firstWords, want) {
		t.Fatalf("starts %v: %q", starts, firstWords)
	}
	lines := []int{}
	for _, start := range starts {
		lines = append(lines, 1+strings.Count(batch[:start], "\n"))
	}
	if !reflect.DeepEqual(lines, []int{1, 3, 4, 7}) {
		t.Errorf("lines %v", lines)
	}
	if got := statementStarts("SELECT a$b, $1 FROM t; SELECT 2"); len(got) != 2 {
		t.Errorf("identifier with $: %v", got)
	}
}

func TestPlaceOf(t *testing.T) {
	batch := "SELECT 1;\nSELECT 1/0;\nSELECT 3;"
	line, procedure := placeOf(batch, &pgconn.PgError{Code: "22012"}, 1, true)
	if line != 2 || procedure != "" {
		t.Errorf("without position: %d %q", line, procedure)
	}
	line, _ = placeOf("SELECT 1;\n\nSELEC 2;", &pgconn.PgError{Position: 12}, 1, true)
	if line != 3 {
		t.Errorf("by position: %d", line)
	}
	line, _ = placeOf("SELECT 'é';\nSELEC", &pgconn.PgError{Position: 13}, 1, true)
	if line != 2 {
		t.Errorf("position counts characters: %d", line)
	}
	line, procedure = placeOf(batch, &pgconn.PgError{Where: "PL/pgSQL function add_one(integer) line 3 at RAISE\nSQL statement \"x\""}, 0, true)
	if line != 3 || procedure != "add_one(integer)" {
		t.Errorf("in a function: %d %q", line, procedure)
	}
	if line, _ := placeOf(batch, &pgconn.PgError{}, 1, false); line != 0 {
		t.Errorf("a notice without place got line %d", line)
	}
}

func TestQuoteLiteral(t *testing.T) {
	if got, ok := quoteLiteral(`it's \ fine`); !ok || got != `'it''s \ fine'` {
		t.Errorf("%s", got)
	}
	if _, ok := quoteLiteral("a\x00b"); ok {
		t.Error("NUL accepted")
	}
}

func TestObjectIDs(t *testing.T) {
	keys := []model.ObjectKey{
		{Class: model.ClassTable, ID: "016384"}, {Class: model.ClassFunction, ID: "20"},
		{Class: model.ClassTrigger, ID: "30"}, {Class: model.ClassConstraint, ID: "40"},
	}
	owners, ids, err := objectIDs(keys)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(owners, []string{"r16384", "p20", "t30", "k40"}) {
		t.Errorf("owners %v", owners)
	}
	statement := withIDs("{relations} {routines} {triggers} {constraints}", ids)
	if statement != "'{16384}'::oid[] '{20}'::oid[] '{30}'::oid[] '{40}'::oid[]" {
		t.Errorf("statement %s", statement)
	}
	for _, bad := range []model.ObjectKey{{Class: model.ClassSchema, ID: "1"}, {Class: model.ClassColumn, ID: "1"}, {Class: model.ClassTable, ID: "x"}, {Class: model.ClassTable, ID: "1; DROP"}} {
		if _, _, err := objectIDs([]model.ObjectKey{bad}); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if _, _, err := objectIDs(nil); err == nil {
		t.Error("no keys accepted")
	}
}

func TestDecodeSourceMismatch(t *testing.T) {
	object := set([]string{"owner_id", "object_id", "class", "kind", "schema_name", "name", "signature", "parent_id", "modified_hint"},
		[]any{"r5", "5", "view", "v", "public", "v", "", nil, "1"})
	view := set([]string{"owner_id", "definition"}, []any{"r5", nil})
	_, mismatch, err := decodeSource("db", sectionSets{"object": object, "view": view})
	if err != nil || mismatch == "" {
		t.Fatalf("%v %q", err, mismatch)
	}
	view = set(view.columns, []any{"r5", "CREATE OR REPLACE VIEW public.v AS\n SELECT 1;"})
	source, mismatch, err := decodeSource("db", sectionSets{"object": object, "view": view})
	if err != nil || mismatch != "" || source.Definition.State != model.DefPresent {
		t.Fatalf("%+v %q %v", source, mismatch, err)
	}
	table := set(object.columns, []any{"r6", "6", "table", "r", "public", "t", "", nil, "1"})
	source, _, _ = decodeSource("db", sectionSets{"object": table})
	if source.Definition.State != model.DefAbsent {
		t.Errorf("table source %+v", source.Definition)
	}
	if _, _, err := decodeSource("db", sectionSets{}); err == nil {
		t.Error("a missing object has a source")
	}
}

func TestCheckExpressionAndTriggerBits(t *testing.T) {
	if got := checkExpression("CHECK ((price > 0)) NOT VALID"); got != "((price > 0))" {
		t.Errorf("%q", got)
	}
	bits := int64(triggerRow | triggerBefore | triggerInsert | triggerUpdate)
	if triggerTiming(bits) != "BEFORE" || !reflect.DeepEqual(triggerEvents(bits), []string{"INSERT", "UPDATE"}) || triggerLevel(bits) != "FOR EACH ROW" {
		t.Errorf("bits %d", bits)
	}
	if triggerTiming(triggerInstead|triggerRow) != "INSTEAD OF" || triggerTiming(triggerDelete) != "AFTER" {
		t.Error("timing")
	}
}

func TestFieldsRefuseShiftedColumns(t *testing.T) {
	f := fieldsOf("x", set([]string{"a"}, []any{"t"}), 0)
	f.flag("b")
	if f.err == nil {
		t.Error("a missing column was read")
	}
	f = fieldsOf("x", set([]string{"a"}, []any{"yes"}), 0)
	f.flag("a")
	if f.err == nil {
		t.Error("a flag that is not t or f was read")
	}
	f = fieldsOf("x", set([]string{"a"}, []any{"1.5"}), 0)
	f.integer("a")
	if f.err == nil {
		t.Error("a fraction was read as an integer")
	}
}

// Without the right to read the system identifier, the GUID is the address
// with the database's oid, and the server name says so.
func TestDatabaseEvidence(t *testing.T) {
	c := &conn{transport: &transport{host: "127.0.0.1", port: 5432}}
	systemID := "7720454139583455273"
	evidence := c.databaseEvidence("shop", "16500", &systemID, true)
	if *evidence.GUID != "7720454139583455273/16500" || evidence.State != "ONLINE" || evidence.CreateDate != notRecorded {
		t.Errorf("%+v", evidence)
	}
	evidence = c.databaseEvidence("shop", "16500", nil, false)
	if *evidence.GUID != "127.0.0.1:5432/16500" || evidence.ServerName != "127.0.0.1:5432" || !strings.Contains(evidence.Note, "may not read the cluster's system identifier") || evidence.State == "ONLINE" {
		t.Errorf("%+v", evidence)
	}
}
