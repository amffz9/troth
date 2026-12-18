package sqlite

import (
	"errors"
	"strings"
)

// Facts that exist only in an object's CREATE text in sqlite_schema: CHECK
// constraints, generated column expressions, column collations,
// AUTOINCREMENT, the expressions and filter of an index, a trigger's timing
// and events, and a virtual table's module. Everything the pragmas report is
// taken from the pragmas; this file reads no more of the text than that.
//
// A text that does not have the expected shape is an error, never a guess:
// the caller then says in NotShown what could not be read.

var errShape = errors.New("the CREATE text does not have the expected shape")

// tableText is what a CREATE TABLE text says beyond the pragmas.
type tableText struct {
	columns       []columnText // in the order written
	checks        []checkText  // table and column CHECKs, in the order written
	autoincrement bool
	deferred      bool // a foreign key is DEFERRABLE INITIALLY DEFERRED
	onConflict    bool // a constraint has an ON CONFLICT clause
}

type columnText struct {
	name      string
	collation string // as written; "" when none is declared
	generated string // the expression with its brackets; "" when not generated
}

type checkText struct {
	name       string // "" when the constraint has no name
	definition string // the expression with its brackets, exactly as written
}

// parseCreateTable reads CREATE [TEMP] TABLE [IF NOT EXISTS] name (...) [...].
func parseCreateTable(text string) (tableText, error) {
	tokens, err := tokenize(text)
	if err != nil {
		return tableText{}, err
	}
	open := indexOfPunct(tokens, "(", afterWord(tokens, "TABLE"))
	if open < 0 {
		return tableText{}, errShape
	}
	close, ok := group(tokens, open)
	if !ok {
		return tableText{}, errShape
	}
	items, ok := splitAtCommas(tokens[open+1 : close])
	if !ok {
		return tableText{}, errShape
	}
	var out tableText
	for _, item := range items {
		if len(item) == 0 {
			return tableText{}, errShape
		}
		if isTableConstraint(item[0]) {
			if err := out.readConstraints(text, item, nil); err != nil {
				return tableText{}, err
			}
			continue
		}
		if item[0].kind != tokenWord && item[0].kind != tokenQuoted && item[0].kind != tokenString {
			return tableText{}, errShape
		}
		column := columnText{name: item[0].name()}
		if err := out.readConstraints(text, item[1:], &column); err != nil {
			return tableText{}, err
		}
		out.columns = append(out.columns, column)
	}
	return out, nil
}

func isTableConstraint(t token) bool {
	for _, word := range []string{"CONSTRAINT", "PRIMARY", "UNIQUE", "CHECK", "FOREIGN"} {
		if t.is(word) {
			return true
		}
	}
	return false
}

// readConstraints walks the tokens of one column definition (after its name)
// or one table constraint at bracket depth 0. Brackets it does not need, such
// as a type's length or a DEFAULT expression, are stepped over whole.
func (out *tableText) readConstraints(text string, tokens []token, column *columnText) error {
	name := "" // of the constraint that follows CONSTRAINT name
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		next := func(offset int) token {
			if i+offset < len(tokens) {
				return tokens[i+offset]
			}
			return token{}
		}
		switch {
		case t.kind == tokenPunct && t.text == "(":
			close, ok := group(tokens, i)
			if !ok {
				return errShape
			}
			i = close
		case t.is("CONSTRAINT"):
			if next(1).kind == tokenPunct || next(1).text == "" {
				return errShape
			}
			name = next(1).name()
			i++
		case t.is("CHECK"):
			definition, close, err := bracketed(text, tokens, i+1)
			if err != nil {
				return err
			}
			out.checks = append(out.checks, checkText{name: name, definition: definition})
			name, i = "", close
		case t.is("COLLATE") && column != nil:
			if next(1).text == "" || next(1).kind == tokenPunct {
				return errShape
			}
			column.collation = next(1).name()
			i++
		case (t.is("GENERATED") || t.is("AS")) && column != nil:
			at := i + 1
			if t.is("GENERATED") {
				if !next(1).is("ALWAYS") || !next(2).is("AS") {
					return errShape
				}
				at = i + 3
			}
			definition, close, err := bracketed(text, tokens, at)
			if err != nil {
				return err
			}
			column.generated, i = definition, close
		case t.is("AUTOINCREMENT"):
			out.autoincrement = true
		case t.is("ON") && next(1).is("CONFLICT"):
			out.onConflict = true
		case t.is("DEFERRABLE") && next(1).is("INITIALLY") && next(2).is("DEFERRED") && (i == 0 || !tokens[i-1].is("NOT")):
			out.deferred = true
		}
	}
	return nil
}

// bracketed returns the bracket group that starts at tokens[at], exactly as
// written, and the index of its closing bracket.
func bracketed(text string, tokens []token, at int) (string, int, error) {
	if at >= len(tokens) || tokens[at].kind != tokenPunct || tokens[at].text != "(" {
		return "", 0, errShape
	}
	close, ok := group(tokens, at)
	if !ok {
		return "", 0, errShape
	}
	return span(text, tokens[at:close+1]), close, nil
}

// indexText is what a CREATE INDEX text says beyond the pragmas.
type indexText struct {
	parts []indexPartText // the key parts, in order
	where string          // the filter after WHERE, exactly as written; "" when none
}

type indexPartText struct {
	expression string // the column or expression, without COLLATE and ASC/DESC
}

