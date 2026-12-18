package sqltext

import (
	"strconv"
	"strings"
)

// Batch is what is sent to the server at once: the text between two lines that
// say GO. GO is not SQL; the server does not know it.
type Batch struct {
	Text       string
	Start, End int // byte positions in the whole text
	Line       int // line of the whole text where the batch begins, from 1
	Times      int // GO 3 sends the batch three times
	Statements []Statement

	dialect *Dialect
}

// Dialect is the dialect the batch was read in.
func (b Batch) Dialect() *Dialect { return b.dialect.or() }

// Statement is one statement. Positions are those of the whole text.
type Statement struct {
	Tokens     []Token // without comments
	Start, End int
	First      string // its first word in capitals, or "" if it begins with something else

	dialect *Dialect
}

// Dialect is the dialect the statement was read in.
func (s Statement) Dialect() *Dialect { return s.dialect.or() }

// Has reports whether one of these keywords stands anywhere in the statement.
func (s Statement) Has(words ...string) bool { return s.Find(words...) >= 0 }

// Find returns the index of the first of these keywords, or -1.
func (s Statement) Find(words ...string) int {
	for i, token := range s.Tokens {
		if token.Is(words...) {
			return i
		}
	}
	return -1
}

// Batches splits a T-SQL text at GO and each batch into statements.
func Batches(text string) []Batch { return TSQL.Batches(text) }

// Batches splits a text into batches, and each batch into statements.
// Batches without any statement, such as a comment alone, are left out. Only
// T-SQL has more than one batch: elsewhere the whole text is sent at once.
func (d *Dialect) Batches(text string) []Batch {
	d = d.or()
	var batches []Batch
	tokens := d.Tokens(text)
	start, from := 0, 0
	add := func(to, end, times int) {
		var statements []Statement
		if d == TSQL {
			statements = split(Code(tokens[from:to]))
		} else {
			statements = d.splitAtSemicolons(text, tokens[from:to])
		}
		for i := range statements {
			statements[i].dialect = d
		}
		if len(statements) > 0 {
			batches = append(batches, Batch{Text: text[start:end], Start: start, End: end,
				Line: 1 + strings.Count(text[:start], "\n"), Times: times, Statements: statements, dialect: d})
		}
	}
	for i := 0; d.lex.goBatches && i < len(tokens); i++ {
		times, last, ok := separator(text, tokens, i)
		if !ok {
			continue
		}
		add(i, tokens[i].Start, times)
		start, from, i = tokens[last].End, last+1, last
	}
	add(len(tokens), len(text), 1)
	return batches
}

// separator reports a GO that stands alone on its line, with the number of times
// the batch before it runs and the index of its last token.
func separator(text string, tokens []Token, i int) (times, last int, ok bool) {
	if !tokens[i].Is("GO") || !startsLine(text, tokens[i].Start) {
		return 0, 0, false
	}
	times, last = 1, i
	if next := i + 1; next < len(tokens) && tokens[next].Kind == Number && sameLine(text, tokens[i].End, tokens[next].Start) {
		count, err := strconv.Atoi(tokens[next].Text)
		if err != nil {
			return 0, 0, false
		}
		times, last = count, next
	}
	if next := last + 1; next < len(tokens) && sameLine(text, tokens[last].End, tokens[next].Start) && tokens[next].Kind != Comment {
		return 0, 0, false
	}
	return times, last, true
}

func startsLine(text string, at int) bool {
	line := strings.LastIndexByte(text[:at], '\n') + 1
	return strings.TrimSpace(text[line:at]) == ""
}

func sameLine(text string, from, to int) bool { return !strings.Contains(text[from:to], "\n") }

// Statements returns the statements of all batches of a T-SQL text.
func Statements(text string) []Statement { return TSQL.Statements(text) }

// split finds statements at semicolons, and where a word begins a new one
// without any, as T-SQL allows.
func split(tokens []Token) []Statement {
	var statements []Statement
	var current *openStatement
	finish := func() {
		if current != nil {
			statements = append(statements, current.Statement)
			current = nil
		}
	}
	for _, token := range tokens {
		if token.IsOp(";") {
			if current != nil {
				current.End = token.End
			}
			finish()
			continue
		}
		if current != nil && current.endsBefore(token) {
			finish()
		}
		if current == nil {
			current = begin(token)
		}
		current.add(token)
	}
	finish()
	return statements
}

// openStatement is a statement whose end has not been found yet.
type openStatement struct {
	Statement
	depth  int  // open brackets
	cases  int  // open CASE ... END
	inMain bool // past the part that comes before the statement proper, such as WITH x AS (...)
}

func begin(token Token) *openStatement {
	statement := &openStatement{Statement: Statement{Start: token.Start}}
	if token.Kind == Word {
		statement.First = strings.ToUpper(token.Text)
	}
	switch statement.First {
	case "WITH", "INSERT", "IF", "WHILE", "CREATE", "ALTER":
	default:
		statement.inMain = true
	}
	return statement
}

