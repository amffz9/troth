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
	NotApproved  IdentityState = "not-approved"
	Matching     IdentityState = "matching"
	Changed      IdentityState = "changed"
	CannotVerify IdentityState = "cannot-verify"
	NotListed    IdentityState = "not-listed"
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
	ID            m.DatabaseID  `json:"id"`
	Name          string        `json:"name"`
	Environment   m.Environment `json:"environment"`
	Identity      IdentityState `json:"identity"`
	Availability  Availability  `json:"availability"`
	EngineState   string        `json:"engineState"` // engine's own word
	Coverage      m.Coverage    `json:"coverage"`
	Names         Unit          `json:"names"`
	Counts        string        `json:"counts"` // ready-made honest wording
	Introspection Introspection `json:"introspection"`
	Show          Decision      `json:"show"`
	Read          Decision      `json:"read"`
	Search        Decision      `json:"search"`
}

// Introspection is how much of the structure behind the names is held, and
// whether the rest is being read in the background. The numbers describe what
// is held now, not what a run once read.
type Introspection struct {
	Running  bool   `json:"running"`
	Stopping bool   `json:"stopping"` // stop was asked; the last batch is being read
	Total    int    `json:"total"`    // objects listed, without constraints
	Current  int    `json:"current"`  // read, and nothing known that makes them old
	Failed   int    `json:"failed"`   // could not be read
	Note     string `json:"note"`     // why the last run ended before everything was read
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
	NeedsReview       bool               `json:"needsReview"` // something awaits the approval panel
	Databases         []DatabaseView     `json:"databases"`
}

// CertificateChange names both certificates by their hex SHA-256.
type CertificateChange struct {
	Remembered string `json:"remembered"`
	Presented  string `json:"presented"`
}

type ProfileInput struct {
	Profile      m.Profile `json:"profile"`
	Password     string    `json:"password"` // empty keeps the stored one
	SavePassword bool      `json:"savePassword"`
}

type ApprovalGroup string

const (
	GroupChanged      ApprovalGroup = "changed"
	GroupRenamed      ApprovalGroup = "renamed"
	GroupNew          ApprovalGroup = "new"
	GroupCannotVerify ApprovalGroup = "cannot-verify"
	GroupNotListed    ApprovalGroup = "not-listed"
	GroupUnchanged    ApprovalGroup = "unchanged"
)

type ApprovalRow struct {
	ID          m.DatabaseID        `json:"id"`
	Group       ApprovalGroup       `json:"group"`
	Approved    *m.DatabaseEvidence `json:"approved"` // nil when never approved
	Observed    *m.DatabaseEvidence `json:"observed"` // nil when not listed
	Differences []string            `json:"differences"`
	Strength    string              `json:"strength"`
	Environment m.Environment       `json:"environment"`
	CanApprove  bool                `json:"canApprove"`
	Reason      string              `json:"reason,omitempty"` // why it cannot be approved, or what approving means
	// EvidenceToken must be sent back; approval is refused if the evidence moved on.
	EvidenceToken string     `json:"evidenceToken"`
	ApprovedAt    *time.Time `json:"approvedAt,omitempty"`
}

type ApprovalView struct {
	Profile   m.ProfileID   `json:"profile"`
	Principal string        `json:"principal"`
	Rows      []ApprovalRow `json:"rows"`
}

type ApproveItem struct {
	ID            m.DatabaseID  `json:"id"`
	EvidenceToken string        `json:"evidenceToken"`
	Environment   m.Environment `json:"environment"`
}

type ObjectRow struct {
	Object m.Object  `json:"object"`
	State  UnitState `json:"state"` // detail state, or no-longer-listed / dropped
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
	Profile     m.ProfileID   `json:"profile"`
	Connection  string        `json:"connection"`
	Database    string        `json:"database"`
	Environment m.Environment `json:"environment"`
	Object      m.Object      `json:"object"`
	Mark        Mark          `json:"mark"`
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
}

// Core is implemented by internal/core. Calls that read block until the read is
// published, refused or failed; progress is visible meanwhile through events.
// Read failures appear in the returned view, not as an error.
type Core interface {
	Connections(ctx context.Context) []ConnectionView
	SaveConnection(ctx context.Context, in ProfileInput) (ConnectionView, error)
	DeleteConnection(ctx context.Context, id m.ProfileID) error
	Connect(ctx context.Context, id m.ProfileID, password string) (ConnectionView, error)
	Disconnect(ctx context.Context, id m.ProfileID) error
	RefreshServer(ctx context.Context, id m.ProfileID) (ConnectionView, error)
	// AcceptCertificate remembers the presented certificate of a
	// CertificateChange in place of the old one. It is refused if the server
	// presented another one since. It does not connect.
	AcceptCertificate(ctx context.Context, id m.ProfileID, presented string) (ConnectionView, error)

	Approval(ctx context.Context, id m.ProfileID) (ApprovalView, error)
	Approve(ctx context.Context, id m.ProfileID, items []ApproveItem) (ApprovalView, error)
	SetEnvironment(ctx context.Context, id m.ProfileID, db m.DatabaseID, env m.Environment) error

	Names(ctx context.Context, id m.ProfileID, db m.DatabaseID) (NamesView, error)     // held view, no I/O
	LoadNames(ctx context.Context, id m.ProfileID, db m.DatabaseID) (NamesView, error) // reads
	// Introspect reads every object that is missing or out of date, in the
	// background. LoadNames starts it by itself, and then everything that was
	// read before the names is read again too.
	Introspect(ctx context.Context, id m.ProfileID, db m.DatabaseID) error
	StopIntrospection(ctx context.Context, id m.ProfileID, db m.DatabaseID) error
	FocusGained(ctx context.Context) // automatic refresh; never touches live or unset

	OpenObject(ctx context.Context, id m.ProfileID, key m.ObjectKey) (ObjectView, error) // reads live
	Object(ctx context.Context, id m.ProfileID, key m.ObjectKey) (ObjectView, error)     // held view, no I/O
	CloseObject(ctx context.Context, id m.ProfileID, key m.ObjectKey)
	Source(ctx context.Context, id m.ProfileID, key m.ObjectKey) (SourceView, error)

	Search(ctx context.Context, query string, limit int) SearchView
	Details(ctx context.Context, id m.ProfileID, db m.DatabaseID, key *m.ObjectKey) (DetailsView, error)
	Verify(ctx context.Context, id m.ProfileID, db m.DatabaseID) (VerifyView, error)

	// Warnings lists problems with the program's own files that the user should
	// know about, such as a damaged last line in the approval log.
	Warnings(ctx context.Context) []string

	// Subscribe calls fn for every event until cancel is called. fn must not call
	// Close: Close waits for a callback in progress.
	Subscribe(fn func(Event)) (cancel func())
	Close() error
}
