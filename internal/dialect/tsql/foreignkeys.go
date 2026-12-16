package tsql

import (
	"fmt"
	"sort"
	"strings"

	m "troth/internal/model"
)

func (g *generator) addForeignKeys(edges []m.Edge) {
	sorted := append([]m.Edge(nil), edges...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	for _, edge := range sorted {
		g.addForeignKey(edge)
	}
}

// addForeignKey writes an enabled, trusted key inside CREATE TABLE. An
// untrusted enabled key is added afterwards WITH NOCHECK, which is how SQL
// Server creates one; a disabled key is created and then disabled.
func (g *generator) addForeignKey(edge m.Edge) {
	name := QuoteIdent(edge.Name)
	if problem := foreignKeyProblem(edge); problem != "" {
		g.note(fmt.Sprintf("foreign key %s %s", name, problem))
		g.bodyComment(fmt.Sprintf("CONSTRAINT %s FOREIGN KEY: %s", name, problem))
		return
	}
	definition := fmt.Sprintf("CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)",
		name, quoteList(edge.From.Columns), Qualified(edge.To.Schema, edge.To.Name), quoteList(edge.To.Columns))
	definition += g.referentialActions(name, edge)

	enabledButUntrusted := !edge.Disabled && !edge.Trusted
	switch {
	case enabledButUntrusted:
		g.statement(fmt.Sprintf("ALTER TABLE %s WITH NOCHECK ADD %s", g.table, definition))
		g.note(fmt.Sprintf("foreign key %s is not trusted on the server (existing rows were not checked); it is added WITH NOCHECK to match", name))
	case edge.Disabled:
		g.element(definition)
		g.statement(fmt.Sprintf("ALTER TABLE %s NOCHECK CONSTRAINT %s", g.table, name))
	default:
		g.element(definition)
	}
}

// foreignKeyProblem says why a key cannot be written, or "" when it can.
func foreignKeyProblem(edge m.Edge) string {
	switch edge.To.State {
	case m.EndResolved:
	case m.EndNotAccessible:
		return "references a table this login cannot see"
	case m.EndOutsideScope:
		return "references a table in another database, not loaded"
	case m.EndMissing:
		return "references a table that does not exist"
	default:
		problem := "has a target that cannot be resolved"
		if edge.To.Reason != "" {
			problem += ": " + edge.To.Reason
		}
		return problem
	}
	for _, column := range append(append([]string(nil), edge.From.Columns...), edge.To.Columns...) {
		if column == "" {
			return "has a column that could not be read"
		}
	}
	if len(edge.From.Columns) == 0 || len(edge.From.Columns) != len(edge.To.Columns) {
		return "has columns that do not pair up"
	}
	return ""
}

func (g *generator) referentialActions(name string, edge m.Edge) string {
	text := ""
	for _, rule := range []struct{ event, action string }{{"DELETE", edge.OnDelete}, {"UPDATE", edge.OnUpdate}} {
		action, known := referentialAction(rule.action)
		if !known {
			g.note(fmt.Sprintf("foreign key %s has an ON %s action %q that is not generated", name, rule.event, rule.action))
			continue
		}
		if action != "" {
			text += " ON " + rule.event + " " + action
		}
	}
	return text
}

// referentialAction maps the catalog's action word; known is false for a word
// it does not recognise. NO ACTION is the default and is left out.
func referentialAction(word string) (action string, known bool) {
	normal := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(word), "_", " "))
	switch normal {
	case "", "NO ACTION":
		return "", true
	case "CASCADE", "SET NULL", "SET DEFAULT":
		return normal, true
	}
	return "", false
}
