// Package model holds the catalog types shared by the core, the adapters and
// the interface layer. It contains no I/O and no SQL. See db-tool-design-v2.3.md.
package model

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

type ProfileID string
type DatabaseID string // internal registry entry id, never a database name

// Access says whether queries may change data. It is the tool's own policy,
// independent of what the login may do on the server.
type Access string

const (
	AccessInherit  Access = "" // a database's: as its connection
	AccessReadOnly Access = "read-only"
	AccessWritable Access = "writable"
)

// Valid reports whether the value is one a database can have of its own.
func (a Access) Valid() bool {
	switch a {
	case AccessInherit, AccessReadOnly, AccessWritable:
		return true
	}
	return false
}

// MaxTagLength is how long a tag can be. It stands beside a name on one line.
const MaxTagLength = 24

type RefreshMode string

const (
	RefreshManual  RefreshMode = "manual"
	RefreshOnFocus RefreshMode = "focus" // the default for a new connection
)

type TLSPolicy string

const (
	TLSVerify      TLSPolicy = "verify"           // chain and name verified
	TLSPinFirstUse TLSPolicy = "pin-first-use"    // the default: any certificate at first, then only that one
	TLSTrustAnyway TLSPolicy = "trust-unverified" // explicit choice, permanent badge
)

// The engines a profile can name.
const (
	EngineSQLServer = "sqlserver"
	EnginePostgres  = "postgres"
	EngineMySQL     = "mysql" // also MariaDB
	EngineSQLite    = "sqlite"
)

// Profile is a route plus a credential reference. It is never evidence of identity.
type Profile struct {
	ID              ProfileID `json:"id"`
	Label           string    `json:"label"`
	Colour          string    `json:"colour"`
	Glyph           string    `json:"glyph"`
	Engine          string    `json:"engine"` // one of the Engine constants
	Host            string    `json:"host"`   // IP literal or DNS name; "localhost" is refused
	Port            int       `json:"port"`
	TLSName         string    `json:"tlsName,omitempty"`
	ExplicitTLSName bool      `json:"explicitTLSName,omitempty"`
	TLSPolicy       TLSPolicy `json:"tlsPolicy"`
	// PinnedCert is the hex SHA-256 of the DER leaf certificate (pin-first-use).
	PinnedCert  string `json:"pinnedCert,omitempty"`
	User        string `json:"user"`
	WindowsAuth bool   `json:"windowsAuth,omitempty"`
	// File is the path of the database file, for an engine that has no server.
	File      string `json:"file,omitempty"`
	Principal string `json:"principal,omitempty"` // written by version 0.1, not used any more
	// AllowChanges lets queries change data. Without it the connection is
	// read-only, which is how a new one starts. A database can have an
	// exception of its own.
	AllowChanges bool `json:"allowChanges,omitempty"`
	// Tag is a word of the user's own, such as "live" or a client's name. It is
	// shown beside the connection and decides nothing.
	Tag string `json:"tag,omitempty"`
	// NamedDatabases are added by hand when the login cannot list databases.
	NamedDatabases []string `json:"namedDatabases,omitempty"`
	// OnlyLoadNamed limits automatic catalog reads and filters Explorer, never SQL access.
	OnlyLoadNamed  bool        `json:"onlyLoadNamed,omitempty"`
	ShowUnselected bool        `json:"showUnselected"`
	RefreshMode    RefreshMode `json:"refreshMode,omitempty"`
	// IdleMinutes ends the connection after so many minutes without use, but
	// never while a query runs, a transaction is open or a changed row waits
	// for a commit. 0 never ends it.
	IdleMinutes int `json:"idleMinutes,omitempty"`
	// DontKeepQueries keeps no text of this connection's query tabs on disk.
	DontKeepQueries bool `json:"dontKeepQueries,omitempty"`
	// ConnectAtStart connects when Troth starts, without being asked. An editor
	// then also starts Troth, without its window.
	ConnectAtStart bool `json:"connectAtStart,omitempty"`
}

// MaxIdleMinutes is the longest idle time a connection can have: a day.
const MaxIdleMinutes = 24 * 60

// RefreshesOnFocus reports whether a database's catalog is read again when
// the window comes back. It has nothing to do with what queries may do.
func (p Profile) RefreshesOnFocus(name string) bool {
	return p.RefreshMode != RefreshManual && p.LoadsAutomatically(name)
}

