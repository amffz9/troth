package sqlite

import (
	"fmt"
	"slices"
	"strings"

	"troth/internal/change"
	m "troth/internal/model"
)

// shape is a table as SQLite's CREATE TABLE says it, taken from what Troth
// read, so that a change can be made to it and the table written anew.
type shape struct {
	columns     []shapeColumn
	primary     []string
	primaryName string
	uniques     []namedColumns
	checks      []namedCheck
	foreignKeys []foreignKey
	indexes     []m.Index // indexes of their own, created again after
	options     []string  // WITHOUT ROWID and STRICT, written after the columns
}

type shapeColumn struct {
	name, typ, collation string
	nullable, identity   bool
	defaultText          string
}

type namedColumns struct {
	name    string // "" for one SQLite named itself
	columns []string
}

type namedCheck struct{ name, expression string }

type foreignKey struct {
	name                         string
	columns, refColumns          []string
	refTable, onDelete, onUpdate string
}

// shapeOf takes a table apart. Whatever it cannot carry over it says as a
// warning.
func (w *writer) shapeOf() shape {
	detail := w.At.Detail
	var s shape
	for _, column := range detail.Columns {
		if column.Computed.State != m.DefAbsent {
			w.Warn(fmt.Sprintf("%s is a generated column; Troth writes it as a plain one, and its values are copied as they are.", column.Name))
		}
		each := shapeColumn{name: column.Name, typ: column.Type, collation: column.Collation, nullable: column.Nullable, identity: column.Identity != nil}
		switch column.Default.State {
		case m.DefPresent:
			each.defaultText = column.Default.Text
		case m.DefHidden:
			w.Warn(fmt.Sprintf("The default of %s could not be read, so the new table has none.", column.Name))
		}
		s.columns = append(s.columns, each)
	}
	// The adapter says both as properties of the table (its decode_detail.go).
	for _, property := range detail.Properties {
		switch {
		case property.Name == "table type" && property.Value == "WITHOUT ROWID":
			s.options = append(s.options, "WITHOUT ROWID")
		case property.Name == "STRICT":
			s.options = append(s.options, "STRICT")
		}
	}
	for _, index := range detail.Indexes {
		columns := change.KeyColumns(index)
		switch {
		case index.PrimaryKey:
			s.primary, s.primaryName = columns, index.Name
			// SQLite's own name of the index, and the adapter's words for a
			// rowid alias, are no names a constraint was given.
			if strings.HasPrefix(index.Name, "sqlite_autoindex_") || index.Type == "ROWID" {
				s.primaryName = ""
			}
		case index.UniqueConstraint || strings.HasPrefix(index.Name, "sqlite_autoindex_"):
			name := index.Name
			if strings.HasPrefix(name, "sqlite_autoindex_") {
				name = ""
			}
			s.uniques = append(s.uniques, namedColumns{name: name, columns: columns})
		default:
			s.indexes = append(s.indexes, index)
		}
	}
	for _, check := range detail.Checks {
		if check.Definition.State != m.DefPresent {
			w.Warn(fmt.Sprintf("The text of check %s could not be read, so the new table does not have it.", check.Name))
			continue
		}
		s.checks = append(s.checks, namedCheck{name: check.Name, expression: check.Definition.Text})
	}
	for _, edge := range w.At.ForeignKeys {
		if edge.To.State != m.EndResolved && edge.To.Name == "" {
			w.Warn(fmt.Sprintf("Foreign key %s points at a table Troth cannot name, so the new table does not have it.", edge.Name))
			continue
		}
		name := edge.Name
		if strings.HasPrefix(name, "(") {
			name = "" // the adapter's description of a key without a name
		}
		s.foreignKeys = append(s.foreignKeys, foreignKey{name: name, columns: edge.From.Columns, refColumns: edge.To.Columns,
			refTable: edge.To.Name, onDelete: edge.OnDelete, onUpdate: edge.OnUpdate})
	}
	return s
}

