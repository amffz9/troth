package tsql

import (
	"fmt"
	"regexp"
	"strings"

	"troth/internal/change"
	m "troth/internal/model"
)

// The statements of each operation, with what they can lose or what will
// make them fail.

func (w *planWriter) createTable(table change.NewTable) {
	quoted := Qualified(table.Schema, table.Name)
	shown := change.Shown(table.Schema, table.Name)
	w.guard = append(w.guard, fmt.Sprintf("IF SCHEMA_ID(%s) IS NULL\n    THROW %d, %s, 1;",
		QuoteString(table.Schema), guardError, QuoteString(fmt.Sprintf("There is no schema %s. Nothing was changed.", table.Schema))))
	w.guardAbsent(table.Schema, table.Name)
	var lines []string
	for _, column := range table.Columns {
		lines = append(lines, "    "+columnDefinition(column, change.NameFor("DF", w.at, table.Name, []string{column.Name}, 128)))
	}
	if len(table.PrimaryKey) > 0 {
		name := table.PrimaryKeyName
		if name == "" {
			name = change.NameFor("PK", w.at, table.Name, nil, 128)
		}
		var exact []string
		for _, key := range table.PrimaryKey {
			for _, column := range table.Columns {
				if strings.EqualFold(column.Name, key) {
					exact = append(exact, column.Name)
				}
			}
		}
		lines = append(lines, fmt.Sprintf("    CONSTRAINT %s PRIMARY KEY (%s)", QuoteIdent(name), quoteNames(exact)))
	} else {
		w.warn(fmt.Sprintf("%s has no primary key. Rows of it cannot be changed from a result in Troth until it has one.", shown))
	}
	w.statement("Create "+shown, fmt.Sprintf("CREATE TABLE %s (\n%s\n);", quoted, strings.Join(lines, ",\n")))
	w.reverse = append(w.reverse, fmt.Sprintf("DROP TABLE %s;", quoted))
	w.reverseFor = fmt.Sprintf("It deletes %s again, with every row written to it since.", shown)
}

func (w *planWriter) renameTable(newName string) {
	schema := w.at.Detail.Object.Schema
	w.guardAbsent(schema, newName)
	w.statement(fmt.Sprintf("Rename %s to %s", w.shown, newName),
		fmt.Sprintf("EXEC sp_rename %s, %s;", QuoteString(w.table), QuoteString(newName)))
	w.warn(fmt.Sprintf("Views, procedures, functions and triggers that name %s are not changed. They stop working until they name %s.",
		w.shown, change.Shown(schema, newName)))
	w.reverse = append(w.reverse, fmt.Sprintf("EXEC sp_rename %s, %s;", QuoteString(Qualified(schema, newName)), QuoteString(w.at.Detail.Object.Name)))
	w.reverseFor = "It gives the table its old name again."
}

func (w *planWriter) dropTable() {
	w.statement("Delete "+w.shown, fmt.Sprintf("DROP TABLE %s;", w.table))
	w.warn(change.DropsRows(w.shown, len(w.at.Detail.Columns)))
	if others := w.otherReferences(); len(others) > 0 {
		w.warn(change.ReferencedBy(others, w.shown, "delete the table"))
	}
}

// otherReferences names the foreign keys of other tables that point at the
// table.
func (w *planWriter) otherReferences() []string {
	var names []string
	for _, edge := range w.at.ReferencedBy {
		if edge.From.Key != w.at.Detail.Object.Key {
			names = append(names, fmt.Sprintf("%s of %s", edge.Name, change.Shown(edge.From.Schema, edge.From.Name)))
		}
	}
	return names
}

