package sqlite

import (
	"strings"

	"troth/internal/model"
)

// decodeDetail builds a table's or view's detail (§4.4) from one read's
// facts. The object's key and name are the ones this read found, not the
// ones requested (§5.1).
func decodeDetail(db model.DatabaseID, s *schema, facts *objectFacts) (model.ObjectDetail, error) {
	if facts.unreadable != nil {
		return model.ObjectDetail{}, &model.Error{Kind: model.ErrOther, Message: "the columns of " + facts.object.name + " cannot be read: " + facts.unreadable.reason}
	}
	lines := &notShown{lines: []string{}}
	text := tableTextOf(facts)
	if facts.object.kind == "table" && facts.kind.kind != "virtual" && text == nil {
		lines.add("The CREATE TABLE text could not be read with certainty, so its CHECK constraints, generated column expressions, column collations and AUTOINCREMENT are not shown; the source has them.")
	}
	detail := model.ObjectDetail{
		Object:      objectOf(db, s, facts.object),
		Columns:     buildColumns(db, facts, text, lines),
		Indexes:     buildIndexes(db, s, facts, lines),
		Checks:      buildChecks(db, facts.object.name, text),
		Triggers:    buildTriggers(db, s, facts.object.name, lines),
		Parameters:  []model.Parameter{},
		Properties:  tableProperties(facts),
		ForeignKeys: []model.ForeignKeyID{},
	}
	for _, id := range foreignKeyIDs(groupForeignKeys(facts.foreignKeys)) {
		detail.ForeignKeys = append(detail.ForeignKeys, model.ForeignKeyID{ID: id, Name: id})
	}
	if text != nil && text.deferred {
		lines.add("A foreign key of this table is DEFERRABLE INITIALLY DEFERRED: it is checked when the transaction commits; the source says which.")
	}
	if text != nil && text.onConflict {
		lines.add("A constraint of this table has an ON CONFLICT clause, which decides what a violation does; the source says which.")
	}
	detail.NotShown = lines.lines
	return detail, nil
}

// tableProperties says what kind of table it is, in SQLite's words.
func tableProperties(facts *objectFacts) []model.Property {
	properties := []model.Property{}
	if facts.object.kind != "table" {
		return properties
	}
	add := func(name, value string) { properties = append(properties, model.Property{Name: name, Value: value}) }
	switch {
	case facts.kind.kind == "virtual":
		add("table type", "virtual table")
		if virtual, err := parseCreateVirtual(facts.object.text()); err == nil {
			add("module", virtual.module)
			if virtual.arguments != "" {
				add("module arguments", virtual.arguments)
			}
		}
	case facts.kind.kind == "shadow":
		add("table type", "shadow table, kept by a virtual table's module")
	case facts.kind.withoutRowid:
		add("table type", "WITHOUT ROWID")
	default:
		add("table type", "rowid table")
	}
	if facts.kind.withoutRowid && facts.kind.kind == "shadow" {
		add("WITHOUT ROWID", "yes")
	}
	if facts.kind.strict {
		add("STRICT", "yes: every value must have the column's declared type")
	}
	if strings.HasPrefix(strings.ToLower(facts.object.name), "sqlite_") {
		add("kept by SQLite", "yes: SQLite itself makes and changes this table")
	}
	return properties
}

// decodeTriggerDetail is a trigger's detail: what its text says, as
// properties.
func decodeTriggerDetail(db model.DatabaseID, s *schema, object schemaObject) model.ObjectDetail {
	detail := model.ObjectDetail{
		Object: objectOf(db, s, object), Columns: []model.Column{}, Indexes: []model.Index{}, Checks: []model.Check{},
		Triggers: []model.Trigger{}, Parameters: []model.Parameter{}, Properties: []model.Property{},
		NotShown: []string{}, ForeignKeys: []model.ForeignKeyID{},
	}
	add := func(name, value string) {
		detail.Properties = append(detail.Properties, model.Property{Name: name, Value: value})
	}
	add("table", detail.Object.Key.Parent)
	text, err := parseCreateTrigger(object.text())
	if err != nil {
		detail.NotShown = append(detail.NotShown, "The CREATE TRIGGER text could not be read with certainty, so its timing, events and condition are not shown; the source has them.")
		return detail
	}
	add("timing", text.timing)
	add("events", strings.Join(text.events, ", "))
	add("for each", "row")
	if text.when != "" {
		add("when", text.when)
	}
	return detail
}
