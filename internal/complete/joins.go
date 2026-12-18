package complete

import (
	"fmt"
	"strings"
	"unicode"

	"troth/internal/api"
	m "troth/internal/model"
)

// wholeJoins offers, after JOIN, a table with an alias and the condition from
// its foreign key. insert is the table's name as it goes into the text.
func (a *answer) wholeJoins(database *Database, object m.Object, insert string) {
	taken := map[string]bool{}
	for _, table := range a.scope.all() {
		taken[strings.ToLower(table.called)] = true
	}
	joined := seen{called: newAlias(object.Name, taken, a.quote), database: database, object: &object}
	for _, table := range a.tablesBefore() {
		for _, edge := range keysBetween(joined, table) {
			join := fmt.Sprintf(" %s %s %s %s", a.cased("AS"), joined.called, a.cased("ON"), a.condition(edge, joined, table))
			a.offerObject(rankExact, object, api.Suggestion{Kind: api.SuggestJoin, Label: a.nameOf(database, object) + join, Insert: insert + join,
				Type: keyState(edge), Source: edge.Name})
		}
	}
}

// joinConditions offers, after ON, the foreign keys between the table joined
// last and those before it.
func (a *answer) joinConditions() {
	joined := a.tablesBefore()
	if len(joined) < 2 {
		return
	}
	last, found := joined[len(joined)-1], false
	for _, other := range joined[:len(joined)-1] {
		for _, edge := range keysBetween(last, other) {
			found = true
			condition := a.condition(edge, last, other)
			a.offer(rankExact, condition, api.Suggestion{Kind: api.SuggestJoin, Label: condition, Insert: condition, Type: keyState(edge), Source: edge.Name})
		}
	}
	if !found {
		reason := "No foreign key links these tables."
		if a.own.OnlyVisible {
			reason = "No foreign key between these tables is visible to this login."
		}
		a.leaveOut("A join condition", reason)
	}
}

// tablesBefore returns the query's own tables that stand before the cursor.
// Those after it are joined later.
func (a *answer) tablesBefore() []seen {
	var before []seen
	for _, table := range a.scope.here {
		if table.source.End <= a.place.from {
			before = append(before, table)
		}
	}
	return before
}

// keysBetween returns the foreign keys between two tables of one database. A
// key never leads into another database, and one whose columns could not all be
// read makes no condition.
func keysBetween(one, other seen) []m.Edge {
	if one.object == nil || other.object == nil || one.database != other.database {
		return nil
	}
	var keys []m.Edge
	for _, edge := range one.database.Names.Edges {
		links := edge.From.Key == one.object.Key && edge.To.Key == other.object.Key ||
			edge.From.Key == other.object.Key && edge.To.Key == one.object.Key
		if links && isWhole(edge) {
			keys = append(keys, edge)
		}
	}
	return keys
}

func isWhole(edge m.Edge) bool {
	if edge.From.State != m.EndResolved || edge.To.State != m.EndResolved || len(edge.From.Columns) == 0 || len(edge.From.Columns) != len(edge.To.Columns) {
		return false
	}
	for i := range edge.From.Columns {
		if edge.From.Columns[i] == "" || edge.To.Columns[i] == "" {
			return false
		}
	}
	return true
}

func keyState(edge m.Edge) string {
	switch {
	case edge.Disabled:
		return "key is disabled"
	case !edge.Trusted:
		return "key is not trusted"
	}
	return ""
}

// condition writes a foreign key as a condition, with the table joined last on
// the left. Where a table is joined with itself, the one joined last is the one
// that is pointed to.
func (a *answer) condition(edge m.Edge, last, other seen) string {
	left, right := edge.From.Columns, edge.To.Columns
	if edge.To.Key == last.object.Key {
		left, right = right, left
	}
	var pairs []string
	for i := range left {
		pairs = append(pairs, fmt.Sprintf("%s.%s = %s.%s", a.quote(last.called), a.quote(left[i]), a.quote(other.called), a.quote(right[i])))
	}
	return strings.Join(pairs, " "+a.cased("AND")+" ")
}

// newAlias makes a short name that is not taken: OrderLines becomes ol.
func newAlias(name string, taken map[string]bool, quote func(string) string) string {
	short := ""
	for _, char := range name {
		if unicode.IsUpper(char) {
			short += string(unicode.ToLower(char))
		}
	}
	if short == "" {
		short = firstLetter(name)
	}
	for i := 1; ; i++ {
		alias := short
		if i > 1 {
			alias = fmt.Sprint(short, i)
		}
		if !taken[alias] && quote(alias) == alias {
			return alias
		}
	}
}

func firstLetter(name string) string {
	for _, char := range strings.ToLower(name) {
		if unicode.IsLetter(char) {
			return string(char)
		}
	}
	return "t"
}
