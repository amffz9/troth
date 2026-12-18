package postgres

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

// Where an error stands in the batch. PostgreSQL gives the place of an error
// in one of three ways: a position, counted in characters from 1 in the whole
// text that was sent (syntax errors, unknown names); a context line of the
// PL/pgSQL function it happened in; or nothing (division by zero, a broken
// constraint). In the last case the server has finished one statement for
// every CommandComplete before the error, so the error belongs to the next
// statement of the batch, and its line is where that statement starts.

// placeOf returns the line of the batch, from 1, or the line of a function
// with its name. 0 means unknown. A notice without a position or context is
// left without a line: it may come from anywhere.
func placeOf(batch string, said *pgconn.PgError, completed int, isError bool) (line int, procedure string) {
	if function, functionLine, ok := plpgsqlContext(said.Where); ok {
		return functionLine, function
	}
	if said.Position > 0 {
		return lineAtCharacter(batch, int(said.Position)), ""
	}
	if !isError {
		return 0, ""
	}
	starts := statementStarts(batch)
	if completed < len(starts) {
		return 1 + strings.Count(batch[:starts[completed]], "\n"), ""
	}
	return 0, ""
}

// lineAtCharacter is the line of the character at position (from 1).
func lineAtCharacter(text string, position int) int {
	line, seen := 1, 0
	for _, r := range text {
		seen++
		if seen >= position {
			break
		}
		if r == '\n' {
			line++
		}
	}
	return line
}

// plpgsqlWhere is the context line PL/pgSQL writes for its functions, for
// example "PL/pgSQL function add_one(integer) line 3 at RAISE"; a DO block is
// "inline_code_block". The first line is the innermost call.
var plpgsqlWhere = regexp.MustCompile(`^PL/pgSQL function (.+) line (\d+) at `)

func plpgsqlContext(where string) (function string, line int, ok bool) {
	first, _, _ := strings.Cut(where, "\n")
	match := plpgsqlWhere.FindStringSubmatch(first)
	if match == nil {
		return "", 0, false
	}
	line, err := strconv.Atoi(match[2])
	if err != nil {
		return "", 0, false
	}
	return match[1], line, true
}

// statementStarts returns the byte offset of the first token of every
// statement in the batch, the way the server divides it: at semicolons
// outside quotes, dollar quotes and comments. A statement of nothing but
// space and comments is no statement; the server skips it. A function body
// written with BEGIN ATOMIC, whose semicolons are not quoted, is divided where
// the server would not; this only moves the line given for an error without a
// position.
func statementStarts(batch string) []int {
	var starts []int
	start := -1 // the first token of the statement being read
	markToken := func(at int) {
		if start < 0 {
			start = at
		}
	}
	for i := 0; i < len(batch); {
		c := batch[i]
		switch {
		case c == ';':
			if start >= 0 {
				starts = append(starts, start)
			}
			start = -1
			i++
		case c == '-' && strings.HasPrefix(batch[i:], "--"):
			end := strings.IndexByte(batch[i:], '\n')
			if end < 0 {
				return finish(starts, start)
			}
			i += end + 1
		case c == '/' && strings.HasPrefix(batch[i:], "/*"):
			i = skipBlockComment(batch, i)
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == '\'':
			markToken(i)
			escapes := i > 0 && (batch[i-1] == 'E' || batch[i-1] == 'e') && (i < 2 || !isIdentifierByte(batch[i-2]))
			i = skipString(batch, i, escapes)
		case c == '"':
			markToken(i)
			i = skipQuoted(batch, i, '"')
		case c == '$':
			markToken(i)
			i = skipDollar(batch, i)
		default:
			markToken(i)
			if isIdentifierByte(c) {
				// An identifier may hold $ (a$b), which then starts no dollar quote.
				for i < len(batch) && (isIdentifierByte(batch[i]) || batch[i] == '$') {
					i++
				}
				continue
			}
			_, size := utf8.DecodeRuneInString(batch[i:])
			i += size
		}
	}
	return finish(starts, start)
}

func finish(starts []int, start int) []int {
	if start >= 0 {
		starts = append(starts, start)
	}
	return starts
}

func isIdentifierByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

// skipBlockComment returns the offset after the comment at i; PostgreSQL's
// block comments nest.
func skipBlockComment(text string, i int) int {
	depth := 0
	for i < len(text) {
		switch {
		case strings.HasPrefix(text[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(text[i:], "*/"):
			depth--
			i += 2
			if depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return i
}

// skipString returns the offset after the string literal at i. A quote is
// escaped by doubling it, and in a string written with E before it also by a backslash.
func skipString(text string, i int, backslashEscapes bool) int {
	for i++; i < len(text); i++ {
		switch {
		case backslashEscapes && text[i] == '\\':
			i++
		case text[i] == '\'' && i+1 < len(text) && text[i+1] == '\'':
			i++
		case text[i] == '\'':
			return i + 1
		}
	}
	return i
}

func skipQuoted(text string, i int, quote byte) int {
	for i++; i < len(text); i++ {
		if text[i] == quote {
			if i+1 < len(text) && text[i+1] == quote {
				i++
				continue
			}
			return i + 1
		}
	}
	return i
}

// skipDollar returns the offset after the dollar-quoted string at i, or after
// the $ when it starts none (a parameter such as $1).
func skipDollar(text string, i int) int {
	end := i + 1
	for end < len(text) && text[end] != '$' {
		c := text[end]
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80 || end > i+1 && c >= '0' && c <= '9') {
			return i + 1
		}
		end++
	}
	if end >= len(text) {
		return i + 1
	}
	tag := text[i : end+1]
	closing := strings.Index(text[end+1:], tag)
	if closing < 0 {
		return len(text)
	}
	return end + 1 + closing + len(tag)
}
