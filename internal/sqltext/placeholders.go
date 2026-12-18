package sqltext

import "strings"

// Placeholders stand in a text for values that are given apart from it. Which
// tokens are placeholders depends on the dialect, so each engine gets a finder
// of its own; this one is T-SQL's. In T-SQL a colon before a name and a lone
// question mark are valid nowhere else, so where they stand they can only have
// come from application code, and nothing that T-SQL means is taken for one.
// In PostgreSQL, by contrast, ? is also an operator on JSON, and its finder
// will have to say so.

// PlaceholderStyle says how a placeholder is written.
type PlaceholderStyle int

const (
	AtName     PlaceholderStyle = iota + 1 // @name, a variable that the batch does not declare
	ColonName                              // :name
	Question                               // ?
	Numbered                               // $1 in PostgreSQL, ?1 in SQLite
	DollarName                             // $name in SQLite
)

// Placeholder is one place in a text that stands for a value.
type Placeholder struct {
	Style PlaceholderStyle
	// Name is written with its sign, as in the text: @Id, :id or ?.
	Name       string
	Start, End int // byte positions in the text, the sign included
	Batch      int // the index of its batch in Batches(text)
}

// Placeholders finds the placeholders of a T-SQL text.
func Placeholders(text string) []Placeholder { return TSQL.Placeholders(text) }

// Placeholders finds the placeholders of a text in this dialect.
func (d *Dialect) Placeholders(text string) []Placeholder {
	if d.or() != TSQL {
		return d.otherPlaceholders(text)
	}
	return tsqlPlaceholders(text)
}

// tsqlPlaceholders finds the placeholders of a T-SQL text. Strings, comments,
// quoted names and @@ functions never hold one. A variable is one only in a
// batch that does not declare it: each batch is sent on its own, so a
// DECLARE in another batch does not count. The text of a procedure, function
// or trigger that a batch defines holds none.
func tsqlPlaceholders(text string) []Placeholder {
	var found []Placeholder
	for index, batch := range Batches(text) {
		declared := declaredIn(batch.Statements)
		// A name after a colon can begin a statement of its own, as :select
		// would, so the tokens of the batch are looked at in one row.
		var tokens []Token
		var owners []Statement
		for _, statement := range batch.Statements {
			if definesCode(statement) {
				continue
			}
			for _, token := range statement.Tokens {
				tokens = append(tokens, token)
				owners = append(owners, statement)
			}
		}
		for i := range tokens {
			if place, ok := placeholderAt(tokens, i, owners[i], declared); ok {
				place.Batch = index
				found = append(found, place)
			}
		}
	}
	return found
}

func placeholderAt(tokens []Token, i int, statement Statement, declared map[string]bool) (Placeholder, bool) {
	token := tokens[i]
	switch {
	case token.IsOp("?"):
		return Placeholder{Style: Question, Name: "?", Start: token.Start, End: token.End}, true
	case token.IsOp(":") && i+1 < len(tokens) && tokens[i+1].Kind == Word && tokens[i+1].Start == token.End && !followsClosely(tokens, i):
		return Placeholder{Style: ColonName, Name: ":" + tokens[i+1].Text, Start: token.Start, End: tokens[i+1].End}, true
	case token.Kind != Variable || strings.HasPrefix(token.Text, "@@") || len(token.Text) < 2:
		return Placeholder{}, false
	case declared[strings.ToLower(token.Text)], namesArgument(statement, tokens, i):
		return Placeholder{}, false
	}
	return Placeholder{Style: AtName, Name: token.Text, Start: token.Start, End: token.End}, true
}

// followsClosely reports a colon right after a name, a number or a bracket:
// the end of a label (done:), not the beginning of a placeholder.
func followsClosely(tokens []Token, i int) bool {
	if i == 0 || tokens[i-1].End != tokens[i].Start {
		return false
	}
	before := tokens[i-1]
	return before.Kind == Word || before.Kind == Quoted || before.Kind == Number || before.Kind == Variable || before.IsOp(")")
}

// namesArgument reports @x = in a call of a procedure: the name of one of its
// parameters, or the variable that takes its return value, and not a value.
func namesArgument(statement Statement, tokens []Token, i int) bool {
	isCall := statement.Has("EXEC", "EXECUTE") || !starters[statement.First]
	return isCall && i+1 < len(tokens) && tokens[i+1].IsOp("=")
}

// declaredIn returns the variables, in lower case, that DECLARE makes in a
// batch: those right after DECLARE and after a comma outside brackets.
func declaredIn(statements []Statement) map[string]bool {
	declared := map[string]bool{}
	for _, statement := range statements {
		if statement.First != "DECLARE" {
			continue
		}
		depth := 0
		for i, token := range statement.Tokens {
			switch {
			case token.IsOp("("):
				depth++
			case token.IsOp(")"):
				depth--
			case token.Kind == Variable && depth == 0 && i > 0 && (statement.Tokens[i-1].Is("DECLARE") || statement.Tokens[i-1].IsOp(",")):
				declared[strings.ToLower(token.Text)] = true
			}
		}
	}
	return declared
}

// definesCode reports CREATE or ALTER of a procedure, function, trigger or
// view, whose variables belong to that code.
func definesCode(statement Statement) bool {
	open := &openStatement{Statement: statement}
	return open.definesCode()
}
