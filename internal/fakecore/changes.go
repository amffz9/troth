// What the demo's server remembers of changes, so that a row that was changed
// shows its new values: an UPDATE that names one row by its key, with plain
// values. A change made in a transaction counts once it is committed, and for
// its own session before that; a rollback forgets it. Everything else is
// still made up (answers.go).

package fakecore

import (
	"strings"
	"sync"

	"troth/internal/change"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// remembered holds, for each connection, the values that were set by key.
var remembered sync.Map // *fakeConnection → *keptChanges

type keptChanges struct {
	mu      sync.Mutex
	rows    map[string]map[string]m.QueryValue // row → column, in lower case → value
	columns map[string][]change.Column         // columns added to a table (structure.go), not read yet
}

func keptFor(conn *fakeConnection) *keptChanges {
	kept, _ := remembered.LoadOrStore(conn, &keptChanges{rows: map[string]map[string]m.QueryValue{}, columns: map[string][]change.Column{}})
	return kept.(*keptChanges)
}

// sessionChanges are a session's changes that are not committed yet.
type sessionChanges struct {
	kept    *keptChanges
	mu      sync.Mutex
	open    bool
	pending map[string]map[string]m.QueryValue
	columns map[string][]change.Column
}

func newSessionChanges(conn *fakeConnection) *sessionChanges {
	return &sessionChanges{kept: keptFor(conn), pending: map[string]map[string]m.QueryValue{}, columns: map[string][]change.Column{}}
}

// heard follows the session's own transactions: Begin, Commit and Rollback.
func (s *sessionChanges) heard(text string) {
	s.mu.Lock()
	pending, columns := s.pending, s.columns
	switch text {
	case "begin":
		s.open = true
	case "commit", "rollback":
		s.open, s.pending, s.columns = false, map[string]map[string]m.QueryValue{}, map[string][]change.Column{}
	}
	s.mu.Unlock()
	if text == "commit" {
		s.kept.merge(pending)
		s.kept.addColumns(columns)
	}
}

// addColumn remembers a column added to a table.
func (s *sessionChanges) addColumn(table string, column change.Column) {
	s.mu.Lock()
	open := s.open
	if open {
		s.columns[table] = append(s.columns[table], column)
	}
	s.mu.Unlock()
	if !open {
		s.kept.addColumns(map[string][]change.Column{table: {column}})
	}
}

func (k *keptChanges) addColumns(columns map[string][]change.Column) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for table, added := range columns {
		k.columns[table] = append(k.columns[table], added...)
	}
}

// takeColumns returns the columns added to a table since it was last read.
func (k *keptChanges) takeColumns(table string) []change.Column {
	k.mu.Lock()
	defer k.mu.Unlock()
	columns := k.columns[table]
	delete(k.columns, table)
	return columns
}

func (k *keptChanges) merge(changes map[string]map[string]m.QueryValue) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for row, values := range changes {
		if k.rows[row] == nil {
			k.rows[row] = map[string]m.QueryValue{}
		}
		for column, value := range values {
			k.rows[row][column] = value
		}
	}
}

// set remembers the values of an UPDATE of one row.
func (s *sessionChanges) set(row string, values map[string]m.QueryValue) {
	s.mu.Lock()
	open := s.open
	if open {
		if s.pending[row] == nil {
			s.pending[row] = map[string]m.QueryValue{}
		}
		for column, value := range values {
			s.pending[row][column] = value
		}
	}
	s.mu.Unlock()
	if !open {
		s.kept.merge(map[string]map[string]m.QueryValue{row: values})
	}
}

// valuesOf returns what was set in a row, as this session sees it.
func (s *sessionChanges) valuesOf(row string) map[string]m.QueryValue {
	seen := map[string]m.QueryValue{}
	s.kept.mu.Lock()
	for column, value := range s.kept.rows[row] {
		seen[column] = value
	}
	s.kept.mu.Unlock()
	s.mu.Lock()
	for column, value := range s.pending[row] {
		seen[column] = value
	}
	s.mu.Unlock()
	return seen
}

// rowKey names a row by its table and the values of its key.
func rowKey(table string, key []string, values map[string]m.QueryValue) (string, bool) {
	parts := []string{strings.ToLower(table)}
	for _, column := range key {
		value, ok := values[strings.ToLower(column)]
		if !ok || value == nil {
			return "", false
		}
		parts = append(parts, *value)
	}
	return strings.Join(parts, "\x00"), true
}

// pairs reads name = value, name = value from tokens joined by a word or a
// sign: AND in WHERE, a comma in SET. Values are plain literals. It returns
// false for anything else.
func pairs(tokens []sqltext.Token, joint func(sqltext.Token) bool) (map[string]m.QueryValue, bool) {
	found := map[string]m.QueryValue{}
	for len(tokens) > 0 {
		at := 0
		for at+2 < len(tokens) && tokens[at+1].IsOp(".") {
			at += 2 // a column with its table in front
		}
		if at+2 >= len(tokens) || !tokens[at].IsName() || !tokens[at+1].IsOp("=") {
			return nil, false
		}
		value, ok := literalOf(tokens[at+2])
		if !ok {
			return nil, false
		}
		found[strings.ToLower(tokens[at].Name)] = value
		tokens = tokens[at+3:]
		if len(tokens) > 0 {
			if !joint(tokens[0]) {
				return nil, false
			}
			tokens = tokens[1:]
		}
	}
	return found, len(found) > 0
}

func literalOf(token sqltext.Token) (m.QueryValue, bool) {
	switch {
	case token.Kind == sqltext.Number:
		return textPtr(token.Text), true
	case token.Kind == sqltext.String:
		return textPtr(token.Name), true
	case token.Is("NULL"):
		return nil, true
	}
	return nil, false
}

// clause returns the tokens from after a keyword to the next of some others,
// without a closing semicolon.
func clause(statement sqltext.Statement, from string, until ...string) []sqltext.Token {
	tokens := sqltext.Code(statement.Tokens)
	start := -1
	for i, token := range tokens {
		switch {
		case start < 0 && token.Is(from):
			start = i + 1
		case start >= 0 && token.Is(until...):
			return tokens[start:i]
		}
	}
	if start < 0 {
		return nil
	}
	if last := len(tokens) - 1; last >= start && tokens[last].IsOp(";") {
		return tokens[start:last]
	}
	return tokens[start:]
}

func isAnd(token sqltext.Token) bool   { return token.Is("AND") }
func isComma(token sqltext.Token) bool { return token.IsOp(",") }
