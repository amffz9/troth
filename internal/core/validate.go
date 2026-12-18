package core

import (
	"fmt"
	"strings"

	m "troth/internal/model"
)

// The checks in this file run on every read before the gate sees it
// (section 5.2). A failed check is an invalid read, never shown; a names read
// whose foreign keys point outside a full list is instead inconsistent, and is
// read again.

// invalidRead builds the error for a read that failed a check, naming the
// adapter's statement so the failure can be traced.
func invalidRead(statement, format string, args ...any) error {
	return &m.Error{Kind: m.ErrInvalidRead, Message: fmt.Sprintf(format, args...) + fmt.Sprintf(" (query %s)", statement)}
}

// validateNames applies the checks of sections 4.3 and 5.2 to a names read.
// It may rewrite a referenced end to not-accessible when coverage is not
// proven; with full coverage an end missing from the list means the read was
// inconsistent, which is returned as the mismatch.
func validateNames(names m.NamesAndEdges, ref m.DatabaseRef, coverage m.Coverage, statement string) (m.NamesAndEdges, string, error) {
	schemaNames, err := checkSchemas(names.Schemas, ref, statement)
	if err != nil {
		return names, "", err
	}
	objects, err := checkObjects(names.Objects, schemaNames, ref, statement)
	if err != nil {
		return names, "", err
	}
	if err := checkOutlines(names.Outlines, objects, statement); err != nil {
		return names, "", err
	}
	checked := names
	checked.Edges = make([]m.Edge, len(names.Edges))
	edgeKeys := map[m.ObjectKey]bool{}
	for i, edge := range names.Edges {
		if edge.Key.DB != ref.ID || edge.Key.Class != m.ClassConstraint || edge.Key.ID == "" {
			return names, "", invalidRead(statement, "foreign key %s has an incomplete key or one under another database", edge.Name)
		}
		if edgeKeys[edge.Key] {
			return names, "", invalidRead(statement, "duplicate foreign key %v", edge.Key)
		}
		edgeKeys[edge.Key] = true
		checkedEdge, mismatch, err := checkEdge(edge, objects, coverage, statement)
		if mismatch != "" || err != nil {
			return names, mismatch, err
		}
		checked.Edges[i] = checkedEdge
	}
	return checked, "", nil
}

// checkSchemas returns the set of schema names in the list.
func checkSchemas(schemas []m.Schema, ref m.DatabaseRef, statement string) (map[string]bool, error) {
	names := map[string]bool{}
	keys := map[m.ObjectKey]bool{}
	for _, schema := range schemas {
		if schema.Key.DB != ref.ID {
			return nil, invalidRead(statement, "schema %q is keyed under another database", schema.Name)
		}
		if keys[schema.Key] {
			return nil, invalidRead(statement, "duplicate schema key %v", schema.Key)
		}
		keys[schema.Key] = true
		names[schema.Name] = true
	}
	return names, nil
}

// checkObjects returns the listed objects by key. No two may share a name: a
// list that has one table twice is refused and never shown. Routines can differ
// in their signature alone, and constraints and triggers in their table, on
// servers that name them so.
func checkObjects(listed []m.Object, schemaNames map[string]bool, ref m.DatabaseRef, statement string) (map[m.ObjectKey]m.Object, error) {
	type fullName struct {
		class                           m.Class
		schema, parent, name, signature string
	}
	objects := make(map[m.ObjectKey]m.Object, len(listed))
	named := make(map[fullName]bool, len(listed))
	for _, object := range listed {
		if object.Key.DB != ref.ID {
			return nil, invalidRead(statement, "object %s.%s is keyed under another database", object.Schema, object.Name)
		}
		if object.Key.Class == "" {
			return nil, invalidRead(statement, "object %s.%s has no class", object.Schema, object.Name)
		}
		if _, repeated := objects[object.Key]; repeated {
			return nil, invalidRead(statement, "duplicate object key %s/%s", object.Key.Class, object.Key.ID)
		}
		objects[object.Key] = object
		name := fullName{object.Key.Class, object.Schema, object.Key.Parent, object.Name, object.Key.Signature}
		if named[name] {
			return nil, invalidRead(statement, "two objects of class %s are named %s.%s", object.Key.Class, object.Schema, object.Name)
		}
		named[name] = true
		if object.Key.Class == m.ClassDBTrigger {
			if object.Schema != "" {
				return nil, invalidRead(statement, "database-level trigger %s names a schema, %s", object.Name, object.Schema)
			}
		} else if !schemaNames[object.Schema] && !(len(schemaNames) == 0 && object.Schema == "") {
			// A read without any schema comes from an engine that has no such
			// level; its objects then name none.
			return nil, invalidRead(statement, "object %s.%s names a schema that is not in the list", object.Schema, object.Name)
		}
	}
	return objects, nil
}

