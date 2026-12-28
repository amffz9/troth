package query

import (
	"strings"
	"time"
	"unicode/utf8"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// What is kept of one run. Beyond it the window says that more exists.
const (
	maxResults     = 200
	maxHeldBytes   = 64 << 20
	maxValueLength = 64 << 10 // bytes; a longer value is cut and marked
)

// result is one result with the rows that are kept. Engine.mu guards it.
type result struct {
	columns        []m.QueryColumn
	rows           [][]m.QueryValue
	cut            []api.CutValue
	more           bool
	database       string
	mayBeElsewhere bool
	origin         *origin // nil when the rows are not proven to be a table's
	noSource       string  // why not
	changes        int     // of held rows, since the run
	dialect        Dialect // of the engine that gave it
}

// receiver takes in the answer to one batch.
type receiver struct {
	engine *Engine
	tab    *tab
	run    *run
	batch  sqltext.Batch // as the user wrote it, for places in the text
	// sent is the batch as it is sent, with @ names for :id and ?, and
	// parameters are its values.
	sent       sqltext.Batch
	parameters []m.QueryParameter
	chosen     chosenText
	database   string // where the session is
	// searchPath is where the session looked up bare names when the batch
	// began (m.QueryPlace.SearchPath); nil when that is not known.
	searchPath []string
	enough     func() // ends the batch early; nil when the rest of it matters
	target     Target

	current *result // the result whose rows arrive
	told    time.Time
	// For tracing results to their tables (source.go).
	results   int // given by the batch so far
	errorSeen bool
	held      map[m.DatabaseID]Held

	// For what the batch changed of structure (structure.go): whether it was
	// sent, and the line of its first error, -1 if that has no place in it.
	reached    bool
	errorLine  int
	errorStart int
}

var _ m.QueryReceiver = (*receiver)(nil)

// tellWindowEvery keeps a fast result from flooding the window with events.
const tellWindowEvery = 200 * time.Millisecond

func (r *receiver) tell() {
	if now := time.Now(); now.Sub(r.told) >= tellWindowEvery {
		r.told = now
		r.engine.changed(r.tab)
	}
}

func (r *receiver) Columns(columns []m.QueryColumn) {
	r.end()
	traced, why := r.trace(columns)
	r.engine.mu.Lock()
	if len(r.run.results) == maxResults {
		r.run.add(api.RunMessage{Text: "There were more results. Only the first 200 are kept."})
	}
	hidden := false
	for _, statement := range r.sent.Statements {
		hidden = hidden || statement.RunsHiddenCode()
	}
	r.current = &result{columns: columns, database: r.database, mayBeElsewhere: hidden, origin: traced, noSource: why, dialect: r.target.dialect()}
	if len(r.run.results) < maxResults {
		r.run.results = append(r.run.results, r.current)
	} else {
		r.current.more = true // its rows are not kept
	}
	r.engine.mu.Unlock()
	r.tell()
}

// trace finds the table that a result shows the rows of. The caller does not
// hold e.mu.
func (r *receiver) trace(columns []m.QueryColumn) (*origin, string) {
	index := r.results
	r.results++
	if r.errorSeen {
		return nil, "An error came before this result, so Troth cannot tell which statement gave it."
	}
	statement, why := statementOf(r.sent, index)
	if why != "" {
		return nil, why
	}
	if r.held == nil {
		r.held = r.engine.host.Held(r.target.Ref.Profile)
	}
	isFirst := statement.Tokens[0].Start == r.sent.Statements[0].Tokens[0].Start
	return sourceOf(statement, columns, where{target: r.target, held: r.held, database: r.database, searchPath: r.searchPath, isFirstInBatch: isFirst})
}

func (r *receiver) Row(values []m.QueryValue) (more bool) {
	r.engine.mu.Lock()
	kept := r.keep(values)
	r.engine.mu.Unlock()
	if !kept && r.enough != nil {
		r.enough()
	}
	r.tell()
	return kept
}

// keep adds a row to the current result, or notes that more rows exist.
func (r *receiver) keep(values []m.QueryValue) bool {
	into := r.current
	if into.more || len(into.rows) >= r.run.limit || r.run.held >= maxHeldBytes {
		into.more = true
		return false
	}
	for column, value := range values {
		if value == nil {
			continue
		}
		if len(*value) > maxValueLength {
			into.cut = append(into.cut, api.CutValue{Row: len(into.rows), Column: column, Length: utf8.RuneCountInString(*value)})
			short := strings.ToValidUTF8((*value)[:maxValueLength], "")
			values[column] = &short
		}
		r.run.held += len(*values[column])
	}
	into.rows = append(into.rows, values)
	return true
}

// end closes the result whose rows arrived, if any.
func (r *receiver) end() {
	if r.current == nil {
		return
	}
	r.engine.mu.Lock()
	defer r.engine.mu.Unlock()
	text := counted(len(r.current.rows), "row", "rows")
	if r.current.more {
		text = "The first " + text + ". More exist"
	}
	if r.current.database != r.tab.homeName() {
		text += ", from " + r.current.database
	}
	r.run.add(api.RunMessage{Text: text + "."})
	r.current = nil
}

// homeName is the name of the tab's own database.
func (t *tab) homeName() string {
	if t.session == nil {
		return ""
	}
	return t.session.target.Ref.Name
}

func (r *receiver) Affected(rows int64) {
	r.end()
	r.engine.mu.Lock()
	defer r.engine.mu.Unlock()
	text := counted(int(rows), "row affected", "rows affected")
	if r.tab.transaction != nil && r.sent.MayChange() {
		r.tab.transaction.rows += rows
		text += ", not kept before you commit"
	}
	r.run.add(api.RunMessage{Text: text + "."})
}

func (r *receiver) Database(name string) {
	r.end()
	r.database = name
	r.engine.say(r.run, "Changed to database %s.", name)
}

func (r *receiver) Message(message m.QueryMessage) {
	r.end()
	r.errorSeen = r.errorSeen || message.Error
	if message.Error && r.errorLine == 0 {
		r.errorStart = message.StatementStart
		r.errorLine = -1
		if message.Line > 0 && message.Procedure == "" {
			r.errorLine = message.Line
		}
	}
	said := api.RunMessage{Text: message.Text, Error: message.Error}
	if message.Procedure != "" {
		said.Text += " (in " + message.Procedure + ")"
	}
	if message.State != "" && !strings.Contains(said.Text, message.State) {
		said.Text += " (SQLSTATE " + message.State + ")"
	}
	if message.Error && r.target.dialect().NotInTransaction(message) {
		said.Text += " Choose “Keep each change at once” to run this statement."
	}
	if message.Line > 0 && message.Procedure == "" {
		start, end := placeInBatch(r.batch, message)
		said = r.chosen.locate(said, start, end)
	}
	r.engine.mu.Lock()
	r.run.failed = r.run.failed || message.Error
	r.run.add(said)
	r.engine.mu.Unlock()
	r.tell()
}

// placeInBatch finds what a message of the server is about: the name it quotes,
// if that stands on its line or later in the same statement, else the line.
// The result is in bytes of the chosen text.
func placeInBatch(batch sqltext.Batch, message m.QueryMessage) (start, end int) {
	lineStart := 0
	for range message.Line - 1 {
		next := strings.IndexByte(batch.Text[lineStart:], '\n')
		if next < 0 {
			break
		}
		lineStart += next + 1
	}
	lineEnd := len(batch.Text)
	if next := strings.IndexByte(batch.Text[lineStart:], '\n'); next >= 0 {
		lineEnd = lineStart + next
	}
	lineStart, lineEnd = lineStart+batch.Start, lineEnd+batch.Start

	quoted := lastPart(quotedName(message.Text))
	for _, statement := range batch.Statements {
		if quoted == "" || statement.End <= lineStart {
			continue
		}
		for _, token := range statement.Tokens {
			if token.Start >= lineStart && strings.EqualFold(token.Name, quoted) {
				return token.Start, token.End
			}
		}
		break // only the statement that the line belongs to
	}
	line := batch.Text[lineStart-batch.Start : lineEnd-batch.Start]
	indent := len(line) - len(strings.TrimLeft(line, " \t"))
	return lineStart + indent, lineStart + len(strings.TrimRight(line, " \t\r"))
}

// quotedName returns what stands between the first pair of quotes: the name in
// "Invalid column name 'x'.".
func quotedName(text string) string {
	_, after, found := strings.Cut(text, "'")
	if !found {
		return ""
	}
	name, _, _ := strings.Cut(after, "'")
	return name
}

func lastPart(name string) string { return name[strings.LastIndexByte(name, '.')+1:] }