// LoadsAutomatically applies to initial catalog reads and refresh on focus.
func (p Profile) LoadsAutomatically(name string) bool {
	return !p.OnlyLoadNamed || NamesDatabase(p.NamedDatabases, name)
}

// NamesDatabase reports whether a list typed by hand names a database. The
// capitals of a typed name need not be the server's: a server that tells
// names apart by them opens only the one that was typed, and Troth then goes
// by the name the database gives itself.
func NamesDatabase(typed []string, name string) bool {
	return slices.ContainsFunc(typed, func(one string) bool { return strings.EqualFold(one, name) })
}

// Coverage says whether the login provably sees every object.
type Coverage string

const (
	CoverageUnproven Coverage = "unproven" // zero-like default: never assume full
	CoverageFull     Coverage = "full"
)

// DatabaseEvidence is what the server returned about one database.
// Nil or empty means "not returned", never "equal".
type DatabaseEvidence struct {
	Name       string  `json:"name"`
	GUID       *string `json:"guid"`
	CreateDate string  `json:"createDate"` // exact server text, ISO 8601 with full precision
	State      string  `json:"state"`      // engine's word, e.g. ONLINE, RECOVERING
	ServerName string  `json:"serverName"`
	// Note says, in one sentence, why this evidence proves less than its
	// fields suggest, such as a GUID made from an address. It is shown with
	// the evidence's strength and never compared.
	Note string `json:"note,omitempty"`
}

type ServerInfo struct {
	ServerName  string `json:"serverName"`
	Version     string `json:"version"`
	Edition     string `json:"edition"`
	Principal   string `json:"principal"`
	IsSysadmin  bool   `json:"isSysadmin"`
	PeerAddress string `json:"peerAddress"`
	TLSState    string `json:"tlsState"`   // plain words for the details panel
	CertSHA256  string `json:"certSha256"` // leaf certificate seen on this connection
	CanListAll  bool   `json:"canListAll"`
}

// Stamp says which database answered, and as whom. It is the first thing read
// in the same batch as the data. A batch runs in one session, and no statement
// of an adapter moves a session to another database, so it holds for all of it.
type Stamp struct {
	Evidence  DatabaseEvidence `json:"evidence"`
	Principal string           `json:"principal"`
	SessionID int              `json:"sessionId"`
	Coverage  Coverage         `json:"coverage"`
}

// ReadMethod says how a read was made to show one state of the catalog.
type ReadMethod string

const (
	// ReadTwoPass: the content was read twice in one batch and both passes
	// were compared, because the engine's catalog keeps no snapshot.
	ReadTwoPass ReadMethod = "two-pass"
	// ReadSnapshot: the content was read once, in one transaction whose
	// snapshot every part of the read sees.
	ReadSnapshot ReadMethod = "snapshot"
)

// ReadEvidence accompanies every read. The adapter reports it; only the core
// compares it with what is remembered and decides whether to publish.
type ReadEvidence struct {
	Stamp Stamp `json:"stamp"`
	// Method is how the read was made consistent. PassesMatched is the
	// outcome of a two-pass read, and always true for a snapshot.
	Method        ReadMethod `json:"method"`
	PassesMatched bool       `json:"passesMatched"`
	Mismatch      string     `json:"mismatch,omitempty"` // first differing section, for the details panel
	StatementID   string     `json:"statementId"`
	StatementSQL  string     `json:"statementSql"`
	StartedAt     time.Time  `json:"startedAt"`
	FinishedAt    time.Time  `json:"finishedAt"`
}

type DatabaseRef struct {
	Profile ProfileID
	ID      DatabaseID
	Name    string // name to open the session in
}

type Class string

const (
	ClassSchema     Class = "schema"
	ClassTable      Class = "table"
	ClassView       Class = "view"
	ClassProcedure  Class = "procedure"
	ClassFunction   Class = "function"
	ClassSynonym    Class = "synonym"
	ClassSequence   Class = "sequence"
	ClassTrigger    Class = "trigger"    // parent is a table or view
	ClassDBTrigger  Class = "db-trigger" // database-level
	ClassConstraint Class = "constraint"
	ClassColumn     Class = "column"
	ClassIndex      Class = "index"
)

