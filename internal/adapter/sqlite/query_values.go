package sqlite

import (
	"encoding/hex"
	"strconv"
	"strings"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"

	"troth/internal/model"
)

// Values are shown as text that loses nothing: an integer's digits, a real
// number's shortest exact form, text as stored, and bytes as 0x..., as the
// SQL Server adapter shows binary. A column's type is the type its table
// declares, exactly as written, or "" for an expression: SQLite stores each
// value with a type of its own, whatever the column says.

// describeColumns names a statement's columns and their declared types.
func describeColumns(h *handle, statement uintptr) []model.QueryColumn {
	count := int(sqlite3.Xsqlite3_column_count(h.tls, statement))
	columns := make([]model.QueryColumn, count)
	for i := range columns {
		columns[i] = model.QueryColumn{
			Name: libc.GoString(sqlite3.Xsqlite3_column_name(h.tls, statement, int32(i))),
			Type: libc.GoString(sqlite3.Xsqlite3_column_decltype(h.tls, statement, int32(i))),
		}
	}
	return columns
}

// withNumeric marks the columns shown to the right: by the declared type's
// affinity, or for an expression by the first row's value. statement is 0
// when there is no row.
func withNumeric(columns []model.QueryColumn, h *handle, statement uintptr) []model.QueryColumn {
	out := make([]model.QueryColumn, len(columns))
	for i, column := range columns {
		out[i] = column
		if column.Type != "" {
			out[i].Numeric = numericAffinity(column.Type)
			continue
		}
		if statement != 0 {
			switch sqlite3.Xsqlite3_column_type(h.tls, statement, int32(i)) {
			case sqlite3.SQLITE_INTEGER, sqlite3.SQLITE_FLOAT:
				out[i].Numeric = true
			}
		}
	}
	return out
}

// numericAffinity follows SQLite's rules for a declared type's affinity
// (datatype3.html, 3.1): INTEGER, REAL and NUMERIC are numbers.
func numericAffinity(declared string) bool {
	upper := strings.ToUpper(declared)
	switch {
	case strings.Contains(upper, "INT"):
		return true
	case strings.Contains(upper, "CHAR"), strings.Contains(upper, "CLOB"), strings.Contains(upper, "TEXT"), strings.Contains(upper, "BLOB"):
		return false
	}
	return true // REAL, FLOA, DOUB, and anything else is NUMERIC
}

// rowValues reads the current row.
func rowValues(h *handle, statement uintptr, count int) []model.QueryValue {
	values := make([]model.QueryValue, count)
	for i := range values {
		column := int32(i)
		var text string
		switch sqlite3.Xsqlite3_column_type(h.tls, statement, column) {
		case sqlite3.SQLITE_NULL:
			continue
		case sqlite3.SQLITE_INTEGER:
			text = strconv.FormatInt(int64(sqlite3.Xsqlite3_column_int64(h.tls, statement, column)), 10)
		case sqlite3.SQLITE_FLOAT:
			text = realText(sqlite3.Xsqlite3_column_double(h.tls, statement, column))
		case sqlite3.SQLITE_BLOB:
			data := sqlite3.Xsqlite3_column_blob(h.tls, statement, column)
			size := int(sqlite3.Xsqlite3_column_bytes(h.tls, statement, column))
			text = "0x"
			if data != 0 && size > 0 {
				text += strings.ToUpper(hex.EncodeToString(libc.GoBytes(data, size)))
			}
		default: // SQLITE_TEXT
			data := sqlite3.Xsqlite3_column_text(h.tls, statement, column)
			size := int(sqlite3.Xsqlite3_column_bytes(h.tls, statement, column))
			if data != 0 && size > 0 {
				text = string(libc.GoBytes(data, size)) // copies out of SQLite's memory
			}
		}
		values[i] = &text
	}
	return values
}

// realText writes a real number in the shortest form that reads back as the
// same number, keeping a decimal point so that 2.0 does not look like 2.
func realText(value float64) string {
	text := strconv.FormatFloat(value, 'g', -1, 64)
	if !strings.ContainsAny(text, ".eEnN") { // not 1e+20, NaN or Inf
		text += ".0"
	}
	return text
}
