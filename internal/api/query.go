package api

import (
	"context"
	"time"

	m "troth/internal/model"
)

// Queries is the part of the core that runs the user's own SQL. A query tab
// belongs to one database and has a session of its own. Nothing here waits for
// the server: a call starts something and returns, and events say when the
// tab's view has changed.
type Queries interface {
	// OpenQuery makes a tab. It logs in only when something has to run, or
	// when it must find out what the login may do on live.
	OpenQuery(ctx context.Context, id m.ProfileID, db m.DatabaseID) (QueryView, error)
	Queries(ctx context.Context) []QueryView
	Query(ctx context.Context, query QueryID) (QueryView, error)
	// CloseQuery ends the tab and its session. While a transaction is open it
	// is refused, unless discard is set; the server then rolls back.
	CloseQuery(ctx context.Context, query QueryID, discard bool) error
	// MoveQuery gives the tab another database. Its session ends.
	MoveQuery(ctx context.Context, query QueryID, id m.ProfileID, db m.DatabaseID) (QueryView, error)

	RunQuery(ctx context.Context, query QueryID, input QueryInput) (QueryView, error)
	// StopQuery asks the server to stop what runs, or stops waiting for the
	// end of a transaction.
	StopQuery(ctx context.Context, query QueryID) (QueryView, error)
	// QueryRows returns rows of one result of the tab's last run.
	QueryRows(ctx context.Context, query QueryID, rows RowsWanted) (QueryRows, error)

	SetTransactionMode(ctx context.Context, query QueryID, mode TransactionMode) (QueryView, error)
	EndTransaction(ctx context.Context, query QueryID, commit bool) (QueryView, error)
	// AllowOnLive lets reading statements run on a live database although the
	// login could change data there. It lasts until the connection, the login,
	// the database or its environment changes.
	AllowOnLive(ctx context.Context, query QueryID) (QueryView, error)
	DismissNotice(ctx context.Context, query QueryID) (QueryView, error)
	// CompleteQuery answers at once, from what is held.
	CompleteQuery(ctx context.Context, query QueryID, wanted CompletionWanted) (Completion, error)
}

type QueryID string

type QueryView struct {
	ID           QueryID         `json:"id"`
	Profile      m.ProfileID     `json:"profile"`
	Database     m.DatabaseID    `json:"database"`
	DatabaseName string          `json:"databaseName"`
	Right        QueryRight      `json:"right"`
	Transaction  TransactionView `json:"transaction"`
	Run          *QueryRun       `json:"run"`
	Notice       *QueryNotice    `json:"notice"`
}

// QueryRight says whether the tab may run, and how.
type QueryRight struct {
	Allow  bool   `json:"allow"`
	Reason string `json:"reason,omitempty"` // why not
	// Live is set when the database is live, or not set and so treated as live.
	// Only statements that read are sent there.
	Live bool `json:"live"`
	// Words stand beside Run for as long as they are true.
	Words string `json:"words,omitempty"`
	Warn  bool   `json:"warn"`
	// MayAllow is set when AllowOnLive would let it run. Rights then says what
	// the login could change.
	MayAllow bool     `json:"mayAllow"`
	Rights   []string `json:"rights"`
}

type TransactionMode string

const (
	// AskBeforeKeeping opens a transaction before the first statement that can
	// change something. Nothing is kept until Commit.
	AskBeforeKeeping TransactionMode = "ask"
	KeepAtOnce       TransactionMode = "each"
	// ManualTransaction opens one before any statement, also one that reads.
	ManualTransaction TransactionMode = "manual"
)

type TransactionView struct {
	Mode  TransactionMode `json:"mode"`
	Open  bool            `json:"open"`
	Since *time.Time      `json:"since"`
	// Rows counts the rows that statements in it reported as changed.
	Rows         int64  `json:"rows"`
	OnlyRollback bool   `json:"onlyRollback"` // an error has made Commit impossible
	Ending       string `json:"ending"`       // commit | rollback while that is under way
}

// QueryNotice is something about the tab that must be read, such as a commit
// whose outcome is not known. It stays until dismissed.
type QueryNotice struct {
	Bad   bool   `json:"bad"`
	Title string `json:"title"`
	Text  string `json:"text"`
	// Look is SQL that shows the data concerned, or empty.
	Look string `json:"look"`
}

// QueryInput is a text to run. Positions are UTF-16 units, as the window counts.
type QueryInput struct {
	Text string `json:"text"`
	From int    `json:"from"` // the selection; From equal to To runs everything
	To   int    `json:"to"`
	// Limit is how many rows of each result to keep; 0 takes the default.
	Limit int `json:"limit"`
}

