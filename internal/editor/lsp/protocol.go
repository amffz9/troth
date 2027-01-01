package lsp

import "encoding/json"

// The parts of LSP 3.17 that Troth uses. Field names follow the specification.

type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

type Location struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
}

type TextDocumentIdentifier struct {
	URI string `json:"uri"`
}

type TextDocumentItem struct {
	URI        string `json:"uri"`
	LanguageID string `json:"languageId"`
	Version    int    `json:"version"`
	Text       string `json:"text"`
}

type VersionedTextDocumentIdentifier struct {
	URI     string `json:"uri"`
	Version int    `json:"version"`
}

type ContentChange struct {
	Range *Range `json:"range,omitempty"`
	Text  string `json:"text"`
}

type DidOpenParams struct {
	TextDocument TextDocumentItem `json:"textDocument"`
}

type DidChangeParams struct {
	TextDocument   VersionedTextDocumentIdentifier `json:"textDocument"`
	ContentChanges []ContentChange                 `json:"contentChanges"`
}

type DidCloseParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

type TextDocumentPositionParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
}

type WorkspaceFolder struct {
	URI  string `json:"uri"`
	Name string `json:"name"`
}

type ClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// ClientCapabilities holds the few capabilities Troth reads.
type ClientCapabilities struct {
	General struct {
		PositionEncodings []string `json:"positionEncodings,omitempty"`
	} `json:"general"`
	TextDocument struct {
		Completion struct {
			DynamicRegistration bool `json:"dynamicRegistration,omitempty"`
		} `json:"completion"`
		Hover struct {
			DynamicRegistration bool `json:"dynamicRegistration,omitempty"`
		} `json:"hover"`
		Definition struct {
			DynamicRegistration bool `json:"dynamicRegistration,omitempty"`
		} `json:"definition"`
	} `json:"textDocument"`
	// Workspace says which lists the editor asks for again when told that
	// they changed.
	Workspace struct {
		SemanticTokens struct {
			RefreshSupport bool `json:"refreshSupport,omitempty"`
		} `json:"semanticTokens"`
		Diagnostics struct {
			RefreshSupport bool `json:"refreshSupport,omitempty"`
		} `json:"diagnostics"`
	} `json:"workspace"`
}

type InitializeParams struct {
	ProcessID             *int               `json:"processId"`
	ClientInfo            *ClientInfo        `json:"clientInfo,omitempty"`
	RootURI               *string            `json:"rootUri,omitempty"`
	Capabilities          ClientCapabilities `json:"capabilities"`
	InitializationOptions json.RawMessage    `json:"initializationOptions,omitempty"`
	WorkspaceFolders      []WorkspaceFolder  `json:"workspaceFolders,omitempty"`
}

// Options are what an editor plugin configures, in initializationOptions or
// with troth/configure.
type Options struct {
	// Builders are the query builder methods that take SQL. No method is
	// assumed to take SQL unless it is listed here.
	Builders []BuilderOption `json:"builders,omitempty"`
	// SpaceTrigger adds a space to the completion trigger characters. It is
	// read at initialize only.
	SpaceTrigger bool `json:"spaceTrigger,omitempty"`
	// FullNames writes tables as Database.schema.Table.
	FullNames bool `json:"fullNames,omitempty"`
	// Dialects say how to read SQL where there is no database.
	Dialects []DialectOption `json:"dialects,omitempty"`
}

type BuilderOption struct {
	Method   string `json:"method"`
	Argument int    `json:"argument"`
	Kind     string `json:"kind"` // table | columns | condition | raw
}

type CompletionOptions struct {
	TriggerCharacters []string `json:"triggerCharacters,omitempty"`
	ResolveProvider   bool     `json:"resolveProvider"`
}

type TextDocumentSyncOptions struct {
	OpenClose bool `json:"openClose"`
	Change    int  `json:"change"` // 2: incremental
}

type ServerCapabilities struct {
	PositionEncoding   string                  `json:"positionEncoding,omitempty"`
	TextDocumentSync   TextDocumentSyncOptions `json:"textDocumentSync"`
	CompletionProvider *CompletionOptions      `json:"completionProvider,omitempty"`
	HoverProvider      bool                    `json:"hoverProvider,omitempty"`
	DefinitionProvider bool                    `json:"definitionProvider,omitempty"`
	// SemanticTokensProvider is Troth's colouring of SQL (tokens.go).
	SemanticTokensProvider *SemanticTokensOptions `json:"semanticTokensProvider,omitempty"`
	DiagnosticProvider     *DiagnosticOptions     `json:"diagnosticProvider,omitempty"`
	CodeActionProvider     *CodeActionOptions     `json:"codeActionProvider,omitempty"`
	Workspace              *struct {
		WorkspaceFolders struct {
			Supported           bool `json:"supported"`
			ChangeNotifications bool `json:"changeNotifications"`
		} `json:"workspaceFolders"`
	} `json:"workspace,omitempty"`
}

