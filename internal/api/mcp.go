package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	m "troth/internal/model"
)

// MCP is what the window uses to let AI assistants read database structure
// that Troth already holds, through `troth mcp` (internal/mcp). It is off by
// default. Only databases the user approved one by one are ever visible, and
// only their held names, details, definitions and foreign keys: no SQL is
// run, no row data is given, and nothing is read from a database server
// because of an assistant. Every approval is a call from the window, made by
// the user; nothing an assistant sends can approve anything. An assistant can
// suggest an SQL text, which does nothing until the user opens and runs it.
//
// "Connected" means that at least one assistant session is open on the link.
type MCP interface {
	// MCPState is the switch, the approved databases with whether each can be
	// used now, and the open sessions.
	MCPState(ctx context.Context) MCPState
	// SetMCPEnabled turns MCP on or off. Turning it off ends every session at
	// once and refuses calls still being answered.
	SetMCPEnabled(ctx context.Context, enabled bool) (MCPState, error)
	// ApproveMCPDatabase lets assistants read the held structure of one
	// database, as the database Troth remembers under it now. It is refused
	// while Troth does not know which database answers there. Approving a
	// database whose identity changed approves the new one.
	ApproveMCPDatabase(ctx context.Context, profile m.ProfileID, database m.DatabaseID) (MCPState, error)
	// RevokeMCPDatabase ends an approval. Calls still being answered for it
	// are refused.
	RevokeMCPDatabase(ctx context.Context, profile m.ProfileID, database m.DatabaseID) (MCPState, error)
	// EndMCPSession closes one assistant session. That assistant's `troth mcp`
	// does not connect again until it is restarted.
	EndMCPSession(ctx context.Context, id MCPSessionID) error
	// TakeMCPSuggestion gives the SQL text of a suggestion to the window, which
	// opens it, and takes it off the list of those that wait. It runs nothing.
	TakeMCPSuggestion(ctx context.Context, id MCPSuggestionID) (MCPSuggestedSQL, error)
	// DismissMCPSuggestions forgets the suggestions named. One that is not
	// there any more is passed over.
	DismissMCPSuggestions(ctx context.Context, ids []MCPSuggestionID) MCPState
	// SubscribeMCP calls fn whenever the state may have changed. fn must not
	// block.
	SubscribeMCP(fn func(MCPEvent)) (cancel func())
}

type MCPSessionID string

type MCPState struct {
	Enabled bool `json:"enabled"`
	// Connected is set while at least one assistant session is open.
	Connected bool          `json:"connected"`
	Databases []MCPDatabase `json:"databases"`
	Sessions  []MCPSession  `json:"sessions"`
	// Suggestions are the SQL texts that wait for the user, the oldest first.
	Suggestions []MCPSuggestion `json:"suggestions"`
	// Stopped says what turned MCP off last, while it is off. Nil when it was
	// not turned off since Troth started.
	Stopped *MCPStop `json:"stopped"`
	// Command is how an assistant starts this Troth's MCP side: the program
	// and its arguments. It is for the user to copy into the assistant's
	// settings, and is never given to an assistant. Empty when not known.
	Command []string `json:"command,omitempty"`
	// Problem is set when the permissions file cannot be used. MCP stays off
	// and nothing can be approved until it is fixed or removed.
	Problem string `json:"problem,omitempty"`
}

type MCPStop struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
}

// MCPDatabase is one approved database.
type MCPDatabase struct {
	Profile    m.ProfileID  `json:"profile"`
	Database   m.DatabaseID `json:"database"`
	Connection string       `json:"connection"` // the connection's label
	Name       string       `json:"name"`
	Approved   time.Time    `json:"approved"`
	// Shared is set when assistants can read its held structure now.
	Shared bool `json:"shared"`
	// Problem says why not, as a sentence.
	Problem string `json:"problem,omitempty"`
	// IdentityChanged is set when another database answers under the name
	// than the one approved. It stays hidden from assistants until it is
	// approved again.
	IdentityChanged bool `json:"identityChanged"`
	// Missing is set when Troth no longer has the connection or database.
	Missing bool `json:"missing"`
}

// MCPSession is one assistant connected through `troth mcp`.
type MCPSession struct {
	ID MCPSessionID `json:"id"`
	// Client and ClientVersion are what the assistant called itself in
	// MCP's initialize. They are not proof of anything.
	Client        string     `json:"client"`
	ClientVersion string     `json:"clientVersion"`
	Protocol      string     `json:"protocol"` // the MCP revision in use
	Since         time.Time  `json:"since"`
	Calls         int        `json:"calls"`
	LastTool      string     `json:"lastTool,omitempty"`
	LastAt        *time.Time `json:"lastAt,omitempty"`
	// Recent are the latest calls, newest last, at most 100. They are kept in
	// memory only; arguments and results are never kept.
	Recent []MCPCall `json:"recent"`
}