// checkOutlines makes sure that every outline belongs to an object of the same
// read, so that no column can be filed under a table of another database.
func checkOutlines(outlines map[m.ObjectKey]m.Outline, objects map[m.ObjectKey]m.Object, statement string) error {
	for key := range outlines {
		if _, listed := objects[key]; !listed {
			return invalidRead(statement, "columns or parameters were read for object %s/%s, which is not in the list", key.Class, key.ID)
		}
	}
	return nil
}

// checkEdge checks one foreign key against the objects of the same read. Its
// referencing table must be listed under the labels its key names (review
// 14). A referenced table missing from an unproven list is not accessible to
// this login; missing from a full list, the read is inconsistent.
func checkEdge(edge m.Edge, objects map[m.ObjectKey]m.Object, coverage m.Coverage, statement string) (m.Edge, string, error) {
	fullList := coverage == m.CoverageFull
	if _, listed := objects[edge.From.Key]; edge.From.State != m.EndResolved || !listed {
		if fullList {
			return edge, fmt.Sprintf("foreign key %s has a referencing table missing from the list", edge.Name), nil
		}
		return edge, "", invalidRead(statement, "foreign key %s is listed but its table is not", edge.Name)
	}
	if problem := endLabelProblem(edge.From, objects[edge.From.Key]); problem != "" {
		return edge, "", invalidRead(statement, "foreign key %s: its referencing end %s", edge.Name, problem)
	}
	if edge.Key.Parent != edge.From.ObjectID {
		return edge, "", invalidRead(statement, "foreign key %s belongs to object %s but its referencing end is object %s", edge.Name, edge.Key.Parent, edge.From.ObjectID)
	}
	switch edge.To.State {
	case m.EndResolved:
		target, listed := objects[edge.To.Key]
		if listed {
			if problem := endLabelProblem(edge.To, target); problem != "" {
				return edge, "", invalidRead(statement, "foreign key %s: its referenced end %s", edge.Name, problem)
			}
			break
		}
		if fullList {
			return edge, fmt.Sprintf("foreign key %s references a table missing from the list", edge.Name), nil
		}
		edge.To = m.EdgeEnd{State: m.EndNotAccessible, ObjectID: edge.To.ObjectID, Columns: edge.To.Columns, Reason: "not in the name list for this login"}
	case m.EndNotAccessible:
		if fullList {
			return edge, fmt.Sprintf("foreign key %s references a table missing from a full list", edge.Name), nil
		}
	case m.EndOutsideScope, m.EndMissing, m.EndUnknown:
	default:
		return edge, "", invalidRead(statement, "foreign key %s has an end in an unknown state %q", edge.Name, edge.To.State)
	}
	if edge.To.State != m.EndResolved && edge.To.Key != (m.ObjectKey{}) {
		return edge, "", invalidRead(statement, "foreign key %s has an unresolved end that carries a key", edge.Name)
	}
	return edge, "", nil
}

// endLabelProblem checks that a resolved end's labels are those of the object
// its key names, in the same read (review 14).
func endLabelProblem(end m.EdgeEnd, object m.Object) string {
	switch {
	case end.ObjectID != object.Key.ID:
		return fmt.Sprintf("names object %s but its key is object %s", end.ObjectID, object.Key.ID)
	case end.Schema != object.Schema || end.Name != object.Name:
		return fmt.Sprintf("is labelled %s.%s but its key is %s.%s", end.Schema, end.Name, object.Schema, object.Name)
	}
	return ""
}

// validateDetail applies the checks of section 5.2 to a detail read. Every
// child must be keyed under this database and this object, and every index
// part must name a column of this object once (review 15).
func validateDetail(detail m.ObjectDetail, ref m.DatabaseRef, engine m.EngineInfo, statement string) error {
	object := detail.Object
	if object.Key.DB != ref.ID {
		return invalidRead(statement, "the detail answered for another database entry")
	}
	if object.Key.Class == "" || object.Key.ID == "" {
		return invalidRead(statement, "the detail returned no object key")
	}
	hasColumns := object.Key.Class == m.ClassTable || object.Key.Class == m.ClassView
	if hasColumns && len(detail.Columns) == 0 && !engine.EmptyTables {
		return invalidRead(statement, "%s.%s returned no columns; a %s has at least one column, so the read is treated as failed", object.Schema, object.Name, object.Key.Class)
	}
	children := childChecker{ref: ref, parent: object.Key.ID, statement: statement}
	columnNames, err := children.columns(detail.Columns)
	if err != nil {
		return err
	}
	if err := children.indexes(detail.Indexes, columnNames); err != nil {
		return err
	}
	if err := children.checks(detail.Checks); err != nil {
		return err
	}
	return children.triggers(detail.Triggers)
}

// childChecker checks the parts of one object's detail.
type childChecker struct {
	ref       m.DatabaseRef
	parent    string // the object's id
	statement string
}

// problem says why a child's key does not belong to this object, or "".
func (checker childChecker) problem(key m.ObjectKey, class m.Class) string {
	switch {
	case key.DB != checker.ref.ID:
		return "is keyed under another database"
	case key.Class != class:
		return fmt.Sprintf("has class %q, not %q", key.Class, class)
	case key.ID == "":
		return "has no id"
	case key.Parent != checker.parent:
		return fmt.Sprintf("belongs to object %q, not %q", key.Parent, checker.parent)
	}
	return ""
}

