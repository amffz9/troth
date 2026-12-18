package sqltext

import "strings"

// splitAtSemicolons finds the statements of a PostgreSQL, MySQL or SQLite
// text. These engines need a semicolon between two statements, so a statement
// ends there and nowhere else. Bodies with semicolons of their own stay whole:
// SQLite's CREATE TRIGGER ... BEGIN ... END and PostgreSQL's BEGIN ATOMIC ...
// END. In MySQL, as in its client and the adapter, a DELIMITER line sets what
// ends a statement instead, and is itself no statement.
func (d *Dialect) splitAtSemicolons(text string, tokens []Token) []Statement {
	var statements []Statement
	var current *Statement
	depth, cases := 0, 0 // open bodies, and CASE ... END inside them
	delimiter := ";"
	finish := func(end int) {
		if current != nil {
			if end > current.End {
				current.End = end
			}
			statements = append(statements, *current)
		}
		current, depth, cases = nil, 0, 0
	}
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		if token.Kind == Comment {
			continue
		}
		if d == MySQL && current == nil && token.Is("DELIMITER") && startsLine(text, token.Start) {
			lineEnd := strings.IndexByte(text[token.End:], '\n')
			if lineEnd < 0 {
				lineEnd = len(text)
			} else {
				lineEnd += token.End
			}
			if fields := strings.Fields(text[token.End:lineEnd]); len(fields) > 0 {
				delimiter = fields[0]
			}
			for i+1 < len(tokens) && tokens[i+1].Start < lineEnd {
				i++
			}
			continue
		}
		if depth == 0 && endsAt(text, token, delimiter) {
			end := token.Start + len(delimiter)
			for i+1 < len(tokens) && tokens[i+1].Start < end { // a delimiter of several signs
				i++
			}
			finish(end)
			continue
		}
		if current == nil {
			current = &Statement{Start: token.Start}
			if token.Kind == Word {
				current.First = strings.ToUpper(token.Text)
			}
		}
		switch {
		case token.Is("CASE") && depth > 0:
			cases++
		case token.Is("END") && depth > 0 && cases > 0:
			cases--
		case token.Is("END") && depth > 0:
			depth--
		case token.Is("BEGIN") && d.opensBody(*current):
			depth++
		}
		current.Tokens = append(current.Tokens, token)
		current.End = token.End
	}
	finish(0)
	return statements
}

// endsAt reports a delimiter that begins at the token.
func endsAt(text string, token Token, delimiter string) bool {
	if delimiter == ";" {
		return token.IsOp(";")
	}
	return token.Kind != String && token.Kind != Quoted && strings.HasPrefix(text[token.Start:], delimiter)
}

// opensBody reports a BEGIN that opens a body whose statements end in
// semicolons of their own.
func (d *Dialect) opensBody(statement Statement) bool {
	if statement.First != "CREATE" {
		return false
	}
	switch d {
	case SQLite:
		return statement.Has("TRIGGER")
	case PostgreSQL:
		// BEGIN ATOMIC: the next token is not known yet, so any BEGIN of a
		// function or procedure counts; there is no other.
		return statement.Has("FUNCTION", "PROCEDURE")
	}
	return false
}
