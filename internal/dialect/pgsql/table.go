package pgsql

import (
	"fmt"
	"sort"
	"strings"

	m "troth/internal/model"
)

// PostgreSQL keeps no text of a table's definition, so the core shows a
// CREATE TABLE written from the detail that was read. It says what it leaves
// out, in the text and in the list of reasons.

// TableSubset heads every generated table: what it reproduces and what it
// never does.
const TableSubset = "Generated from the catalog. It reproduces columns (type, collation, nullability, identity, defaults, generated expressions), " +
	"primary keys, unique constraints, indexes, check constraints and outgoing foreign keys. " +
	"It does not reproduce storage parameters, tablespaces, partitioning, inheritance, policies, permissions, comments or triggers."

// TableInput is what CreateTable needs: the detail, the table's outgoing
// foreign keys, and the coverage of the read they came from.
type TableInput struct {
	Detail      m.ObjectDetail
	ForeignKeys []m.Edge
	Coverage    m.Coverage
}

// CreateTable writes the statements for a table and every reason they do not
// recreate it fully. The reasons begin with TableSubset.
func CreateTable(in TableInput) (text string, incomplete []string) {
	object := in.Detail.Object
	g := &tableWriter{table: qualified(object.Schema, object.Name)}
	g.note(TableSubset)
	g.header = append(g.header, comment(TableSubset))
	if object.Key.Class != m.ClassTable {
		g.note(fmt.Sprintf("%s is a %s, not a table; no table statement was written", g.table, object.Key.Class))
		return g.result()
	}
	if in.Coverage != m.CoverageFull {
		g.note("This login is not shown to see every object, so constraints, indexes or foreign keys it cannot see may be missing.")
	}
	columns := append([]m.Column(nil), in.Detail.Columns...)
	sort.SliceStable(columns, func(i, j int) bool { return columns[i].Ordinal < columns[j].Ordinal })
	for _, column := range columns {
		g.body = append(g.body, g.column(column))
	}
	g.indexes(in.Detail.Indexes)
	g.checks(in.Detail.Checks)
	edges := append([]m.Edge(nil), in.ForeignKeys...)
	sort.SliceStable(edges, func(i, j int) bool { return edges[i].Name < edges[j].Name })
	for _, edge := range edges {
		g.foreignKey(edge)
	}
	if count := len(in.Detail.Triggers); count > 0 {
		g.note(fmt.Sprintf("%d trigger(s) are separate objects and are not included", count))
	}
	for _, sentence := range in.Detail.NotShown {
		g.note("Not included: " + sentence)
		g.header = append(g.header, comment("Not included: "+sentence))
	}
	return g.result()
}

type tableWriter struct {
	table      string
	header     []string
	body       []string // inside CREATE TABLE ( ... )
	after      []string // statements after it
	incomplete []string
}

func (g *tableWriter) note(reason string) { g.incomplete = append(g.incomplete, reason) }

func (g *tableWriter) column(column m.Column) string {
	text := QuoteIdent(column.Name) + " " + column.Type
	if column.Collation != "" {
		text += " COLLATE " + column.Collation // read as PostgreSQL writes it, quoted where needed
	}
	switch column.Computed.State {
	case m.DefPresent:
		kind := " VIRTUAL"
		if column.Persisted {
			kind = " STORED"
		}
		text += " GENERATED ALWAYS AS (" + column.Computed.Text + ")" + kind
		if !column.Nullable {
			text += " NOT NULL"
		}
		return text
	case m.DefHidden:
		g.note(fmt.Sprintf("the expression of column %s is not known", QuoteIdent(column.Name)))
	}
	if identity := column.Identity; identity != nil {
		kind := "BY DEFAULT"
		if identity.Always {
			kind = "ALWAYS"
		}
		text += fmt.Sprintf(" GENERATED %s AS IDENTITY (START WITH %s INCREMENT BY %s)", kind, orOne(identity.Seed), orOne(identity.Increment))
	}
	if !column.Nullable {
		text += " NOT NULL"
	}
	if column.Default.State == m.DefPresent {
		text += " DEFAULT " + column.Default.Text
	}
	return text
}