// parseCreateIndex reads CREATE [UNIQUE] INDEX [IF NOT EXISTS] name ON table
// (parts) [WHERE filter].
func parseCreateIndex(text string) (indexText, error) {
	tokens, err := tokenize(text)
	if err != nil {
		return indexText{}, err
	}
	on := -1
	for i := afterWord(tokens, "INDEX"); i >= 0 && i < len(tokens); i++ {
		if tokens[i].is("ON") {
			on = i
			break
		}
	}
	open := indexOfPunct(tokens, "(", on)
	if on < 0 || open < 0 {
		return indexText{}, errShape
	}
	close, ok := group(tokens, open)
	if !ok {
		return indexText{}, errShape
	}
	items, ok := splitAtCommas(tokens[open+1 : close])
	if !ok {
		return indexText{}, errShape
	}
	var out indexText
	for _, item := range items {
		if n := len(item); n > 0 && (item[n-1].is("ASC") || item[n-1].is("DESC")) {
			item = item[:n-1]
		}
		if n := len(item); n > 2 && item[n-2].is("COLLATE") {
			item = item[:n-2]
		}
		if len(item) == 0 {
			return indexText{}, errShape
		}
		out.parts = append(out.parts, indexPartText{expression: span(text, item)})
	}
	rest := tokens[close+1:]
	switch {
	case len(rest) == 0:
	case rest[0].is("WHERE") && len(rest) > 1:
		out.where = span(text, rest[1:])
	default:
		return indexText{}, errShape
	}
	return out, nil
}

// triggerText is what a CREATE TRIGGER text says: SQLite keeps no other
// record of a trigger.
type triggerText struct {
	timing string   // BEFORE, AFTER or INSTEAD OF; BEFORE when none is written
	events []string // one, such as "UPDATE OF a, b", as written
	when   string   // the WHEN condition as written; "" when none
}

// parseCreateTrigger reads CREATE [TEMP] TRIGGER [IF NOT EXISTS] name
// [BEFORE|AFTER|INSTEAD OF] event ON table [FOR EACH ROW] [WHEN expr] BEGIN.
func parseCreateTrigger(text string) (triggerText, error) {
	tokens, err := tokenize(text)
	if err != nil {
		return triggerText{}, err
	}
	i := afterWord(tokens, "TRIGGER")
	if i < 0 {
		return triggerText{}, errShape
	}
	if i+2 < len(tokens) && tokens[i].is("IF") && tokens[i+1].is("NOT") && tokens[i+2].is("EXISTS") {
		i += 3
	}
	i++ // the name
	if i+1 < len(tokens) && tokens[i].kind == tokenPunct && tokens[i].text == "." {
		i += 2 // schema.name
	}
	if i >= len(tokens) {
		return triggerText{}, errShape
	}
	out := triggerText{timing: "BEFORE"}
	switch {
	case tokens[i].is("BEFORE"), tokens[i].is("AFTER"):
		out.timing = strings.ToUpper(tokens[i].text)
		i++
	case tokens[i].is("INSTEAD") && i+1 < len(tokens) && tokens[i+1].is("OF"):
		out.timing = "INSTEAD OF"
		i += 2
	}
	if i >= len(tokens) || !(tokens[i].is("DELETE") || tokens[i].is("INSERT") || tokens[i].is("UPDATE")) {
		return triggerText{}, errShape
	}
	on := i + 1
	for on < len(tokens) && !tokens[on].is("ON") {
		on++
	}
	if on >= len(tokens) {
		return triggerText{}, errShape
	}
	event := strings.ToUpper(tokens[i].text)
	if on > i+1 {
		event += " " + span(text, tokens[i+1:on])
	}
	out.events = []string{event}
	for j := on + 1; j < len(tokens); j++ {
		if tokens[j].is("WHEN") {
			end := j + 1
			for end < len(tokens) && !tokens[end].is("BEGIN") {
				end++
			}
			if end == len(tokens) || end == j+1 {
				return triggerText{}, errShape
			}
			out.when = span(text, tokens[j+1:end])
			break
		}
		if tokens[j].is("BEGIN") {
			break
		}
	}
	return out, nil
}

// virtualText is what CREATE VIRTUAL TABLE name USING module(arguments) says.
type virtualText struct {
	module    string
	arguments string // with their brackets, as written; "" when none
}

func parseCreateVirtual(text string) (virtualText, error) {
	tokens, err := tokenize(text)
	if err != nil {
		return virtualText{}, err
	}
	using := -1
	for i, t := range tokens {
		if t.is("USING") {
			using = i
			break
		}
	}
	if using < 0 || using+1 >= len(tokens) {
		return virtualText{}, errShape
	}
	out := virtualText{module: tokens[using+1].name()}
	if using+2 < len(tokens) {
		_, close, err := bracketed(text, tokens, using+2)
		if err != nil || close != len(tokens)-1 {
			return virtualText{}, errShape
		}
		if close > using+3 {
			out.arguments = span(text, tokens[using+3:close]) // inside the brackets
		}
	}
	return out, nil
}

// afterWord returns the index after the first bare word, or -1.
func afterWord(tokens []token, word string) int {
	for i, t := range tokens {
		if t.is(word) {
			return i + 1
		}
	}
	return -1
}

// indexOfPunct returns the index of the first punctuation token text at or
// after from, or -1.
func indexOfPunct(tokens []token, text string, from int) int {
	if from < 0 {
		return -1
	}
	for i := from; i < len(tokens); i++ {
		if tokens[i].kind == tokenPunct && tokens[i].text == text {
			return i
		}
	}
	return -1
}
