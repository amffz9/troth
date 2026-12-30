package api

import (
	"context"
	"time"

	m "troth/internal/model"
)

// Editors is what the window uses to decide which editor workspaces may
// receive names (design/editor-plugins.md, §10.4). It is implemented by the
// language server in internal/editor/lsp. Nothing here reaches a database
// server, and nothing an editor sends can approve anything: every approval is
// a call from the window, made by the user.
//
// A root is a workspace root in the canonical form of scope.RootIdentity:
// "local:c:/work/shop", "local:/home/me/shop" or "wsl://Ubuntu/home/me/shop".
type Editors interface {
	// EditorGrants lists the approved roots.
	EditorGrants(ctx context.Context) []EditorGrant
	// MissingEditorPaths looks which files and folders of a root with a target
	// of their own are gone. It reads the disk, unlike the other calls here.
	MissingEditorPaths(ctx context.Context, root string) (EditorMissing, error)
	// EditorRequests lists roots that an editor asked to use and that wait for
	// the user. Requests are few (at most 16) and expire after 15 minutes.
	EditorRequests(ctx context.Context) []EditorRequest
	// ApproveEditorRequest grants a requested root with its default target.
	// The rules the editor sent with it count as reviewed. shownRules is the
	// fingerprint of the rule file the user was shown with the request
	// (EditorRequest.Rules), or "" when none was shown; the approval is
	// refused if the editor has since sent another one. Nil is for a caller
	// that shows the user no rules, such as the demo's own approvals.
	ApproveEditorRequest(ctx context.Context, id EditorRequestID, target EditorTarget, shownRules *string) (EditorGrant, error)
	// DismissEditorRequest drops a request without granting anything.
	DismissEditorRequest(ctx context.Context, id EditorRequestID) error
	// RevokeEditorGrant ends a grant. Editors lose its names at once, and
	// answers still being worked out are dropped.
	RevokeEditorGrant(ctx context.Context, root string) error
	// SetEditorTarget changes the default target of an approved root. Its
	// aliases, file overrides and reviewed rules stay.
	SetEditorTarget(ctx context.Context, root string, target EditorTarget) (EditorGrant, error)
	// SetEditorAlias binds an alias of .troth/scope.toml to a target, or
	// removes it when target is nil.
	SetEditorAlias(ctx context.Context, root, alias string, target *EditorTarget) (EditorGrant, error)
	// SetEditorPaths gives files and folders of a root a target of their own,
	// or takes it away when target is nil: all of them, or none if one cannot
	// be done. A file's own wins over everything; a folder's covers what is
	// below it, the nearest folder first, and wins over the shared rules. That
	// of the root itself (".") only stands in for the default target.
	SetEditorPaths(ctx context.Context, root string, paths []EditorPath, target *EditorTarget) (EditorGrant, error)
	// SetEditorChoices replaces the targets that are approved for a root
	// without being in use (EditorGrant.Choices).
	SetEditorChoices(ctx context.Context, root string, choices []EditorTarget) (EditorGrant, error)
	// ReviewEditorRules accepts the rule file whose fingerprint is given, as
	// shown in EditorGrant.Changed. It is refused if the editor has since sent
	// another one.
	ReviewEditorRules(ctx context.Context, root, fingerprint string) (EditorGrant, error)
	// SubscribeEditors calls fn whenever grants, requests or rule changes
	// change. fn must not block.
	SubscribeEditors(fn func(EditorEvent)) (cancel func())
	// OnEditorOpen calls fn when an editor asks the window to show an object
	// or a statement preview. Only objects of granted targets are passed.
	// fn reports whether the window will show it.
	OnEditorOpen(fn func(EditorOpen) bool) (cancel func())
}

// EditorTarget is a database an editor root is bound to.
type EditorTarget struct {
	Profile  m.ProfileID  `json:"profile"`
	Database m.DatabaseID `json:"database"`
	// Also lists further databases of the same connection whose names may be
	// used in qualified references such as Archive.dbo.Orders.
	Also []m.DatabaseID `json:"also"`
}

// EditorPath is a file or a folder of a root, by its root-relative path with
// forward slashes. The root itself is the folder ".".
type EditorPath struct {
	Path   string `json:"path"`
	Folder bool   `json:"folder"`
}

// EditorRule is one [[rule]] of .troth/scope.toml.
type EditorRule struct {
	Path   string   `json:"path"`
	Target string   `json:"target"`
	Also   []string `json:"also"`
	Line   int      `json:"line"`
}

// EditorRules is a rule file as it was read: its fingerprint (scope.Fingerprint)
// and its rules. A missing file has no rules.
type EditorRules struct {
	Fingerprint string       `json:"fingerprint"`
	Rules       []EditorRule `json:"rules"`
}

