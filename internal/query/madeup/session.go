// Package madeup is a query session without a server. It follows USE, BEGIN,
// COMMIT, ROLLBACK and WAITFOR itself and leaves every other statement to a
// function. The demo and the tests of the query engine use it.
package madeup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	m "troth/internal/model"
	"troth/internal/sqltext"
)

// Answer plays the server for one statement. It returns the server's error, or
// nil. text is the statement as written.
type Answer func(database string, statement sqltext.Statement, text string, receive m.QueryReceiver) *m.QueryMessage

// Session implements model.QuerySession and model.ParameterRunner.
type Session struct {
	// Stamp identifies a database by name; false means that there is none.
	Stamp func(database string) (m.Stamp, bool)
	Reply Answer
	// May is what the login may do besides reading.
	May []string
	// Before is called before anything is sent, with the text: the user's
	// batch, or one of the words place, rights, begin, commit, rollback and
	// use. An error is returned in place of the answer. May be nil.
	Before func(ctx context.Context, text string) error
	// Fails, if set, may refuse any statement, also those the session
	// answers itself, with an error of the server.
	Fails func(text string) *m.QueryMessage
	// Wrote, if set, makes the session one that can be asked whether its
	// open transaction has written (m.WriteAsker), and is the answer.
	Wrote func() bool
	// SearchPath, if set, gives the session's place its search path
	// (m.QueryPlace.SearchPath), as a PostgreSQL session reports it.
	SearchPath func() []string

	mu       sync.Mutex
	database string
	open     int // BEGIN TRANSACTION without an end
	saved    int // open when SAVE TRANSACTION was last sent
	closed   bool
	done     chan struct{}
	identity int // the last value given to an identity column
}

// Open begins a session in a database.
func (s *Session) Open(database string) *Session {
	s.database, s.done = database, make(chan struct{})
	return s
}

func lost() error { return &m.Error{Kind: m.ErrInterrupted, Message: "the session has ended"} }

