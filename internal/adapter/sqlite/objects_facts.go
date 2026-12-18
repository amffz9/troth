package sqlite

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"troth/internal/model"
)

// objectFacts is everything one read found about one table or view.
type objectFacts struct {
	object      schemaObject
	kind        tableKind
	columns     []columnRow
	unreadable  *unreadable // set when the columns cannot be read
	indexes     []indexFacts
	foreignKeys []foreignKeyRow
}

// readObject reads a table's or view's columns, and a table's indexes and
// foreign keys.
func (r *reader) readObject(s *schema, object schemaObject) (*objectFacts, error) {
	facts := &objectFacts{object: object, kind: s.kinds[foldName(object.name)]}
	var err error
	if facts.columns, facts.unreadable, err = r.readColumns(s, object); err != nil {
		return nil, err
	}
	if !s.hasIndexes(object) || facts.unreadable != nil {
		return facts, nil
	}
	if facts.indexes, err = r.readIndexes(object.name); err != nil {
		return nil, err
	}
	if facts.foreignKeys, err = r.readForeignKeys(object.name); err != nil {
		return nil, err
	}
	return facts, nil
}

// ---------------------------------------------------------------- keys (§4.1)

// SQLite has no stable ids, so an object is keyed by its class and its name,
// both in ID and Name; a column, index, constraint or trigger also by the
// name of its table in Parent. A name alone is never proof that an object is
// the one seen before: a table dropped and made again under its name has the
// same key, which is why ModifiedHint carries a digest of its texts.

func classOf(kind string) model.Class {
	switch kind {
	case "table":
		return model.ClassTable
	case "view":
		return model.ClassView
	case "trigger":
		return model.ClassTrigger
	case "index":
		return model.ClassIndex
	}
	return ""
}

func nameKey(db model.DatabaseID, class model.Class, name, parent string) model.ObjectKey {
	return model.ObjectKey{DB: db, Class: class, ID: name, Name: name, Parent: parent}
}

// objectOf is the listed object for a row of sqlite_schema. A trigger's or
// index's parent is its table's own name, which can differ in case from the
// name its text uses.
func objectOf(db model.DatabaseID, s *schema, object schemaObject) model.Object {
	parent := ""
	if object.kind == "trigger" || object.kind == "index" {
		parent = object.table
		if table, ok := s.lookup(object.table); ok {
			parent = table.name
		}
	}
	return model.Object{Key: nameKey(db, classOf(object.kind), object.name, parent), Name: object.name, ModifiedHint: s.digest(object)}
}

// digest is a short hash of an object's CREATE text and of the texts of its
// indexes and triggers. Another value in a later list shows that the object
// changed; an equal one proves nothing (§5.2).
func (s *schema) digest(object schemaObject) string {
	texts := []string{object.kind + "\x00" + object.text()}
	if object.kind == "table" || object.kind == "view" {
		var own []string
		for _, kind := range []string{"index", "trigger"} {
			for _, child := range s.belongingTo(kind, object.name) {
				own = append(own, kind+"\x00"+child.name+"\x00"+child.text())
			}
		}
		sort.Strings(own)
		texts = append(texts, own...)
	}
	sum := sha256.Sum256([]byte(strings.Join(texts, "\x01")))
	return "sql " + hex.EncodeToString(sum[:8])
}