// rebuild writes the change as a script that builds the table anew.
func (w *writer) rebuild(why string) {
	s := w.shapeOf()
	copied := w.apply(&s)
	if len(w.Problems) > 0 {
		return
	}
	newName := w.name + "__troth_new"
	var text strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&text, format+"\n", args...) }
	line("PRAGMA foreign_keys = OFF;")
	line("BEGIN;")
	line("%s", s.createTable(quote.Name(newName)))
	list := quote.List(copied)
	line("INSERT INTO %s (%s)\nSELECT %s FROM %s;", quote.Name(newName), list, list, w.table)
	line("DROP TABLE %s;", w.table)
	line("-- The old way of renaming leaves the triggers and views of other tables as they are.")
	line("PRAGMA legacy_alter_table = ON;")
	line("ALTER TABLE %s RENAME TO %s;", quote.Name(newName), w.table)
	line("PRAGMA legacy_alter_table = OFF;")
	var indexNames []string
	for _, index := range s.indexes {
		if statement, ok := w.indexStatement(index); ok {
			line("%s", statement)
			indexNames = append(indexNames, index.Name)
		}
	}
	line("-- Lists every row whose foreign key now points at nothing; it should list none.")
	line("PRAGMA foreign_key_check(%s);", w.table)
	line("COMMIT;")
	line("PRAGMA foreign_keys = ON;")

	w.ScriptOnly = why + " The script builds " + w.name + " anew and copies every row with its values; read it, then run it yourself."
	w.Script = text.String()
	if len(indexNames) > 0 {
		w.Warn(fmt.Sprintf("Index %s is created again from what Troth read.", change.Join(indexNames)))
	}
	if triggers := w.At.Detail.Triggers; len(triggers) > 0 {
		var names []string
		for _, trigger := range triggers {
			names = append(names, trigger.Name)
		}
		w.Warn(fmt.Sprintf("Trigger %s goes with the old table and is not created again: Troth does not hold its text. Copy it before you run the script.", change.Join(names)))
	}
	w.Warn("Views that name " + w.name + " are not checked by the script. SQLite reads them again when they are used.")
	if len(w.At.ReferencedBy) > 0 {
		w.Warn(fmt.Sprintf("Foreign keys of other tables point at %s. The script turns foreign keys off while it runs and checks them at the end.", w.name))
	}
}