// send stands for the way to the server.
func (s *Session) send(ctx context.Context, text string) error {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return lost()
	}
	if s.Before != nil {
		if err := s.Before(ctx, text); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (s *Session) Place(ctx context.Context) (m.QueryPlace, error) {
	if err := s.send(ctx, "place"); err != nil {
		return m.QueryPlace{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	stamp, _ := s.Stamp(s.database)
	place := m.QueryPlace{Stamp: stamp, Transactions: s.open}
	if s.SearchPath != nil {
		place.SearchPath = s.SearchPath()
	}
	return place, nil
}

func (s *Session) Rights(ctx context.Context) ([]string, error) {
	return s.May, s.send(ctx, "rights")
}

func (s *Session) SetDatabase(ctx context.Context, name string) error {
	if err := s.send(ctx, "use"); err != nil {
		return err
	}
	if _, ok := s.Stamp(name); !ok {
		return &m.Error{Kind: m.ErrOther, Message: fmt.Sprintf("Database '%s' does not exist.", name)}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.database = name
	return nil
}

func (s *Session) Begin(ctx context.Context) error {
	return s.transact(ctx, "begin", func() { s.open++ })
}
func (s *Session) Commit(ctx context.Context) error {
	return s.transact(ctx, "commit", func() { s.open = 0 })
}
func (s *Session) Rollback(ctx context.Context) error {
	return s.transact(ctx, "rollback", func() { s.open = 0 })
}

// WroteInTransaction implements m.WriteAsker. Nothing was written unless
// Wrote says so.
func (s *Session) WroteInTransaction(ctx context.Context) (bool, error) {
	if err := s.send(ctx, "wrote?"); err != nil {
		return false, err
	}
	return s.Wrote != nil && s.Wrote(), nil
}

func (s *Session) transact(ctx context.Context, text string, change func()) error {
	if err := s.send(ctx, text); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
	return nil
}

func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.done)
	}
	return nil
}

// Run answers statement by statement. Like SQL Server, it goes on after an
// error only if the statement could be read at all; here it always stops.
// Parameters are written into the text as literals, so that Reply sees the
// values.
func (s *Session) Run(ctx context.Context, batch string, receive m.QueryReceiver) error {
	return s.RunWith(ctx, m.QueryBatch{Text: batch}, receive)
}

// RunWith is Run with parameters.
func (s *Session) RunWith(ctx context.Context, sent m.QueryBatch, receive m.QueryReceiver) error {
	if err := s.send(ctx, sent.Text); err != nil {
		return err
	}
	batch := withValues(sent)
	counting := &counter{QueryReceiver: receive}
	catching := false // in a CATCH block, which runs only after an error, and here an error ends the run
	for _, statement := range sqltext.Statements(batch) {
		if statement.First == "BEGIN" && statement.Has("CATCH") || catching {
			catching = !(statement.First == "END" && statement.Has("CATCH"))
			continue
		}
		problem, err := s.one(ctx, statement, batch[statement.Start:statement.End], counting)
		if err != nil {
			return err
		}
		if problem != nil {
			problem.Error = true
			if problem.Line == 0 {
				problem.Line = 1 + strings.Count(batch[:statement.Start], "\n")
			}
			receive.Message(*problem)
			return nil
		}
	}
	return nil
}

func (s *Session) one(ctx context.Context, statement sqltext.Statement, text string, receive *counter) (*m.QueryMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if isCount(statement) {
		receive.tell(s.identity)
		return nil, nil
	}
	receive.last = 0
	if s.Fails != nil {
		if refused := s.Fails(text); refused != nil {
			return refused, nil
		}
	}
	switch statement.First {
	case "USE":
		name := statement.Tokens[len(statement.Tokens)-1].Name
		if _, ok := s.Stamp(name); !ok {
			return &m.QueryMessage{Number: 911, Text: fmt.Sprintf("Database '%s' does not exist.", name)}, nil
		}
		s.database = name
		receive.Database(name)
	case "BEGIN":
		// SQLite's BEGIN IMMEDIATE and PostgreSQL's BEGIN; also begin one.
		if statement.Has("TRAN", "TRANSACTION", "IMMEDIATE", "DEFERRED", "EXCLUSIVE") || len(statement.Tokens) == 1 {
			s.open++
		}
	case "END", "PRINT":
	case "SAVE":
		s.saved = s.open
	case "ROLLBACK", "COMMIT":
		if statement.First == "ROLLBACK" && len(statement.Tokens) > 2 && statement.Tokens[2].IsName() {
			if s.saved == 0 || s.saved > s.open {
				return &m.QueryMessage{Number: 3931, Text: "Cannot roll back " + statement.Tokens[2].Name + ". No transaction or savepoint of that name was found."}, nil
			}
			return nil, nil // back to the savepoint: the transaction stays open
		}
		if s.open == 0 {
			return &m.QueryMessage{Number: 3902, Text: "The " + statement.First + " TRANSACTION request has no corresponding BEGIN TRANSACTION."}, nil
		}
		s.open--
		if statement.First == "ROLLBACK" {
			s.open = 0
		}
	case "WAITFOR":
		return nil, s.wait(ctx, statement)
	default:
		if statement.First == "INSERT" {
			s.identity = max(s.identity, firstIdentity) + 1
		}
		return s.Reply(s.database, statement, text, receive), nil
	}
	return nil, nil
}

// firstIdentity is below the first value that a made-up INSERT gets for an
// identity column.
const firstIdentity = 5000

// wait does WAITFOR DELAY 'hh:mm:ss'. The caller holds s.mu, which is let go
// while waiting.
func (s *Session) wait(ctx context.Context, statement sqltext.Statement) error {
	length := time.Second
	if clock, err := time.Parse("15:04:05", statement.Tokens[len(statement.Tokens)-1].Name); err == nil {
		length = clock.Sub(clock.Truncate(24 * time.Hour))
	}
	s.mu.Unlock()
	defer s.mu.Lock()
	select {
	case <-time.After(length):
		return nil
	case <-s.done:
		return lost()
	case <-ctx.Done():
		return &m.Error{Kind: m.ErrDeadline, Message: errors.Join(ctx.Err()).Error()}
	}
}
