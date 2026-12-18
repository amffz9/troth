package mcp

import "encoding/json"

// The tools. All of them only read what Troth holds; none runs anything or
// changes anything, and none reaches a database server.

const (
	toolListDatabases     = "list_databases"
	toolListObjects       = "list_objects"
	toolDescribeObject    = "describe_object"
	toolGetDefinition     = "get_definition"
	toolSearch            = "search"
	toolFindRelationships = "find_relationships"
)

// Size caps. Each cut is marked "truncated" in the answer.
const (
	defaultPage     = 100
	maxPage         = 500
	defaultHits     = 50
	maxHits         = 200
	maxQuery        = 128
	maxNameArg      = 512
	maxDefinition   = 64 << 10 // bytes of one definition
	maxExpression   = 4 << 10  // bytes of a default, computed column, check or filter
	maxListed       = 2000     // columns, indexes, keys and the like of one object
	defaultPathLen  = 4
	maxPathLen      = 6
	maxPaths        = 10
	maxResultBytes  = 2 << 20 // a whole answer
	maxArgumentSize = 16 << 10
)

var classes = []string{"table", "view", "procedure", "function", "synonym", "sequence", "trigger", "db-trigger"}

// Tool is one entry of tools/list.
type Tool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"` // 2025-06-18
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations *toolAnnotation `json:"annotations,omitempty"` // 2025-03-26 and later
}

type toolAnnotation struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

var readOnly = &toolAnnotation{ReadOnlyHint: true, IdempotentHint: true}

const databaseProp = `"database":{"type":"string","description":"The database's handle from list_databases."}`
const objectProps = `"schema":{"type":"string","description":"The schema. Needed only when the name is in more than one."},` +
	`"name":{"type":"string","description":"The object's name."},` +
	`"class":{"type":"string","enum":["table","view","procedure","function","synonym","sequence","trigger","db-trigger"],"description":"Needed only when objects of several classes share the name."},` +
	`"signature":{"type":"string","description":"The argument list of a routine, as list_objects gives it, such as \"integer, text\". Needed only when the name has overloads; name(arguments) works too."}`

// Tools is the tool list, the same for every session.
var Tools = []Tool{
	{
		Name: toolListDatabases, Title: "List shared databases",
		Description: "Lists the databases the user has shared with assistants in Troth, with each one's handle, connection label, " +
			"database name, engine and how fresh the structure Troth holds is. Other databases are never shown.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		Annotations: readOnly,
	},
	{
		Name: toolListObjects, Title: "List objects",
		Description: "Lists the names and classes of the objects Troth holds for one shared database, in pages. " +
			"Filter by schema, class or part of the name.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` + databaseProp + `,` +
			`"schema":{"type":"string"},` +
			`"class":{"type":"string","enum":["table","view","procedure","function","synonym","sequence","trigger","db-trigger"]},` +
			`"name":{"type":"string","description":"Part of the name, any case."},` +
			`"offset":{"type":"integer","minimum":0},` +
			`"limit":{"type":"integer","minimum":1,"maximum":500,"default":100}` +
			`},"required":["database"],"additionalProperties":false}`),
		Annotations: readOnly,
	},
	{
		Name: toolDescribeObject, Title: "Describe an object",
		Description: "Columns with types, nullability, defaults, identity and computed columns; keys, indexes, checks, " +
			"foreign keys in both directions and triggers of one object, from the detail Troth holds. " +
			"If Troth holds no detail of it, the answer says so; the user can open the object in Troth to load it.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` + databaseProp + `,` + objectProps +
			`},"required":["database","name"],"additionalProperties":false}`),
		Annotations: readOnly,
	},
	{
		Name: toolGetDefinition, Title: "Get a definition",
		Description: "The definition Troth holds of a view, procedure, function or trigger, or CREATE TABLE text generated " +
			"from a table's held detail. Says plainly when it is hidden from the login or not held.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` + databaseProp + `,` + objectProps +
			`},"required":["database","name"],"additionalProperties":false}`),
		Annotations: readOnly,
	},
	{
		Name: toolSearch, Title: "Search names",
		Description: "Finds objects and columns by name across the shared databases, from the names Troth holds.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` +
			`"query":{"type":"string","minLength":1,"maxLength":128},` +
			`"limit":{"type":"integer","minimum":1,"maximum":200,"default":50}` +
			`},"required":["query"],"additionalProperties":false}`),
		Annotations: readOnly,
	},
	{
		Name: toolFindRelationships, Title: "Find foreign-key paths",
		Description: "The shortest foreign-key paths between two tables of one shared database, following keys in either " +
			"direction, from the foreign keys Troth holds.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` + databaseProp + `,` +
			`"from":{"type":"object","properties":{"schema":{"type":"string"},"name":{"type":"string"}},"required":["name"],"additionalProperties":false},` +
			`"to":{"type":"object","properties":{"schema":{"type":"string"},"name":{"type":"string"}},"required":["name"],"additionalProperties":false},` +
			`"maxLength":{"type":"integer","minimum":1,"maximum":6,"default":4}` +
			`},"required":["database","from","to"],"additionalProperties":false}`),
		Annotations: readOnly,
	},
}

func knownTool(name string) bool {
	for _, t := range Tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

// toolsFor gives the list in the form a protocol revision knows.
func toolsFor(protocol string) []Tool {
	out := make([]Tool, len(Tools))
	copy(out, Tools)
	if protocol == protocolOld {
		for i := range out {
			out[i].Title, out[i].Annotations = "", nil
		}
	}
	return out
}

// ToolResult is the result of tools/call.
type ToolResult struct {
	Content           []TextContent   `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"` // 2025-06-18
	IsError           bool            `json:"isError,omitempty"`
}

type TextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// errorResult is a refusal or a problem with the call, as one sentence.
func errorResult(message string) ToolResult {
	return ToolResult{Content: []TextContent{{Type: "text", Text: message}}, IsError: true}
}
