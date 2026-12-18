package pgsql

import (
	"fmt"
	"strconv"
	"strings"

	"troth/internal/dialect/plain"
	m "troth/internal/model"
)

// GuardState is the SQLSTATE of the check at the start of a plan's
// transaction, when the table is not the one the plan was made from. The
// runner reads it as "make the plan again".
const GuardState = "TR001"

// lockWait is how long the lock on the table is waited for before the step
// fails, as for SQL Server.
const lockWait = "15s"

// guard writes the start of the transaction: a lock on the table held to the
// end, then a check under it that the table is the one the plan was made
// from. The table's own catalog row must be the same row version (xmin, which
// changes when it is altered, renamed or rebuilt), and its columns must be
// the same names, types and nullability in the same order, because some
// changes of columns do not touch that row.
func guard(object m.Object, columns []m.Column, table, shown string) []string {
	lines := []string{
		fmt.Sprintf("-- %s must still be there, and as it was read; it stays locked until the end.", shown),
		"SET LOCAL lock_timeout = '" + lockWait + "';",
		fmt.Sprintf("LOCK TABLE %s IN ACCESS EXCLUSIVE MODE;", table),
	}
	oid, err := strconv.ParseUint(strings.TrimPrefix(object.Key.ID, "r"), 10, 32)
	if err != nil || !strings.HasPrefix(object.Key.ID, "r") {
		return lines // no id to check against: the lock alone
	}
	var same []string
	same = append(same, fmt.Sprintf("c.oid = %d", oid))
	if object.ModifiedHint != "" {
		same = append(same, "c.xmin::text = "+plain.String(object.ModifiedHint))
	}
	changed := fmt.Sprintf("%s has changed since the plan was made", shown)
	lines = append(lines, fmt.Sprintf(`DO $troth$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_class AS c WHERE %s)
     OR (SELECT string_agg(a.attname || ' ' || pg_catalog.format_type(a.atttypid, a.atttypmod) || CASE WHEN a.attnotnull THEN ' NOT NULL' ELSE '' END, ', ' ORDER BY a.attnum)
         FROM pg_catalog.pg_attribute AS a WHERE a.attrelid = %d AND a.attnum > 0 AND NOT a.attisdropped) IS DISTINCT FROM %s THEN
    RAISE EXCEPTION USING ERRCODE = '%s', MESSAGE = %s;
  END IF;
END
$troth$;`, strings.Join(same, " AND "), oid, plain.String(columnsText(columns)), GuardState, plain.String(changed)))
	return lines
}

// columnsText writes the columns as the check reads them from the catalog.
func columnsText(columns []m.Column) string {
	var each []string
	for _, column := range columns {
		text := column.Name + " " + column.Type
		if !column.Nullable {
			text += " NOT NULL"
		}
		each = append(each, text)
	}
	return strings.Join(each, ", ")
}
