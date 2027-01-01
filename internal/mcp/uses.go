package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
)

// find_uses: what would be touched by a change of an object. The foreign keys
// that point at it are exact. The definitions that name it are found by name
// in the text Troth holds (mentions.go), so the answer says what such a match
// cannot tell, and how many definitions it could not look into.

const (
	maxUses     = 200 // definitions in one answer
	maxUseLines = 20  // lines of one definition
)

// pointingKey is a foreign key that points at the object asked about.
type pointingKey struct {
	Name string `json:"name"`
	From endOut `json:"from"` // the table that holds the key
	// ToColumns are the columns of the object asked about.
	ToColumns []string `json:"toColumns"`
	Disabled  bool     `json:"disabled,omitempty"`
}

// namingDefinition is a definition whose text names the object.
type namingDefinition struct {
	objectRef
	Lines     []int `json:"lines"` // from 1, of the text get_definition gives
	MoreLines int   `json:"moreLines,omitempty"`
}

// definitionCoverage counts the definitions of the database by whether they
// could be searched.
type definitionCoverage struct {
	Held    int `json:"held"`
	NotHeld int `json:"notHeld"`
	// Hidden are withheld from the login; WithoutText have none, such as code
	// in an assembly.
	Hidden      int `json:"hidden,omitempty"`
	WithoutText int `json:"withoutText,omitempty"`
	// Old are those held that may have changed since they were read.
	Old     int    `json:"old,omitempty"`
	Message string `json:"message,omitempty"`
}

func findUses(ctx context.Context, st Structure, sc *scope, args json.RawMessage) outcome {
	var in struct {
		Database  string  `json:"database"`
		Schema    string  `json:"schema"`
		Name      string  `json:"name"`
		Class     string  `json:"class"`
		Signature *string `json:"signature"`
		Column    string  `json:"column"`
	}
	if err := decodeArgs(args, maxArgumentSize, &in); err != nil {
		return problem(err.Error())
	}
	e, refused := database(sc, in.Database)
	if refused != nil {
		return *refused
	}
	names, why := heldNames(ctx, st, e)
	if why != nil {
		return *why
	}
	o, wrong := findObject(names, in.Schema, in.Name, in.Class, in.Signature, e)
	if wrong != nil {
		return wrong.alone(e)
	}
	view, wrong := heldObject(ctx, st, e, o.Key, detailNotHeld)
	if wrong != nil {
		return wrong.alone(e)
	}
	column, message, wrong := columnOf(st, e, view, in.Column)
	if wrong != nil {
		return wrong.alone(e)
	}

	truncated := false
	objects := objectIndex(names)
	keys := []pointingKey{}
	for _, edge := range capped(keysPointingAt(view.ReferencedBy, column), &truncated) {
		ends := foreignKeyOf(edge, e.ref.Database, objects)
		keys = append(keys, pointingKey{Name: ends.Name, From: ends.From, ToColumns: ends.To.Columns, Disabled: ends.Disabled})
	}
	definitions, coverage := definitionsNaming(ctx, st, e, names, newMentioned(o, column, e))
	total := 0 // said only when it is more than the list shows
	if len(definitions) > maxUses {
		total, truncated = len(definitions), true
		definitions = definitions[:maxUses]
	}
	return success(struct {
		Notice      string             `json:"notice"`
		Database    string             `json:"database"`
		Object      objectRef          `json:"object"`
		Column      string             `json:"column,omitempty"`
		Message     string             `json:"message,omitempty"`
		ForeignKeys []pointingKey      `json:"foreignKeys"`
		Definitions []namingDefinition `json:"definitions"`
		Total       int                `json:"totalDefinitions,omitempty"`
		Truncated   bool               `json:"truncated"`
		Limits      string             `json:"limits"`
		Coverage    definitionCoverage `json:"coverage"`
		Basis       basis              `json:"basis"`
	}{dataNotice, e.handle, refOf(o), column, message, keys, definitions, total, truncated,
		limitsOf(names, o, column, e), coverage, basisOf(e)}, e)
}

// columnOf checks the column asked about against those held of the object, and
// returns its name as the database writes it. message says when there are none
// to check it against.
func columnOf(st Structure, e *entry, view api.ObjectView, asked string) (column, message string, wrong *objectProblem) {
	asked = strings.TrimSpace(asked)
	if asked == "" {
		return "", "", nil
	}
	if len(asked) > maxNameArg {
		return "", "", &objectProblem{message: "The column is too long."}
	}
	if parts, ok := writtenParts(asked); ok && len(parts) == 1 {
		asked = parts[0] // [Id] is Id
	}
	columns, known := heldColumns(st, e, view)
	if !known {
		return asked, "Troth holds no columns of this object, so whether it has this column was not checked.", nil
	}
	// The name as written first: two columns may differ by their case alone.
	if slices.Contains(columns, asked) {
		return asked, "", nil
	}
	if at := slices.IndexFunc(columns, func(name string) bool { return strings.EqualFold(name, asked) }); at >= 0 {
		return columns[at], "", nil
	}
	shown, _ := cut(asked, 80)
	return "", "", &objectProblem{message: fmt.Sprintf("No column named %q is held for this object. describe_object lists its columns.", shown)}
}