func (w *planWriter) addColumn(column change.Column) {
	defaultName := w.nameFor("DF", "", w.at.Detail.Object.Name, []string{column.Name})
	w.statement(fmt.Sprintf("Add %s to %s", column.Name, w.shown),
		fmt.Sprintf("ALTER TABLE %s ADD %s;", w.table, columnDefinition(column, defaultName)))
	switch {
	case !column.Nullable && column.Default == "" && column.Identity == nil:
		w.warn(change.NewNotNull(column.Name, w.shown))
	case column.Nullable && column.Default != "":
		w.warn(fmt.Sprintf("Rows already in %s get NULL in %s; the default is for rows added later.", w.shown, column.Name))
	case column.Identity != nil:
		w.warn(fmt.Sprintf("Rows already in %s are numbered in an order that SQL Server chooses.", w.shown))
	}
	if column.Default != "" {
		w.reverse = append(w.reverse, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;", w.table, QuoteIdent(defaultName)))
	}
	w.reverse = append(w.reverse, fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s;", w.table, QuoteIdent(column.Name)))
	w.reverseFor = fmt.Sprintf("It deletes %s again, with every value written to it since.", column.Name)
}

func (w *planWriter) alterColumn(wanted change.ColumnChange) {
	column := w.columnOf(wanted.Column)
	if wanted.AddIdentity != nil {
		w.rebuildWithIdentity(column, wanted)
		return
	}
	typeChanges := !change.SameType(column.Type, wanted.Type)
	nullChanges := column.Nullable != wanted.Nullable
	alters := typeChanges || nullChanges
	hidden := column.Default.State == m.DefHidden
	// Where the default is hidden, an empty field leaves it alone.
	keepsHidden := hidden && wanted.Default == ""
	defaultChanges := !keepsHidden && (column.Default.State == m.DefPresent && !sameDefault(column.Default.Text, wanted.Default) ||
		column.Default.State != m.DefPresent && wanted.Default != "")
	if !alters && !defaultChanges {
		w.refuse("", fmt.Sprintf("Nothing would change: %s is %s already.", column.Name, describe(column)))
		return
	}
	dropsDefault := column.Default.State != m.DefAbsent && (alters || defaultChanges)
	if dropsDefault {
		w.dropDefault(column, "SQL Server requires that before the column changes")
	}
	if alters {
		definition := strings.TrimSpace(wanted.Type)
		if column.Collation != "" && isTextType(wanted.Type) && isTextType(column.Type) {
			if collationName.MatchString(column.Collation) {
				definition += " COLLATE " + column.Collation
			} else {
				w.warn(fmt.Sprintf("The collation of %s is written oddly (%s), so it is left out; the column takes the database's.", column.Name, column.Collation))
			}
		}
		if wanted.Nullable {
			definition += " NULL"
		} else {
			definition += " NOT NULL"
		}
		w.statement(fmt.Sprintf("Change %s to %s", column.Name, definition),
			fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s %s;", w.table, QuoteIdent(column.Name), definition))
	}
	switch {
	case keepsHidden && dropsDefault:
		w.scriptOnly = fmt.Sprintf("The default of %s is hidden from this login, so Troth cannot put it back after the change.", column.Name)
		w.warn(fmt.Sprintf("Write the default of %s into the script before you run it: Troth cannot see it.", column.Name))
	case wanted.Default != "" || column.Default.State == m.DefPresent && !defaultChanges:
		text := wanted.Default
		if text == "" {
			text = column.Default.Text
		}
		name := column.DefaultName
		if name == "" {
			name = w.nameFor("DF", "", w.at.Detail.Object.Name, []string{column.Name})
		}
		w.statement(fmt.Sprintf("Give %s the default %s", column.Name, text),
			fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s DEFAULT %s FOR %s;", w.table, QuoteIdent(name), bracketed(text), QuoteIdent(column.Name)))
	}
	if typeChanges {
		w.warn(change.TypeChange(column.Name, column.Type, wanted.Type))
	}
	if nullChanges && !wanted.Nullable {
		w.warn(change.NotNull(column.Name, w.shown))
	}
	if uses := change.Uses(w.at, column.Name); alters && len(uses) > 0 {
		w.warn(fmt.Sprintf("%s is used by %s. SQL Server refuses to change it while they do, unless only a varchar, nvarchar or varbinary becomes longer; "+
			"delete them first, then add them again after.", column.Name, change.Join(uses)))
	}
}

var collationName = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// describe says what a column is now, for "nothing would change".
func describe(column m.Column) string {
	text := column.Type
	if column.Nullable {
		text += " NULL"
	} else {
		text += " NOT NULL"
	}
	if column.Default.State == m.DefPresent {
		text += " with default " + column.Default.Text
	}
	return text
}

// dropDefault deletes a column's default by its name. Where the name is not
// known, the plan becomes a script that finds it when it runs.
func (w *planWriter) dropDefault(column m.Column, why string) {
	if column.DefaultName != "" {
		w.statement(fmt.Sprintf("Delete the default %s of %s, as %s", column.DefaultName, column.Name, why),
			fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;", w.table, QuoteIdent(column.DefaultName)))
		return
	}
	w.scriptOnly = fmt.Sprintf("Troth does not know the name of the default of %s, which SQL Server needs to delete it first. "+
		"The script finds the name when it runs; read it, then run it yourself.", column.Name)
	table := QuoteString(w.table)
	w.statement(fmt.Sprintf("Delete the default of %s, whatever its name, as %s", column.Name, why),
		fmt.Sprintf("DECLARE @default sysname = (SELECT name FROM sys.default_constraints\n"+
			"    WHERE parent_object_id = OBJECT_ID(%s)\n"+
			"      AND parent_column_id = COLUMNPROPERTY(OBJECT_ID(%s), %s, 'ColumnId'));\n"+
			"IF @default IS NOT NULL\n    EXEC (%s + QUOTENAME(@default));",
			table, table, QuoteString(column.Name), QuoteString("ALTER TABLE "+w.table+" DROP CONSTRAINT ")))
}

func (w *planWriter) renameColumn(rename change.ColumnRename) {
	column := w.columnOf(rename.Column)
	w.statement(fmt.Sprintf("Rename %s to %s", column.Name, rename.NewName),
		fmt.Sprintf("EXEC sp_rename %s, %s, N'COLUMN';", QuoteString(w.table+"."+QuoteIdent(column.Name)), QuoteString(rename.NewName)))
	w.warn(fmt.Sprintf("Views, procedures, functions and triggers that name %s are not changed. They stop working until they name %s.", column.Name, rename.NewName))
	w.reverse = append(w.reverse, fmt.Sprintf("EXEC sp_rename %s, %s, N'COLUMN';", QuoteString(w.table+"."+QuoteIdent(rename.NewName)), QuoteString(column.Name)))
	w.reverseFor = "It gives the column its old name again."
}

func (w *planWriter) dropColumn(name string) {
	column := w.columnOf(name)
	if column.Default.State != m.DefAbsent {
		w.dropDefault(column, "SQL Server requires that before the column goes")
	}
	w.statement(fmt.Sprintf("Delete %s", column.Name), fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s;", w.table, QuoteIdent(column.Name)))
	w.warn(change.DropsValues(column.Name, w.shown))
	if uses := change.Uses(w.at, column.Name); len(uses) > 0 {
		w.warn(change.UsedBy(column.Name, "delete", uses))
	}
}

func (w *planWriter) addKey(primary bool, key change.Key) {
	columns := w.columnNames(key.Columns)
	kind, prefix, words := "UNIQUE", "UQ", "unique constraint"
	if primary {
		kind, prefix, words = "PRIMARY KEY", "PK", "primary key"
		for _, name := range columns {
			if column := w.columnOf(name); column.Nullable {
				w.refuse("columns", fmt.Sprintf("%s allows NULL, and SQL Server refuses a primary key on such a column. Change it to NOT NULL first.", column.Name))
			}
		}
	}
	var name string
	if primary {
		name = w.nameFor(prefix, key.Name, w.at.Detail.Object.Name, nil)
	} else {
		name = w.nameFor(prefix, key.Name, w.at.Detail.Object.Name, columns)
	}
	w.statement(fmt.Sprintf("Add the %s %s on %s", words, name, change.Join(columns)),
		fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s %s (%s);", w.table, QuoteIdent(name), kind, quoteNames(columns)))
	w.warn(fmt.Sprintf("If two rows of %s have the same values in %s, the change fails. Troth does not look at the data.", w.shown, change.Join(columns)))
	if primary && !w.hasClustered() {
		w.warn(fmt.Sprintf("%s has no clustered index, so the key becomes one and the table is written anew, which takes a while for many rows.", w.shown))
	}
	w.reverse = append(w.reverse, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;", w.table, QuoteIdent(name)))
	w.reverseFor = fmt.Sprintf("It deletes the %s again.", words)
}

func (w *planWriter) hasClustered() bool {
	for _, index := range w.at.Detail.Indexes {
		if strings.EqualFold(index.Type, "CLUSTERED") {
			return true
		}
	}
	return false
}

func (w *planWriter) addForeignKey(key change.ForeignKey) {
	columns := w.columnNames(key.Columns)
	name := w.nameFor("FK", key.Name, w.at.Detail.Object.Name, []string{key.RefTable})
	target := Qualified(key.RefSchema, key.RefTable)
	shownTarget := change.Shown(key.RefSchema, key.RefTable)
	w.guardTableExists(key.RefSchema, key.RefTable)
	text := fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s FOREIGN KEY (%s)\n    REFERENCES %s (%s)", w.table, QuoteIdent(name), quoteNames(columns), target, quoteNames(key.RefColumns))
	for _, rule := range []struct{ event, action string }{{"DELETE", key.OnDelete}, {"UPDATE", key.OnUpdate}} {
		if rule.action != "" && rule.action != "NO ACTION" {
			text += " ON " + rule.event + " " + rule.action
		}
	}
	w.statement(fmt.Sprintf("Add the foreign key %s to %s", name, shownTarget), text+";")
	w.warn(fmt.Sprintf("If a row of %s has values in %s that %s does not have, the change fails. Troth does not look at the data.", w.shown, change.Join(columns), shownTarget))
	w.warn(fmt.Sprintf("SQL Server refuses the key unless %s of %s are its primary key or a unique key.", change.Join(key.RefColumns), shownTarget))
	if key.OnDelete == "CASCADE" {
		w.warn(fmt.Sprintf("With ON DELETE CASCADE, deleting a row of %s deletes the rows of %s that point at it.", shownTarget, w.shown))
	}
	w.reverse = append(w.reverse, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;", w.table, QuoteIdent(name)))
	w.reverseFor = "It deletes the foreign key again."
}

func (w *planWriter) addCheck(check change.Check) {
	name := w.nameFor("CK", check.Name, w.at.Detail.Object.Name, nil)
	w.statement(fmt.Sprintf("Add the check %s", name),
		fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s CHECK %s;", w.table, QuoteIdent(name), bracketed(check.Expression)))
	w.warn(fmt.Sprintf("If a row of %s does not meet %s, the change fails. Troth does not look at the data.", w.shown, check.Expression))
	w.reverse = append(w.reverse, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;", w.table, QuoteIdent(name)))
	w.reverseFor = "It deletes the check again."
}

func (w *planWriter) createIndex(index change.Index) {
	var keys, names []string
	for _, column := range index.Columns {
		exact := w.columnOf(column.Name).Name
		names = append(names, exact)
		order := " ASC"
		if column.Descending {
			order = " DESC"
		}
		keys = append(keys, QuoteIdent(exact)+order)
	}
	name := w.nameFor("IX", index.Name, w.at.Detail.Object.Name, names)
	unique := ""
	if index.Unique {
		unique = "UNIQUE "
	}
	text := fmt.Sprintf("CREATE %sNONCLUSTERED INDEX %s ON %s (%s)", unique, QuoteIdent(name), w.table, strings.Join(keys, ", "))
	if len(index.Include) > 0 {
		text += " INCLUDE (" + quoteNames(w.columnNames(index.Include)) + ")"
	}
	if index.Filter != "" {
		text += " WHERE " + index.Filter
	}
	w.statement(fmt.Sprintf("Add the index %s on %s", name, change.Join(names)), text+";")
	if index.Unique {
		w.warn(fmt.Sprintf("If two rows of %s have the same values in %s, the change fails. Troth does not look at the data.", w.shown, change.Join(names)))
	}
	w.warn(fmt.Sprintf("Building the index holds %s for its whole time; on a large table that takes a while.", w.shown))
	w.reverse = append(w.reverse, fmt.Sprintf("DROP INDEX %s ON %s;", QuoteIdent(name), w.table))
	w.reverseFor = "It deletes the index again."
}

// dropKey deletes a primary key or a unique constraint.
func (w *planWriter) dropKey(index *m.Index) {
	words := "unique constraint"
	if index.PrimaryKey {
		words = "primary key"
	}
	w.statement(fmt.Sprintf("Delete the %s %s", words, index.Name),
		fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;", w.table, QuoteIdent(index.Name)))
	var pointing []string
	keyColumns := change.KeyColumns(*index)
	for _, edge := range w.at.ReferencedBy {
		if sameColumns(edge.To.Columns, keyColumns) {
			pointing = append(pointing, fmt.Sprintf("%s of %s", edge.Name, change.Shown(edge.From.Schema, edge.From.Name)))
		}
	}
	if len(pointing) > 0 {
		w.warn(change.ReferencedBy(pointing, w.shown+" by this key", "delete it"))
	}
	if strings.EqualFold(index.Type, "CLUSTERED") {
		w.warn(fmt.Sprintf("%s is the clustered index of %s, so the table is written anew without it, which takes a while for many rows.", index.Name, w.shown))
	}
	g := &generator{table: w.table}
	g.addKeyConstraint(*index)
	w.reverseFromGenerator(g, fmt.Sprintf("It adds the %s again, as Troth read it.", words))
}

func sameColumns(a, b []string) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	for i := range a {
		if !strings.EqualFold(a[i], b[i]) {
			return false
		}
	}
	return true
}

func (w *planWriter) dropForeignKey(edge *m.Edge) {
	w.statement(fmt.Sprintf("Delete the foreign key %s", edge.Name),
		fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;", w.table, QuoteIdent(edge.Name)))
	g := &generator{table: w.table}
	g.addForeignKey(*edge)
	w.reverseFromGenerator(g, "It adds the foreign key again, as Troth read it. It checks the rows that are there then.")
}

func (w *planWriter) dropCheck(check *m.Check) {
	w.statement(fmt.Sprintf("Delete the check %s", check.Name),
		fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;", w.table, QuoteIdent(check.Name)))
	g := &generator{table: w.table}
	g.addChecks([]m.Check{*check})
	w.reverseFromGenerator(g, "It adds the check again, as Troth read it. It checks the rows that are there then.")
}

func (w *planWriter) dropIndex(index *m.Index) {
	w.statement(fmt.Sprintf("Delete the index %s", index.Name), fmt.Sprintf("DROP INDEX %s ON %s;", QuoteIdent(index.Name), w.table))
	if strings.EqualFold(index.Type, "CLUSTERED") {
		w.warn(fmt.Sprintf("%s is the clustered index of %s, so the table is written anew without it, which takes a while for many rows.", index.Name, w.shown))
	}
	g := &generator{table: w.table}
	g.addIndex(*index)
	w.reverseFromGenerator(g, "It adds the index again, as Troth read it.")
}

// reverseFromGenerator takes what the CREATE TABLE generator wrote for one
// part, as statements on their own. It offers none where the generator could
// not write the part in full.
func (w *planWriter) reverseFromGenerator(g *generator, note string) {
	if len(g.incomplete) > 0 {
		return
	}
	var statements []string
	for _, line := range g.body {
		if line.isComment {
			return
		}
		statements = append(statements, fmt.Sprintf("ALTER TABLE %s ADD %s;", w.table, strings.TrimSpace(line.text)))
	}
	statements = append(statements, g.after...)
	if len(statements) == 0 {
		return
	}
	w.reverse = append(w.reverse, statements...)
	w.reverseFor = note
}
