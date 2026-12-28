package tsql

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"troth/internal/change"
	m "troth/internal/model"
)

// Changes writes plans of structure changes for SQL Server (change.Dialect).
// A plan that can run is one transaction with XACT_ABORT ON: its first batch
// checks, under a lock held to the end, that the table is still the one the
// plan was made from; each change is a batch of its own in TRY/CATCH; the
// last batch commits. The script shown is exactly these batches, with GO
// between them.
type Changes struct{}

var _ change.Dialect = Changes{}

// guardError is the number that the first batch throws when the table is no
// longer what the plan was made from. The runner tells it apart from other
// errors: it means "plan again", and that nothing changed.
const guardError = 50001

// GuardError is guardError, for the runner.
const GuardError = guardError

// lockWait is how long, in milliseconds, a step waits for a lock before it
// fails and everything is rolled back.
const lockWait = 15000

func (Changes) Engine() string { return m.EngineSQLServer }

func (Changes) Operations() []change.Support {
	direct := func(kind change.Kind, note string) change.Support {
		return change.Support{Kind: kind, Mark: change.Direct, Note: note}
	}
	return []change.Support{
		direct(change.CreateTable, ""),
		direct(change.RenameTable, "With sp_rename. What names the table by its old name is not changed."),
		direct(change.DropTable, ""),
		direct(change.AddColumn, ""),
		direct(change.AlterColumn, "Type, NULL and default. A default is deleted by its name first and added again. "+
			"Making an existing column an identity column is a script without Run, and so is a change where the name of the default is not known."),
		direct(change.RenameColumn, "With sp_rename."),
		direct(change.DropColumn, "Its default is deleted by its name first. Where the name is not known, it is a script without Run."),
		direct(change.AddPrimaryKey, ""),
		direct(change.DropPrimaryKey, ""),
		direct(change.AddUnique, ""),
		direct(change.DropUnique, ""),
		direct(change.AddForeignKey, ""),
		direct(change.DropForeignKey, ""),
		direct(change.AddCheck, ""),
		direct(change.DropCheck, ""),
		direct(change.CreateIndex, "Key columns ascending or descending, included columns, a filter."),
		direct(change.DropIndex, ""),
	}
}

func (Changes) Types() []string {
	return []string{
		"int", "bigint", "smallint", "tinyint", "bit",
		"decimal(18, 2)", "numeric(18, 2)", "money", "float", "real",
		"nvarchar(50)", "nvarchar(255)", "nvarchar(max)", "varchar(50)", "varchar(max)", "nchar(10)", "char(10)",
		"date", "datetime2(7)", "datetimeoffset(7)", "time(7)", "datetime", "smalldatetime",
		"uniqueidentifier", "varbinary(max)", "binary(16)", "xml", "rowversion",
	}
}

func (Changes) Features() change.Features {
	return change.Features{
		Schemas:     true,
		Actions:     []string{"NO ACTION", "CASCADE", "SET NULL", "SET DEFAULT"},
		Include:     true,
		Filter:      true,
		Descending:  true,
		Identity:    true,
		MaxName:     128,
		IdentityFor: "IDENTITY",
	}
}

// Plan writes a change out.
func (d Changes) Plan(c change.Change, at change.Current) (change.Plan, []change.Problem) {
	at = change.Scoped(c, at)
	if problems := change.Validate(c, d.Features(), at); len(problems) > 0 {
		return change.Plan{}, problems
	}
	w := &planWriter{c: c, at: at}
	if at.Detail != nil {
		w.table = Qualified(at.Detail.Object.Schema, at.Detail.Object.Name)
		w.shown = change.Shown(at.Detail.Object.Schema, at.Detail.Object.Name)
		if !w.guardTable() {
			return change.Plan{}, w.problems
		}
	}
	w.write()
	if len(w.problems) > 0 {
		return change.Plan{}, w.problems
	}
	return w.plan(), nil
}

// planWriter collects the steps of one plan.
type planWriter struct {
	c        change.Change
	at       change.Current
	table    string // the table, quoted: [dbo].[Orders]
	shown    string // the same in words: dbo.Orders
	guard    []string
	steps    []change.Step
	warnings []string
	problems []change.Problem
	// scriptOnly says why there is no Run; script is then the whole text.
	scriptOnly string
	script     string
	reverse    []string
	reverseFor string
}

func (w *planWriter) warn(text string) {
	if text != "" {
		w.warnings = append(w.warnings, text)
	}
}

func (w *planWriter) refuse(field, text string) {
	w.problems = append(w.problems, change.Problem{Field: field, Text: text})
}

// statement adds one change step.
func (w *planWriter) statement(about, sql string) {
	w.steps = append(w.steps, change.Step{Role: change.RoleChange, About: about, SQL: sql, InTransaction: true})
}

