package mysql

import (
	"database/sql/driver"
	"encoding/hex"
	"fmt"
	"math"
	"strings"

	"troth/internal/model"
)

// Values reach a query tab as the server wrote them: the bytes of the text
// protocol, unchanged (driver_state.go), so a DOUBLE, a DECIMAL, a date or a
// ZEROFILL number reads exactly as the mysql client shows it. Binary values
// (BINARY, VARBINARY, BLOB, BIT, GEOMETRY, VECTOR, and binary strings that
// functions return) are written as 0x and their bytes in hex, which is exact
// and is how the mysql client shows them with --binary-as-hex.

// valueText writes one non-NULL value.
type valueText func(raw []byte) string

func showText(raw []byte) string { return string(raw) }

func showHex(raw []byte) string { return "0x" + strings.ToUpper(hex.EncodeToString(raw)) }

// binaryTypeNames are the driver's names of types whose values are bytes.
var binaryTypeNames = map[string]bool{
	"BINARY": true, "VARBINARY": true, "TINYBLOB": true, "BLOB": true, "MEDIUMBLOB": true, "LONGBLOB": true,
	"BIT": true, "GEOMETRY": true, "VECTOR": true,
}

// numericTypeNames are shown to the right.
var numericTypeNames = map[string]bool{
	"TINYINT": true, "SMALLINT": true, "MEDIUMINT": true, "INT": true, "BIGINT": true,
	"UNSIGNED TINYINT": true, "UNSIGNED SMALLINT": true, "UNSIGNED MEDIUMINT": true, "UNSIGNED INT": true, "UNSIGNED BIGINT": true,
	"DECIMAL": true, "FLOAT": true, "DOUBLE": true, "YEAR": true,
}

// describeColumns names a result's columns and says how to write their
// values. The type is the driver's name of the protocol type, in lower case,
// with the precision and scale of a DECIMAL; the server does not send a
// column's declared length in characters.
func describeColumns(rows driver.Rows, names []string) ([]model.QueryColumn, []valueText) {
	columns := make([]model.QueryColumn, len(names))
	show := make([]valueText, len(names))
	for i, name := range names {
		typeName := ""
		if typed, ok := rows.(driver.RowsColumnTypeDatabaseTypeName); ok {
			typeName = typed.ColumnTypeDatabaseTypeName(i)
		}
		columns[i] = model.QueryColumn{Name: name, Type: sqlTypeName(rows, i, typeName), Numeric: numericTypeNames[typeName]}
		show[i] = showText
		if binaryTypeNames[typeName] {
			show[i] = showHex
		}
	}
	return columns, show
}

// sqlTypeName writes a type as SQL does: "UNSIGNED INT" is "int unsigned".
func sqlTypeName(rows driver.Rows, i int, typeName string) string {
	name := strings.ToLower(typeName)
	if rest, unsigned := strings.CutPrefix(name, "unsigned "); unsigned {
		name = rest + " unsigned"
	}
	if typeName == "DECIMAL" {
		if scaled, ok := rows.(driver.RowsColumnTypePrecisionScale); ok {
			if precision, scale, ok := scaled.ColumnTypePrecisionScale(i); ok && precision != math.MaxInt64 {
				return fmt.Sprintf("decimal(%d,%d)", precision, scale)
			}
		}
	}
	return name
}
