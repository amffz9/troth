// Package api is the contract between the core and the window. The window holds
// no rules: every state word, refusal and mark comes from here.
package api

import (
	"context"
	"time"

	m "troth/internal/model"
)

type Transport string

const (
	Disconnected Transport = "disconnected"
	Connecting   Transport = "connecting"
	EngineSilent Transport = "engine-silent"
	LoginRefused Transport = "login-refused"
	// CertificateRefused: the server answered, but its certificate was not
	// accepted, so no login was sent.
	CertificateRefused Transport = "certificate-refused"
	Connected          Transport = "connected"
	Unreachable        Transport = "unreachable"
)

type Availability string

const (
	AvailUnknown  Availability = "unknown"
	AvailOnline   Availability = "online"
	AvailNotReady Availability = "not-ready"
	AvailBlocked  Availability = "blocked"
)

type IdentityState string

const (
	Unknown   IdentityState = "unknown"    // nothing usable was seen of it yet
	Matching  IdentityState = "matching"   // the database seen before
	Changed   IdentityState = "changed"    // a different database than before; waits for the user
	NotListed IdentityState = "not-listed" // seen before, not on the server's list now
)

type UnitState string

const (
	UnitNotLoaded      UnitState = "not-loaded"
	UnitLoading        UnitState = "loading"
	UnitRead           UnitState = "read"
	UnitStale          UnitState = "stale"
	UnitFailed         UnitState = "failed"
	UnitNoLongerListed UnitState = "no-longer-listed"
	UnitDropped        UnitState = "dropped"
)

type MarkKind string

const (
	MarkNone         MarkKind = ""
	MarkRead         MarkKind = "read"
	MarkStale        MarkKind = "stale"
	MarkPartial      MarkKind = "partial"
	MarkInconsistent MarkKind = "inconsistent"
)

// Mark is one status mark of section 6.3. Reasons are complete sentences.
type Mark struct {
	Kind    MarkKind   `json:"kind"`
	At      *time.Time `json:"at,omitempty"`
	Reasons []string   `json:"reasons"`
}

type Action string

const (
	ActShow   Action = "show"
	ActRead   Action = "read"
	ActSearch Action = "search"
)

type Decision struct {
	Allow  bool   `json:"allow"`
	Reason string `json:"reason,omitempty"`
}

type Unit struct {
	State   UnitState `json:"state"`
	Mark    Mark      `json:"mark"`
	Attempt int       `json:"attempt,omitempty"` // >1 while "catalog changing, retrying"
	Error   string    `json:"error,omitempty"`
}

type DatabaseView struct {
	ID   m.DatabaseID `json:"id"`
	Name string       `json:"name"`
	// Generation advances whenever everything held for this entry is thrown
	// away, because another database, or another name, took its place. Views of
	// different generations must never be shown together.
	Generation uint64 `json:"generation"`
	// ReadOnly is what applies: its own setting, or else the connection's.
	ReadOnly  bool     `json:"readOnly"`
	OwnAccess m.Access `json:"ownAccess"` // its exception to the connection's, or empty
	// Tag is the word shown beside it: its own, or else the connection's.
	Tag      string        `json:"tag"`
	OwnTag   string        `json:"ownTag"`
	Identity IdentityState `json:"identity"`
	// Opening is set from connecting until the database was checked and its
	// names were read; with many databases it waits its turn.
	Opening      bool         `json:"opening"`
	Availability Availability `json:"availability"`
	EngineState  string       `json:"engineState"` // engine's own word
	Coverage     m.Coverage   `json:"coverage"`
	Names        Unit         `json:"names"`
	Counts       string       `json:"counts"` // ready-made honest wording
	Show         Decision     `json:"show"`
	Read         Decision     `json:"read"`
	Search       Decision     `json:"search"`
	// Difference is set while the database is Changed and the one that answers
	// now can be accepted. AcceptDatabases settles it.
	Difference *DatabaseDifference `json:"difference"`
	// DetailsLoad is set while LoadDetails runs for this database.
	DetailsLoad *DetailsProgress `json:"detailsLoad"`
}

// DetailsProgress is how far LoadDetails has come.
type DetailsProgress struct {
	Done   int `json:"done"`   // read now, held already, or failed
	Listed int `json:"listed"` // 0 until the name list is there
}

// DetailsLoaded is what came of LoadDetails, in objects. Those that are in none
// of the three counts were not reached.
type DetailsLoaded struct {
	Listed      int  `json:"listed"`
	Read        int  `json:"read"`
	AlreadyHeld int  `json:"alreadyHeld"`
	Failed      int  `json:"failed"`
	Stopped     bool `json:"stopped"` // somebody ended it before its time
	// Reason is a sentence that says why the database could not be read any
	// further. It is empty after a stop, and when every object had its turn.
	Reason string `json:"reason,omitempty"`
}

