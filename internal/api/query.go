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
	// AllowQueries lets reading statements run in a read-only database although
	// the login could change data there. It holds for every tab of that
	// database until the connection, the login or the database changes.
	AllowQueries(ctx context.Context, query QueryID) (QueryView, error)
	DismissNotice(ctx context.Context, query QueryID) (QueryView, error)
	// CompleteQuery answers at once, from what is held.
	CompleteQuery(ctx context.Context, query QueryID, wanted CompletionWanted) (Completion, error)

	// QueryParameters says which placeholders the text that would run holds,
	// and whether the values given would do. It answers at once.
	QueryParameters(ctx context.Context, query QueryID, input QueryInput) (ParameterView, error)
	// RowActions says what can be done with one held row of a result: which
	// keys can be followed from it, and whether it can be changed. It answers
	// at once, from what is held.
	RowActions(ctx context.Context, query QueryID, row RowWanted) (RowActions, error)
	// FollowKey writes the query that shows the rows a key leads to from one
	// row. The window opens it in a new tab of that database and runs it.
	FollowKey(ctx context.Context, query QueryID, wanted FollowWanted) (FollowedKey, error)
	// EditRow changes, deletes or adds one row of the table that a result
	// comes from, on the tab's own session and under its transaction mode. It
	// returns at once; the result keeps its rows, and the run's messages say
	// what became of the change.
	EditRow(ctx context.Context, query QueryID, edit RowEdit) (QueryView, error)
	// ExportResult writes the held rows of a result to a file that the user
	// chose. It replaces a file only when asked to.
	ExportResult(ctx context.Context, query QueryID, wanted ExportWanted) (Exported, error)
	// ResultText writes the held rows of a result as text, for the clipboard.
	ResultText(ctx context.Context, query QueryID, wanted ExportWanted) (Exported, error)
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
	// ReadOnly is set when only statements that read are sent there.
	ReadOnly bool `json:"readOnly"`
	// Words stand beside Run for as long as they are true.
	Words string `json:"words,omitempty"`
	Warn  bool   `json:"warn"`
	// MayAllow is set when AllowQueries would let it run. Rights then says what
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
	// Values are for the placeholders of the text, by their names as
	// ParameterView gives them, each written as an SQL literal: 42, 'text',
	// N'text', NULL, 0x0A. They are kept only in memory.
	Values map[string]string `json:"values,omitempty"`
}

// ParameterView lists the placeholders of a text, each once, in the order in
// which they first appear.
type ParameterView struct {
	Parameters []Parameter `json:"parameters"`
	// Missing says why the text cannot run with the values given, or is empty.
	Missing string `json:"missing"`
}

type Parameter struct {
	// Name is as written, @Id or :id; a ? is named by its place: ?1, ?2.
	Name string `json:"name"`
	// Problem says why the value given cannot be used, or is empty.
	Problem string `json:"problem"`
	// Given is set when a value was given, a usable one or not.
	Given bool `json:"given"`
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
	// Editing says what change of a row is under way after the run, or is
	// empty. The tab is busy meanwhile, and its results stay.
	Editing string `json:"editing"`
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
	// Source is the one table whose rows these are, when that is proven.
	// NoSource says why it is not, or is empty when nothing was asked.
	Source   *ResultSource `json:"source"`
	NoSource string        `json:"noSource"`
	// Changes counts the changes of held rows since the run, so the window
	// knows when rows that it has fetched are no longer what is held.
	Changes int `json:"changes"`
}

// ResultSource is the table that a result is proven to show the rows of: a
// SELECT of one table, without joins, grouping or expressions, whose columns
// are the table's columns as the names that were read describe them.
type ResultSource struct {
	Database     m.DatabaseID `json:"database"`
	DatabaseName string       `json:"databaseName"`
	Object       m.Object     `json:"object"`
	// Columns names the table's column for each column of the result, or is
	// empty where a column is something else, such as one given another name.
	Columns []string `json:"columns"`
	// Key is the primary key, or else a unique one, when all its columns are
	// in the result; nil otherwise.
	Key *ResultKey `json:"key"`
	// Links are the foreign keys that can be followed from a row.
	Links []ResultLink `json:"links"`
	// Fixed says why rows of this result cannot be changed here, or is empty.
	Fixed string `json:"fixed"`
}

