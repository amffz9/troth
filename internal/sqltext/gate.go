package sqltext

import (
	"fmt"
	"slices"
	"strings"
)

// The gate looks at a text before it is sent. On a read-only database it lets only
// statements pass that read. It names what it knows to be harmless and refuses
// the rest, because a list of harmful statements is never complete.
//
// It is not a guarantee. A function or a view can do more than its name says,
// and only a login that cannot write prevents that. The program says so where
// it asks for permission.

// Finding is a reason not to send a text, with the place it concerns.
type Finding struct {
	Start, End int // byte positions in the text
	Message    string
}

func at(token Token, format string, args ...any) Finding {
	return Finding{Start: token.Start, End: token.End, Message: fmt.Sprintf(format, args...)}
}

// readingStarts are the first words of statements that only read, or that
// change nothing but the session they run in.
var readingStarts = setOf(`SELECT WITH DECLARE SET PRINT USE IF ELSE BEGIN END WHILE BREAK CONTINUE RETURN`)

// neverOnLive stand only in statements that change something, run code the text
// does not show, or reach another server. All but two are reserved words, so a
// column or table can have such a name only in quotes.
var neverOnLive = setOf(`INSERT UPDATE DELETE MERGE TRUNCATE CREATE ALTER DROP INTO EXEC EXECUTE GRANT REVOKE DENY BACKUP
	RESTORE DBCC KILL SHUTDOWN RECONFIGURE CHECKPOINT BULK OPENROWSET OPENQUERY OPENDATASOURCE WRITETEXT UPDATETEXT READTEXT
	COMMIT ROLLBACK SAVE TRAN TRANSACTION SETUSER REVERT DISTRIBUTED WAITFOR`)

// locksOthersOut are the table hints that make a reading statement hold up
// other people's work.
var locksOthersOut = setOf(`TABLOCKX XLOCK UPDLOCK HOLDLOCK SERIALIZABLE REPEATABLEREAD TABLOCK PAGLOCK`)

// harmlessSettings are what SET may change on live, besides variables.
var harmlessSettings = setOf(`NOCOUNT STATISTICS DATEFORMAT DATEFIRST LANGUAGE ARITHABORT ANSI_NULLS ANSI_WARNINGS ANSI_PADDING
	CONCAT_NULL_YIELDS_NULL TEXTSIZE SHOWPLAN_ALL SHOWPLAN_TEXT SHOWPLAN_XML NOEXEC PARSEONLY FMTONLY ROWCOUNT XACT_ABORT`)

// OnlyReads returns what in a T-SQL text is not certain to only read.
func OnlyReads(text string) []Finding { return TSQL.OnlyReads(text) }

// OnlyReads returns what in a text is not certain to only read.
func (d *Dialect) OnlyReads(text string) []Finding {
	d = d.or()
	var findings []Finding
	for _, token := range d.Tokens(text) {
		switch {
		case token.Kind == Unknown && strings.HasPrefix(token.Text, "/*"):
			findings = append(findings, at(token, "MySQL runs what stands in this comment, and Troth does not read inside it. Write it as a statement of its own."))
		case token.Kind == Unknown:
			findings = append(findings, at(token, "This text has a character here that the server may read in its own way. Remove it, or put it in quotes."))
		case token.Open:
			findings = append(findings, at(token, "This has no end, so it is not certain what the server would run."))
		case d.backslashUnsure(token):
			findings = append(findings, at(token, "The server reads a backslash in this string one way or the other by its settings, so it is not certain where the string ends. Write it without a backslash."))
		}
	}
	for _, statement := range d.Statements(text) {
		if finding, refused := d.gate(statement); refused {
			findings = append(findings, finding)
		}
	}
	return findings
}

// notReading returns the first reason why a statement is not sent to live.
func notReading(statement Statement) (Finding, bool) {
	first := statement.Tokens[0]
	for i, token := range statement.Tokens {
		word := ""
		if token.Kind == Word {
			word = strings.ToUpper(token.Text)
		}
		switch {
		case word == "":
		case neverOnLive[word] && !isMemberName(statement.Tokens, i):
			return at(token, "%s is not sent to a read-only database. Troth sends only statements that read.", word), true
		case locksOthersOut[word] && standsInBrackets(statement.Tokens, i):
			return at(token, "The hint %s can hold up other people's work, so it is not sent to a read-only database.", word), true
		case movesSequence(statement.Tokens, i):
			return at(token, "NEXT VALUE FOR moves a sequence on, so it is not sent to a read-only database."), true
		}
	}
	if !readingStarts[statement.First] {
		return at(first, "%s is not among the statements that Troth knows to only read, so it is not sent to a read-only database.", first.Text), true
	}
	if statement.First == "SET" {
		return badSetting(statement)
	}
	// A statement can begin like one that reads and still change something:
	// END CONVERSATION, or IF ... DISABLE TRIGGER, where no word of its own
	// begins the second statement.
	if statement.MayChange() {
		return at(first, "This statement can change something on the server, so it is not sent to a read-only database."), true
	}
	return Finding{}, false
}