// guardTable checks, at the start of the transaction, that the table has the
// id and the dates it had when it was read, and locks it to the end.
func (w *planWriter) guardTable() bool {
	object := w.at.Detail.Object
	if _, err := strconv.ParseInt(object.Key.ID, 10, 64); err != nil {
		w.refuse("", "Troth does not know the id of "+w.shown+", so it cannot check it before the change. Read it again.")
		return false
	}
	name := QuoteString(w.table)
	gone := fmt.Sprintf("%s is not the table this plan was made from. Nothing was changed.", w.shown)
	changed := fmt.Sprintf("%s has changed since this plan was made. Nothing was changed.", w.shown)
	same := []string{"object_id = " + object.Key.ID}
	if object.Key.Created != "" {
		same = append(same, "REPLACE(CONVERT(varchar(23), create_date, 121), ' ', 'T') = "+QuoteString(object.Key.Created))
	}
	if object.ModifiedHint != "" {
		same = append(same, "REPLACE(CONVERT(varchar(23), modify_date, 121), ' ', 'T') = "+QuoteString(object.ModifiedHint))
	}
	w.guard = append(w.guard,
		commentLine(fmt.Sprintf("%s must still be the table this plan was made from. It stays locked until the end.", w.shown)),
		fmt.Sprintf("IF OBJECT_ID(%s, N'U') IS NULL OR OBJECT_ID(%s, N'U') <> %s\n    THROW %d, %s, 1;", name, name, object.Key.ID, guardError, QuoteString(gone)),
		"DECLARE @locked int;",
		fmt.Sprintf("SELECT TOP (1) @locked = 1 FROM %s WITH (TABLOCKX, HOLDLOCK);", w.table),
		fmt.Sprintf("IF NOT EXISTS (SELECT 1 FROM sys.objects\n    WHERE %s)\n    THROW %d, %s, 1;", strings.Join(same, "\n      AND "), guardError, QuoteString(changed)),
	)
	return true
}

// guardAbsent checks that no object has a name yet.
func (w *planWriter) guardAbsent(schema, name string) {
	shown := change.Shown(schema, name)
	w.guard = append(w.guard, fmt.Sprintf("IF OBJECT_ID(%s) IS NOT NULL\n    THROW %d, %s, 1;",
		QuoteString(Qualified(schema, name)), guardError, QuoteString(fmt.Sprintf("There is an object named %s already. Nothing was changed.", shown))))
}

// guardTableExists checks that a table that the change names exists.
func (w *planWriter) guardTableExists(schema, name string) {
	shown := change.Shown(schema, name)
	w.guard = append(w.guard, fmt.Sprintf("IF OBJECT_ID(%s, N'U') IS NULL\n    THROW %d, %s, 1;",
		QuoteString(Qualified(schema, name)), guardError, QuoteString(fmt.Sprintf("There is no table %s. Nothing was changed.", shown))))
}

func (w *planWriter) plan() change.Plan {
	plan := change.Plan{Title: change.Title(w.c, w.at), Warnings: w.warnings, Mark: change.Direct}
	if plan.Warnings == nil {
		plan.Warnings = []string{}
	}
	header := commentLine(plan.Title) + "\n"
	if w.scriptOnly != "" {
		plan.Mark, plan.Why = change.ScriptOnly, w.scriptOnly
		header += commentLine("Troth does not run this script. Read it, then run it yourself in a query tab if you want to.") + "\n"
	}
	if w.script != "" { // written whole, not as steps
		plan.Steps = []change.Step{{Role: change.RoleChange, About: "The whole script", SQL: w.script}}
		plan.Script = header + w.script
		return plan
	}
	begin := []string{"SET XACT_ABORT ON;", fmt.Sprintf("SET LOCK_TIMEOUT %d;", lockWait), "BEGIN TRANSACTION;"}
	plan.Steps = append(plan.Steps, change.Step{Role: change.RoleBegin, About: "Begin the transaction and check what the change needs",
		SQL: strings.Join(append(begin, w.guard...), "\n"), InTransaction: true})
	for _, step := range w.steps {
		step.SQL = tryCatch(step.SQL)
		plan.Steps = append(plan.Steps, step)
	}
	plan.Steps = append(plan.Steps, change.Step{Role: change.RoleCommit, About: "Commit", SQL: "COMMIT TRANSACTION;", InTransaction: true})
	var batches []string
	for _, step := range plan.Steps {
		batches = append(batches, step.SQL)
	}
	plan.Script = header + strings.Join(batches, "\nGO\n") + "\nGO\n"
	if len(w.reverse) > 0 && w.scriptOnly == "" {
		plan.Reverse = commentLine("Reverse of: "+plan.Title) + "\n" + commentLine("This is not an undo. It is a new change; read it before you run it.") + "\n" +
			"SET XACT_ABORT ON;\nBEGIN TRANSACTION;\n" + strings.Join(w.reverse, "\n") + "\nCOMMIT TRANSACTION;\n"
		plan.ReverseNote = w.reverseFor
	}
	return plan
}

// tryCatch makes a step roll everything back when it fails, and pass the
// server's error on.
func tryCatch(sql string) string {
	return "BEGIN TRY\n    " + strings.ReplaceAll(sql, "\n", "\n    ") + "\nEND TRY\nBEGIN CATCH\n    IF @@TRANCOUNT > 0 ROLLBACK TRANSACTION;\n    THROW;\nEND CATCH;"
}