// DatabaseDifference compares the database remembered under a name with the
// one that answers under it now.
type DatabaseDifference struct {
	Before      m.DatabaseEvidence `json:"before"`
	BeforeSince time.Time          `json:"beforeSince"` // when Before was first seen here
	Now         m.DatabaseEvidence `json:"now"`
	Differences []string           `json:"differences"`
	// Token must be sent back; accepting is refused if the evidence moved on.
	Token string `json:"token"`
}

// DatabaseSettings are a database's exceptions to its connection. An empty
// value follows the connection.
type DatabaseSettings struct {
	Access m.Access `json:"access"`
	Tag    string   `json:"tag"`
}

type AcceptItem struct {
	ID    m.DatabaseID `json:"id"`
	Token string       `json:"token"`
}

type ConnectionView struct {
	Profile   m.Profile `json:"profile"`
	Transport Transport `json:"transport"`
	Since     time.Time `json:"since"`
	Message   string    `json:"message"` // reason, in plain words
	// CertificateChange is set while the server presents another certificate
	// than the remembered one. AcceptCertificate settles it.
	CertificateChange *CertificateChange `json:"certificateChange"`
	Server            *m.ServerInfo      `json:"server"`
	NeedsPassword     bool               `json:"needsPassword"`
	StoredPassword    bool               `json:"storedPassword"`
	NeedsReview       bool               `json:"needsReview"` // a database changed, or the server list could not be used
	// Engine is how the connection's engine differs from the others: whether
	// it is a file, has schemas, can name other databases.
	Engine    m.EngineInfo   `json:"engine"`
	Databases []DatabaseView `json:"databases"`
}

// CertificateChange names both certificates by their hex SHA-256.
type CertificateChange struct {
	Remembered string `json:"remembered"`
	Presented  string `json:"presented"`
}

type ProfileInput struct {
	Profile              m.Profile `json:"profile"`
	Password             string    `json:"password"` // empty keeps the stored one unless explicitly removed or the account changes
	SavePassword         bool      `json:"savePassword"`
	RemoveStoredPassword bool      `json:"removeStoredPassword"`
}

type ObjectRow struct {
	Object m.Object  `json:"object"`
	State  UnitState `json:"state"` // its detail's state
	Mark   Mark      `json:"mark"`
}

type NamesView struct {
	Database DatabaseView   `json:"database"`
	History  bool           `json:"history"` // earlier data only, label as history
	Schemas  []m.Schema     `json:"schemas"`
	Objects  []ObjectRow    `json:"objects"`
	NotRead  []m.UnreadKind `json:"notRead"`
}

type ObjectView struct {
	Profile             m.ProfileID     `json:"profile"`
	Database            DatabaseView    `json:"database"`
	Key                 m.ObjectKey     `json:"key"`
	Unit                Unit            `json:"unit"`
	History             bool            `json:"history"`
	Detail              *m.ObjectDetail `json:"detail"`
	ForeignKeys         []m.Edge        `json:"foreignKeys"`         // out
	ReferencedBy        []m.Edge        `json:"referencedBy"`        // in
	ReferencedByWording string          `json:"referencedByWording"` // "2" or "2 visible to this login"
	EdgesReadAt         *time.Time      `json:"edgesReadAt"`
	// Source is the source held for the object, or DDL generated from its
	// held detail; nil while there is none. Reading it is a call of its own.
	Source *SourceView `json:"source"`
}

type SourceView struct {
	Unit       Unit         `json:"unit"`
	Definition m.Definition `json:"definition"`
	Generated  bool         `json:"generated"`
	Incomplete []string     `json:"incomplete"` // why generated DDL is incomplete
}

type SearchHit struct {
	Profile    m.ProfileID `json:"profile"`
	Connection string      `json:"connection"`
	Database   string      `json:"database"`
	ReadOnly   bool        `json:"readOnly"`
	Tag        string      `json:"tag"`
	Object     m.Object    `json:"object"`
	// Column is set when a column of the object matches, not its name.
	Column *m.OutlineColumn `json:"column"`
	Mark   Mark             `json:"mark"`
}

type SearchView struct {
	Hits     []SearchHit `json:"hits"`
	Total    int         `json:"total"`
	Coverage string      `json:"coverage"` // always present, always shown
}

type Field struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type DetailsView struct {
	Title     string   `json:"title"`
	Fields    []Field  `json:"fields"`
	Limits    []string `json:"limits"` // what this read does not prove
	Statement string   `json:"statement"`
}

type VerifyCheck struct {
	ID       string   `json:"id"` // V1..V6
	Title    string   `json:"title"`
	Outcome  string   `json:"outcome"` // agrees | differs | not-checked
	Findings []string `json:"findings"`
}