// isMemberName reports a word after a dot. There even a keyword can be a name
// that was typed without its quotes; the server refuses that by itself.
func isMemberName(tokens []Token, i int) bool { return i > 0 && tokens[i-1].IsOp(".") }

func standsInBrackets(tokens []Token, i int) bool {
	depth := 0
	for _, token := range tokens[:i] {
		if token.IsOp("(") {
			depth++
		}
		if token.IsOp(")") {
			depth--
		}
	}
	return depth > 0
}

// badSetting refuses a SET that does more than change how this session reads.
func badSetting(statement Statement) (Finding, bool) {
	if len(statement.Tokens) < 2 {
		return Finding{}, false
	}
	setting := statement.Tokens[1]
	if setting.Kind == Variable || harmlessSettings[strings.ToUpper(setting.Text)] {
		return Finding{}, false
	}
	return at(setting, "SET %s is not sent to a read-only database.", setting.Text), true
}

// changing are the keywords of statements that change data or structure. EXEC is
// one of them because a procedure can.
var changing = []string{"INSERT", "UPDATE", "DELETE", "MERGE", "TRUNCATE", "CREATE", "ALTER", "DROP", "INTO", "EXEC", "EXECUTE",
	"GRANT", "REVOKE", "DENY", "BULK", "WRITETEXT", "UPDATETEXT", "TRIGGER"}

// MayChange reports a statement that changes data or structure, or may.
func (s Statement) MayChange() bool {
	if d := s.Dialect(); d != TSQL {
		return d.mayChange(s)
	}
	switch {
	case s.First == "FETCH", s.First == "THROW": // FETCH ... INTO fills variables
		return false
	case len(s.Tokens) == 2 && s.Tokens[1].IsOp(":"): // the place that a GOTO names
		return false
	case s.Is("BEGIN", "END", "WAITFOR", "IF", "WHILE") && s.Has("CONVERSATION", "DIALOG", "RECEIVE", "SEND"):
		return true // the messages of Service Broker are data too
	}
	return s.Has(changing...) || !starters[s.First] // a procedure can be called without EXEC
}

// Is reports whether the statement begins with one of these words.
func (s Statement) Is(words ...string) bool { return slices.Contains(words, s.First) }

// MovesSequence reports NEXT VALUE FOR. No rollback takes that back.
func (s Statement) MovesSequence() bool {
	for i := range s.Tokens {
		if movesSequence(s.Tokens, i) {
			return true
		}
	}
	return false
}

func movesSequence(tokens []Token, i int) bool {
	return i+2 < len(tokens) && strings.EqualFold(tokens[i].Text, "NEXT") && strings.EqualFold(tokens[i+1].Text, "VALUE") && tokens[i+2].Is("FOR")
}

// MayChange reports a batch with a statement that changes something, or may.
func (b Batch) MayChange() bool { return slices.ContainsFunc(b.Statements, Statement.MayChange) }

// RunsHiddenCode reports a statement whose effect the text does not show.
func (s Statement) RunsHiddenCode() bool {
	if d := s.Dialect(); d != TSQL {
		return s.Has("CALL", "DO", "EXECUTE", "EXEC", "HANDLER") || !d.starts[s.First]
	}
	return s.Has("EXEC", "EXECUTE") || !starters[s.First]
}

// DatabaseName is a place in a text that names a database.
type DatabaseName struct {
	Name  string
	Token Token
	Use   bool // in a USE, which moves the session there
	// Server is set when the name has four parts and so leads to another server.
	Server bool
}

// DatabaseNames returns every place in a T-SQL text that names a database.
func DatabaseNames(text string) []DatabaseName { return TSQL.DatabaseNames(text) }

// DatabaseNames returns every place in a text that names a database: USE, and
// names of three parts where a table, a function or a procedure is named. A
// column written as schema.table.column also has three parts; it is left out
// when the statement reads that table. In MySQL, which has no schemas, a
// database is the first of two parts of a table's name, or of three of a
// column's. Engines that cannot name another database have none.
func (d *Dialect) DatabaseNames(text string) []DatabaseName {
	d = d.or()
	if !d.CrossDatabase {
		return nil
	}
	if d == MySQL {
		return mysqlDatabaseNames(text)
	}
	var names []DatabaseName
	for _, statement := range d.Statements(text) {
		chains := chainsOf(statement.Tokens)
		if statement.First == "USE" && len(statement.Tokens) > 1 {
			names = append(names, DatabaseName{Name: statement.Tokens[1].Name, Token: statement.Tokens[1], Use: true})
			continue
		}
		read := map[string]bool{} // schema.table of every table the statement names
		for _, chain := range chains {
			if chain.position == namesObject {
				read[chain.tail(0, 2)] = true
			}
		}
		aliases := aliasesIn(statement.Tokens, chains)
		for _, chain := range chains {
			count := len(chain.parts)
			isColumn := chain.position == namesValue && read[chain.tail(count-1, 2)]
			isMethod := chain.position == namesValue && aliases[strings.ToLower(chain.parts[0])] // o.Place.STArea()
			if count < 3 || isColumn || isMethod {
				continue
			}
			server := count > 3 && !(chain.position == namesValue && count == 4 && read[chain.tail(3, 2)])
			names = append(names, DatabaseName{Name: chain.parts[0], Token: chain.first, Server: server && chain.position == namesObject})
		}
	}
	return names
}

