package mcp

import "encoding/json"

// The tools. All but suggest_sql only read what Troth holds; that one leaves a
// text for the person to look at (suggest.go). None runs anything or changes a
// database, and none reaches a database server.

const (
	toolListDatabases     = "list_databases"
	toolListObjects       = "list_objects"
	toolDescribeObject    = "describe_object"
	toolGetDefinition     = "get_definition"
	toolSearch            = "search"
	toolFindRelationships = "find_relationships"
	toolFindUses          = "find_uses"
	toolSuggestSQL        = "suggest_sql"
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
	// maxSuggestionSize is the same for suggest_sql: its longest text, each
	// byte of which JSON can write as six, and room for the rest.
	maxSuggestionSize = 6*maxSuggestedSQL + maxArgumentSize
)

// maxArguments is how large the arguments of a tool may be, in bytes.
func maxArguments(tool string) int {
	if tool == toolSuggestSQL {
		return maxSuggestionSize
	}
	return maxArgumentSize
}

// classes are the kinds of object a call can ask for. classEnum is the same
// list as a JSON schema writes it.
var classes = []string{"table", "view", "procedure", "function", "synonym", "sequence", "trigger", "db-trigger", "constraint"}

const classEnum = `"enum":["table","view","procedure","function","synonym","sequence","trigger","db-trigger","constraint"]`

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

// leavesSomething is for a tool that puts something before the person each
// time it is called, and touches no database.
var leavesSomething = &toolAnnotation{}

// The descriptions are what an assistant reads before it calls a tool: what
// the tool gives, what to put in, and what it does not do. Keep them short.

const databaseProp = `"database":{"type":"string","description":"A handle from list_databases. A database name works while only one shared database has it."}`
const nameProp = `"name":{"type":"string","description":"The name, any case. dbo.Orders and [dbo].[Orders] work too."}`
const objectProps = `"schema":{"type":"string","description":"Needed only when the name is in several schemas."},` + nameProp + `,` +
	`"class":{"type":"string",` + classEnum + `,"description":"Needed only when objects of several classes share the name."},` +
	`"signature":{"type":"string","description":"A routine's argument list as list_objects gives it, such as \"integer, text\". Needed only for overloads; name(arguments) works too."}`

// namesProp is for the tools that can be asked about several objects at once.
const namesProp = `"names":{"type":"array","items":{"type":"string"},"minItems":1,"maxItems":8,"description":"Several objects in one call, instead of name: up to 8, each written as in name. schema and class then hold for all of them."}`
const tableProp = `{"type":"object","properties":{"schema":{"type":"string"},` + nameProp + `},"required":["name"],"additionalProperties":false}`

// Tools is the tool list, the same for every session.
var Tools = []Tool{
	{
		Name: toolListDatabases, Title: "List shared databases",
		Description: "The databases the user shared with assistants in Troth. Each has a handle for the other tools, " +
			"its connection, name and engine, and how fresh its structure is. Start here. Other databases are never shown.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		Annotations: readOnly,
	},
	{
		Name: toolListObjects, Title: "List objects",
		Description: "The names and classes of one database's objects, in pages. Filter by schema, class or part of the name. " +
			"Constraints are listed only with class constraint.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` + databaseProp + `,` +
			`"schema":{"type":"string"},` +
			`"class":{"type":"string",` + classEnum + `},` +
			`"name":{"type":"string","description":"Part of the name, any case. No wildcards."},` +
			`"offset":{"type":"integer","minimum":0},` +
			`"limit":{"type":"integer","minimum":1,"maximum":500,"default":100}` +
			`},"required":["database"],"additionalProperties":false}`),
		Annotations: readOnly,
	},
	{
		Name: toolDescribeObject, Title: "Describe an object",
		Description: "An object's columns with types, nullability, defaults, identity and computed columns, and its keys, indexes, " +
			"checks, triggers and foreign keys in both directions. Give name, or names for up to 8 objects at once: a wrong name " +
			"then gets its own error and the rest are answered. When Troth has not read its detail, the answer says so " +
			"and gives the columns and keys it has; the user can open the object in Troth to load the rest.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` + databaseProp + `,` + namesProp + `,` + objectProps +
			`},"required":["database"],"additionalProperties":false}`),
		Annotations: readOnly,
	},
	{
		Name: toolGetDefinition, Title: "Get a definition",
		Description: "The SQL of a view, procedure, function or trigger as Troth holds it, or CREATE TABLE text made from a " +
			"table's detail. Give name, or names for up to 8 objects at once: a wrong name then gets its own error and the rest " +
			"are answered. Says when a definition is hidden from the login or not held.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` + databaseProp + `,` + namesProp + `,` + objectProps +
			`},"required":["database"],"additionalProperties":false}`),
		Annotations: readOnly,
	},
	{
		Name: toolSearch, Title: "Search names",
		Description: "Finds objects and columns by name in every shared database at once. A name fits when it holds every " +
			"word of the query, in any order and any case.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` +
			`"query":{"type":"string","minLength":1,"maxLength":128,"description":"One or more parts of a name, parted by spaces, % or *, such as \"order line\" or \"tbl%pos\"."},` +
			`"limit":{"type":"integer","minimum":1,"maximum":200,"default":50}` +
			`},"required":["query"],"additionalProperties":false}`),
		Annotations: readOnly,
	},
	{
		Name: toolFindRelationships, Title: "Find foreign-key paths",
		Description: "The shortest foreign-key paths between two tables of one database, following keys in either direction. " +
			"Use it to work out joins.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` + databaseProp + `,` +
			`"from":` + tableProp + `,` +
			`"to":` + tableProp + `,` +
			`"maxLength":{"type":"integer","minimum":1,"maximum":6,"default":4}` +
			`},"required":["database","from","to"],"additionalProperties":false}`),
		Annotations: readOnly,
	},
	{
		Name: toolFindUses, Title: "Find what uses an object",
		Description: "What a change to an object, or to one of its columns, could break: the foreign keys that point at it, and the " +
			"views, procedures, functions and triggers whose text names it, with line numbers. Foreign keys are exact; the rest is " +
			"a match by name, and limits says what it can miss. coverage says how many definitions could be searched. " +
			"get_definition gives the text; describe_object gives the object's own keys, indexes and checks.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` + databaseProp + `,` + objectProps + `,` +
			`"column":{"type":"string","description":"Only uses of this column: keys that point at it, and definitions that name both the object and the column."}` +
			`},"required":["database","name"],"additionalProperties":false}`),
		Annotations: readOnly,
	},
	{
		Name: toolSuggestSQL, Title: "Suggest SQL to the user",
		Description: "Offers the user an SQL text for one shared database, instead of printing it for them to copy. Troth shows " +
			"them that it waits; it runs only if they open it and run it themselves. Troth does not check the text, and you are " +
			"not told whether it was run, or its result. At most 10 suggestions wait at a time.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` + databaseProp + `,` +
			`"sql":{"type":"string","minLength":1,"description":"The SQL, in the database's own dialect. At most 64 KB."},` +
			`"title":{"type":"string","description":"A few words that name it, such as \"Unpaid orders by customer\". Cut to 60 characters."},` +
			`"why":{"type":"string","description":"One sentence for the user: what it answers or changes. Cut to 200 characters."}` +
			`},"required":["database","sql"],"additionalProperties":false}`),
		Annotations: leavesSomething,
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
