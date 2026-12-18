// Package sqlite writes SQLite text for structure changes. Its plans are
// run by Troth when marked direct; a rebuild of a table stays a script.
//
// What it follows (design X26): SQLite's ALTER TABLE can rename, add a
// column and drop a plain column. Everything else (a column's type, NULL or
// default, keys, foreign keys and checks) needs the table to be built anew.
// Such a plan is a script without Run: it creates the new table, copies every
// row with its values, replaces the old table, creates its indexes again and
// lists what it cannot carry over.
package sqlite

import (
	"fmt"
	"strings"

	"troth/internal/change"
	"troth/internal/dialect/plain"
	m "troth/internal/model"
)

// Changes is the SQLite dialect (change.Dialect).
type Changes struct{}

var _ change.Dialect = Changes{}

var quote = plain.Quoter{Open: `"`, Close: `"`}

// QuoteIdent quotes a name with double quotes.
func QuoteIdent(name string) string { return quote.Name(name) }

func (Changes) Engine() string { return m.EngineSQLite }

const rebuilds = "SQLite cannot do this in place, so the table is built anew; a script without Run."

func (Changes) Operations() []change.Support {
	support := func(kind change.Kind, mark change.Mark, note string) change.Support {
		return change.Support{Kind: kind, Mark: mark, Note: note}
	}
	return []change.Support{
		support(change.CreateTable, change.Direct, "An identity column is INTEGER PRIMARY KEY AUTOINCREMENT."),
		support(change.RenameTable, change.Direct, ""),
		support(change.DropTable, change.Direct, ""),
		support(change.AddColumn, change.Direct, "Not as a key, and with a constant default where it does not allow NULL."),
		support(change.AlterColumn, change.ScriptOnly, rebuilds),
		support(change.RenameColumn, change.Direct, "SQLite 3.25 and later."),
		support(change.DropColumn, change.Direct, "SQLite 3.35 and later. A column in a key, an index or a check needs the table built anew: a script without Run."),
		support(change.AddPrimaryKey, change.ScriptOnly, rebuilds),
		support(change.DropPrimaryKey, change.ScriptOnly, rebuilds),
		support(change.AddUnique, change.ScriptOnly, rebuilds+" A unique index does the same in place."),
		support(change.DropUnique, change.ScriptOnly, rebuilds),
		support(change.AddForeignKey, change.ScriptOnly, rebuilds),
		support(change.DropForeignKey, change.ScriptOnly, rebuilds),
		support(change.AddCheck, change.ScriptOnly, rebuilds),
		support(change.DropCheck, change.ScriptOnly, rebuilds),
		support(change.CreateIndex, change.Direct, "With a filter; no included columns."),
		support(change.DropIndex, change.Direct, ""),
	}
}

func (Changes) Types() []string {
	return []string{"INTEGER", "TEXT", "REAL", "NUMERIC", "BLOB", "BOOLEAN", "DATE", "DATETIME", "VARCHAR(50)", "DECIMAL(18,2)"}
}

func (Changes) Features() change.Features {
	return change.Features{
		Actions:     []string{"NO ACTION", "RESTRICT", "CASCADE", "SET NULL", "SET DEFAULT"},
		Filter:      true,
		Descending:  true,
		Identity:    true,
		IdentityFor: "AUTOINCREMENT",
	}
}

func (d Changes) Plan(c change.Change, at change.Current) (change.Plan, []change.Problem) {
	at = change.Scoped(c, at)
	if problems := change.Validate(c, d.Features(), at); len(problems) > 0 {
		return change.Plan{}, problems
	}
	w := &writer{Writer: plain.Writer{Change: c, At: at}}
	if at.Detail != nil {
		w.table = quote.Name(at.Detail.Object.Name)
		w.name = at.Detail.Object.Name
	}
	w.write()
	if len(w.Problems) > 0 {
		return change.Plan{}, w.Problems
	}
	// IMMEDIATE takes the file's write lock at once, so that the table read
	// again after it (the runner's check) stays as read until the commit.
	return w.Plan(plain.Shape{Comment: "--", Begin: "BEGIN IMMEDIATE;", Commit: "COMMIT;"}), nil
}

type writer struct {
	plain.Writer
	table, name string
}