// apply makes the change to the shape, and returns the columns whose
// values are copied.
func (w *writer) apply(s *shape) []string {
	c := w.Change
	var copied []string
	for _, column := range s.columns {
		copied = append(copied, column.name)
	}
	switch c.Kind {
	case change.AlterColumn:
		wanted := c.AlterColumn
		for i := range s.columns {
			column := &s.columns[i]
			if !strings.EqualFold(column.name, wanted.Column) {
				continue
			}
			if !change.SameType(column.typ, wanted.Type) {
				if warning := change.TypeChange(column.name, column.typ, wanted.Type); warning != "" {
					w.Warn(warning)
				}
				w.Warn(fmt.Sprintf("SQLite does not hold values of %s to its type: it converts what it can to %s and keeps the rest as it is.", column.name, wanted.Type))
			}
			if column.nullable && !wanted.Nullable {
				w.Warn(change.NotNull(column.name, w.name))
			}
			column.typ, column.nullable = wanted.Type, wanted.Nullable
			if wanted.Default != "" || column.defaultText != "" {
				column.defaultText = wanted.Default
			}
			if wanted.AddIdentity != nil {
				base, _, _ := change.TypeWords(wanted.Type)
				if len(s.primary) != 1 || !strings.EqualFold(s.primary[0], column.name) || base != "integer" {
					w.Refuse("addIdentity", "In SQLite only the one INTEGER column of the primary key can number rows by itself.")
				}
				column.identity = true
			}
		}
	case change.DropColumn:
		name := exactName(w.At, c.DropColumn.Name)
		if slices.ContainsFunc(s.primary, func(key string) bool { return strings.EqualFold(key, name) }) {
			w.Refuse("name", fmt.Sprintf("%s is in the primary key. Delete the key first.", name))
		}
		s.columns = slices.DeleteFunc(s.columns, func(column shapeColumn) bool { return column.name == name })
		copied = slices.DeleteFunc(copied, func(column string) bool { return column == name })
		uses := func(columns []string) bool {
			return slices.ContainsFunc(columns, func(each string) bool { return strings.EqualFold(each, name) })
		}
		var gone []string
		s.uniques = slices.DeleteFunc(s.uniques, func(key namedColumns) bool {
			if uses(key.columns) {
				gone = append(gone, "unique constraint "+orUnnamed(key.name))
			}
			return uses(key.columns)
		})
		s.foreignKeys = slices.DeleteFunc(s.foreignKeys, func(key foreignKey) bool {
			if uses(key.columns) {
				gone = append(gone, "foreign key "+orUnnamed(key.name))
			}
			return uses(key.columns)
		})
		s.indexes = slices.DeleteFunc(s.indexes, func(index m.Index) bool {
			if uses(change.KeyColumns(index)) {
				gone = append(gone, "index "+index.Name)
				return true
			}
			return false
		})
		s.checks = slices.DeleteFunc(s.checks, func(check namedCheck) bool {
			if strings.Contains(strings.ToLower(check.expression), strings.ToLower(name)) {
				gone = append(gone, "check "+orUnnamed(check.name))
				return true
			}
			return false
		})
		w.Warn(change.DropsValues(name, w.name))
		if len(gone) > 0 {
			w.Warn(fmt.Sprintf("%s used %s, and the new table does not have it.", change.Join(gone), name))
		}
	case change.AddPrimaryKey:
		s.primary = plainList(w.At, c.AddKey.Columns)
		s.primaryName = c.AddKey.Name
		w.Warn(fmt.Sprintf("If two rows of %s have the same values in %s, the script fails. Troth does not look at the data.", w.name, change.Join(s.primary)))
	case change.DropPrimaryKey:
		s.primary, s.primaryName = nil, ""
		for i := range s.columns {
			s.columns[i].identity = false
		}
	case change.AddUnique:
		columns := plainList(w.At, c.AddKey.Columns)
		s.uniques = append(s.uniques, namedColumns{name: c.AddKey.Name, columns: columns})
		w.Warn(fmt.Sprintf("If two rows of %s have the same values in %s, the script fails. Troth does not look at the data.", w.name, change.Join(columns)))
	case change.DropUnique:
		s.uniques = slices.DeleteFunc(s.uniques, func(key namedColumns) bool { return key.name == c.Drop.Name })
	case change.AddForeignKey:
		key := c.AddForeignKey
		s.foreignKeys = append(s.foreignKeys, foreignKey{name: key.Name, columns: plainList(w.At, key.Columns), refColumns: key.RefColumns,
			refTable: key.RefTable, onDelete: key.OnDelete, onUpdate: key.OnUpdate})
		w.Warn(fmt.Sprintf("Rows of %s whose values %s does not have are listed by the check at the end; the script does not stop for them.", w.name, key.RefTable))
	case change.DropForeignKey:
		s.foreignKeys = slices.DeleteFunc(s.foreignKeys, func(key foreignKey) bool { return key.name == c.Drop.Name })
	case change.AddCheck:
		s.checks = append(s.checks, namedCheck{name: c.AddCheck.Name, expression: c.AddCheck.Expression})
		w.Warn(fmt.Sprintf("If a row of %s does not meet %s, the script fails. Troth does not look at the data.", w.name, c.AddCheck.Expression))
	case change.DropCheck:
		s.checks = slices.DeleteFunc(s.checks, func(check namedCheck) bool { return check.name == c.Drop.Name })
	}
	return copied
}

