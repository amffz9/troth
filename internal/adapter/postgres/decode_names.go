package postgres

import (
	"fmt"

	"troth/internal/model"
)

// decodeNames builds the names-and-edges unit (§4.4) from namesSections. A
// non-empty mismatch means that the read cannot be shown as it is: an object
// was dropped while its text was being written by a catalog function (which
// reads the newest state, read.go), or a row names an object the list does
// not have. The caller then reports PassesMatched=false.
func decodeNames(db model.DatabaseID, defaultSchema string, sets sectionSets) (model.NamesAndEdges, string, error) {
	out := model.NamesAndEdges{DefaultSchema: defaultSchema}
	var err error
	if out.Schemas, err = decodeSchemas(db, sets["schemas"]); err != nil {
		return model.NamesAndEdges{}, "", err
	}
	visible, objects, mismatch, err := decodeObjects(db, sets["objects"])
	if err != nil {
		return model.NamesAndEdges{}, "", err
	}
	edges, edgeMismatch, err := decodeEdges(db, sets["foreign_keys"], sets["foreign_key_columns"], visible)
	if err != nil {
		return model.NamesAndEdges{}, "", err
	}
	if out.NotRead, err = decodeNotRead(sets["not_read"]); err != nil {
		return model.NamesAndEdges{}, "", err
	}
	outlines, outlineMismatch, err := decodeOutlines(sets["outline_columns"], sets["outline_keys"], sets["outline_parameters"], visible)
	if err != nil {
		return model.NamesAndEdges{}, "", err
	}
	for _, found := range []string{edgeMismatch, outlineMismatch} {
		if mismatch == "" {
			mismatch = found
		}
	}
	out.Objects, out.Edges, out.Outlines = objects, edges, outlines
	return out, mismatch, nil
}

func decodeSchemas(db model.DatabaseID, set resultSet) ([]model.Schema, error) {
	schemas := []model.Schema{}
	seen := map[string]bool{}
	err := each("schemas", set, func(f *fields) error {
		id := f.text("schema_id")
		if seen[id] {
			return invalidRead("schemas: schema %s repeats", id)
		}
		seen[id] = true
		schemas = append(schemas, model.Schema{Key: model.ObjectKey{DB: db, Class: model.ClassSchema, ID: id}, Name: f.text("name")})
		return nil
	})
	return schemas, err
}

// decodeObjects returns the objects, and a map from owner_id to object used
// to file foreign key ends and outlines. A repeated owner is an error (§2 R4).
func decodeObjects(db model.DatabaseID, set resultSet) (map[string]model.Object, []model.Object, string, error) {
	visible := map[string]model.Object{}
	objects := []model.Object{}
	mismatch := ""
	err := each("objects", set, func(f *fields) error {
		owner := f.text("owner_id")
		object, dropped, err := objectFromRow(db, f)
		if err != nil {
			return err
		}
		if dropped != "" {
			if mismatch == "" {
				mismatch = "objects: " + dropped
			}
			return nil
		}
		if _, repeated := visible[owner]; repeated {
			return invalidRead("objects: %s repeats", owner)
		}
		visible[owner] = object
		objects = append(objects, object)
		return nil
	})
	return visible, objects, mismatch, err
}

// objectFromRow reads an object row of objectsSQL or objectSQL. dropped
// says why the row cannot be used: a routine whose arguments could no longer
// be written, because it was dropped after the read's snapshot was taken.
func objectFromRow(db model.DatabaseID, f *fields) (object model.Object, dropped string, err error) {
	class := model.Class(f.text("class"))
	id := f.text("object_id")
	key := model.ObjectKey{DB: db, Class: class, ID: id}
	name := f.text("name")
	switch class {
	case model.ClassTable, model.ClassView, model.ClassSequence:
	case model.ClassFunction, model.ClassProcedure:
		if f.isNull("signature") {
			return model.Object{}, fmt.Sprintf("%s %s was dropped while the read ran", class, name), f.err
		}
		key.Signature = f.text("signature")
		name = routineName(name, key.Signature)
	case model.ClassTrigger, model.ClassConstraint:
		key.Parent = f.text("parent_id")
	default:
		if f.err != nil {
			return model.Object{}, "", f.err
		}
		return model.Object{}, "", invalidRead("objects: unexpected class %q", class)
	}
	object = model.Object{Key: key, Schema: f.text("schema_name"), Name: name, ModifiedHint: f.text("modified_hint")}
	return object, "", f.err
}