func (w *planWriter) write() {
	switch w.c.Kind {
	case change.CreateTable:
		w.createTable(*w.c.CreateTable)
	case change.RenameTable:
		w.renameTable(w.c.RenameTable.NewName)
	case change.DropTable:
		w.dropTable()
	case change.AddColumn:
		w.addColumn(*w.c.AddColumn)
	case change.AlterColumn:
		w.alterColumn(*w.c.AlterColumn)
	case change.RenameColumn:
		w.renameColumn(*w.c.RenameColumn)
	case change.DropColumn:
		w.dropColumn(w.c.DropColumn.Name)
	case change.AddPrimaryKey, change.AddUnique:
		w.addKey(w.c.Kind == change.AddPrimaryKey, *w.c.AddKey)
	case change.AddForeignKey:
		w.addForeignKey(*w.c.AddForeignKey)
	case change.AddCheck:
		w.addCheck(*w.c.AddCheck)
	case change.CreateIndex:
		w.createIndex(*w.c.CreateIndex)
	case change.DropPrimaryKey:
		w.dropKey(change.PrimaryKey(w.at.Detail))
	case change.DropUnique:
		w.dropKey(change.FindIndex(w.at.Detail, w.c.Drop.Name))
	case change.DropForeignKey:
		w.dropForeignKey(change.FindEdge(w.at.ForeignKeys, w.c.Drop.Name))
	case change.DropCheck:
		w.dropCheck(change.FindCheck(w.at.Detail, w.c.Drop.Name))
	case change.DropIndex:
		w.dropIndex(change.FindIndex(w.at.Detail, w.c.Drop.Name))
	}
}

// ---- names and pieces ------------------------------------------------------------

func (w *planWriter) nameFor(prefix, given, table string, columns []string) string {
	if given != "" {
		return given
	}
	return change.NameFor(prefix, w.at, table, columns, 128)
}

// columnOf returns the column as the table has it, so that its name is
// written exactly as the server has it.
func (w *planWriter) columnOf(name string) m.Column {
	column, _ := change.FindColumn(w.at.Detail, name)
	return *column
}

func (w *planWriter) columnNames(names []string) []string {
	exact := make([]string, len(names))
	for i, name := range names {
		exact[i] = w.columnOf(name).Name
	}
	return exact
}

// columnDefinition writes a new column: its name, type, identity, NULL and
// default with a name of its own.
func columnDefinition(column change.Column, defaultName string) string {
	text := QuoteIdent(column.Name) + " " + strings.TrimSpace(column.Type)
	if column.Identity != nil {
		text += fmt.Sprintf(" IDENTITY(%s, %s)", orOne(column.Identity.Seed), orOne(column.Identity.Increment))
	}
	if column.Nullable {
		text += " NULL"
	} else {
		text += " NOT NULL"
	}
	if column.Default != "" {
		text += " CONSTRAINT " + QuoteIdent(defaultName) + " DEFAULT " + bracketed(column.Default)
	}
	return text
}

func orOne(number string) string {
	if number == "" {
		return "1"
	}
	return number
}

// bracketed puts an expression in brackets unless it is in one pair already.
func bracketed(expression string) string {
	expression = strings.TrimSpace(expression)
	if strings.HasPrefix(expression, "(") && strings.HasSuffix(expression, ")") && change.ExpressionProblem(expression[1:len(expression)-1]) == "" {
		return expression
	}
	return "(" + expression + ")"
}

// sameDefault compares two defaults, without the brackets SQL Server adds.
// Letter case and spaces count only inside a text in quotes: 'abc' is
// another default than 'ABC' or 'a bc', and getdate() the same as GETDATE ( ).
func sameDefault(a, b string) bool {
	strip := func(text string) string {
		text = plainOutsideQuotes(text)
		for strings.HasPrefix(text, "(") && strings.HasSuffix(text, ")") && change.ExpressionProblem(text[1:len(text)-1]) == "" {
			text = text[1 : len(text)-1]
		}
		return text
	}
	return strip(a) == strip(b)
}

// plainOutsideQuotes lower-cases what is not within single quotes and takes
// the spaces out of it. What is within quotes stays as it is.
func plainOutsideQuotes(text string) string {
	var out strings.Builder
	quoted := false
	for _, r := range text {
		if r == '\'' {
			quoted = !quoted // a doubled quote leaves and enters again, which is the same
		}
		switch {
		case quoted:
			out.WriteRune(r)
		case !unicode.IsSpace(r):
			out.WriteString(strings.ToLower(string(r)))
		}
	}
	return out.String()
}

func quoteNames(names []string) string { return quoteList(names) }

// isTextType reports the types that have a collation.
func isTextType(columnType string) bool {
	switch BaseType(columnType) {
	case "char", "varchar", "nchar", "nvarchar", "text", "ntext":
		return true
	}
	return false
}
