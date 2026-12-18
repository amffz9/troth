package sqltext

import "strings"

// Placeholders in PostgreSQL, MySQL and SQLite. A lone ? and :name come from
// application code in all three. PostgreSQL also writes $1, and uses ? as an
// operator on JSON: there a ? is a placeholder only where a value has to
// come, after an operator, a bracket, a comma or a keyword, never after a
// value. :: (a cast), := and a slice of an array, a[1:2], are never
// placeholders. In MySQL @name is a variable of the session, not a
// placeholder. SQLite takes ?, ?1, :name, @name and $name itself.

func (d *Dialect) otherPlaceholders(text string) []Placeholder {
	var found []Placeholder
	for index, batch := range d.Batches(text) {
		for _, statement := range batch.Statements {
			for _, place := range d.placeholdersIn(statement.Tokens) {
				place.Batch = index
				found = append(found, place)
			}
		}
	}
	return found
}

func (d *Dialect) placeholdersIn(tokens []Token) []Placeholder {
	var found []Placeholder
	brackets := 0 // open [ of an array, in PostgreSQL
	for i, token := range tokens {
		switch {
		case token.IsOp("["):
			brackets++
		case token.IsOp("]"):
			brackets = max(0, brackets-1)
		}
		switch {
		case token.Kind == Variable && d == PostgreSQL && strings.HasPrefix(token.Text, "$"):
			found = append(found, Placeholder{Style: Numbered, Name: token.Text, Start: token.Start, End: token.End})
		case token.Kind == Variable && d == SQLite && len(token.Text) > 1:
			found = append(found, Placeholder{Style: AtName, Name: token.Text, Start: token.Start, End: token.End})
		case token.IsOp("?") && d == SQLite && i+1 < len(tokens) && tokens[i+1].Kind == Number && tokens[i+1].Start == token.End:
			found = append(found, Placeholder{Style: Numbered, Name: "?" + tokens[i+1].Text, Start: token.Start, End: tokens[i+1].End})
		case token.IsOp("?") && (d != PostgreSQL || standsForValue(tokens, i)):
			found = append(found, Placeholder{Style: Question, Name: "?", Start: token.Start, End: token.End})
		case token.IsOp("$") && d == SQLite && nextWordTouches(tokens, i):
			found = append(found, Placeholder{Style: DollarName, Name: "$" + tokens[i+1].Text, Start: token.Start, End: tokens[i+1].End})
		case token.IsOp(":") && nextWordTouches(tokens, i) && !followsClosely(tokens, i) && brackets == 0:
			found = append(found, Placeholder{Style: ColonName, Name: ":" + tokens[i+1].Text, Start: token.Start, End: tokens[i+1].End})
		}
	}
	return found
}

func nextWordTouches(tokens []Token, i int) bool {
	return i+1 < len(tokens) && tokens[i+1].Kind == Word && tokens[i+1].Start == tokens[i].End
}

// standsForValue reports a place where a value comes: at the start, or after
// an operator other than a closing bracket, a comma or a keyword. After a
// name, a number, a string or a closing bracket, a ? is an operator.
func standsForValue(tokens []Token, i int) bool {
	if i == 0 {
		return true
	}
	before := tokens[i-1]
	switch before.Kind {
	case Operator:
		return !before.IsOp(")") && !before.IsOp("]")
	case Word:
		return before.IsKeyword()
	}
	return false
}
