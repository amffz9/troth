// Package mysql writes MySQL and MariaDB text for structure changes. Troth
// runs the plans marked direct, one statement after the other.
//
// What it follows (design X25): MySQL commits every statement that changes
// structure by itself, so each step is kept as soon as it has run and is
// reported on its own; a type change restates the whole column, because
// MODIFY COLUMN forgets whatever it is not told.
package mysql

import (
	"fmt"
	"strings"

	"troth/internal/change"
	"troth/internal/dialect/plain"
	m "troth/internal/model"
)

// Changes is the MySQL and MariaDB dialect (change.Dialect).
type Changes struct{}

var _ change.Dialect = Changes{}

var quote = plain.Quoter{Open: "`", Close: "`"}

// QuoteIdent quotes a name with backticks.
func QuoteIdent(name string) string { return quote.Name(name) }

const maxName = 64

func (Changes) Engine() string { return m.EngineMySQL }

func (Changes) Operations() []change.Support {
	direct := func(kind change.Kind, note string) change.Support {
		return change.Support{Kind: kind, Mark: change.Direct, Note: note}
	}
	return []change.Support{
		direct(change.CreateTable, ""),
		direct(change.RenameTable, "RENAME TABLE."),
		direct(change.DropTable, ""),
		direct(change.AddColumn, ""),
		direct(change.AlterColumn, "MODIFY COLUMN, which restates the whole column."),
		direct(change.RenameColumn, "RENAME COLUMN: MySQL 8.0 or MariaDB 10.5.2 and later."),
		direct(change.DropColumn, ""),
		direct(change.AddPrimaryKey, "Every primary key is called PRIMARY."),
		direct(change.DropPrimaryKey, ""),
		direct(change.AddUnique, ""),
		direct(change.DropUnique, "DROP INDEX."),
		direct(change.AddForeignKey, ""),
		direct(change.DropForeignKey, "DROP FOREIGN KEY; the index behind it stays."),
		direct(change.AddCheck, "MySQL 8.0.16 or MariaDB 10.2 and later enforce it."),
		direct(change.DropCheck, "DROP CHECK on MySQL, DROP CONSTRAINT on MariaDB."),
		direct(change.CreateIndex, "No included columns, no filter."),
		direct(change.DropIndex, ""),
	}
}

func (Changes) Types() []string {
	return []string{
		"int", "bigint", "smallint", "tinyint", "int unsigned", "bigint unsigned",
		"decimal(18,2)", "double", "float", "bit(1)", "boolean",
		"varchar(50)", "varchar(255)", "char(10)", "text", "mediumtext", "longtext",
		"date", "datetime", "datetime(6)", "timestamp", "time", "year",
		"json", "blob", "binary(16)", "varbinary(255)", "enum('a','b')",
	}
}

func (Changes) Features() change.Features {
	return change.Features{
		Actions:     []string{"NO ACTION", "RESTRICT", "CASCADE", "SET NULL"},
		Descending:  true,
		Identity:    true,
		MaxName:     maxName,
		IdentityFor: "AUTO_INCREMENT",
	}
}

func (d Changes) Plan(c change.Change, at change.Current) (change.Plan, []change.Problem) {
	at = change.Scoped(c, at)
	if problems := change.Validate(c, d.Features(), at); len(problems) > 0 {
		return change.Plan{}, problems
	}
	w := &writer{Writer: plain.Writer{Change: c, At: at}}
	if at.Detail != nil {
		w.table = quote.Table(at.Detail.Object.Schema, at.Detail.Object.Name)
		w.shown = change.Shown(at.Detail.Object.Schema, at.Detail.Object.Name)
		w.name = at.Detail.Object.Name
	}
	w.write()
	if len(w.Problems) > 0 {
		return change.Plan{}, w.Problems
	}
	if len(w.Steps) > 1 {
		w.Warn("MySQL keeps each statement as soon as it has run. If a later step fails, the earlier ones stay done, and the table is half changed.")
	}
	return w.Plan(plain.Shape{Comment: "--"}), nil
}

type writer struct {
	plain.Writer
	table, shown, name string
}

// dropCheck writes the statement that deletes a check. MySQL has DROP CHECK
// since it has checks (8.0.16) and DROP CONSTRAINT only since 8.0.19;
// MariaDB has DROP CONSTRAINT and no DROP CHECK. A server whose version is
// not known gets DROP CONSTRAINT, which both have in their current versions.
func (w *writer) dropCheck(name string) string {
	version := strings.ToLower(w.At.ServerVersion)
	word := "CONSTRAINT"
	if version != "" && !strings.Contains(version, "mariadb") {
		word = "CHECK"
	}
	return fmt.Sprintf("ALTER TABLE %s DROP %s %s;", w.table, word, quote.Name(name))
}