type ResultKey struct {
	Name    string `json:"name"`
	Primary bool   `json:"primary"`
	Columns []int  `json:"columns"` // of the result
}

// ResultLink is a foreign key that can be followed from a row: to the row it
// names (out), or to the rows that name this one.
type ResultLink struct {
	Name  string `json:"name"`
	Label string `json:"label"` // what the window offers, as a sentence
	Out   bool   `json:"out"`
	// Off says why it cannot be followed from any row, or is empty.
	Off string `json:"off"`
}

type RunMessage struct {
	Text    string `json:"text"`
	Error   bool   `json:"error"`
	Code    bool   `json:"code"`    // the text is SQL, as it was sent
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

// RowWanted names one held row of a result of the tab's last run.
type RowWanted struct {
	Run    int `json:"run"`
	Result int `json:"result"`
	Row    int `json:"row"` // -1 for none: RowActions then says only what the result allows, such as Add
	// Changes is the result's count of changes (QueryResult.Changes) that
	// the window saw: a change of held rows moves rows to other indexes, so
	// a row named under another count is refused.
	Changes int `json:"changes"`
}

// RowActions is what can be done with one row. An Off text says why
// something cannot be done; empty means it can.
type RowActions struct {
	Links []RowLink `json:"links"`
	// Change, Delete and Add are about changing the row's table.
	Change string `json:"change"`
	Delete string `json:"delete"`
	Add    string `json:"add"`
	// Cells says for each column why its value cannot be changed, or is empty.
	Cells []string `json:"cells"`
	// New lists the columns that a new row can be given, for Add.
	New []NewColumn `json:"new"`
}

type RowLink struct {
	Link  int    `json:"link"` // in ResultSource.Links
	Label string `json:"label"`
	Off   string `json:"off"`
}

type NewColumn struct {
	Column   int    `json:"column"` // of the result
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
	// Default is set when the server fills it in if it is left out.
	Default bool `json:"default"`
}

type FollowWanted struct {
	RowWanted
	Link int `json:"link"` // in ResultSource.Links
}

// FollowedKey is a query to open in a new tab of a database, and run.
type FollowedKey struct {
	Profile  m.ProfileID  `json:"profile"`
	Database m.DatabaseID `json:"database"`
	Title    string       `json:"title"`
	Text     string       `json:"text"`
}

type RowEditKind string

const (
	EditUpdate RowEditKind = "update"
	EditDelete RowEditKind = "delete"
	EditInsert RowEditKind = "insert"
)

// RowEdit is one change of a row. For an update, Row is the row and Values
// the columns that change; for a delete, Row alone; for an insert, Values are
// the columns of the new row, and Row is ignored.
type RowEdit struct {
	RowWanted
	Kind   RowEditKind `json:"kind"`
	Values []CellValue `json:"values"`
}

// CellValue is a new value as text, the way the result shows values; the
// server converts it to the column's type. Null sets NULL.
type CellValue struct {
	Column int    `json:"column"` // of the result
	Text   string `json:"text"`
	Null   bool   `json:"null"`
}

type ExportFormat string

const (
	ExportCSV  ExportFormat = "csv"
	ExportTSV  ExportFormat = "tsv"
	ExportJSON ExportFormat = "json"
	ExportSQL  ExportFormat = "sql" // INSERT statements
)

type ExportWanted struct {
	Run    int          `json:"run"`
	Result int          `json:"result"`
	Format ExportFormat `json:"format"`
	// Path is where the file goes, as the user chose it; not for ResultText.
	Path string `json:"path"`
	// Replace lets an existing file be replaced.
	Replace bool `json:"replace"`
	// BOM begins a CSV or TSV file with the mark that tells some programs it
	// is UTF-8.
	BOM bool `json:"bom"`
	// Table is the table that INSERT statements name when the result has no
	// proven source, as the user typed it.
	Table string `json:"table"`
}

type Exported struct {
	Path string `json:"path"`
	Rows int    `json:"rows"`
	// Text is the result written out, for ResultText only.
	Text string `json:"text"`
	// Note says what is not in it, such as rows that were not held, or is
	// empty.
	Note string `json:"note"`
	// Exists is set when nothing was written because a file is there already
	// and Replace was not set. Note then says so.
	Exists bool `json:"exists"`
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