// quoteName writes a name as SQLite reads it back, in double quotes.
func quoteName(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// foreignKeyID names a foreign key by what it is, since SQLite gives it no
// name and numbers it anew whenever the table is rebuilt: its columns and
// what they refer to. A second one with the same text gets a number.
func foreignKeyID(rows []foreignKeyRow) string {
	from, to := make([]string, len(rows)), []string{}
	for i, row := range rows {
		from[i] = quoteName(row.from)
		if row.to != nil {
			to = append(to, quoteName(*row.to))
		}
	}
	id := "(" + strings.Join(from, ", ") + ") REFERENCES " + quoteName(rows[0].table)
	if len(to) > 0 {
		id += " (" + strings.Join(to, ", ") + ")"
	}
	return id
}

// groupForeignKeys returns the rows of each foreign key together, in the order
// the table's text declares them (SQLite numbers the last one 0).
func groupForeignKeys(rows []foreignKeyRow) [][]foreignKeyRow {
	var groups [][]foreignKeyRow
	for i := 0; i < len(rows); {
		j := i
		for j < len(rows) && rows[j].id == rows[i].id {
			j++
		}
		groups = append(groups, rows[i:j])
		i = j
	}
	for i, j := 0, len(groups)-1; i < j; i, j = i+1, j-1 {
		groups[i], groups[j] = groups[j], groups[i]
	}
	return groups
}

// foreignKeyIDs returns the id of every foreign key, with a number added
// where two have the same text.
func foreignKeyIDs(groups [][]foreignKeyRow) []string {
	ids := make([]string, len(groups))
	seen := map[string]int{}
	for i, group := range groups {
		id := foreignKeyID(group)
		seen[id]++
		if n := seen[id]; n > 1 {
			id = fmt.Sprintf("%s #%d", id, n)
		}
		ids[i] = id
	}
	return ids
}

// ---------------------------------------------------------------- the table's text

// tableTextOf parses a table's CREATE text and checks it against the
// pragmas: the same columns in the same order. When it cannot be read with
// certainty it returns nil.
func tableTextOf(facts *objectFacts) *tableText {
	if facts.object.kind != "table" || facts.kind.kind == "virtual" {
		return nil
	}
	text, err := parseCreateTable(facts.object.text())
	if err != nil || len(text.columns) != len(facts.columns) {
		return nil
	}
	for i, column := range text.columns {
		if column.name != facts.columns[i].name {
			return nil
		}
	}
	return &text
}

// rowidAlias returns the column that is the table's rowid (an INTEGER
// PRIMARY KEY of a rowid table), or -1. Such a column has no index; a
// primary key with an automatic index, as INTEGER PRIMARY KEY DESC has, is
// not an alias.
func rowidAlias(facts *objectFacts) int {
	if facts.object.kind != "table" || facts.kind.withoutRowid || facts.kind.kind == "virtual" {
		return -1
	}
	for _, index := range facts.indexes {
		if index.origin == "pk" {
			return -1
		}
	}
	alias := -1
	for i, column := range facts.columns {
		if column.pk == 0 {
			continue
		}
		if alias >= 0 || !strings.EqualFold(column.declared, "INTEGER") {
			return -1
		}
		alias = i
	}
	return alias
}

// ---------------------------------------------------------------- columns

// buildColumns turns the pragma rows into the model's columns. text is the
// table's parsed CREATE text, or nil when it could not be read with
// certainty; what only the text holds is then left out and said in lines.
func buildColumns(db model.DatabaseID, facts *objectFacts, text *tableText, lines *notShown) []model.Column {
	parent := facts.object.name
	alias := rowidAlias(facts)
	columns := make([]model.Column, 0, len(facts.columns))
	for i, row := range facts.columns {
		column := model.Column{
			Key:      nameKey(db, model.ClassColumn, row.name, parent),
			Ordinal:  row.cid + 1,
			Name:     row.name,
			Type:     row.declared,
			Nullable: !row.notNull && i != alias,
			Default:  absent,
			Computed: absent,
		}
		if row.dflt != nil {
			column.Default = model.Definition{State: model.DefPresent, Text: *row.dflt}
		}
		if text != nil {
			column.Collation = text.columns[i].collation
			// AUTOINCREMENT can stand only on the rowid alias. Its values
			// start at 1 and each is larger than any the table ever had.
			if text.autoincrement && i == alias {
				column.Identity = &model.Identity{Seed: "1", Increment: "1"}
			}
		}
		switch row.hidden {
		case 1:
			lines.add("Column %s is a hidden column of the virtual table: SELECT * leaves it out.", row.name)
		case 2, 3:
			column.Persisted = row.hidden == 3
			if text != nil && text.columns[i].generated != "" {
				column.Computed = model.Definition{State: model.DefPresent, Text: text.columns[i].generated}
			} else {
				column.Computed = model.Definition{State: model.DefHidden}
				lines.add("Column %s is generated, but its expression could not be read from the CREATE TABLE text with certainty; the source has it.", row.name)
			}
		}
		columns = append(columns, column)
	}
	return columns
}

// ---------------------------------------------------------------- indexes

// buildIndexes turns the pragma rows into the model's indexes, with the
// expressions and filters from the CREATE INDEX texts. A rowid alias is
// shown as the primary key it is, although SQLite has no index for it.
func buildIndexes(db model.DatabaseID, s *schema, facts *objectFacts, lines *notShown) []model.Index {
	parent := facts.object.name
	indexes := []model.Index{}
	if alias := rowidAlias(facts); alias >= 0 {
		indexes = append(indexes, model.Index{
			Key:  nameKey(db, model.ClassIndex, rowidKeyID, parent),
			Name: "PRIMARY KEY (rowid)", Type: "ROWID", Unique: true, PrimaryKey: true,
			Parts:  []model.IndexPart{{Kind: model.PartColumn, Text: facts.columns[alias].name}},
			Filter: absent,
		})
	}
	for _, found := range facts.indexes {
		index := model.Index{
			Key:              nameKey(db, model.ClassIndex, found.name, parent),
			Name:             found.name,
			Unique:           found.unique,
			PrimaryKey:       found.origin == "pk",
			UniqueConstraint: found.origin == "u",
			Parts:            []model.IndexPart{},
			Filter:           absent,
		}
		var text *indexText
		keyParts := 0
		for _, part := range found.parts {
			if part.key {
				keyParts++
			}
		}
		if object, ok := s.lookup(found.name); ok && object.sql != nil {
			if parsed, err := parseCreateIndex(*object.sql); err == nil && len(parsed.parts) == keyParts {
				text = &parsed
			} else {
				lines.add("The CREATE INDEX text of %s could not be read with certainty, so its expressions and filter are not shown; the source has them.", found.name)
			}
		}
		position := 0
		named := map[string]bool{}
		for _, part := range found.parts {
			if !part.key {
				continue // columns SQLite appends to find the row
			}
			shown := model.IndexPart{Kind: model.PartColumn, Descending: part.descending}
			switch {
			case part.name != nil && named[foldName(*part.name)]:
				// SQLite takes a column twice in one index; a column part
				// names a column once, so the repeat is shown as what it
				// is in the text: an expression that is the column.
				shown.Kind, shown.Text = model.PartExpression, quoteName(*part.name)
				lines.add("Index %s names column %s more than once; the repeat is shown as an expression.", found.name, *part.name)
			case part.name != nil:
				shown.Text = *part.name
				named[foldName(*part.name)] = true
			case part.cid == -2 && text != nil:
				shown.Kind, shown.Text = model.PartExpression, text.parts[position].expression
			case part.cid == -2:
				shown.Kind = model.PartNotAccessible // the expression is in the source
			default:
				shown.Text = "rowid"
				shown.Kind = model.PartExpression
			}
			if part.collation != "" && !strings.EqualFold(part.collation, "BINARY") {
				lines.add("Index %s compares %s with COLLATE %s.", found.name, describePart(shown), part.collation)
			}
			index.Parts = append(index.Parts, shown)
			position++
		}
		if found.partial {
			if text != nil && text.where != "" {
				index.Filter = model.Definition{State: model.DefPresent, Text: text.where}
			} else {
				index.Filter = model.Definition{State: model.DefHidden}
			}
		}
		indexes = append(indexes, index)
	}
	return indexes
}

// rowidKeyID keys the primary key that a rowid alias is. Names that begin
// with sqlite_ are SQLite's own, so no index of the user's can have it.
const rowidKeyID = "sqlite_rowid_primary_key"

func describePart(part model.IndexPart) string {
	if part.Kind == model.PartExpression {
		return "the expression " + part.Text
	}
	return "column " + part.Text
}

// ---------------------------------------------------------------- checks and triggers

func buildChecks(db model.DatabaseID, parent string, text *tableText) []model.Check {
	checks := []model.Check{}
	if text == nil {
		return checks
	}
	unnamed := 0
	for _, check := range text.checks {
		id := "check " + quoteName(check.name)
		if check.name == "" {
			unnamed++
			id = fmt.Sprintf("check #%d", unnamed)
		}
		checks = append(checks, model.Check{
			Key:        model.ObjectKey{DB: db, Class: model.ClassConstraint, ID: id, Name: check.name, Parent: parent},
			Name:       check.name,
			Definition: model.Definition{State: model.DefPresent, Text: check.definition},
		})
	}
	return checks
}

func buildTriggers(db model.DatabaseID, s *schema, parent string, lines *notShown) []model.Trigger {
	triggers := []model.Trigger{}
	for _, object := range s.belongingTo("trigger", parent) {
		trigger := model.Trigger{Key: nameKey(db, model.ClassTrigger, object.name, parent), Name: object.name, Events: []string{}}
		if text, err := parseCreateTrigger(object.text()); err == nil {
			trigger.Timing, trigger.Events = text.timing, text.events
		} else {
			lines.add("The CREATE TRIGGER text of %s could not be read with certainty, so its timing and events are not shown; the source has them.", object.name)
		}
		triggers = append(triggers, trigger)
	}
	return triggers
}

// notShown collects the NotShown sentences of one detail read: every feature
// the read found that model.ObjectDetail has no field for.
type notShown struct{ lines []string }

func (n *notShown) add(format string, args ...any) {
	n.lines = append(n.lines, fmt.Sprintf(format, args...))
}

var absent = model.Definition{State: model.DefAbsent}
