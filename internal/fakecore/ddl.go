// Generated DDL for objects without a stored definition.

package fakecore

import (
	"fmt"
	"strings"

	m "troth/internal/model"
)

// generateDDL writes CREATE statements from an object's detail. The second
// result lists what the DDL leaves out, so the window can label it incomplete.
func generateDDL(db *fakeDatabase, object *fakeObject) (string, []string) {
	var ddl strings.Builder
	var incomplete []string
	det := object.detail
	fmt.Fprintf(&ddl, "CREATE TABLE %s.%s (\n", quote(object.obj.Schema), quote(object.obj.Name))
	for i, column := range det.Columns {
		fmt.Fprintf(&ddl, "    %s %s", quote(column.Name), column.Type)
		if column.Computed.State == m.DefPresent {
			fmt.Fprintf(&ddl, " AS %s PERSISTED", column.Computed.Text)
		}
		if column.Identity != nil {
			fmt.Fprintf(&ddl, " IDENTITY(%s,%s)", column.Identity.Seed, column.Identity.Increment)
		}
		if column.Nullable {
			ddl.WriteString(" NULL")
		} else {
			ddl.WriteString(" NOT NULL")
		}
		switch column.Default.State {
		case m.DefPresent:
			fmt.Fprintf(&ddl, " CONSTRAINT %s DEFAULT %s", quote(column.DefaultName), column.Default.Text)
		case m.DefHidden:
			incomplete = append(incomplete, "The default on column "+column.Name+" is hidden from this login; the script leaves it out.")
		}
		if i < len(det.Columns)-1 {
			ddl.WriteString(",")
		}
		ddl.WriteString("\n")
	}
	ddl.WriteString(");\n")
	for _, index := range det.Indexes {
		var parts, inc []string
		for _, part := range index.Parts {
			if part.Kind == m.PartNotAccessible {
				incomplete = append(incomplete, "Index "+index.Name+" has a part this login cannot see.")
				continue
			}
			text := quote(part.Text)
			if part.Kind == m.PartExpression {
				text = part.Text
			}
			if part.Included {
				inc = append(inc, text)
				continue
			}
			if part.Descending {
				text += " DESC"
			}
			parts = append(parts, text)
		}
		if index.PrimaryKey {
			fmt.Fprintf(&ddl, "ALTER TABLE %s.%s ADD CONSTRAINT %s PRIMARY KEY %s (%s);\n", quote(object.obj.Schema), quote(object.obj.Name), quote(index.Name), index.Type, strings.Join(parts, ", "))
			continue
		}
		unique := ""
		if index.Unique {
			unique = "UNIQUE "
		}
		fmt.Fprintf(&ddl, "CREATE %s%s INDEX %s ON %s.%s (%s)", unique, index.Type, quote(index.Name), quote(object.obj.Schema), quote(object.obj.Name), strings.Join(parts, ", "))
		if len(inc) > 0 {
			fmt.Fprintf(&ddl, " INCLUDE (%s)", strings.Join(inc, ", "))
		}
		if index.Filter.State == m.DefPresent {
			fmt.Fprintf(&ddl, " WHERE %s", index.Filter.Text)
		}
		ddl.WriteString(";\n")
	}
	for _, check := range det.Checks {
		if check.Definition.State == m.DefHidden {
			incomplete = append(incomplete, "Check "+check.Name+" is hidden from this login; the script leaves it out.")
			continue
		}
		fmt.Fprintf(&ddl, "ALTER TABLE %s.%s ADD CONSTRAINT %s CHECK %s;\n", quote(object.obj.Schema), quote(object.obj.Name), quote(check.Name), check.Definition.Text)
	}
	for _, edge := range db.edges {
		if edge.From.Key != object.obj.Key {
			continue
		}
		if edge.To.State != m.EndResolved {
			incomplete = append(incomplete, "Foreign key "+edge.Name+" points to a table this login cannot see; the script leaves it out.")
			continue
		}
		var fromColumns, toColumns []string
		for _, columnName := range edge.From.Columns {
			fromColumns = append(fromColumns, quote(columnName))
		}
		for _, columnName := range edge.To.Columns {
			toColumns = append(toColumns, quote(columnName))
		}
		fmt.Fprintf(&ddl, "ALTER TABLE %s.%s ADD CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s.%s (%s);\n",
			quote(object.obj.Schema), quote(object.obj.Name), quote(edge.Name), strings.Join(fromColumns, ", "), quote(edge.To.Schema), quote(edge.To.Name), strings.Join(toColumns, ", "))
	}
	return ddl.String(), incomplete
}

// quote brackets a name as T-SQL does, doubling closing brackets.
func quote(s string) string { return "[" + strings.ReplaceAll(s, "]", "]]") + "]" }
