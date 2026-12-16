package mssql

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"troth/internal/model"
)

// plainTable is a detailTableSQL row with every setting at its default.
func plainTable(changes row) row {
	base := row{
		"temporal_type": "NON_TEMPORAL_TABLE", "is_memory_optimized": false, "durability": "SCHEMA_AND_DATA",
		"is_node": false, "is_edge": false, "is_external": false, "is_filetable": false, "lock_escalation": "TABLE",
		"text_in_row_limit": int64(0), "large_value_types_out_of_row": false, "uses_ansi_nulls": true,
		"lock_on_bulk_load": false, "is_tracked_by_cdc": false, "is_published": false, "is_stretched": false, "is_change_tracked": false,
		"ledger_type": "NON_LEDGER_TABLE", "data_retention_period": int64(-1),
	}
	maps.Copy(base, changes)
	return base
}

func withColumn(changes row) row {
	column := intColumn(1, "C")
	maps.Copy(column, changes)
	return column
}

// Every setting a test server cannot have (or that live tests cover only on
// one version) still produces exactly its sentence, and a default produces
// none.
func TestEachSettingNamesItself(t *testing.T) {
	cases := []struct {
		name   string
		table  row
		column row
		want   []string
	}{
		{"all defaults", plainTable(nil), intColumn(1, "C"), []string{}},
		{"published", plainTable(row{"is_published": true}), nil, []string{"Table is published for replication."}},
		{"stretched", plainTable(row{"is_stretched": true}), nil, []string{"Table uses Stretch Database (REMOTE_DATA_ARCHIVE)."}},
		{"captured", plainTable(row{"is_tracked_by_cdc": true}), nil, []string{"Table is captured by change data capture."}},
		{"finite retention", plainTable(row{"temporal_type": "SYSTEM_VERSIONED_TEMPORAL_TABLE", "history_table": "dbo.H", "history_retention_period": int64(6), "history_retention_unit": "MONTH"}), nil,
			[]string{"Table is SYSTEM_VERSIONED with history table dbo.H and HISTORY_RETENTION_PERIOD = 6 MONTH."}},
		{"history table hidden", plainTable(row{"temporal_type": "SYSTEM_VERSIONED_TEMPORAL_TABLE", "history_retention_period": int64(-1)}), nil,
			[]string{"Table is SYSTEM_VERSIONED with a history table this login cannot see and HISTORY_RETENTION_PERIOD = INFINITE."}},
		{"data retention", plainTable(row{"data_retention_period": int64(30), "data_retention_unit": "DAY"}), nil,
			[]string{"Table has DATA_DELETION with a retention period of 30 DAY."}},
		{"encrypted column", nil, withColumn(row{"encryption_type": "DETERMINISTIC"}), []string{"Column C is encrypted with Always Encrypted (DETERMINISTIC)."}},
		{"mask hidden", nil, withColumn(row{"is_masked": true}), []string{"Column C is MASKED; the masking function is not visible to this login."}},
		{"filestream", nil, withColumn(row{"is_filestream": true}), []string{"Column C is FILESTREAM."}},
		{"rule hidden", nil, withColumn(row{"rule_object_id": int64(9)}), []string{"Column C has a bound rule this login cannot see."}},
		{"typed XML collection hidden", nil, withColumn(row{"xml_collection_id": int64(5), "is_xml_document": false}),
			[]string{"Column C is typed XML (CONTENT) with a schema collection this read cannot name."}},
		{"dropped ledger column", nil, withColumn(row{"is_dropped_ledger_column": true}), []string{"Column C is a dropped ledger column."}},
	}
	for _, c := range cases {
		extra := map[string][]row{}
		if c.table != nil {
			extra["table"] = []row{c.table}
		}
		columns := []row{intColumn(2, "Other")}
		if c.column != nil {
			columns = append(columns, c.column)
		}
		detail, err := decodeDetail("db1", detailPass(t, "U", columns, extra))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if !slices.Equal(detail.NotShown, c.want) {
			t.Errorf("%s: NotShown %q, want %q", c.name, detail.NotShown, c.want)
		}
	}
}