// ObjectKey is comparable and usable as a map key. Engine-assigned ids go in ID.
// Namespace, Name and Signature are used only by engines without stable ids.
type ObjectKey struct {
	DB        DatabaseID `json:"db"`
	Class     Class      `json:"class"`
	ID        string     `json:"id,omitempty"`
	Namespace string     `json:"namespace,omitempty"`
	Name      string     `json:"name,omitempty"`
	Signature string     `json:"signature,omitempty"`
	Parent    string     `json:"parent,omitempty"`  // engine id of the parent object
	Created   string     `json:"created,omitempty"` // creation stamp, exact server text
}

type Object struct {
	Key    ObjectKey `json:"key"`
	Schema string    `json:"schema"`
	Name   string    `json:"name"`
	// ModifiedHint is never used to accept or skip a read. Another value in a
	// later name list shows that held content is old.
	ModifiedHint string `json:"modifiedHint,omitempty"`
}

type Schema struct {
	Key  ObjectKey `json:"key"`
	Name string    `json:"name"`
}

type EndState string

const (
	EndResolved      EndState = "resolved"
	EndNotAccessible EndState = "not-accessible"
	EndOutsideScope  EndState = "outside-scope"
	EndMissing       EndState = "missing"
	EndUnknown       EndState = "unknown"
)

// EdgeEnd is one end of a foreign key. ObjectID is the engine id as read, even
// when the object itself is not visible.
type EdgeEnd struct {
	State    EndState  `json:"state"`
	ObjectID string    `json:"objectId"`
	Key      ObjectKey `json:"key"` // zero unless resolved
	// Database names the database of an end outside the one read, where the
	// engine says which (EndOutsideScope on MySQL); empty otherwise.
	Database string   `json:"database,omitempty"`
	Schema   string   `json:"schema,omitempty"`
	Name     string   `json:"name,omitempty"`
	Columns  []string `json:"columns"` // "" for a column that could not be read
	Reason   string   `json:"reason,omitempty"`
}

type Edge struct {
	Key      ObjectKey `json:"key"`
	Name     string    `json:"name"`
	From     EdgeEnd   `json:"from"`
	To       EdgeEnd   `json:"to"`
	OnDelete string    `json:"onDelete"`
	OnUpdate string    `json:"onUpdate"`
	Disabled bool      `json:"disabled"`
	Trusted  bool      `json:"trusted"`
}

type UnreadKind struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"` // -1 when it could not be counted
	Note  string `json:"note,omitempty"`
}

// NamesAndEdges is one unit: published together or not at all.
type NamesAndEdges struct {
	Schemas       []Schema     `json:"schemas"`
	Objects       []Object     `json:"objects"`
	Edges         []Edge       `json:"edges"`
	NotRead       []UnreadKind `json:"notRead"`
	DefaultSchema string       `json:"defaultSchema"`
	// Outlines say what the objects look like, for those that have columns or
	// parameters. They come from the same read and are filed under the owner
	// that each row itself names. Nobody changes them after the read.
	Outlines map[ObjectKey]Outline `json:"-"`
}

// Outline is what completion and the tree need of an object. Everything else
// about it is in its ObjectDetail, which is read when the object is opened.
type Outline struct {
	Columns    []OutlineColumn `json:"columns"`
	Keys       []OutlineKey    `json:"keys"`
	Parameters []Parameter     `json:"parameters"`
}

type OutlineColumn struct {
	Name       string `json:"name"`
	Type       string `json:"type"` // display type, as in Column
	Nullable   bool   `json:"nullable"`
	Identity   bool   `json:"identity,omitempty"`
	Computed   bool   `json:"computed,omitempty"`
	HasDefault bool   `json:"hasDefault,omitempty"`
}

// OutlineKey is an index with its key columns, in order.
type OutlineKey struct {
	Name    string   `json:"name"`
	Primary bool     `json:"primary"`
	Unique  bool     `json:"unique"`
	Columns []string `json:"columns"`
}

// Definition keeps absent, hidden and present apart. Hidden is never an empty string.
// State must always be set: the core treats an empty State as a failed read.
type DefinitionState string

const (
	DefAbsent  DefinitionState = "absent"
	DefPresent DefinitionState = "present"
	DefHidden  DefinitionState = "hidden"
)

