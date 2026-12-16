package mssql

import (
	"strings"
	"testing"
	"unicode"
)

// Unit-test fixtures are written by column name and laid out using the
// aliases of the real SELECT in statements.go, so a fixture follows the
// statement it stands in for and a renamed column fails the test.

// row is one fixture row: column alias to value. Columns left out are NULL.
type row map[string]any

// setFor builds the result set that statement would return with these rows.
func setFor(t *testing.T, statement string, rows ...row) resultSet {
	t.Helper()
	columns := selectColumns(statement)
	known := map[string]bool{}
	for _, c := range columns {
		known[c] = true
	}
	set := resultSet{columns: columns}
	for _, r := range rows {
		values := make([]any, len(columns))
		for name, value := range r {
			if !known[name] {
				t.Fatalf("fixture column %q is not in the statement's columns %v", name, columns)
			}
			for i, c := range columns {
				if c == name {
					values[i] = value
				}
			}
		}
		set.rows = append(set.rows, values)
	}
	return set
}

// selectColumns returns the column names of a statement's first SELECT
// list: each item's alias, or the column name after the last dot.
func selectColumns(statement string) []string {
	text := strings.TrimSpace(statement)
	text = strings.TrimSpace(strings.TrimPrefix(text, "SELECT"))
	var items []string
	depth, start := 0, 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				items = append(items, text[start:i])
				start = i + 1
			}
		}
		if depth == 0 && startsKeyword(text[i:], "FROM") && i > 0 && unicode.IsSpace(rune(text[i-1])) {
			items = append(items, text[start:i])
			start = -1
			break
		}
	}
	if start >= 0 {
		items = append(items, text[start:])
	}
	var columns []string
	for _, item := range items {
		words := strings.Fields(item)
		last := words[len(words)-1]
		if dot := strings.LastIndex(last, "."); dot >= 0 {
			last = last[dot+1:]
		}
		columns = append(columns, last)
	}
	return columns
}

func startsKeyword(text, keyword string) bool {
	return strings.HasPrefix(text, keyword) && len(text) > len(keyword) && unicode.IsSpace(rune(text[len(keyword)]))
}

func TestSelectColumnsReadsAliases(t *testing.T) {
	cases := map[string]string{
		namesContextSQL:                    "default_schema",
		namesSchemasSQL:                    "schema_id name",
		stampSQL:                           "database_name database_guid create_date state server_name principal session_id full_coverage",
		namesNotReadSQL(map[string]bool{}): "kind n",
		sourceCheckSQL:                     "owner_id definition",
		detailSynonymSQL:                   "owner_id base_object_name",
	}
	for statement, want := range cases {
		if got := strings.Join(selectColumns(statement), " "); got != want {
			t.Errorf("columns %q, want %q", got, want)
		}
	}
	if got := len(selectColumns(detailColumnsSQL(nil))); got != 42 {
		t.Errorf("detailColumnsSQL has %d columns, want 42", got)
	}
	if got := strings.Join(selectColumns(detailStorageSQL), " "); got != "owner_id index_id index_name data_space data_space_type data_space_is_default partition_columns compression" {
		t.Errorf("detailStorageSQL columns %q", got)
	}
}

func stringPointer(s string) *string { return &s }