type MCPCall struct {
	Tool string `json:"tool"`
	// Database is "connection / database" for an approved database, empty
	// when the call named none or named one that is not shared.
	Database string    `json:"database,omitempty"`
	At       time.Time `json:"at"`
	Refused  bool      `json:"refused"`
}

type MCPSuggestionID string

// MCPSuggestion is an SQL text an assistant suggested for a shared database,
// without the text. Everything in it that is not an id comes from the
// assistant: it is data to show, and proof of nothing.
type MCPSuggestion struct {
	ID       MCPSuggestionID `json:"id"`
	Profile  m.ProfileID     `json:"profile"`
	Database m.DatabaseID    `json:"database"`
	// Assistant is what the assistant called itself, or empty.
	Assistant string    `json:"assistant"`
	Title     string    `json:"title"` // may be empty
	Why       string    `json:"why"`   // may be empty
	At        time.Time `json:"at"`
}

// MCPSuggestedSQL is a suggestion with its text, for the user to read and run.
type MCPSuggestedSQL struct {
	MCPSuggestion
	SQL string `json:"sql"`
}

type MCPEvent struct {
	// Reason is "switch", "approvals", "sessions", "calls", "suggestions" or
	// "catalog".
	Reason string `json:"reason"`
}

// MCPHeld is what a core holds of one database, as the MCP server needs it to
// decide whether assistants may see it. Building it does no I/O.
type MCPHeld struct {
	Profile    m.ProfileID  `json:"profile"`
	Database   m.DatabaseID `json:"database"`
	Connection string       `json:"connection"` // the connection's label, for the window
	// AssistantConnection is what assistants are told the connection is
	// called: MCPConnectionName of its profile, never its host or file.
	AssistantConnection string `json:"-"`
	Name                string `json:"name"`
	Engine              string `json:"engine"`
	// Identity is MCPIdentity of the remembered evidence; empty when nothing
	// is remembered.
	Identity string `json:"identity"`
	// Known is set when the database that answers is the remembered one, as
	// far as Troth knows: not changed, listed, and not unknown.
	Known bool `json:"known"`
	// Problem says why no structure may be given now, or is empty.
	Problem   string     `json:"problem,omitempty"`
	Connected bool       `json:"connected"`
	Names     Unit       `json:"names"`
	Coverage  m.Coverage `json:"coverage"`
	// Generation changes whenever what is held may have changed.
	Generation EditorGeneration `json:"-"`
}

// MCPIdentity is a short fingerprint of a remembered database identity: the
// GUID, creation date and server, and the name only when there is no GUID. It
// changes when another database is accepted under the same entry.
func MCPIdentity(e *m.DatabaseEvidence) string {
	if e == nil {
		return ""
	}
	h := sha256.New()
	guid := ""
	if e.GUID != nil {
		guid = *e.GUID
	}
	for _, part := range []string{guid, e.CreateDate, e.ServerName} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	if guid == "" {
		h.Write([]byte(e.Name))
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// MCPNoNames is the problem of a database whose names Troth does not hold.
// It is one of the few sentences an assistant may be given as it is.
const MCPNoNames = "Troth holds no names of this database. The user can load them in Troth."

// MCPConnectionName is what assistants are told a connection is called. The
// form names a connection after its host when it is given no label, and
// assistants are never told hosts or file paths, so a label that holds the
// host, the file or the file's name gives way to the tag, and a tag that
// does too to a name made from the connection's id.
func MCPConnectionName(p m.Profile) string {
	for _, name := range []string{p.Label, p.Tag} {
		if name = strings.TrimSpace(name); name != "" && !tellsWhere(name, p) {
			return name
		}
	}
	sum := sha256.Sum256([]byte(p.ID))
	return "connection " + hex.EncodeToString(sum[:3])
}

// tellsWhere reports whether a name holds the profile's host or file.
func tellsWhere(name string, p m.Profile) bool {
	lower := strings.ToLower(name)
	places := []string{p.Host, p.TLSName, p.File}
	if p.File != "" {
		places = append(places, p.File[strings.LastIndexAny(p.File, `/\`)+1:]) // the file's name, whichever system wrote it
	}
	for _, place := range places {
		if place = strings.ToLower(strings.TrimSpace(place)); place != "" && place != "." && strings.Contains(lower, place) {
			return true
		}
	}
	return false
}
