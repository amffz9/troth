package fake

import (
	"context"

	m "troth/internal/model"
	"troth/internal/query/madeup"
	"troth/internal/sqltext"
)

// OpenQuery opens a session for a query tab. Every SELECT returns one row with
// the name of the database; every change reports one row.
func (c *conn) OpenQuery(ctx context.Context, ref m.DatabaseRef, _ m.QueryOptions) (m.QuerySession, error) {
	select {
	case <-c.dead:
		return nil, &m.Error{Kind: m.ErrInterrupted, Message: "connection lost"}
	default:
	}
	c.s.lock()
	c.s.calls = append(c.s.calls, "query")
	c.s.unlock()
	stamp := func(name string) (m.Stamp, bool) {
		c.s.lock()
		database := c.s.dbByName(name)
		c.s.unlock()
		if database == nil {
			return m.Stamp{}, false
		}
		return c.stamp(database), true
	}
	if _, ok := stamp(ref.Name); !ok {
		return nil, &m.Error{Kind: m.ErrNotReady, Message: "cannot open database " + ref.Name}
	}
	session := &madeup.Session{Stamp: stamp, Reply: answerQuery, Before: func(ctx context.Context, text string) error {
		select {
		case <-c.dead:
			return &m.Error{Kind: m.ErrInterrupted, Message: "connection lost"}
		default:
		}
		c.s.lock()
		c.s.calls = append(c.s.calls, "query: "+text)
		c.s.unlock()
		return nil
	}}
	return session.Open(ref.Name), nil
}

func answerQuery(database string, statement sqltext.Statement, _ string, receive m.QueryReceiver) *m.QueryMessage {
	if statement.First == "SELECT" {
		receive.Columns([]m.QueryColumn{{Name: "Database", Type: "nvarchar(128)"}})
		receive.Row([]m.QueryValue{&database})
		return nil
	}
	receive.Affected(1)
	return nil
}