type VerifyView struct {
	// Database is the name of the database that was checked. Its entry in the
	// tree can have another name by the time the result is looked at.
	Database string        `json:"database"`
	At       time.Time     `json:"at"`
	Checks   []VerifyCheck `json:"checks"`
}

// Event tells the window to fetch a view again. It carries no data.
type Event struct {
	Profile  m.ProfileID  `json:"profile"`
	Database m.DatabaseID `json:"database,omitempty"`
	Key      *m.ObjectKey `json:"key,omitempty"`
	// Query is set alone with Profile when a query tab's view has changed.
	Query QueryID `json:"query,omitempty"`
}

// Core is implemented by internal/core. Calls that read block until the read is
// published, refused or failed; progress is visible meanwhile through events.
// Read failures appear in the returned view, not as an error.
type Core interface {
	Connections(ctx context.Context) []ConnectionView
	// Engines lists the engines a connection can have, in the order they are
	// offered.
	Engines(ctx context.Context) []m.EngineInfo
	SaveConnection(ctx context.Context, in ProfileInput) (ConnectionView, error)
	DeleteConnection(ctx context.Context, id m.ProfileID) error
	// Connect returns once the server has answered. Its databases are then
	// checked and loaded in the background, and events say when each is there.
	Connect(ctx context.Context, id m.ProfileID, password string) (ConnectionView, error)
	Disconnect(ctx context.Context, id m.ProfileID) error
	// ConnectAtStart begins to connect every connection the user chose for it
	// (Profile.ConnectAtStart), and returns how many. It does not wait for them.
	ConnectAtStart(ctx context.Context) int
	RefreshServer(ctx context.Context, id m.ProfileID) (ConnectionView, error)
	// AcceptCertificate remembers the presented certificate of a
	// CertificateChange in place of the old one. It is refused if the server
	// presented another one since. It does not connect.
	AcceptCertificate(ctx context.Context, id m.ProfileID, presented string) (ConnectionView, error)

	// AcceptDatabases makes the databases that answer now the remembered ones.
	// What was held of the earlier ones is dropped. All items or none.
	AcceptDatabases(ctx context.Context, id m.ProfileID, items []AcceptItem) (ConnectionView, error)
	// SetDatabaseSettings sets what one database has of its own.
	SetDatabaseSettings(ctx context.Context, id m.ProfileID, db m.DatabaseID, settings DatabaseSettings) error

	Names(ctx context.Context, id m.ProfileID, db m.DatabaseID) (NamesView, error)     // held view, no I/O
	LoadNames(ctx context.Context, id m.ProfileID, db m.DatabaseID) (NamesView, error) // reads
	FocusGained(ctx context.Context)                                                   // automatic refresh, where the connection asks for it

	OpenObject(ctx context.Context, id m.ProfileID, key m.ObjectKey) (ObjectView, error) // reads live
	Object(ctx context.Context, id m.ProfileID, key m.ObjectKey) (ObjectView, error)     // held view, no I/O
	CloseObject(ctx context.Context, id m.ProfileID, key m.ObjectKey)
	Source(ctx context.Context, id m.ProfileID, key m.ObjectKey) (SourceView, error)

	// LoadDetails reads the detail and the source of every listed object that
	// is not held and current, and the names first if those are not. It can
	// take minutes: DatabaseView.DetailsLoad says how far it is. An object that
	// cannot be read is counted, and the others go on. What it read is not
	// dropped to save memory.
	LoadDetails(ctx context.Context, id m.ProfileID, db m.DatabaseID) (DetailsLoaded, error)
	// StopLoadingDetails ends a LoadDetails in progress, which then returns what
	// it came to. Without one it does nothing.
	StopLoadingDetails(ctx context.Context, id m.ProfileID, db m.DatabaseID) error

	Search(ctx context.Context, query string, limit int) SearchView
	Details(ctx context.Context, id m.ProfileID, db m.DatabaseID, key *m.ObjectKey) (DetailsView, error)
	Verify(ctx context.Context, id m.ProfileID, db m.DatabaseID) (VerifyView, error)

	Queries // the user's own SQL (query.go)
	// SavedQueries returns the texts of query tabs from the last time, and
	// SaveQueries replaces them.
	SavedQueries(ctx context.Context) (m.SavedQueries, error)
	SaveQueries(ctx context.Context, saved m.SavedQueries) error

	// Warnings lists problems with the program's own files that the user should
	// know about, such as a damaged last line in the log.
	Warnings(ctx context.Context) []string

	// Subscribe calls fn for every event until cancel is called. fn must not call
	// Close: Close waits for a callback in progress.
	Subscribe(fn func(Event)) (cancel func())
	Close() error
}