type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// InitializeResult carries Troth's link status beside the standard fields.
type InitializeResult struct {
	Capabilities ServerCapabilities `json:"capabilities"`
	ServerInfo   ServerInfo         `json:"serverInfo"`
	Troth        LinkStatus         `json:"troth"`
}

// LinkStatus says whether Troth itself is reachable.
type LinkStatus struct {
	State   string `json:"state"` // running | not-running (a proxy of Troth 0.5.1 or older also said restart-needed)
	Message string `json:"message"`
}

type CompletionContext struct {
	TriggerKind      int    `json:"triggerKind"`
	TriggerCharacter string `json:"triggerCharacter,omitempty"`
}

type CompletionParams struct {
	TextDocumentPositionParams
	Context *CompletionContext `json:"context,omitempty"`
}

type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

// TextDocumentEdit changes one document, if it still has this version.
type TextDocumentEdit struct {
	TextDocument VersionedTextDocumentIdentifier `json:"textDocument"`
	Edits        []TextEdit                      `json:"edits"`
}

// WorkspaceEdit always names the version of the document it was made for, so
// "changes", the form of LSP without versions, is not used.
type WorkspaceEdit struct {
	DocumentChanges []TextDocumentEdit `json:"documentChanges"`
}

type CodeActionOptions struct {
	CodeActionKinds []string `json:"codeActionKinds"`
}

type CodeActionContext struct {
	Only []string `json:"only,omitempty"` // the kinds wanted; empty for all
}

type CodeActionParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Range        Range                  `json:"range"`
	Context      CodeActionContext      `json:"context"`
}

type CodeAction struct {
	Title string        `json:"title"`
	Kind  string        `json:"kind"`
	Edit  WorkspaceEdit `json:"edit"`
}

type CompletionItemLabelDetails struct {
	Detail      string `json:"detail,omitempty"`
	Description string `json:"description,omitempty"`
}

type MarkupContent struct {
	Kind  string `json:"kind"` // plaintext | markdown
	Value string `json:"value"`
}

type CompletionItem struct {
	Label         string                      `json:"label"`
	LabelDetails  *CompletionItemLabelDetails `json:"labelDetails,omitempty"`
	Kind          int                         `json:"kind,omitempty"`
	Detail        string                      `json:"detail,omitempty"`
	Documentation *MarkupContent              `json:"documentation,omitempty"`
	SortText      string                      `json:"sortText,omitempty"`
	FilterText    string                      `json:"filterText,omitempty"`
	TextEdit      *TextEdit                   `json:"textEdit,omitempty"`
	Data          *ItemData                   `json:"data,omitempty"`
}

// ItemData travels with an item so that completionItem/resolve can describe
// it without looking anything up.
type ItemData struct {
	Origin    string   `json:"origin,omitempty"`
	Freshness string   `json:"freshness,omitempty"`
	Type      string   `json:"type,omitempty"`
	Facts     []string `json:"facts,omitempty"`
	Notes     []string `json:"notes,omitempty"`
}

type CompletionList struct {
	IsIncomplete bool             `json:"isIncomplete"`
	Items        []CompletionItem `json:"items"`
}

type Hover struct {
	Contents MarkupContent `json:"contents"`
	Range    *Range        `json:"range,omitempty"`
}

type Registration struct {
	ID              string `json:"id"`
	Method          string `json:"method"`
	RegisterOptions any    `json:"registerOptions,omitempty"`
}

type RegistrationParams struct {
	Registrations []Registration `json:"registrations"`
}

type WorkspaceFoldersChangeEvent struct {
	Added   []WorkspaceFolder `json:"added"`
	Removed []WorkspaceFolder `json:"removed"`
}

type DidChangeWorkspaceFoldersParams struct {
	Event WorkspaceFoldersChangeEvent `json:"event"`
}

type CancelParams struct {
	ID json.RawMessage `json:"id"`
}

// LSP completion item kinds used here.
const (
	kindMethod        = 2
	kindFunction      = 3
	kindField         = 5
	kindVariable      = 6
	kindClass         = 7
	kindInterface     = 8
	kindModule        = 9
	kindKeyword       = 14
	kindSnippet       = 15
	kindReference     = 18
	kindFolder        = 19
	kindStruct        = 22
	kindTypeParameter = 25
)