type RunState string

const (
	RunRunning RunState = "running"
	RunDone    RunState = "done"
	RunFailed  RunState = "failed" // an error, or refused before anything was sent
	// A cancel has three ends. Unknown is never rounded to one of the others.
	RunCancelled     RunState = "cancelled"
	RunFinishedFirst RunState = "finished-first"
	RunUnknown       RunState = "unknown"
)

type QueryRun struct {
	Number   int           `json:"number"` // counts the runs of the tab
	State    RunState      `json:"state"`
	Waiting  string        `json:"waiting"` // what it waits for, while running
	Stopping bool          `json:"stopping"`
	Began    time.Time     `json:"began"`
	Ended    *time.Time    `json:"ended"`
	Limit    int           `json:"limit"`
	Results  []QueryResult `json:"results"`
	Messages []RunMessage  `json:"messages"`
}

type QueryResult struct {
	Columns []m.QueryColumn `json:"columns"`
	Rows    int             `json:"rows"` // how many are held
	// More is set only when one more row was really read.
	More     bool   `json:"more"`
	Database string `json:"database"` // where the session was
	// MayBeElsewhere is set when the batch ran code that the text does not
	// show, which can have read from another database.
	MayBeElsewhere bool `json:"mayBeElsewhere"`
}

type RunMessage struct {
	Text    string `json:"text"`
	Error   bool   `json:"error"`
	Refused bool   `json:"refused"` // not sent to the server
	// Outdated is set when what it says about the transaction is no longer so.
	Outdated bool `json:"outdated"`
	// Line and the place From..To are in the text that was run; 0 if unknown.
	Line int `json:"line"`
	From int `json:"from"`
	To   int `json:"to"`
}

type RowsWanted struct {
	Run    int `json:"run"`
	Result int `json:"result"`
	From   int `json:"from"`
	Count  int `json:"count"`
}

type QueryRows struct {
	Rows [][]m.QueryValue `json:"rows"` // null is NULL
	// Cut lists the values that are longer than what is shown.
	Cut []CutValue `json:"cut"`
}

type CutValue struct {
	Row    int `json:"row"` // within the result
	Column int `json:"column"`
	Length int `json:"length"` // of the whole value, in characters
}

// CompletionWanted asks what can stand at a place of a text. At is in UTF-16
// units.
type CompletionWanted struct {
	Text string `json:"text"`
	At   int    `json:"at"`
	// FullNames writes every table as Database.schema.Table, also where the
	// query does not do so yet.
	FullNames bool `json:"fullNames"`
}

// Completion is worked out from the structure that is held. Nothing is sent to
// a server for it.
type Completion struct {
	From     int          `json:"from"` // what a suggestion replaces
	To       int          `json:"to"`
	Expected string       `json:"expected"` // what stands here, in words
	Items    []Suggestion `json:"items"`    // the best first
	More     int          `json:"more"`     // how many are not in Items
	Notes    []string     `json:"notes"`    // what is missing or may be old
	Left     []LeftOut    `json:"left"`     // what was not offered, and why
}

type SuggestionKind string

const (
	SuggestColumn    SuggestionKind = "column"
	SuggestColumns   SuggestionKind = "columns" // all columns of a table, by name
	SuggestTable     SuggestionKind = "table"
	SuggestView      SuggestionKind = "view"
	SuggestSynonym   SuggestionKind = "synonym"
	SuggestFunction  SuggestionKind = "function"
	SuggestProcedure SuggestionKind = "procedure"
	SuggestWith      SuggestionKind = "with" // defined in WITH
	SuggestAlias     SuggestionKind = "alias"
	SuggestSchema    SuggestionKind = "schema"
	SuggestDatabase  SuggestionKind = "database"
	SuggestJoin      SuggestionKind = "join" // from a foreign key
	SuggestKeyword   SuggestionKind = "keyword"
	SuggestType      SuggestionKind = "type"
)

type Suggestion struct {
	Kind   SuggestionKind `json:"kind"`
	Label  string         `json:"label"`
	Insert string         `json:"insert"`
	Type   string         `json:"type"`   // a column's type, or what it is
	Source string         `json:"source"` // where it comes from
	Facts  []string       `json:"facts"`  // more about it, one sentence each
	// Again is set when more has to follow, as after a schema: ask again once
	// it is inserted.
	Again bool `json:"again"`
}

type LeftOut struct {
	What   string `json:"what"`
	Reason string `json:"reason"`
}