// EditorRulesChange is a rule file that differs from the reviewed one.
type EditorRulesChange struct {
	Rules EditorRules `json:"rules"`
	// Aliases and Paths are what the change touches (scope.Diff).
	Aliases []string `json:"aliases"`
	Paths   []string `json:"paths"`
	// Problem is set when the new file cannot be read. There is nothing to
	// review then; the root gives no names until the file is fixed.
	Problem string `json:"problem,omitempty"`
}

type EditorGrant struct {
	Root      string                  `json:"root"`
	RootLabel string                  `json:"rootLabel"` // the folder as a person reads it
	Client    string                  `json:"client"`    // the editor that asked, as it named itself
	Approved  time.Time               `json:"approved"`
	Target    EditorTarget            `json:"target"`    // the folder default
	Aliases   map[string]EditorTarget `json:"aliases"`   // aliases of the rule file
	Overrides map[string]EditorTarget `json:"overrides"` // root-relative file -> target
	Folders   map[string]EditorTarget `json:"folders"`   // root-relative folder, or "." -> target
	// Choices are further targets approved for this root. The editor's menu
	// offers them, with every target named above, for any file and folder.
	Choices []EditorTarget `json:"choices"`
	Rules   EditorRules    `json:"rules"` // the reviewed rule file
	// Changed is set while an editor has sent a rule file other than the
	// reviewed one. The root gives no names until it is reviewed.
	Changed *EditorRulesChange `json:"changed"`
	// Connected are the editors that have the folder open now, as they name
	// themselves.
	Connected []string `json:"connected"`
	// Revision advances with every change to the grant.
	Revision uint64 `json:"revision"`
}

// EditorMissing are the files and folders of a grant that are not on disk.
type EditorMissing struct {
	Paths []EditorPath `json:"paths"`
	// Unchecked says why nothing could be looked at, as a sentence.
	Unchecked string `json:"unchecked,omitempty"`
}

type EditorRequestID string

// EditorRequest is a root an editor asked to use: "PhpStorm wants to use
// Troth for C:\work\shop".
type EditorRequest struct {
	ID        EditorRequestID `json:"id"`
	Root      string          `json:"root"`
	RootLabel string          `json:"rootLabel"`
	Client    string          `json:"client"`
	// Paths are set when the editor asks for a target for these files and
	// folders only. Approving gives them a target of their own; a root that is
	// not granted yet is granted too, with the same default.
	Paths   []EditorPath `json:"paths,omitempty"`
	At      time.Time    `json:"at"`
	Expires time.Time    `json:"expires"`
	// Rules is the rule file the editor has sent for the root, if any.
	Rules *EditorRules `json:"rules"`
}

type EditorEvent struct {
	// Root is the root concerned, or empty when several may be.
	Root string `json:"root,omitempty"`
}

type EditorOpenKind string

const (
	EditorOpenObject  EditorOpenKind = "object"
	EditorOpenPreview EditorOpenKind = "preview"
	// EditorOpenRequest shows where a folder is approved, for a user who
	// asked in the editor to connect one. It approves nothing.
	EditorOpenRequest EditorOpenKind = "request"
)

// EditorOpen asks the window to show something. It never asks it to run.
type EditorOpen struct {
	Kind     EditorOpenKind `json:"kind"`
	Root     string         `json:"root"`
	Client   string         `json:"client"`
	Profile  m.ProfileID    `json:"profile"`
	Database m.DatabaseID   `json:"database"`
	Schema   string         `json:"schema,omitempty"` // for an object
	Name     string         `json:"name,omitempty"`
	Preview  *EditorPreview `json:"preview,omitempty"`
}

// EditorPreview is a statement as the editor holds it. It is shown, not run.
type EditorPreview struct {
	Text string `json:"text"`
	File string `json:"file"` // root-relative
	// Complete is false when the text has dynamic parts or could not be read
	// with certainty; such a text could not be run as it stands.
	Complete bool     `json:"complete"`
	Reasons  []string `json:"reasons"`
}

// EditorCatalogInfo says what an editor catalog stands on. A core implements
// it with the catalog itself (see internal/editor/lsp Catalogs).
type EditorCatalogInfo struct {
	// Problem says why no names may be given for the target, as a sentence:
	// not connected, another database under the name, not loaded. Empty when
	// the catalog may be used.
	Problem string `json:"problem"`
	// Missing is set when the connection or the database does not exist.
	Missing      bool   `json:"missing"`
	Connection   string `json:"connection"`   // the connection's label
	DatabaseName string `json:"databaseName"` // the target's own database
	ReadOnly     bool   `json:"readOnly"`
	// Generations has an entry for every database in the catalog. Any change
	// of one means that an answer worked out before it must be dropped.
	Generations map[m.DatabaseID]EditorGeneration `json:"-"`
	// Names are the names of the databases in Generations.
	Names map[m.DatabaseID]string `json:"-"`
}

// EditorGeneration changes whenever what is held of a database may have
// changed: another login, another database under the name, a new read.
type EditorGeneration struct {
	Session, Database, Validity, Names uint64
}
