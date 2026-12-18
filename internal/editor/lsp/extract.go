package lsp

import (
	"path"
	"regexp"
	"strings"

	"troth/internal/editor/phpsql"
)

// language is how a document is read.
type language int

const (
	langNone language = iota
	langSQL           // the whole text is SQL
	langPHP           // SQL is found in strings
)

func languageOf(doc *document) language {
	switch strings.ToLower(doc.lang) {
	case "sql", "tsql", "mssql":
		return langSQL
	case "php":
		return langPHP
	}
	switch strings.ToLower(path.Ext(doc.uri)) {
	case ".sql":
		return langSQL
	case ".php", ".phtml", ".inc":
		return langPHP
	}
	return langNone
}

// Confidence of the SQL at the cursor, after design/editor-plugins.md "PHP
// extraction".
type confidence int

const (
	silent    confidence = iota // prose, a lone fragment: stay silent
	statement                   // an unmarked SELECT ... FROM or UPDATE ... SET: proven names only
	builder                     // a configured builder fragment: names from its chain only
	marked                      // a SQL file, a marker, a configured SQL argument: full suggestions
)

func (c confidence) String() string {
	switch c {
	case statement:
		return "statement"
	case builder:
		return "builder"
	case marked:
		return "marked"
	}
	return "silent"
}

// extraction is the SQL around the cursor and how far it can be trusted.
type extraction struct {
	sql  string // the SQL completion reads; for a builder, with the chain's tables around the fragment
	at   int    // the cursor, in bytes of sql
	conf confidence
	// For PHP: the fragment, and where its SQL starts in sql.
	frag   *phpsql.Fragment
	prefix int
	// dynamic is set when a hole may stand for a name or a clause, or a
	// builder chain may be missing a table: bare column names are then
	// withheld, since they may belong to what is not known.
	dynamic bool
	reason  string // why it is silent, or what is uncertain
}

// extract finds the SQL at a byte offset of the document.
func extract(doc *document, off int, builders []phpsql.Builder) extraction {
	switch languageOf(doc) {
	case langSQL:
		return extraction{sql: doc.text, at: off, conf: marked}
	case langPHP:
		return extractPHP(doc.text, off, builders)
	}
	return extraction{reason: "Troth reads SQL files and SQL in PHP strings only."}
}

func extractPHP(src string, off int, builders []phpsql.Builder) extraction {
	if len(builders) > 0 {
		if ctx, ok := phpsql.BuilderAt(src, off, builders); ok {
			return fromBuilder(ctx, off)
		}
	}
	frag, ok := phpsql.At(src, off)
	if !ok {
		return extraction{reason: "The cursor is not in a string."}
	}
	at, ok := frag.ToSQL(off)
	if !ok {
		return extraction{reason: "The cursor is inside an escape sequence or a dynamic value."}
	}
	ex := extraction{sql: frag.SQL, at: at, frag: &frag, dynamic: hasDynamicName(frag)}
	switch {
	case isMarked(src, frag):
		ex.conf = marked
	case phpsql.Classify(frag.SQL) == phpsql.Statement:
		ex.conf = statement
	default:
		ex.reason = "This string does not read as a whole SQL statement, so Troth stays silent. Mark it as SQL to get suggestions."
	}
	return ex
}

// hasDynamicName reports a hole that may be a name or a clause.
func hasDynamicName(f phpsql.Fragment) bool {
	for _, h := range f.Holes {
		if h.Kind != phpsql.HoleValue {
			return true
		}
	}
	return false
}

// fromBuilder puts a builder fragment into a statement with the tables its
// chain names, so that aliases resolve. Nothing else is assumed: a chain
// without a table gives no columns.
func fromBuilder(ctx phpsql.BuilderContext, off int) extraction {
	frag := ctx.Fragment
	at, ok := frag.ToSQL(off)
	if !ok {
		return extraction{reason: "The cursor is inside an escape sequence or a dynamic value."}
	}
	var prefix, suffix string
	tables := tableList(ctx.Tables)
	switch ctx.Kind {
	case phpsql.BuilderRaw:
		return extraction{sql: frag.SQL, at: at, conf: marked, frag: &frag, dynamic: hasDynamicName(frag)}
	case phpsql.BuilderTable:
		prefix = "SELECT * FROM "
	case phpsql.BuilderColumns:
		prefix = "SELECT "
		if tables != "" {
			suffix = " FROM " + tables
		}
	case phpsql.BuilderCondition:
		if tables == "" {
			return extraction{reason: "The builder chain names no table, so there is nothing to suggest."}
		}
		prefix = "SELECT * FROM " + tables + " WHERE "
	}
	return extraction{sql: prefix + frag.SQL + suffix, at: len(prefix) + at, conf: builder, frag: &frag, prefix: len(prefix),
		dynamic: hasDynamicName(frag) || !ctx.Complete}
}

func tableList(tables []phpsql.Table) string {
	var parts []string
	for _, t := range tables {
		var name []string
		for _, p := range t.Name {
			name = append(name, bracket(p))
		}
		s := strings.Join(name, ".")
		if t.Alias != "" {
			s += " AS " + bracket(t.Alias)
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ", ")
}

func bracket(name string) string { return "[" + strings.ReplaceAll(name, "]", "]]") + "]" }

// Markers that make a PHP string SQL, as PhpStorm writes them: a heredoc or
// nowdoc labelled SQL, /** @lang SQL */ or /* sql */ right before the string,
// or // language=SQL on the line above it.
var (
	heredocMarker = regexp.MustCompile(`(?i)<<<[ \t]*["']?sql["']?[ \t]*$`)
	commentMarker = regexp.MustCompile(`(?i)/\*\*?\s*(@lang(uage)?\s*=?\s*sql|sql)\s*\*/\s*$`)
	lineMarker    = regexp.MustCompile(`(?i)^\s*(//|#)\s*language\s*=\s*sql\s*$`)
)

func isMarked(src string, f phpsql.Fragment) bool {
	if len(f.Pieces) == 0 {
		return false
	}
	for _, p := range f.Pieces {
		if p.Form == phpsql.Heredoc || p.Form == phpsql.Nowdoc {
			if heredocMarker.MatchString(previousLine(src, p.SrcFrom)) {
				return true
			}
		}
	}
	first := f.Pieces[0]
	open := first.SrcFrom
	switch first.Form {
	case phpsql.Single, phpsql.Double:
		open-- // the quote
	case phpsql.Heredoc, phpsql.Nowdoc:
		open = startOfLine(src, first.SrcFrom)
		open = startOfLine(src, max(open-1, 0))
		if i := strings.LastIndex(src[open:first.SrcFrom], "<<<"); i >= 0 {
			open += i
		}
	}
	if open < 0 || open > len(src) {
		return false
	}
	line := startOfLine(src, open)
	if commentMarker.MatchString(src[line:open]) {
		return true
	}
	return line > 0 && lineMarker.MatchString(previousLine(src, line))
}

func startOfLine(src string, at int) int {
	at = min(at, len(src))
	return strings.LastIndexByte(src[:at], '\n') + 1
}

// previousLine is the line before the one that holds at, without its end.
func previousLine(src string, at int) string {
	start := startOfLine(src, at)
	if start == 0 {
		return ""
	}
	prev := startOfLine(src, start-1)
	return strings.TrimRight(src[prev:start-1], "\r")
}