func (g *tableWriter) indexes(indexes []m.Index) {
	sorted := append([]m.Index(nil), indexes...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	for _, index := range sorted {
		parts, ok := g.parts(index)
		if !ok {
			continue
		}
		name := QuoteIdent(index.Name)
		if index.PrimaryKey || index.UniqueConstraint {
			kind := "UNIQUE"
			if index.PrimaryKey {
				kind = "PRIMARY KEY"
			}
			g.body = append(g.body, fmt.Sprintf("CONSTRAINT %s %s %s", name, kind, parts))
			continue
		}
		unique := ""
		if index.Unique {
			unique = "UNIQUE "
		}
		text := fmt.Sprintf("CREATE %sINDEX %s ON %s USING %s %s", unique, name, g.table, orWord(index.Type, "btree"), parts)
		if index.Filter.State == m.DefPresent {
			text += " WHERE " + index.Filter.Text
		}
		g.after = append(g.after, text+";")
	}
}

// parts writes an index's parts in brackets, and after them the columns that
// are only stored with it (INCLUDE): those are no part of what a unique index
// or a key keeps unique. ok is false when a part could not be read.
func (g *tableWriter) parts(index m.Index) (string, bool) {
	var parts, included []string
	for _, part := range index.Parts {
		if part.Included {
			included = append(included, QuoteIdent(part.Text))
			continue
		}
		var text string
		switch part.Kind {
		case m.PartColumn:
			text = QuoteIdent(part.Text)
		case m.PartExpression:
			text = part.Text
		default:
			g.note(fmt.Sprintf("a part of index %s could not be read, so the index is not included", QuoteIdent(index.Name)))
			return "", false
		}
		if part.Collation != "" {
			text += " COLLATE " + part.Collation
		}
		if part.Descending {
			text += " DESC"
		}
		parts = append(parts, text)
	}
	text := "(" + strings.Join(parts, ", ") + ")"
	if len(included) > 0 {
		text += " INCLUDE (" + strings.Join(included, ", ") + ")"
	}
	return text, true
}

func (g *tableWriter) checks(checks []m.Check) {
	sorted := append([]m.Check(nil), checks...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	for _, check := range sorted {
		if check.Definition.State != m.DefPresent {
			g.note(fmt.Sprintf("the definition of check %s is not known", QuoteIdent(check.Name)))
			continue
		}
		g.body = append(g.body, fmt.Sprintf("CONSTRAINT %s CHECK %s", QuoteIdent(check.Name), check.Definition.Text))
	}
}

func (g *tableWriter) foreignKey(edge m.Edge) {
	name := QuoteIdent(edge.Name)
	if edge.To.State != m.EndResolved || len(edge.From.Columns) == 0 || len(edge.From.Columns) != len(edge.To.Columns) {
		g.note(fmt.Sprintf("foreign key %s is not included: its target could not be written", name))
		return
	}
	text := fmt.Sprintf("CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)", name, quoteNames(edge.From.Columns),
		qualified(edge.To.Schema, edge.To.Name), quoteNames(edge.To.Columns))
	for _, rule := range []struct{ event, action string }{{"DELETE", edge.OnDelete}, {"UPDATE", edge.OnUpdate}} {
		action := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(rule.action), "_", " "))
		switch action {
		case "", "NO ACTION":
		case "CASCADE", "SET NULL", "SET DEFAULT", "RESTRICT":
			text += " ON " + rule.event + " " + action
		default:
			g.note(fmt.Sprintf("foreign key %s has an ON %s action %q that is not written", name, rule.event, rule.action))
		}
	}
	g.body = append(g.body, text)
}

func (g *tableWriter) result() (string, []string) {
	var text strings.Builder
	for _, line := range g.header {
		text.WriteString(line + "\n")
	}
	if len(g.body) > 0 || len(g.header) > 0 {
		fmt.Fprintf(&text, "CREATE TABLE %s (\n", g.table)
		for i, line := range g.body {
			text.WriteString("    " + line)
			if i < len(g.body)-1 {
				text.WriteString(",")
			}
			text.WriteString("\n")
		}
		text.WriteString(");\n")
	}
	for _, statement := range g.after {
		text.WriteString(statement + "\n")
	}
	return text.String(), g.incomplete
}

func qualified(schema, name string) string {
	if schema == "" {
		return QuoteIdent(name)
	}
	return QuoteIdent(schema) + "." + QuoteIdent(name)
}

func quoteNames(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = QuoteIdent(name)
	}
	return strings.Join(quoted, ", ")
}

func orWord(text, word string) string {
	if text == "" {
		return word
	}
	return text
}

// comment makes a single-line comment that no character of a name can end.
func comment(text string) string {
	return "-- " + strings.Map(func(r rune) rune {
		switch r {
		case '\r', '\n', '\v', '\f', '\u0085', '\u2028', '\u2029':
			return ' '
		}
		return r
	}, text)
}