// add adds a statement that MySQL keeps by itself.
func (w *writer) add(about, sql string) { w.Add(about, sql, false) }

func (w *writer) write() {
	c := w.Change
	switch c.Kind {
	case change.CreateTable:
		w.createTable(*c.CreateTable)
	case change.RenameTable:
		w.add("Rename "+w.shown, fmt.Sprintf("RENAME TABLE %s TO %s;", w.table, quote.Table(w.At.Detail.Object.Schema, c.RenameTable.NewName)))
		w.Warn(fmt.Sprintf("Views, procedures and triggers that name %s are not changed. They stop working until they name %s.", w.shown, c.RenameTable.NewName))
		w.Undo("It gives the table its old name again.",
			fmt.Sprintf("RENAME TABLE %s TO %s;", quote.Table(w.At.Detail.Object.Schema, c.RenameTable.NewName), w.table))
	case change.DropTable:
		w.add("Delete "+w.shown, fmt.Sprintf("DROP TABLE %s;", w.table))
		w.Warn(change.DropsRows(w.shown, len(w.At.Detail.Columns)))
		var others []string
		for _, edge := range w.At.ReferencedBy {
			if edge.From.Key != w.At.Detail.Object.Key {
				others = append(others, edge.Name+" of "+edge.From.Name)
			}
		}
		if len(others) > 0 {
			w.Warn(change.ReferencedBy(others, w.shown, "delete the table"))
		}
	case change.AddColumn:
		w.addColumn(*c.AddColumn)
	case change.AlterColumn:
		w.alterColumn(*c.AlterColumn)
	case change.RenameColumn:
		column := plain.ExactColumns(w.At, []string{c.RenameColumn.Column})[0]
		w.add("Rename "+column, fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s;", w.table, quote.Name(column), quote.Name(c.RenameColumn.NewName)))
		w.Warn(fmt.Sprintf("Views, procedures and triggers that name %s are not changed.", column))
		w.Undo("It gives the column its old name again.",
			fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s;", w.table, quote.Name(c.RenameColumn.NewName), quote.Name(column)))
	case change.DropColumn:
		column := plain.ExactColumns(w.At, []string{c.DropColumn.Name})[0]
		w.add("Delete "+column, fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s;", w.table, quote.Name(column)))
		w.Warn(change.DropsValues(column, w.shown))
		if uses := change.Uses(w.At, column); len(uses) > 0 {
			w.Warn(fmt.Sprintf("%s uses %s. MySQL takes the column out of an index, deletes an index that has no other column, and refuses while a foreign key uses it.",
				change.Join(uses), column))
		}
	case change.AddPrimaryKey:
		columns := plain.ExactColumns(w.At, c.AddKey.Columns)
		if c.AddKey.Name != "" && c.AddKey.Name != "PRIMARY" {
			w.Warn("MySQL calls every primary key PRIMARY, so the name " + c.AddKey.Name + " is not used.")
		}
		w.add("Add the primary key", fmt.Sprintf("ALTER TABLE %s ADD PRIMARY KEY (%s);", w.table, quote.List(columns)))
		w.Warn(fmt.Sprintf("If two rows of %s have the same values in %s, or one has NULL there, the change fails. Troth does not look at the data.", w.shown, change.Join(columns)))
		w.Warn(fmt.Sprintf("InnoDB orders %s by its primary key, so the table is written anew.", w.shown))
		w.Undo("It deletes the primary key again.", fmt.Sprintf("ALTER TABLE %s DROP PRIMARY KEY;", w.table))
	case change.AddUnique:
		columns := plain.ExactColumns(w.At, c.AddKey.Columns)
		name := plain.NewName(c.AddKey.Name, "uq", w.At, w.name, columns, maxName)
		w.add("Add the unique constraint "+name, fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s UNIQUE (%s);", w.table, quote.Name(name), quote.List(columns)))
		w.Warn(fmt.Sprintf("If two rows of %s have the same values in %s, the change fails. Troth does not look at the data.", w.shown, change.Join(columns)))
		w.Undo("It deletes the unique constraint again.", fmt.Sprintf("ALTER TABLE %s DROP INDEX %s;", w.table, quote.Name(name)))
	case change.AddForeignKey:
		w.addForeignKey(*c.AddForeignKey)
	case change.AddCheck:
		name := plain.NewName(c.AddCheck.Name, "ck", w.At, w.name, nil, maxName)
		w.add("Add the check "+name, fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s CHECK (%s);", w.table, quote.Name(name), c.AddCheck.Expression))
		w.Warn(fmt.Sprintf("If a row of %s does not meet %s, the change fails. MySQL before 8.0.16 accepts the check and ignores it.", w.shown, c.AddCheck.Expression))
		w.Undo("It deletes the check again.", w.dropCheck(name))
	case change.CreateIndex:
		w.createIndex(*c.CreateIndex)
	case change.DropPrimaryKey:
		w.add("Delete the primary key", fmt.Sprintf("ALTER TABLE %s DROP PRIMARY KEY;", w.table))
		w.Warn(fmt.Sprintf("InnoDB orders %s by its primary key, so the table is written anew. An AUTO_INCREMENT column must stay in a key, so MySQL refuses while one depends on it.", w.shown))
	case change.DropUnique:
		w.add("Delete the unique constraint "+c.Drop.Name, fmt.Sprintf("ALTER TABLE %s DROP INDEX %s;", w.table, quote.Name(c.Drop.Name)))
	case change.DropForeignKey:
		w.add("Delete the foreign key "+c.Drop.Name, fmt.Sprintf("ALTER TABLE %s DROP FOREIGN KEY %s;", w.table, quote.Name(c.Drop.Name)))
		w.Warn("The index that MySQL made for the key stays. Delete it as an index if it is not wanted.")
	case change.DropCheck:
		w.add("Delete the check "+c.Drop.Name, w.dropCheck(c.Drop.Name))
	case change.DropIndex:
		w.add("Delete the index "+c.Drop.Name, fmt.Sprintf("DROP INDEX %s ON %s;", quote.Name(c.Drop.Name), w.table))
		w.Warn("MySQL refuses to delete an index that a foreign key needs.")
	}
}

// columnDefinition writes a column in full, as MODIFY COLUMN needs it.
func columnDefinition(name, columnType, collation string, nullable bool, defaultText string, identity bool) string {
	text := quote.Name(name) + " " + strings.TrimSpace(columnType)
	if collation != "" && isTextType(columnType) {
		text += " COLLATE " + collation
	}
	if nullable {
		text += " NULL"
	} else {
		text += " NOT NULL"
	}
	if defaultText != "" {
		text += " DEFAULT " + defaultText
	}
	if identity {
		text += " AUTO_INCREMENT"
	}
	return text
}

func isTextType(columnType string) bool {
	base, _, _ := change.TypeWords(columnType)
	switch base {
	case "char", "varchar", "tinytext", "text", "mediumtext", "longtext", "enum", "set":
		return true
	}
	return false
}

// identityProblems refuses what MySQL cannot do with AUTO_INCREMENT.
func (w *writer) identityProblems(field string, identity *change.Identity) {
	if identity == nil {
		return
	}
	if identity.Increment != "" && identity.Increment != "1" {
		w.Refuse(field+"increment", "MySQL counts by the server's setting auto_increment_increment; a column cannot have its own increment.")
	}
}

func (w *writer) createTable(table change.NewTable) {
	quoted := quote.Table(table.Schema, table.Name)
	var lines []string
	seed := ""
	for i, column := range table.Columns {
		w.identityProblems(fmt.Sprintf("columns.%d.", i), column.Identity)
		if column.Identity != nil {
			seed = column.Identity.Seed
			if !containsFold(table.PrimaryKey, column.Name) {
				w.Refuse(fmt.Sprintf("columns.%d.identity", i), "MySQL needs an AUTO_INCREMENT column to be in a key; make it the primary key.")
			}
		}
		lines = append(lines, "    "+columnDefinition(column.Name, column.Type, "", column.Nullable, column.Default, column.Identity != nil))
	}
	if len(table.PrimaryKey) > 0 {
		lines = append(lines, fmt.Sprintf("    PRIMARY KEY (%s)", quote.List(table.PrimaryKey)))
	}
	text := fmt.Sprintf("CREATE TABLE %s (\n%s\n)", quoted, strings.Join(lines, ",\n"))
	if seed != "" && seed != "1" {
		text += " AUTO_INCREMENT = " + seed
	}
	w.add("Create "+change.Shown(table.Schema, table.Name), text+";")
	w.Undo(fmt.Sprintf("It deletes %s again, with every row written to it since.", table.Name), fmt.Sprintf("DROP TABLE %s;", quoted))
}

func containsFold(names []string, name string) bool {
	for _, each := range names {
		if strings.EqualFold(each, name) {
			return true
		}
	}
	return false
}

func (w *writer) addColumn(column change.Column) {
	w.identityProblems("", column.Identity)
	w.add("Add "+column.Name, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s;", w.table,
		columnDefinition(column.Name, column.Type, "", column.Nullable, column.Default, column.Identity != nil)))
	if column.Identity != nil {
		w.Warn("MySQL refuses an AUTO_INCREMENT column that is not in a key. Add it to the primary key in the same statement, or as a key after.")
	}
	if !column.Nullable && column.Default == "" && column.Identity == nil {
		w.Warn(fmt.Sprintf("Rows already in %s get the empty value of %s in %s: 0, an empty text or a zero date.", w.shown, column.Type, column.Name))
	}
	w.Undo(fmt.Sprintf("It deletes %s again, with every value written to it since.", column.Name),
		fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s;", w.table, quote.Name(column.Name)))
}

func (w *writer) alterColumn(wanted change.ColumnChange) {
	column, _ := change.FindColumn(w.At.Detail, wanted.Column)
	w.identityProblems("addIdentity.", wanted.AddIdentity)
	current := ""
	if column.Default.State == m.DefPresent {
		current = column.Default.Text
	}
	defaultText := wanted.Default
	if column.Default.State == m.DefHidden && defaultText == "" {
		w.Refuse("default", fmt.Sprintf("The default of %s is hidden from this login, and MODIFY COLUMN would delete it. Write the default it should have.", column.Name))
	}
	identity := column.Identity != nil || wanted.AddIdentity != nil
	if change.SameType(column.Type, wanted.Type) && column.Nullable == wanted.Nullable && strings.TrimSpace(current) == strings.TrimSpace(defaultText) && wanted.AddIdentity == nil {
		w.Refuse("", fmt.Sprintf("Nothing would change: %s is %s already.", column.Name, column.Type))
		return
	}
	definition := columnDefinition(column.Name, wanted.Type, column.Collation, wanted.Nullable, defaultText, identity)
	w.add("Restate "+column.Name+" as "+strings.TrimPrefix(definition, quote.Name(column.Name)+" "),
		fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s;", w.table, definition))
	w.Warn(fmt.Sprintf("MODIFY COLUMN restates the whole of %s. What Troth did not read of it, such as a comment, ON UPDATE or a character set, is lost unless you write it into the statement.", column.Name))
	if !change.SameType(column.Type, wanted.Type) {
		w.Warn(change.TypeChange(column.Name, column.Type, wanted.Type))
		w.Warn(fmt.Sprintf("Changing the type writes %s anew. In strict mode a value that does not fit makes it fail; without strict mode MySQL cuts the value.", w.shown))
	}
	if column.Nullable && !wanted.Nullable {
		w.Warn(change.NotNull(column.Name, w.shown))
	}
	if wanted.AddIdentity != nil {
		w.Warn(fmt.Sprintf("MySQL refuses AUTO_INCREMENT on %s unless it is in a key.", column.Name))
		if seed := wanted.AddIdentity.Seed; seed != "" && seed != "1" {
			w.add("Number new rows from "+seed, fmt.Sprintf("ALTER TABLE %s AUTO_INCREMENT = %s;", w.table, seed))
		}
	}
}

func (w *writer) addForeignKey(key change.ForeignKey) {
	columns := plain.ExactColumns(w.At, key.Columns)
	name := plain.NewName(key.Name, "fk", w.At, w.name, []string{key.RefTable}, maxName)
	w.add("Add the foreign key "+name, fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s)\n    REFERENCES %s (%s)%s%s;",
		w.table, quote.Name(name), quote.List(columns), quote.Table(key.RefSchema, key.RefTable), quote.List(key.RefColumns),
		plain.Action("DELETE", key.OnDelete), plain.Action("UPDATE", key.OnUpdate)))
	w.Warn(fmt.Sprintf("If a row of %s has values in %s that %s does not have, the change fails. Troth does not look at the data.", w.shown, change.Join(columns), key.RefTable))
	w.Warn(fmt.Sprintf("MySQL needs an index on %s of %s; where there is none, it makes one.", change.Join(key.RefColumns), key.RefTable))
	w.Undo("It deletes the foreign key again; the index MySQL made for it stays.", fmt.Sprintf("ALTER TABLE %s DROP FOREIGN KEY %s;", w.table, quote.Name(name)))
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
	name := plain.NewName(index.Name, "ix", w.At, w.name, names, maxName)
	unique := ""
	if index.Unique {
		unique = "UNIQUE "
	}
	w.add("Add the index "+name, fmt.Sprintf("CREATE %sINDEX %s ON %s (%s);", unique, quote.Name(name), w.table, strings.Join(keys, ", ")))
	if index.Unique {
		w.Warn(fmt.Sprintf("If two rows of %s have the same values in %s, the change fails. Troth does not look at the data.", w.shown, change.Join(names)))
	}
	w.Undo("It deletes the index again.", fmt.Sprintf("DROP INDEX %s ON %s;", quote.Name(name), w.table))
}