// heldColumns are the names of an object's columns, from its detail or else
// from the name list. known is false when Troth holds neither.
func heldColumns(st Structure, e *entry, view api.ObjectView) (columns []string, known bool) {
	if view.Detail != nil {
		for _, c := range view.Detail.Columns {
			columns = append(columns, c.Name)
		}
		return columns, true
	}
	outline, known := st.MCPOutline(e.ref.Profile, view.Key)
	for _, c := range outline.Columns {
		columns = append(columns, c.Name)
	}
	return columns, known
}

// keysPointingAt are the keys that refer to the column, or all without one.
func keysPointingAt(edges []m.Edge, column string) []m.Edge {
	if column == "" {
		return edges
	}
	var found []m.Edge
	for _, edge := range edges {
		if slices.ContainsFunc(edge.To.Columns, func(name string) bool { return strings.EqualFold(name, column) }) {
			found = append(found, edge)
		}
	}
	return found
}

// hasDefinitionText reports whether objects of a class are defined by a text
// that can name other objects.
func hasDefinitionText(class m.Class) bool {
	switch class {
	case m.ClassView, m.ClassProcedure, m.ClassFunction, m.ClassTrigger, m.ClassDBTrigger:
		return true
	}
	return false
}

// definitionsNaming searches every definition held of the database, except the
// object's own, and counts those it could and could not search.
func definitionsNaming(ctx context.Context, st Structure, e *entry, names api.NamesView, target mentioned) ([]namingDefinition, definitionCoverage) {
	found := []namingDefinition{}
	var coverage definitionCoverage
	for _, row := range names.Objects {
		o := row.Object
		if !hasDefinitionText(o.Key.Class) || o.Key == target.object.Key {
			continue
		}
		text, held := coverage.count(heldSource(ctx, st, e, o.Key))
		if !held {
			continue
		}
		if lines := target.linesIn(text, o); len(lines) > 0 {
			shown := clipList(lines, maxUseLines)
			found = append(found, namingDefinition{objectRef: refOf(o), Lines: shown, MoreLines: len(lines) - len(shown)})
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].before(found[j].objectRef) })
	coverage.Message = coverage.explained()
	return found, coverage
}

// heldSource is the source held of an object, or nil.
func heldSource(ctx context.Context, st Structure, e *entry, key m.ObjectKey) *api.SourceView {
	view, wrong := heldObject(ctx, st, e, key, sourceNotHeld)
	if wrong != nil {
		return nil
	}
	return view.Source
}

// count counts one definition, and returns its text when there is one to
// search. A source Troth generated is not the database's own text.
func (c *definitionCoverage) count(source *api.SourceView) (text string, held bool) {
	if source == nil || source.Generated {
		c.NotHeld++
		return "", false
	}
	switch source.Definition.State {
	case m.DefPresent:
		c.Held++
		if stateOf(source.Unit) == "stale" {
			c.Old++
		}
		return source.Definition.Text, true
	case m.DefHidden:
		c.Hidden++
	case m.DefAbsent:
		c.WithoutText++
	default: // being read, or the read failed
		c.NotHeld++
	}
	return "", false
}

// explained says what the counts mean for the answer, or "" when everything
// was searched and nothing is old.
func (c definitionCoverage) explained() string {
	var sentences []string
	if c.NotHeld > 0 {
		sentences = append(sentences, `This answer is partial: the definitions not held were not searched. `+
			`The user can read them in Troth with "Read all details" on the database's menu.`)
	}
	if c.Hidden > 0 {
		sentences = append(sentences, "The hidden ones are withheld from the login Troth uses, so they cannot be searched.")
	}
	if c.Old > 0 {
		sentences = append(sentences, "The old ones may have changed since Troth read them.")
	}
	return strings.Join(sentences, " ")
}

// limitsOf says what a match by name does not prove and cannot see, as far as
// it concerns this object.
func limitsOf(names api.NamesView, o m.Object, column string, e *entry) string {
	proof := "Definitions are found by name in their text, which is not proof: "
	unseen := []string{"dynamic SQL", "names built at run time", "use through a synonym"}
	switch {
	case column != "":
		proof += "a column of another table can have the same name."
		unseen = append(unseen, "SELECT *")
	case o.Schema != "":
		proof += "a column, an alias, or an object of another schema (where the text writes no schema) can have the same name."
	default:
		proof += "a column or an alias can have the same name."
	}
	switch o.Key.Class {
	case m.ClassFunction, m.ClassSequence:
		unseen = append(unseen, "defaults, checks and computed columns of tables")
	}
	if o.Key.Class == m.ClassSequence && engineOf(e.held.Engine) == m.EnginePostgres {
		unseen = append(unseen, "names in quotes, as in nextval('name')")
	}
	limits := proof + " Not seen: " + strings.Join(unseen, ", ") + "."
	if hasOverloads(names, o) {
		limits += " Its overloads are not told apart."
	}
	return limits
}

// hasOverloads reports whether another routine has the object's schema and name.
func hasOverloads(names api.NamesView, o m.Object) bool {
	return slices.ContainsFunc(names.Objects, func(row api.ObjectRow) bool {
		other := row.Object
		return other.Key != o.Key && other.Key.Class == o.Key.Class && other.Schema == o.Schema && other.Name == o.Name
	})
}