// columns checks keys, names and ordinals, each unique, and returns the
// column names.
func (checker childChecker) columns(columns []m.Column) (map[string]bool, error) {
	keys := map[m.ObjectKey]bool{}
	ordinals := map[int]bool{}
	names := map[string]bool{}
	for _, column := range columns {
		if problem := checker.problem(column.Key, m.ClassColumn); problem != "" {
			return nil, invalidRead(checker.statement, "column %s %s", column.Name, problem)
		}
		switch {
		case column.Name == "":
			return nil, invalidRead(checker.statement, "a column has no name")
		case column.Ordinal < 1:
			return nil, invalidRead(checker.statement, "column %s has ordinal %d", column.Name, column.Ordinal)
		case keys[column.Key]:
			return nil, invalidRead(checker.statement, "column key %s repeats", column.Key.ID)
		case ordinals[column.Ordinal]:
			return nil, invalidRead(checker.statement, "column ordinal %d repeats", column.Ordinal)
		case names[column.Name]:
			return nil, invalidRead(checker.statement, "column name %s repeats", column.Name)
		}
		keys[column.Key], ordinals[column.Ordinal], names[column.Name] = true, true, true
		for _, definition := range []m.Definition{column.Default, column.Computed} {
			if !validDef(definition) {
				return nil, invalidRead(checker.statement, "column %s has a definition in an unknown state", column.Name)
			}
		}
	}
	return names, nil
}

// indexes checks that every index but a heap has parts, and that each column
// part names one of the object's columns, once.
func (checker childChecker) indexes(indexes []m.Index, columnNames map[string]bool) error {
	keys := map[m.ObjectKey]bool{}
	for _, index := range indexes {
		if problem := checker.problem(index.Key, m.ClassIndex); problem != "" {
			return invalidRead(checker.statement, "index %s %s", index.Name, problem)
		}
		if keys[index.Key] {
			return invalidRead(checker.statement, "index key %s repeats", index.Key.ID)
		}
		keys[index.Key] = true
		isHeap := strings.EqualFold(index.Type, "HEAP")
		if !isHeap && len(index.Parts) == 0 {
			return invalidRead(checker.statement, "index %s has no parts", index.Name)
		}
		partColumns := map[string]bool{}
		for _, part := range index.Parts {
			switch part.Kind {
			case m.PartColumn:
				if !columnNames[part.Text] {
					return invalidRead(checker.statement, "index %s names column %s, which the object does not have", index.Name, part.Text)
				}
				if partColumns[part.Text] {
					return invalidRead(checker.statement, "index %s names column %s twice", index.Name, part.Text)
				}
				partColumns[part.Text] = true
			case m.PartExpression, m.PartNotAccessible:
			default:
				return invalidRead(checker.statement, "index %s has a part of unknown kind %q", index.Name, part.Kind)
			}
		}
		if !validDef(index.Filter) {
			return invalidRead(checker.statement, "index %s has a filter in an unknown state", index.Name)
		}
	}
	return nil
}

func (checker childChecker) checks(checks []m.Check) error {
	keys := map[m.ObjectKey]bool{}
	for _, check := range checks {
		if problem := checker.problem(check.Key, m.ClassConstraint); problem != "" {
			return invalidRead(checker.statement, "check %s %s", check.Name, problem)
		}
		if keys[check.Key] {
			return invalidRead(checker.statement, "check key %s repeats", check.Key.ID)
		}
		keys[check.Key] = true
		if !validDef(check.Definition) {
			return invalidRead(checker.statement, "check %s has a definition in an unknown state", check.Name)
		}
	}
	return nil
}

func (checker childChecker) triggers(triggers []m.Trigger) error {
	keys := map[m.ObjectKey]bool{}
	for _, trigger := range triggers {
		if problem := checker.problem(trigger.Key, m.ClassTrigger); problem != "" {
			return invalidRead(checker.statement, "trigger %s %s", trigger.Name, problem)
		}
		if keys[trigger.Key] {
			return invalidRead(checker.statement, "trigger key %s repeats", trigger.Key.ID)
		}
		keys[trigger.Key] = true
	}
	return nil
}

// validateSource checks a source read's identity and definition state.
func validateSource(source m.SourceText, ref m.DatabaseRef, statement string) error {
	switch {
	case source.Object.Key.DB != ref.ID:
		return invalidRead(statement, "the source read answered for another database entry")
	case source.Object.Key.Class == "" || source.Object.Key.ID == "":
		return invalidRead(statement, "the source read returned no object key")
	case !validDef(source.Definition):
		return invalidRead(statement, "the definition is in an unknown state")
	}
	return nil
}

// validDef reports whether a definition's state is one of the three known
// states; an empty state is a failed read (model.Definition).
func validDef(definition m.Definition) bool {
	switch definition.State {
	case m.DefAbsent, m.DefPresent, m.DefHidden:
		return true
	}
	return false
}