func (w *writer) write() {
	c := w.Change
	switch c.Kind {
	case change.CreateTable:
		w.createTable(*c.CreateTable)
	case change.RenameTable:
		w.Add("Rename "+w.name, fmt.Sprintf("ALTER TABLE %s RENAME TO %s;", w.table, quote.Name(c.RenameTable.NewName)), true)
		w.Warn(fmt.Sprintf("SQLite 3.26 and later change the triggers and views that name %s; earlier versions do not.", w.name))
		w.Undo("It gives the table its old name again.", fmt.Sprintf("ALTER TABLE %s RENAME TO %s;", quote.Name(c.RenameTable.NewName), w.table))
	case change.DropTable:
		w.Add("Delete "+w.name, fmt.Sprintf("DROP TABLE %s;", w.table), true)
		w.Warn(change.DropsRows(w.name, len(w.At.Detail.Columns)))
		w.Warn("Views that name the table stay, and fail when they are used.")
	case change.AddColumn:
		w.addColumn(*c.AddColumn)
	case change.RenameColumn:
		column := plain.ExactColumns(w.At, []string{c.RenameColumn.Column})[0]
		w.Add("Rename "+column, fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s;", w.table, quote.Name(column), quote.Name(c.RenameColumn.NewName)), true)
		w.Undo("It gives the column its old name again.",
			fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s;", w.table, quote.Name(c.RenameColumn.NewName), quote.Name(column)))
	case change.DropColumn:
		column := plain.ExactColumns(w.At, []string{c.DropColumn.Name})[0]
		if uses := change.Uses(w.At, column); len(uses) > 0 {
			w.rebuild(fmt.Sprintf("%s is used by %s, so SQLite cannot drop it in place.", column, change.Join(uses)))
			return
		}
		w.Add("Delete "+column, fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s;", w.table, quote.Name(column)), true)
		w.Warn(change.DropsValues(column, w.name))
	case change.CreateIndex:
		w.createIndex(*c.CreateIndex)
	case change.DropIndex:
		w.Add("Delete the index "+c.Drop.Name, fmt.Sprintf("DROP INDEX %s;", quote.Name(c.Drop.Name)), true)
	default:
		w.rebuild(fmt.Sprintf("SQLite cannot %s in place.", strings.ToLower(change.Words[c.Kind][:1])+change.Words[c.Kind][1:]))
	}
}

func (w *writer) createTable(table change.NewTable) {
	var lines []string
	inline := false
	for i, column := range table.Columns {
		text := quote.Name(column.Name) + " " + strings.TrimSpace(column.Type)
		if column.Identity != nil {
			isSoleKey := len(table.PrimaryKey) == 1 && strings.EqualFold(table.PrimaryKey[0], column.Name)
			base, _, _ := change.TypeWords(column.Type)
			switch {
			case !isSoleKey || base != "integer":
				w.Refuse(fmt.Sprintf("columns.%d.identity", i), "In SQLite only the one INTEGER column of the primary key can number rows by itself.")
			case orOne(column.Identity.Seed) != "1" || orOne(column.Identity.Increment) != "1":
				w.Refuse(fmt.Sprintf("columns.%d.seed", i), "SQLite starts at 1 and counts by 1.")
			}
			text += " PRIMARY KEY AUTOINCREMENT"
			inline = true
		}
		if !column.Nullable {
			text += " NOT NULL"
		}
		if column.Default != "" {
			text += " DEFAULT " + column.Default
		}
		lines = append(lines, "    "+text)
	}
	if len(table.PrimaryKey) > 0 && !inline {
		name := plain.NewName(table.PrimaryKeyName, "pk", w.At, table.Name, nil, 0)
		lines = append(lines, fmt.Sprintf("    CONSTRAINT %s PRIMARY KEY (%s)", quote.Name(name), quote.List(table.PrimaryKey)))
	}
	w.Add("Create "+table.Name, fmt.Sprintf("CREATE TABLE %s (\n%s\n);", quote.Name(table.Name), strings.Join(lines, ",\n")), true)
	w.Undo(fmt.Sprintf("It deletes %s again, with every row written to it since.", table.Name), fmt.Sprintf("DROP TABLE %s;", quote.Name(table.Name)))
}

func orOne(number string) string {
	if number == "" {
		return "1"
	}
	return number
}

func (w *writer) addColumn(column change.Column) {
	if column.Identity != nil {
		w.Refuse("identity", "SQLite cannot add a column that numbers rows to a table that exists.")
		return
	}
	if !column.Nullable && column.Default == "" {
		w.Refuse("default", "SQLite adds a column that does not allow NULL only with a default for the rows already there.")
		return
	}
	w.Add("Add "+column.Name, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s%s%s;", w.table, quote.Name(column.Name), strings.TrimSpace(column.Type),
		map[bool]string{true: "", false: " NOT NULL"}[column.Nullable], prefixed(" DEFAULT ", column.Default)), true)
	if strings.Contains(column.Default, "(") {
		w.Warn("SQLite refuses a default that is not a constant, such as CURRENT_TIMESTAMP or a function, when it adds a column.")
	}
	w.Undo(fmt.Sprintf("It deletes %s again, with every value written to it since.", column.Name),
		fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s;", w.table, quote.Name(column.Name)))
}

func prefixed(prefix, text string) string {
	if text == "" {
		return ""
	}
	return prefix + text
}

func (w *writer) createIndex(index change.Index) {
	var keys, names []string
	for _, column := range index.Columns {
		exact := plain.ExactColumns(w.At, []string{column.Name})[0]
		names = append(names, exact)
		if column.Descending {
			keys = append(keys, quote.Name(exact)+" DESC")
		} else {
			keys = append(keys, quote.Name(exact))
		}
	}
	name := plain.NewName(index.Name, "ix", w.At, w.name, names, 0)
	unique := ""
	if index.Unique {
		unique = "UNIQUE "
	}
	text := fmt.Sprintf("CREATE %sINDEX %s ON %s (%s)", unique, quote.Name(name), w.table, strings.Join(keys, ", "))
	if index.Filter != "" {
		text += " WHERE " + index.Filter
	}
	w.Add("Add the index "+name, text+";", true)
	if index.Unique {
		w.Warn(fmt.Sprintf("If two rows of %s have the same values in %s, the change fails. Troth does not look at the data.", w.name, change.Join(names)))
	}
	w.Undo("It deletes the index again.", fmt.Sprintf("DROP INDEX %s;", quote.Name(name)))
}
