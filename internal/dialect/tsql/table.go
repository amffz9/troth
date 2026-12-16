package tsql

import (
	"fmt"
	"sort"
	"strings"

	m "troth/internal/model"
)

// Subset says what a generated table statement reproduces and what it never
// does. It heads every result, because the model does not carry the rest of a
// table's definition (design §4.3: generated text states its limits).
const Subset = "Generated from the catalog. It reproduces columns (type, collation, nullability, identity, defaults, computed definitions), " +
	"primary keys, unique constraints, clustered and nonclustered indexes, check constraints and outgoing foreign keys. " +
	"It does not reproduce storage, partitioning, compression, filegroups, temporal or ledger settings, sparse, ROWGUIDCOL or masking attributes, " +
	"permissions, statistics, extended properties, full-text indexes or triggers."

// Input is everything CreateTable needs. ForeignKeys are the table's outgoing
// foreign keys (edges whose From end is this table). Coverage is the coverage
// of the read the foreign keys came from.
type Input struct {
	Detail      m.ObjectDetail
	ForeignKeys []m.Edge
	Coverage    m.Coverage
}

// Result is generated text plus every reason it does not fully recreate the
// object. Incomplete always starts with Subset.
type Result struct {
	SQL        string
	Incomplete []string
}

// CreateTable generates the statement for a table.
func CreateTable(in Input) Result {
	g := &generator{table: Qualified(in.Detail.Object.Schema, in.Detail.Object.Name)}
	g.note(Subset)
	if in.Detail.Object.Key.Class != m.ClassTable {
		g.note(fmt.Sprintf("%s is a %s, not a table; no table statement was generated", g.table, in.Detail.Object.Key.Class))
		return g.result()
	}
	if in.Coverage != m.CoverageFull {
		g.note("This login is not shown to see every object in the database (coverage unproven), so constraints, indexes or foreign keys it cannot see may be missing.")
	}
	g.comment(Subset)
	g.addColumns(in.Detail.Columns)
	g.addIndexes(in.Detail.Indexes)
	g.addChecks(in.Detail.Checks)
	g.addForeignKeys(in.ForeignKeys)
	if count := len(in.Detail.Triggers); count > 0 {
		g.note(fmt.Sprintf("%d trigger(s) are separate objects and are not included", count))
	}
	g.addNotShown(in.Detail.NotShown)
	return g.result()
}

// generator collects the table body, the statements that follow it, header
// comments and the reasons the text is incomplete.
type generator struct {
	table      string
	header     []string // comment lines before the statement
	body       []bodyLine
	after      []string // statements after CREATE TABLE
	incomplete []string
}

// bodyLine is one line inside CREATE TABLE ( ... ). Comment lines do not take
// the separating comma.
type bodyLine struct {
	text      string
	isComment bool
}

func (g *generator) addColumns(columns []m.Column) {
	sorted := append([]m.Column(nil), columns...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Ordinal < sorted[j].Ordinal })
	for _, column := range sorted {
		g.element(g.columnDefinition(column))
	}
}

func (g *generator) columnDefinition(column m.Column) string {
	name := QuoteIdent(column.Name)
	switch column.Computed.State {
	case m.DefPresent:
		text := name + " AS " + column.Computed.Text
		if column.Persisted {
			text += " PERSISTED"
		}
		return text
	case m.DefHidden:
		g.note(fmt.Sprintf("the computed definition of column %s is hidden from this login", name))
		return name + " AS NULL /* computed definition hidden */"
	}
	text := name + " " + column.Type
	if column.Collation != "" {
		text += " COLLATE " + column.Collation
	}
	if column.Identity != nil {
		text += fmt.Sprintf(" IDENTITY(%s,%s)", column.Identity.Seed, column.Identity.Increment)
	}
	if column.Nullable {
		text += " NULL"
	} else {
		text += " NOT NULL"
	}
	switch column.Default.State {
	case m.DefPresent:
		if column.DefaultName != "" {
			text += " CONSTRAINT " + QuoteIdent(column.DefaultName)
		}
		text += " DEFAULT " + column.Default.Text
	case m.DefHidden:
		text += " /* default hidden */"
		g.note(fmt.Sprintf("the default of column %s is hidden from this login", name))
	}
	return text
}

func (g *generator) addChecks(checks []m.Check) {
	sorted := append([]m.Check(nil), checks...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	for _, check := range sorted {
		name := QuoteIdent(check.Name)
		switch check.Definition.State {
		case m.DefPresent:
			g.element(fmt.Sprintf("CONSTRAINT %s CHECK %s", name, check.Definition.Text))
		case m.DefHidden:
			g.bodyComment(fmt.Sprintf("CONSTRAINT %s CHECK: definition hidden", name))
			g.note(fmt.Sprintf("the definition of check %s is hidden from this login", name))
			continue
		default:
			g.note(fmt.Sprintf("check %s has no definition", name))
			continue
		}
		if check.Disabled {
			g.statement(fmt.Sprintf("ALTER TABLE %s NOCHECK CONSTRAINT %s", g.table, name))
			continue
		}
		// The model does not say whether the server trusts an enabled check,
		// so the statement may differ from the server here (review 22, 23).
		g.note(fmt.Sprintf("whether the server trusts check %s is not read; it is created as trusted, which checks existing rows", name))
	}
}

// addNotShown carries every feature the read found but could not describe:
// the text cannot recreate it, so the reader is told in the list and in the
// text itself (model.ObjectDetail.NotShown).
func (g *generator) addNotShown(sentences []string) {
	for _, sentence := range sentences {
		g.note("Not included: " + sentence)
		g.comment("Not included: " + sentence)
	}
}

func (g *generator) note(reason string) { g.incomplete = append(g.incomplete, reason) }

func (g *generator) comment(text string) { g.header = append(g.header, commentLine(text)) }

func (g *generator) element(text string) { g.body = append(g.body, bodyLine{text: "    " + text}) }

func (g *generator) bodyComment(text string) {
	g.body = append(g.body, bodyLine{text: "    " + commentLine(text), isComment: true})
}

func (g *generator) statement(text string) { g.after = append(g.after, text+";") }

func (g *generator) result() Result {
	var text strings.Builder
	for _, line := range g.header {
		text.WriteString(line + "\n")
	}
	if len(g.body) > 0 {
		g.writeCreateTable(&text)
	}
	for _, statement := range g.after {
		text.WriteString(statement + "\n")
	}
	return Result{SQL: text.String(), Incomplete: g.incomplete}
}

func (g *generator) writeCreateTable(text *strings.Builder) {
	lastElement := -1
	for i, line := range g.body {
		if !line.isComment {
			lastElement = i
		}
	}
	fmt.Fprintf(text, "CREATE TABLE %s (\n", g.table)
	for i, line := range g.body {
		text.WriteString(line.text)
		if !line.isComment && i != lastElement {
			text.WriteString(",")
		}
		text.WriteString("\n")
	}
	text.WriteString(");\n")
}

// commentLine makes a single-line "--" comment. Every character that SQL
// Server could treat as the end of a line is replaced, so text taken from an
// identifier or a reason cannot end the comment early (review 43).
func commentLine(text string) string {
	return "-- " + strings.Map(func(character rune) rune {
		switch character {
		case '\r', '\n', '\v', '\f', '\u0085', '\u2028', '\u2029':
			return ' '
		}
		return character
	}, text)
}
