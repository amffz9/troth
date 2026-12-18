package mysql

import (
	"strings"
	"unicode"
)

// A query tab's text is cut into statements here and each is sent on its
// own, as the mysql client does: the server then answers each with its own
// row count and warnings, and a statement that fails stops the rest
// (query_run.go). The rules are the server's lexical ones:
//
//   - a statement ends at the delimiter, ";" unless a DELIMITER line has set
//     another, outside quotes and comments; a DELIMITER line is the client's
//     and is not sent. A procedure whose body holds ";" needs one, as in the
//     mysql client:
//
//     DELIMITER //
//     CREATE PROCEDURE p() BEGIN SELECT 1; SELECT 2; END //
//     DELIMITER ;
//
//   - '...' and "..." are strings in which a doubled quote stands for itself
//     and, unless the session's sql_mode has NO_BACKSLASH_ESCAPES, a
//     backslash escapes the next character; `...` is a name in which a
//     doubled backtick stands for itself. With ANSI_QUOTES "..." is a name,
//     which this cut treats as a string: the two differ only when a name
//     holds a backslash before its closing quote.
//   - # and "-- " (two dashes then a space, a control character or the end)
//     run to the end of the line; /* ... */ is a comment. /*! ... */ and
//     /*+ ... */ hold SQL for the server; they are kept and sent.
//
// A text that holds only comments is not a statement and is not sent.

// statementCut is the next statement of a text.
type statementCut struct {
	text      string // as written, without the delimiter
	line      int    // line of its first character, from 1
	next      int    // where the text after it starts
	delimiter string // the delimiter in force after it
}

// nextStatement finds the statement that starts at or after from. found is
// false at the end of the text.
func nextStatement(text string, from int, delimiter string, backslashEscapes bool) (statementCut, bool) {
	position := from
	for {
		position = skipSpace(text, position)
		if position >= len(text) {
			return statementCut{next: len(text), delimiter: delimiter}, false
		}
		// DELIMITER x, alone at the start of a statement.
		if word, rest := firstWordAt(text, position); strings.EqualFold(word, "DELIMITER") && rest < len(text) && (text[rest] == ' ' || text[rest] == '\t') {
			end := strings.IndexByte(text[rest:], '\n')
			if end < 0 {
				end = len(text)
			} else {
				end += rest
			}
			if fields := strings.Fields(text[rest:end]); len(fields) > 0 {
				delimiter = fields[0]
			}
			position = end
			continue
		}
		break
	}
	start := position
	end := scanToDelimiter(text, start, delimiter, backslashEscapes)
	cut := statementCut{text: strings.TrimRightFunc(text[start:end], unicode.IsSpace), line: 1 + strings.Count(text[:start], "\n"), delimiter: delimiter}
	cut.next = end
	if end < len(text) {
		cut.next = end + len(delimiter)
	}
	if onlyComments(cut.text) {
		cut.text = ""
	}
	return cut, true
}

// scanToDelimiter returns where the statement starting at start ends: at
// the delimiter, or at the end of the text.
func scanToDelimiter(text string, start int, delimiter string, backslashEscapes bool) int {
	for i := start; i < len(text); {
		if strings.HasPrefix(text[i:], delimiter) {
			return i
		}
		i = skipToken(text, i, backslashEscapes)
	}
	return len(text)
}

// skipToken returns the position after the quoted part or comment that
// starts at i, or i+1.
func skipToken(text string, i int, backslashEscapes bool) int {
	switch ch := text[i]; {
	case ch == '\'' || ch == '"':
		return skipQuoted(text, i, ch, backslashEscapes)
	case ch == '`':
		return skipQuoted(text, i, ch, false)
	case ch == '#':
		return skipLine(text, i)
	case ch == '-' && strings.HasPrefix(text[i:], "--") && (i+2 == len(text) || text[i+2] <= ' '):
		return skipLine(text, i)
	case ch == '/' && strings.HasPrefix(text[i:], "/*"):
		if end := strings.Index(text[i+2:], "*/"); end >= 0 {
			return i + 2 + end + 2
		}
		return len(text)
	}
	return i + 1
}