// A clustered columnstore index always reports its lock options off; that is
// not a setting someone chose.
func TestColumnstoreLockOptionsAreNotNamed(t *testing.T) {
	index := row{
		"index_id": int64(1), "name": "CCI", "type": int64(indexTypeClusteredColumnstore), "type_desc": "CLUSTERED COLUMNSTORE",
		"is_unique": false, "is_primary_key": false, "is_unique_constraint": false, "is_disabled": false, "has_filter": false,
		"fill_factor": int64(0), "is_padded": false, "ignore_dup_key": false, "allow_row_locks": false, "allow_page_locks": false,
	}
	part := func(id, order int64, name string) row {
		return row{"index_id": int64(1), "index_column_id": id, "key_ordinal": int64(0), "partition_ordinal": int64(0),
			"is_descending_key": false, "is_included_column": false, "column_id": id, "column_name": name, "columnstore_order": order}
	}

	detail, err := decodeDetail("db1", detailPass(t, "U", []row{intColumn(1, "A")}, map[string][]row{
		"indexes":       {index},
		"index_columns": {part(1, 2, "A"), part(2, 1, "B")},
	}))

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Index CCI is a columnstore index ORDER (B, A)."}; !slices.Equal(detail.NotShown, want) {
		t.Errorf("NotShown %q, want %q", detail.NotShown, want)
	}
	if got := len(detail.Indexes[0].Parts); got != 2 {
		t.Errorf("%d parts, want both columnstore columns", got)
	}
}

// Finding 14: a type this login cannot see is never shown without its
// length. A system type keeps its length through its name; an alias type
// says in words that it is hidden, and NotShown names the column.
func TestHiddenTypeNeverLooksComplete(t *testing.T) {
	hiddenType := func(systemID, userID int64, fallback any) row {
		return withColumn(row{
			"type_name": nil, "type_schema": nil, "type_user_defined": nil, "type_is_table": nil,
			"type_name_fallback": fallback, "system_type_id": systemID, "user_type_id": userID, "max_length": int64(40),
		})
	}
	cases := []struct {
		name     string
		column   row
		wantType string
		wantLine bool
	}{
		{"system type nvarchar(20)", hiddenType(231, 231, "nvarchar"), "nvarchar(20)", false},
		{"alias type, name visible", hiddenType(231, 257, "CustomerName"), "(type not visible to this login)", true},
		{"alias type, nothing visible", hiddenType(231, 257, nil), "(type not visible to this login)", true},
	}
	for _, c := range cases {
		detail, err := decodeDetail("db1", detailPass(t, "U", []row{c.column}, nil))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := detail.Columns[0].Type; got != c.wantType {
			t.Errorf("%s: type %q, want %q", c.name, got, c.wantType)
		}
		line := "Column C's data type is not visible to this login."
		if slices.Contains(detail.NotShown, line) != c.wantLine {
			t.Errorf("%s: NotShown %q, want the line %v", c.name, detail.NotShown, c.wantLine)
		}
	}
}

// Finding 14 for parameters, including a function's unnamed return value.
func TestHiddenParameterTypeIsNamed(t *testing.T) {
	parameter := func(ordinal int64, name string) row {
		return row{"parameter_id": ordinal, "name": name, "type_name": nil, "type_name_fallback": nil,
			"system_type_id": int64(231), "user_type_id": int64(257), "max_length": int64(40), "is_output": ordinal == 0}
	}
	detail, err := decodeDetail("db1", detailPass(t, "FN", nil, map[string][]row{
		"parameters": {parameter(0, ""), parameter(1, "@name")},
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"The return value's data type is not visible to this login.", "Parameter @name's data type is not visible to this login."}
	if !slices.Equal(detail.NotShown, want) {
		t.Errorf("NotShown %q, want %q", detail.NotShown, want)
	}
}

// Finding 14 for a sequence.
func TestHiddenSequenceTypeIsNamed(t *testing.T) {
	detail, err := decodeDetail("db1", detailPass(t, "SO", nil, map[string][]row{
		"sequence": {{"system_type_id": int64(56), "user_type_id": int64(257), "start_value": "1"}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if detail.Properties[0].Value != "(type not visible to this login)" || !slices.Equal(detail.NotShown, []string{"The sequence's data type is not visible to this login."}) {
		t.Errorf("properties %v, NotShown %q", detail.Properties, detail.NotShown)
	}
}

// Finding 19: a wrong type in the object row is an invalid read, never a
// detail with a blank field.
func TestObjectRowDecodeErrorIsReported(t *testing.T) {
	for _, column := range []string{"name", "modify_date"} {
		sets := detailPass(t, "U", []row{intColumn(1, "C")}, nil)
		position := slices.Index(sets["object"].columns, column)
		sets["object"].rows[0][position] = int64(7) // text expected

		_, err := decodeDetail("db1", sets)

		expectKind(t, err, model.ErrInvalidRead)
		if err != nil && !strings.Contains(err.Error(), column) {
			t.Errorf("the error does not name the column %s: %v", column, err)
		}
	}
}