type Definition struct {
	State DefinitionState `json:"state"`
	Text  string          `json:"text,omitempty"`
}

// Identity is how an engine numbers new rows. Seed and Increment are the
// engine's text; both are empty where the engine keeps none for the column,
// and Numbering then says in its words where the values come from.
type Identity struct {
	Seed      string `json:"seed"`
	Increment string `json:"increment"`
	Numbering string `json:"numbering,omitempty"`
	// Always is set when the engine refuses a value given for the column, as
	// PostgreSQL's GENERATED ALWAYS AS IDENTITY does.
	Always bool `json:"always,omitempty"`
}

type Column struct {
	Key         ObjectKey  `json:"key"`
	Ordinal     int        `json:"ordinal"`
	Name        string     `json:"name"`
	Type        string     `json:"type"` // display type, e.g. "decimal(12,2)"
	Nullable    bool       `json:"nullable"`
	Collation   string     `json:"collation,omitempty"`
	Identity    *Identity  `json:"identity,omitempty"`
	DefaultName string     `json:"defaultName,omitempty"`
	Default     Definition `json:"default"`
	Computed    Definition `json:"computed"`
	Persisted   bool       `json:"persisted,omitempty"`
}

type PartKind string

const (
	PartColumn        PartKind = "column"
	PartExpression    PartKind = "expression"
	PartNotAccessible PartKind = "not-accessible"
)

type IndexPart struct {
	Kind       PartKind `json:"kind"`
	Text       string   `json:"text"`
	Descending bool     `json:"descending,omitempty"`
	Included   bool     `json:"included,omitempty"`
	// Collation is the part's own collation, where the index compares with
	// another one than the column's default, such as SQLite's NOCASE.
	Collation string `json:"collation,omitempty"`
	// PrefixLength is set when a column part covers only the column's first
	// characters (MySQL's name(10)); 0 is the whole column.
	PrefixLength int `json:"prefixLength,omitempty"`
}

type Index struct {
	Key              ObjectKey   `json:"key"`
	Name             string      `json:"name"`
	Type             string      `json:"type"` // engine's word, e.g. CLUSTERED
	Unique           bool        `json:"unique"`
	PrimaryKey       bool        `json:"primaryKey"`
	UniqueConstraint bool        `json:"uniqueConstraint"`
	Disabled         bool        `json:"disabled"`
	Parts            []IndexPart `json:"parts"`
	Filter           Definition  `json:"filter"`
}

type Check struct {
	Key        ObjectKey  `json:"key"`
	Name       string     `json:"name"`
	Definition Definition `json:"definition"`
	Disabled   bool       `json:"disabled"`
}

type Trigger struct {
	Key      ObjectKey `json:"key"`
	Name     string    `json:"name"`
	Timing   string    `json:"timing"` // AFTER, INSTEAD OF
	Events   []string  `json:"events"`
	Disabled bool      `json:"disabled"`
}

type Parameter struct {
	Ordinal int    `json:"ordinal"` // 0 is the return value
	Name    string `json:"name"`
	Type    string `json:"type"`
	Output  bool   `json:"output"`
}

// ObjectDetail carries the object's actual key, schema and name as the server
// returned them in this read. They must never be copied from the request.
type ObjectDetail struct {
	Object     Object      `json:"object"`
	Columns    []Column    `json:"columns"`
	Indexes    []Index     `json:"indexes"`
	Checks     []Check     `json:"checks"`
	Triggers   []Trigger   `json:"triggers"`
	Parameters []Parameter `json:"parameters"`
	SynonymFor string      `json:"synonymFor,omitempty"`
	// Properties describes objects that have no columns, such as a sequence.
	Properties []Property `json:"properties"`
	// NotShown names features this read found on the object but cannot show in
	// the fields above, one complete sentence each, for example "Column
	// ValidFrom is GENERATED ALWAYS AS ROW START." A feature must never be
	// left out without a line here.
	NotShown []string `json:"notShown"`
	// ForeignKeys are the foreign keys this read saw on the table. What they
	// refer to comes from the names read (Edge); these tell whether the two
	// reads saw the same ones.
	ForeignKeys []ForeignKeyID `json:"-"`
}

// ForeignKeyID is a foreign key's object id, as in its Edge's key, and name.
type ForeignKeyID struct{ ID, Name string }