type chainPosition int

const (
	namesValue  chainPosition = iota // in an expression: a column, or a function
	namesObject                      // after FROM, JOIN, INTO, UPDATE and so on
)

// nameChain is a name of several parts, such as Audit.dbo.Accounts. A part left
// out, as in Audit..Accounts, is empty.
type nameChain struct {
	parts    []string
	first    Token
	last     int // index of its last token in the statement
	position chainPosition
}

// aliasesIn returns the names, in lower case, that a statement gives to the
// tables and queries it reads.
func aliasesIn(tokens []Token, chains []nameChain) map[string]bool {
	aliases := map[string]bool{}
	after := func(i int) {
		if i < len(tokens) && tokens[i].Is("AS") {
			i++
		}
		if i < len(tokens) && tokens[i].IsName() && !nextIsDot(tokens, i) {
			aliases[strings.ToLower(tokens[i].Name)] = true
		}
	}
	for _, chain := range chains {
		if chain.position == namesObject {
			after(chain.last + 1)
		}
	}
	for i, token := range tokens {
		if token.IsOp(")") {
			after(i + 1)
		}
	}
	return aliases
}

// tail joins count parts that end at part end (0 means the last one), in lower
// case: for dbo.Orders.Id, tail(2, 2) is dbo.orders.
func (c nameChain) tail(end, count int) string {
	if end == 0 {
		end = len(c.parts)
	}
	return strings.ToLower(strings.Join(c.parts[max(0, end-count):end], "\x00"))
}

// chainsOf finds the names of several parts in a statement.
func chainsOf(tokens []Token) []nameChain {
	var chains []nameChain
	listOfTables := false // after FROM, until the next clause: a comma is followed by a table
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		switch {
		case token.Is("FROM"):
			listOfTables = true
		case token.Is("WHERE", "GROUP", "ORDER", "HAVING", "SELECT", "SET", "ON", "UNION", "VALUES"):
			listOfTables = false
		}
		startsName := token.Kind == Quoted || (token.Kind == Word && (!token.IsKeyword() || nextIsDot(tokens, i)))
		if !startsName || (i > 0 && tokens[i-1].IsOp(".")) {
			continue
		}
		chain := nameChain{parts: []string{token.Name}, first: token}
		if i > 0 {
			before := tokens[i-1]
			if before.Is("FROM", "JOIN", "INTO", "UPDATE", "TABLE", "MERGE", "USING", "EXEC", "EXECUTE", "APPLY", "DELETE", "INSERT", "VIEW", "PROC", "PROCEDURE", "FUNCTION", "SYNONYM", "FOR", "REFERENCES") ||
				(before.IsOp(",") && listOfTables) || (before.IsOp("=") && i > 1 && tokens[i-2].Kind == Variable) {
				chain.position = namesObject
			}
		} else {
			chain.position = namesObject // a procedure called without EXEC
		}
		for nextIsDot(tokens, i) {
			i++
			if i+1 < len(tokens) && (tokens[i+1].Kind == Word || tokens[i+1].Kind == Quoted) {
				i++
				chain.parts = append(chain.parts, tokens[i].Name)
			} else {
				chain.parts = append(chain.parts, "")
			}
		}
		chain.last = i
		chains = append(chains, chain)
	}
	return chains
}

func nextIsDot(tokens []Token, i int) bool { return i+1 < len(tokens) && tokens[i+1].IsOp(".") }

// backslashUnsure reports a quoted token with a backslash whose end depends
// on the server's settings: in MySQL on NO_BACKSLASH_ESCAPES (and a "..."
// on ANSI_QUOTES), in PostgreSQL a '...' on standard_conforming_strings.
// PostgreSQL's E'...' and dollar quotes are read alike by every setting.
func (d *Dialect) backslashUnsure(token Token) bool {
	if !strings.Contains(token.Text, `\`) {
		return false
	}
	switch d {
	case MySQL:
		return token.Kind == String || token.Kind == Quoted && strings.HasPrefix(token.Text, `"`)
	case PostgreSQL:
		return token.Kind == String && strings.HasPrefix(token.Text, "'")
	}
	return false
}
