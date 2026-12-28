package hostsql

import "strings"

// Confidence says how sure we are that a string is SQL.
type Confidence int

const (
	None      Confidence = iota // ordinary text: stay silent
	Statement                   // looks like a statement of its own
	Marked                      // the caller knows: a marker, a configured argument, an SQL file
)

func (c Confidence) String() string {
	switch c {
	case Statement:
		return "statement"
	case Marked:
		return "marked"
	}
	return "none"
}

// Classify judges a string that nobody has marked as SQL. A wrong positive
// puts a popup in ordinary text, so only whole statements count: SELECT with
// FROM, UPDATE with SET, INSERT INTO, DELETE FROM, WITH name AS (. Prose such
// as "Select an option" and fragments such as "WHERE x = 1" are None.
// A first keyword written in title case ("Select") is read as prose unless the
// rest has clearly SQL punctuation.
func Classify(sql string) Confidence {
	toks := significant(sqlScan(sql))
	if len(toks) == 0 || toks[0].kind != sqWord {
		return None
	}
	ok := false
	switch strings.ToUpper(toks[0].text) {
	case "SELECT":
		ok = selectShape(toks)
	case "UPDATE":
		ok = updateShape(toks)
	case "INSERT":
		ok = insertShape(toks)
	case "DELETE":
		ok = deleteShape(toks)
	case "WITH":
		ok = withShape(toks)
	}
	if ok {
		return Statement
	}
	return None
}

func isTitle(t sqlTok) bool {
	return t.text != strings.ToUpper(t.text) && t.text != strings.ToLower(t.text)
}

func isUpper(t sqlTok) bool { return t.text == strings.ToUpper(t.text) }

func isOp(t sqlTok, s string) bool { return t.kind == sqOp && t.text == s }

func isName(t sqlTok) bool { return t.kind == sqQuoted || (t.kind == sqWord) }

// dotted reads name.name.name from i and returns the position after it, or i.
func dotted(toks []sqlTok, i int) int {
	if i >= len(toks) || !isName(toks[i]) {
		return i
	}
	i++
	for i+1 < len(toks) && isOp(toks[i], ".") && isName(toks[i+1]) {
		i += 2
	}
	return i
}

func selectShape(toks []sqlTok) bool {
	from := -1
	for i, depth := 1, 0; i < len(toks); i++ {
		switch {
		case isOp(toks[i], "("):
			depth++
		case isOp(toks[i], ")"):
			depth--
		case depth == 0 && toks[i].is("FROM"):
			from = i
		}
		if from >= 0 {
			break
		}
	}
	if from < 2 {
		return false
	}
	list := toks[1:from]
	if list[0].is("DISTINCT", "ALL") {
		list = list[1:]
	}
	if len(list) > 1 && list[0].is("TOP") {
		list = list[1:]
		if isOp(list[0], "(") {
			for len(list) > 0 && !isOp(list[0], ")") {
				list = list[1:]
			}
		}
		if len(list) > 0 {
			list = list[1:]
		}
	}
	if len(list) == 0 {
		return false
	}
	punct := false
	for _, item := range splitTop(list) {
		if len(item) == 0 {
			return false
		}
		sqlish := len(item) == 1
		for _, t := range item {
			if t.kind != sqWord || t.is("AS") {
				sqlish = true
			}
			if t.kind == sqOp {
				punct = true
			}
		}
		if !sqlish {
			return false // "an option": plain words side by side
		}
	}
	if isTitle(toks[0]) && !punct {
		return false
	}
	return from+1 == len(toks) || isName(toks[from+1]) || isOp(toks[from+1], "(")
}

// splitTop cuts a token list at commas outside brackets.
func splitTop(toks []sqlTok) [][]sqlTok {
	var items [][]sqlTok
	depth, from := 0, 0
	for i, t := range toks {
		switch {
		case isOp(t, "("):
			depth++
		case isOp(t, ")"):
			depth--
		case depth == 0 && isOp(t, ","):
			items = append(items, toks[from:i])
			from = i + 1
		}
	}
	return append(items, toks[from:])
}

func updateShape(toks []sqlTok) bool {
	i := dotted(toks, 1)
	if i == 1 {
		return false
	}
	if i < len(toks) && isName(toks[i]) && !toks[i].is("SET") { // an alias
		i++
	}
	if i >= len(toks) || !toks[i].is("SET") {
		return false
	}
	i++
	if i == len(toks) {
		return !isTitle(toks[0])
	}
	j := dotted(toks, i)
	return j > i && j < len(toks) && isOp(toks[j], "=")
}

func insertShape(toks []sqlTok) bool {
	if len(toks) < 2 || !toks[1].is("INTO") {
		return false
	}
	i := dotted(toks, 2)
	if i == len(toks) {
		return isUpper(toks[0]) && isUpper(toks[1]) // INSERT INTO or INSERT INTO t, still being typed
	}
	if i == 2 {
		return false
	}
	return isOp(toks[i], "(") || toks[i].is("VALUES", "SELECT", "DEFAULT", "EXEC", "EXECUTE")
}

func deleteShape(toks []sqlTok) bool {
	if len(toks) < 2 || !toks[1].is("FROM") {
		return false
	}
	i := dotted(toks, 2)
	if i == len(toks) {
		return isUpper(toks[0]) && isUpper(toks[1])
	}
	if i == 2 {
		return false
	}
	if toks[i].is("WHERE", "OUTPUT") || isOp(toks[i], ";") {
		return true
	}
	// an alias must lead to WHERE
	return isName(toks[i]) && i+1 < len(toks) && toks[i+1].is("WHERE")
}

func withShape(toks []sqlTok) bool {
	i := 1
	if i < len(toks) && toks[i].is("RECURSIVE") {
		i++
	}
	if i >= len(toks) || !isName(toks[i]) {
		return false
	}
	i++
	if i < len(toks) && isOp(toks[i], "(") { // a column list
		for i < len(toks) && !isOp(toks[i], ")") {
			i++
		}
		i++
	}
	return i+1 < len(toks) && toks[i].is("AS") && isOp(toks[i+1], "(")
}
