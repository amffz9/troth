package model

import "context"

// The query side: SQL that the user writes. It is kept apart from the catalog
// side. A query never runs on a session that reads structure, and structure is
// never read on a session that runs queries.

// QueryOpener opens a session of its own for one query tab. Conn includes it.
type QueryOpener interface {
	OpenQuery(ctx context.Context, db DatabaseRef, options QueryOptions) (QuerySession, error)
}

// QueryOptions are set once, when the session opens.
type QueryOptions struct {
	// Careful makes the session give way to other people's work: it does not
	// wait long for a lock, and loses when the server has to end one of two
	// sessions. Used on live.
	Careful bool
}

// QuerySession is one login for one query tab. Temporary tables and settings
// last as long as it does. Its methods are called one at a time, except Close.
type QuerySession interface {
	// Place says where the session is and what it holds. It is asked of the
	// server each time. A session that answers has finished everything before.
	Place(ctx context.Context) (QueryPlace, error)
	// Run sends one batch exactly as written and reads the answer to its end.
	// What the server says, errors included, goes to receive in order. The
	// error returned is about the session: the answer did not end as it should,
	// or ctx ended first.
	Run(ctx context.Context, batch string, receive QueryReceiver) error
	// SetDatabase moves the session to another database of the server.
	SetDatabase(ctx context.Context, name string) error

	Begin(ctx context.Context) error
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error

	// Rights lists what this login may do here besides reading, in words. An
	// empty list means that the server itself refuses every change.
	Rights(ctx context.Context) ([]string, error)
	// Close ends the session. The server rolls back what is open. It may be
	// called while another method runs, and more than once.
	Close() error
}

// QueryPlace is the state of a query session.
type QueryPlace struct {
	Stamp Stamp
	// Transactions is how many BEGIN TRANSACTION are open.
	Transactions int
	// OnlyRollback is set when an error has left a transaction that can no
	// longer be committed.
	OnlyRollback bool
	// CancelRollsBack is set while a cancel would also undo the transaction.
	CancelRollsBack bool
}

// QueryReceiver takes the answer to a batch, in the order the server sends it.
type QueryReceiver interface {
	// Columns begins a result. Its rows follow.
	Columns(columns []QueryColumn)
	// Row gives one row of the result begun last. When it returns false, the
	// rest of that result is read but not handed over.
	Row(values []QueryValue) (more bool)
	// Affected is the row count of a statement that returned no result.
	Affected(rows int64)
	// Database says that the session moved to another database.
	Database(name string)
	Message(message QueryMessage)
}

type QueryColumn struct {
	Name    string `json:"name"`
	Type    string `json:"type"`    // as it is written in SQL, such as nvarchar(50)
	Numeric bool   `json:"numeric"` // shown to the right
}

// QueryValue is one value as exact text, or nil for NULL.
type QueryValue *string

// QueryMessage is something the server said. Its text may hold data.
type QueryMessage struct {
	Text      string
	Error     bool
	Number    int
	Line      int    // within the batch, from 1; 0 if unknown
	Procedure string // the line is one of this procedure, not of the batch
}