func orUnnamed(name string) string {
	if name == "" {
		return "without a name"
	}
	return name
}

func exactName(at change.Current, name string) string {
	if column, ok := change.FindColumn(at.Detail, name); ok {
		return column.Name
	}
	return name
}

func plainList(at change.Current, names []string) []string {
	exact := make([]string, len(names))
	for i, name := range names {
		exact[i] = exactName(at, name)
	}
	return exact
}

// createTable writes the shape as a CREATE TABLE statement.
func (s shape) createTable(table string) string {
	var lines []string
	inline := false
	for _, column := range s.columns {
		text := quote.Name(column.name) + " " + column.typ
		if column.identity && len(s.primary) == 1 && strings.EqualFold(s.primary[0], column.name) {
			text += " PRIMARY KEY AUTOINCREMENT"
			inline = true
		}
		if !column.nullable {
			text += " NOT NULL"
		}
		if column.defaultText != "" {
			text += " DEFAULT " + column.defaultText
		}
		if column.collation != "" && !strings.EqualFold(column.collation, "BINARY") {
			text += " COLLATE " + column.collation
		}
		lines = append(lines, "    "+strings.TrimSpace(text))
	}
	constraint := func(name string) string {
		if name == "" {
			return ""
		}
		return "CONSTRAINT " + quote.Name(name) + " "
	}
	if len(s.primary) > 0 && !inline {
		lines = append(lines, fmt.Sprintf("    %sPRIMARY KEY (%s)", constraint(s.primaryName), quote.List(s.primary)))
	}
	for _, key := range s.uniques {
		lines = append(lines, fmt.Sprintf("    %sUNIQUE (%s)", constraint(key.name), quote.List(key.columns)))
	}
	for _, check := range s.checks {
		expression := strings.TrimSpace(check.expression)
		if !strings.HasPrefix(expression, "(") {
			expression = "(" + expression + ")"
		}
		lines = append(lines, fmt.Sprintf("    %sCHECK %s", constraint(check.name), expression))
	}
	for _, key := range s.foreignKeys {
		text := fmt.Sprintf("    %sFOREIGN KEY (%s) REFERENCES %s (%s)", constraint(key.name), quote.List(key.columns), quote.Name(key.refTable), quote.List(key.refColumns))
		for _, rule := range []struct{ event, action string }{{"DELETE", key.onDelete}, {"UPDATE", key.onUpdate}} {
			action := strings.ToUpper(strings.ReplaceAll(rule.action, "_", " "))
			if action != "" && action != "NO ACTION" {
				text += " ON " + rule.event + " " + action
			}
		}
		lines = append(lines, text)
	}
	options := ""
	if len(s.options) > 0 {
		options = " " + strings.Join(s.options, ", ")
	}
	return fmt.Sprintf("CREATE TABLE %s (\n%s\n)%s;", table, strings.Join(lines, ",\n"), options)
}

// indexStatement writes an index again from its parts.
func (w *writer) indexStatement(index m.Index) (string, bool) {
	var parts []string
	for _, part := range index.Parts {
		switch part.Kind {
		case m.PartColumn:
			text := quote.Name(part.Text)
			if part.Collation != "" {
				text += " COLLATE " + quote.Name(part.Collation)
			}
			if part.Descending {
				text += " DESC"
			}
			parts = append(parts, text)
		case m.PartExpression:
			parts = append(parts, part.Text)
		default:
			w.Warn(fmt.Sprintf("A part of index %s could not be read, so it is not created again.", index.Name))
			return "", false
		}
	}
	unique := ""
	if index.Unique {
		unique = "UNIQUE "
	}
	text := fmt.Sprintf("CREATE %sINDEX %s ON %s (%s)", unique, quote.Name(index.Name), w.table, strings.Join(parts, ", "))
	if index.Filter.State == m.DefPresent {
		text += " WHERE " + index.Filter.Text
	}
	return text + ";", true
}