func (s *openStatement) add(token Token) {
	switch {
	case token.IsOp("("):
		s.depth++
	case token.IsOp(")"):
		s.depth = max(0, s.depth-1)
	case token.Is("CASE"):
		s.cases++
	case token.Is("END"):
		s.cases = max(0, s.cases-1)
	case s.depth == 0 && len(s.Tokens) > 0 && token.Is("SELECT", "UPDATE", "DELETE", "INSERT", "MERGE", "EXEC", "EXECUTE"):
		s.inMain = true
	}
	s.Tokens = append(s.Tokens, token)
	s.End = token.End
}

// endsBefore reports whether this token begins another statement.
func (s *openStatement) endsBefore(token Token) bool {
	if s.isBlockWord(token) {
		return true
	}
	if s.depth > 0 || token.Kind != Word || !starters[strings.ToUpper(token.Text)] {
		return false
	}
	previous := s.Tokens[len(s.Tokens)-1]
	switch {
	case s.definesCode() || previous.IsOp("."):
		return false
	case token.Is("ELSE", "END"):
		return s.cases == 0
	case token.Is("IF"):
		return !s.dropsIfExists()
	case token.Is(controls...):
		return !previous.Is("WITH") // ALTER DATABASE ... WITH ROLLBACK IMMEDIATE
	case s.First == "CREATE" || s.First == "ALTER":
		partOfAlter := s.First == "ALTER" && token.Is("SET", "ALTER", "DROP") || previous.Is("OR") // CREATE OR ALTER
		return !partOfAlter && !token.Is("WITH") && !previous.Is("FOR", "AFTER", "ON", "ADD", "WITH") && !previous.IsOp(",")
	case token.Is("SET") && (s.First == "UPDATE" || s.Has("UPDATE")):
		return false // UPDATE t SET ..., also after WITH and in MERGE
	case token.Is("WITH"):
		// A table hint or an option. A query that begins with WITH needs a
		// semicolon before it.
		return false
	case token.Is("FETCH"):
		return !previous.Is("ROW", "ROWS") // OFFSET 5 ROWS FETCH NEXT ...
	case s.First == "SET" && previous.Is("ON"):
		return true
	case (s.First == "GRANT" || s.First == "DENY" || s.First == "REVOKE") && s.Has("TO", "FROM"):
		return !previous.Is("WITH") // WITH GRANT OPTION
	case previous.Is("UNION", "ALL", "EXCEPT", "INTERSECT", "AS", "ON", "THEN", "FOR", "BEGIN", "ELSE", "GRANT", "DENY", "REVOKE", "DEFAULT"):
		return previous.Is("BEGIN", "ELSE") || (previous.Is("ALL") && !s.afterSet())
	case previous.IsOp(","):
		return false
	case s.First == "MERGE":
		return !token.Is("INSERT", "UPDATE", "DELETE")
	case s.First == "GRANT" || s.First == "DENY" || s.First == "REVOKE":
		return false
	case !s.inMain:
		return !token.Is("SELECT", "INSERT", "UPDATE", "DELETE", "MERGE", "EXEC", "EXECUTE")
	}
	return true
}

// isBlockWord reports that the statement is complete as it is, whatever comes
// next: ELSE, BEGIN, END, BEGIN TRY and so on.
func (s *openStatement) isBlockWord(next Token) bool {
	switch {
	case s.First == "ELSE":
		return true
	case s.First != "BEGIN" && s.First != "END":
		return false
	case len(s.Tokens) == 1:
		return !next.Is("TRAN", "TRANSACTION", "DISTRIBUTED", "TRY", "CATCH", "DIALOG", "CONVERSATION")
	}
	return s.Tokens[1].Is("TRY", "CATCH")
}

// controls are reserved words that always begin a statement. Whether one is
// seen decides whether a change is taken to be in a transaction.
var controls = []string{"BEGIN", "COMMIT", "ROLLBACK", "SAVE", "WHILE", "GOTO", "RETURN", "BREAK", "CONTINUE"}

// definesCode reports CREATE or ALTER of something whose body is statements.
// All of a batch after it belongs to it.
func (s *openStatement) definesCode() bool {
	kind := 1
	if len(s.Tokens) > 3 && s.Tokens[1].Is("OR") {
		kind = 3 // CREATE OR ALTER
	}
	return (s.First == "CREATE" || s.First == "ALTER") && kind < len(s.Tokens) &&
		s.Tokens[kind].Is("PROC", "PROCEDURE", "FUNCTION", "TRIGGER", "VIEW")
}

// dropsIfExists reports DROP TABLE, and the like, before the name: an IF there
// belongs to it.
func (s *openStatement) dropsIfExists() bool {
	previous := s.Tokens[len(s.Tokens)-1]
	switch s.First {
	case "DROP":
		return len(s.Tokens) == 2 || (len(s.Tokens) == 3 && strings.EqualFold(previous.Text, "POLICY"))
	case "ALTER":
		return previous.Is("DROP", "COLUMN", "CONSTRAINT")
	}
	return false
}

// afterSet reports UNION ALL, as opposed to SELECT ALL.
func (s *openStatement) afterSet() bool {
	return len(s.Tokens) > 1 && s.Tokens[len(s.Tokens)-2].Is("UNION")
}