func skipQuoted(text string, i int, quote byte, backslashEscapes bool) int {
	for j := i + 1; j < len(text); j++ {
		switch text[j] {
		case '\\':
			if backslashEscapes {
				j++
			}
		case quote:
			if j+1 < len(text) && text[j+1] == quote {
				j++
				continue
			}
			return j + 1
		}
	}
	return len(text)
}

func skipLine(text string, i int) int {
	if end := strings.IndexByte(text[i:], '\n'); end >= 0 {
		return i + end + 1
	}
	return len(text)
}

func skipSpace(text string, i int) int {
	for i < len(text) && (text[i] == ' ' || text[i] == '\t' || text[i] == '\r' || text[i] == '\n' || text[i] == '\f' || text[i] == '\v') {
		i++
	}
	return i
}

// firstWordAt returns the letters at i and where they end.
func firstWordAt(text string, i int) (string, int) {
	end := i
	for end < len(text) && (text[end] >= 'a' && text[end] <= 'z' || text[end] >= 'A' && text[end] <= 'Z' || text[end] == '_') {
		end++
	}
	return text[i:end], end
}

// onlyComments reports a text with nothing but space and comments that the
// server ignores.
func onlyComments(text string) bool {
	for i := 0; i < len(text); {
		i = skipSpace(text, i)
		if i >= len(text) {
			return true
		}
		switch {
		case text[i] == '#',
			strings.HasPrefix(text[i:], "--") && (i+2 == len(text) || text[i+2] <= ' '):
			i = skipLine(text, i)
		case strings.HasPrefix(text[i:], "/*!"), strings.HasPrefix(text[i:], "/*+"):
			return false
		case strings.HasPrefix(text[i:], "/*"):
			i = skipToken(text, i, false)
		default:
			return false
		}
	}
	return true
}

// keywords returns the first words of a statement in upper case, after its
// comments, up to n of them.
func keywords(text string, n int) []string {
	var words []string
	for i := 0; i < len(text) && len(words) < n; {
		i = skipSpace(text, i)
		if i >= len(text) {
			break
		}
		switch {
		case text[i] == '#',
			strings.HasPrefix(text[i:], "--") && (i+2 == len(text) || text[i+2] <= ' '):
			i = skipLine(text, i)
			continue
		case strings.HasPrefix(text[i:], "/*") && !strings.HasPrefix(text[i:], "/*!"):
			i = skipToken(text, i, false)
			continue
		case strings.HasPrefix(text[i:], "/*!"):
			i += 3
			for i < len(text) && text[i] >= '0' && text[i] <= '9' {
				i++
			}
			continue
		}
		word, end := firstWordAt(text, i)
		if word == "" {
			break
		}
		words = append(words, strings.ToUpper(word))
		i = end
	}
	return words
}

// readsDiagnostics reports a statement that reads what the statement before
// it left: its warnings, its row count or its found rows. SHOW WARNINGS is
// not sent between the two, since it would replace them.
func readsDiagnostics(text string) bool {
	upper := strings.ToUpper(text)
	for _, word := range []string{"ROW_COUNT", "FOUND_ROWS", "WARNING_COUNT", "ERROR_COUNT", "DIAGNOSTICS"} {
		if strings.Contains(upper, word) {
			return true
		}
	}
	words := keywords(text, 2)
	return len(words) == 2 && words[0] == "SHOW" && (words[1] == "WARNINGS" || words[1] == "ERRORS" || words[1] == "COUNT")
}

// movesDatabase reports a statement after which the session's database may
// have changed: USE, or dropping a database (the session is then in none).
func movesDatabase(text string) bool {
	words := keywords(text, 2)
	switch {
	case len(words) >= 1 && words[0] == "USE":
		return true
	case len(words) == 2 && words[0] == "DROP" && (words[1] == "DATABASE" || words[1] == "SCHEMA"):
		return true
	}
	return false
}