// Property is one named setting in the engine's own words.
type Property struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type SourceText struct {
	Object     Object     `json:"object"` // as read, like ObjectDetail
	Definition Definition `json:"definition"`
}

type Resolution string

const (
	ResolvedFound      Resolution = "found"
	ResolvedNotVisible Resolution = "not-visible-or-missing"
	ResolvedCannotTell Resolution = "cannot-tell"
)

type QualifiedName struct{ Schema, Name string }

type NamedColumn struct {
	Schema, Object, Column, Type string
	Ordinal                      int
	ObjectType                   string // BASE TABLE, VIEW
}

// ErrorKind is the adapter's positive evidence about a failure. The core maps
// it to a visible state and never guesses beyond it.
type ErrorKind string

const (
	ErrUnreachable  ErrorKind = "unreachable"   // refused, no route, name not found
	ErrEngineSilent ErrorKind = "engine-silent" // port accepts, no protocol answer
	ErrLoginRefused ErrorKind = "login-refused"
	ErrNotReady     ErrorKind = "not-ready" // engine names the database as unavailable
	ErrLockTimeout  ErrorKind = "lock-timeout"
	ErrDeadline     ErrorKind = "deadline"
	ErrInterrupted  ErrorKind = "interrupted" // connection lost mid-read
	ErrTLS          ErrorKind = "tls"
	ErrNotFound     ErrorKind = "not-found-or-not-visible"
	ErrInvalidRead  ErrorKind = "invalid-read" // a check on the result failed
	ErrOther        ErrorKind = "other"
)

// Error text in Message may come from the server: show it, never log it.
type Error struct {
	Kind ErrorKind
	Code int // engine error number, 0 if none
	// State is the engine's text code, such as PostgreSQL's SQLSTATE 42P01;
	// empty if the engine gave none.
	State   string
	Message string
	Blocker string // blocking session, only when the server reports one
	// PresentedCert is the hex SHA-256 of the leaf certificate the server
	// presented, set when Kind is ErrTLS and one was presented.
	PresentedCert string
	Err           error
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Kind, e.Message) }
func (e *Error) Unwrap() error { return e.Err }

// MaxObjectsPerRead is how many objects Details and Sources take at once.
const MaxObjectsPerRead = 200

// DetailResult is what one read of several objects returned for one of them.
type DetailResult struct {
	Detail   ObjectDetail
	Evidence ReadEvidence // PassesMatched is about this object alone
	Err      error
}

// SourceResult is the same for an object's definition.
type SourceResult struct {
	Source   SourceText
	Evidence ReadEvidence
	Err      error
}

// Adapter and Conn: catalog side only. Every method honours ctx deadlines,
// performs no retry and returns *Error on failure.
type Adapter interface {
	Open(ctx context.Context, p Profile, password string) (Conn, error)
}

type Conn interface {
	Server(ctx context.Context) (ServerInfo, []DatabaseEvidence, error)
	// Probe opens a session in the database and returns its own identity evidence.
	Probe(ctx context.Context, db DatabaseRef) (Stamp, error)
	Names(ctx context.Context, db DatabaseRef) (NamesAndEdges, ReadEvidence, error)
	Detail(ctx context.Context, db DatabaseRef, key ObjectKey) (ObjectDetail, ReadEvidence, error)
	Source(ctx context.Context, db DatabaseRef, key ObjectKey) (SourceText, ReadEvidence, error)
	// Details and Sources read up to MaxObjectsPerRead objects at once. Results
	// come in the order of keys, each with its own evidence and its own error.
	// The error returned concerns the whole read, and so does the evidence.
	Details(ctx context.Context, db DatabaseRef, keys []ObjectKey) ([]DetailResult, ReadEvidence, error)
	Sources(ctx context.Context, db DatabaseRef, keys []ObjectKey) ([]SourceResult, ReadEvidence, error)
	Resolve(ctx context.Context, db DatabaseRef, name QualifiedName) (ObjectKey, Resolution, error)
	SecondSource(ctx context.Context, db DatabaseRef) ([]NamedColumn, ReadEvidence, error)
	// QueryOpener opens sessions for the user's own SQL (query.go). Close ends
	// them too.
	QueryOpener
	Close() error
}