// routineName is the name the tree shows for a routine: overloads share a
// name, so the identity arguments are part of it.
func routineName(name, signature string) string { return name + "(" + signature + ")" }

// onAction spells pg_constraint.confdeltype and confupdtype in the words the
// SQL Server adapter uses (sys.foreign_keys), which the rest of the program
// knows.
func onAction(code string) (string, bool) {
	switch code {
	case "a":
		return "NO_ACTION", true
	case "r":
		return "RESTRICT", true
	case "c":
		return "CASCADE", true
	case "n":
		return "SET_NULL", true
	case "d":
		return "SET_DEFAULT", true
	}
	return "", false
}

// decodeEdges builds the foreign keys with both ends (§4.3). Every object is
// visible (coverage is full) and a foreign key refers to a table of the same
// database, so an end that is not in the list means that the read is not
// whole: it is reported as a mismatch.
func decodeEdges(db model.DatabaseID, keysSet, columnsSet resultSet, visible map[string]model.Object) ([]model.Edge, string, error) {
	type columnPair struct{ from, to string }
	columnsByKey := map[string][]columnPair{}
	err := each("foreign_key_columns", columnsSet, func(f *fields) error {
		id := f.text("foreign_key_id")
		columnsByKey[id] = append(columnsByKey[id], columnPair{from: f.text("from_column"), to: f.text("to_column")})
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	mismatch := ""
	resolveEnd := func(edgeName, objectID string, columns []string) model.EdgeEnd {
		end := model.EdgeEnd{ObjectID: objectID, Columns: columns}
		if object, ok := visible["r"+objectID]; ok {
			end.State, end.Key, end.Schema, end.Name = model.EndResolved, object.Key, object.Schema, object.Name
			return end
		}
		end.State, end.Reason = model.EndUnknown, "not in the object list although coverage is full"
		if mismatch == "" {
			mismatch = fmt.Sprintf("foreign_keys: %s refers to table %s, which is not in the object list although coverage is full", edgeName, objectID)
		}
		return end
	}

	edges := []model.Edge{}
	listed := map[string]bool{}
	err = each("foreign_keys", keysSet, func(f *fields) error {
		id := f.text("object_id")
		if listed[id] {
			return invalidRead("foreign_keys: %s repeats", id)
		}
		listed[id] = true
		fromColumns, toColumns := []string{}, []string{}
		for _, pair := range columnsByKey[id] {
			fromColumns = append(fromColumns, pair.from)
			toColumns = append(toColumns, pair.to)
		}
		name, fromID := f.text("name"), f.text("from_id")
		onDelete, deleteKnown := onAction(f.text("on_delete"))
		onUpdate, updateKnown := onAction(f.text("on_update"))
		if !deleteKnown || !updateKnown {
			return invalidRead("foreign_keys: %s has an action this adapter does not know", name)
		}
		edges = append(edges, model.Edge{
			Key:      model.ObjectKey{DB: db, Class: model.ClassConstraint, ID: id, Parent: fromID},
			Name:     name,
			From:     resolveEnd(name, fromID, fromColumns),
			To:       resolveEnd(name, f.text("to_id"), toColumns),
			OnDelete: onDelete,
			OnUpdate: onUpdate,
			// PostgreSQL cannot switch a foreign key off. NOT VALID means
			// that the rows present when it was made were not checked.
			Trusted: f.flag("is_validated"),
		})
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	for id := range columnsByKey {
		if !listed[id] {
			return nil, "", invalidRead("foreign_key_columns: columns for foreign key %s, which is not listed", id)
		}
	}
	return edges, mismatch, nil
}

// decodeNotRead lists the kinds of objects the adapter does not read, with
// their counts (§4.4). Kinds with none are left out.
func decodeNotRead(set resultSet) ([]model.UnreadKind, error) {
	kinds := []model.UnreadKind{}
	err := each("not_read", set, func(f *fields) error {
		if count := f.integer("n"); count > 0 {
			kinds = append(kinds, model.UnreadKind{Kind: f.text("kind"), Count: int(count)})
		}
		return nil
	})
	return kinds, err
}

// decodeOutlines builds the outline of every object that has columns, keys or
// parameters. Each row names its owner, and the outline is filed under that
// owner's key from the same read. An owner that is not in the object list, or
// text a catalog function could no longer write, means that something changed
// during the read: the returned mismatch says so.
func decodeOutlines(columns, keys, parameters resultSet, visible map[string]model.Object) (map[model.ObjectKey]model.Outline, string, error) {
	byOwner := map[string]*model.Outline{}
	outlineOf := func(f *fields) *model.Outline {
		owner := f.text("owner_id")
		outline, ok := byOwner[owner]
		if !ok {
			outline = &model.Outline{}
			byOwner[owner] = outline
		}
		return outline
	}
	mismatch := ""
	noteDropped := func(f *fields, what string) {
		if mismatch == "" {
			mismatch = fmt.Sprintf("%s: the %s of %s could not be written; it was dropped while the read ran", f.section, what, f.text("owner_id"))
		}
	}

	err := each("outline_columns", columns, func(f *fields) error {
		if f.isNull("type") {
			noteDropped(f, "type of a column")
		}
		outline := outlineOf(f)
		outline.Columns = append(outline.Columns, model.OutlineColumn{
			Name: f.text("name"), Type: f.text("type"), Nullable: f.flag("is_nullable"),
			Identity: f.flag("is_identity"), Computed: f.flag("is_computed"), HasDefault: f.flag("has_default"),
		})
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	lastIndex := map[string]string{} // by owner: rows of one index follow each other
	err = each("outline_keys", keys, func(f *fields) error {
		owner, index := f.text("owner_id"), f.text("index_id")
		if f.isNull("column_name") {
			noteDropped(f, "key of an index")
		}
		outline := outlineOf(f)
		if last, any := lastIndex[owner]; !any || last != index {
			lastIndex[owner] = index
			outline.Keys = append(outline.Keys, model.OutlineKey{Name: f.text("name"), Primary: f.flag("is_primary_key"), Unique: f.flag("is_unique"), Columns: []string{}})
		}
		key := &outline.Keys[len(outline.Keys)-1]
		key.Columns = append(key.Columns, f.text("column_name"))
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	err = each("outline_parameters", parameters, func(f *fields) error {
		if f.isNull("type") {
			noteDropped(f, "type of a parameter")
		}
		outline := outlineOf(f)
		outline.Parameters = append(outline.Parameters, parameterFrom(f))
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	outlines := make(map[model.ObjectKey]model.Outline, len(byOwner))
	for owner, outline := range byOwner {
		object, listed := visible[owner]
		if !listed {
			if mismatch == "" {
				mismatch = fmt.Sprintf("outlines: %s has columns or parameters but is not in the object list", owner)
			}
			continue
		}
		outlines[object.Key] = *outline
	}
	return outlines, mismatch, nil
}

// parameterFrom reads a row of routineParameters. Ordinal 0 is the return
// value, which is the routine's output like OUT, INOUT and TABLE parameters.
func parameterFrom(f *fields) model.Parameter {
	mode := f.text("mode")
	return model.Parameter{
		Ordinal: int(f.integer("ordinal")),
		Name:    f.text("name"),
		Type:    f.text("type"),
		Output:  mode == "o" || mode == "b" || mode == "t" || mode == "r",
	}
}
