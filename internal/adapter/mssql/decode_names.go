package mssql

import (
	"fmt"
	"strconv"
	"strings"

	"troth/internal/model"
)

// decodeNames builds the names-and-edges unit (§4.4) from the first pass of
// namesSections, by section name. fullCoverage is true only when header and trailer both
// proved full coverage. A non-empty mismatch means the read is inconsistent
// (a foreign key end missing although every object is visible, §4.3, or a
// column of an object that is not listed); the caller then reports PassesMatched=false.
func decodeNames(db model.DatabaseID, presentViews map[string]bool, sets sectionSets, fullCoverage bool) (model.NamesAndEdges, string, error) {
	var out model.NamesAndEdges
	var err error
	if out.DefaultSchema, err = decodeDefaultSchema(sets["context"]); err != nil {
		return model.NamesAndEdges{}, "", err
	}
	schemaNames, schemas, err := decodeSchemas(db, sets["schemas"])
	if err != nil {
		return model.NamesAndEdges{}, "", err
	}
	visible, objects, err := decodeObjects(db, sets["objects"], schemaNames)
	if err != nil {
		return model.NamesAndEdges{}, "", err
	}
	triggers, err := decodeDatabaseTriggers(db, sets["database_triggers"])
	if err != nil {
		return model.NamesAndEdges{}, "", err
	}
	edges, mismatch, err := decodeEdges(db, sets["foreign_keys"], sets["foreign_key_columns"], visible, fullCoverage)
	if err != nil {
		return model.NamesAndEdges{}, "", err
	}
	notRead, err := decodeNotRead(sets["not_read"], presentViews)
	if err != nil {
		return model.NamesAndEdges{}, "", err
	}
	outlines, unlisted, err := decodeOutlines(sets["outline_columns"], sets["outline_keys"], sets["outline_parameters"], visible)
	if err != nil {
		return model.NamesAndEdges{}, "", err
	}
	if mismatch == "" {
		mismatch = unlisted
	}
	out.Outlines = outlines
	out.Schemas = schemas
	out.Objects = append(objects, triggers...)
	out.Edges = edges
	out.NotRead = notRead
	return out, mismatch, nil
}

func decodeDefaultSchema(set resultSet) (string, error) {
	if len(set.rows) != 1 {
		return "", invalidRead("context returned %d rows", len(set.rows))
	}
	f := fieldsOf("context", set, 0)
	return f.text("default_schema"), f.err
}

// decodeSchemas returns the schemas and a map from schema_id to name.
func decodeSchemas(db model.DatabaseID, set resultSet) (map[int64]string, []model.Schema, error) {
	names := map[int64]string{}
	schemas := []model.Schema{}
	err := each("schemas", set, func(f *fields) error {
		id, name := f.integer("schema_id"), f.text("name")
		if _, repeated := names[id]; repeated {
			return invalidRead("schemas: schema_id %d repeats", id)
		}
		names[id] = name
		schemas = append(schemas, model.Schema{Key: model.ObjectKey{DB: db, Class: model.ClassSchema, ID: idText(id)}, Name: name})
		return nil
	})
	return names, schemas, err
}

// decodeObjects returns the schema-scoped objects and a map from object_id
// to object, used to resolve foreign key ends. A repeated key is an error
// (§2 R4).
func decodeObjects(db model.DatabaseID, set resultSet, schemaNames map[int64]string) (map[int64]model.Object, []model.Object, error) {
	visible := map[int64]model.Object{}
	objects := []model.Object{}
	err := each("objects", set, func(f *fields) error {
		id := f.integer("object_id")
		schema := f.text("schema_name")
		if f.isNull("schema_name") {
			name, ok := schemaNames[f.integer("schema_id")]
			if !ok {
				return invalidRead("objects: object %d is listed but its schema is not visible", id)
			}
			schema = name
		}
		key, ok := objectKey(db, f.text("type"), id, f.integer("parent_object_id"), f.text("create_date"))
		if f.err != nil {
			return f.err
		}
		if !ok {
			return invalidRead("objects: unexpected type %q", f.text("type"))
		}
		if _, repeated := visible[id]; repeated {
			return invalidRead("objects: object %d repeats", id)
		}
		object := model.Object{Key: key, Schema: schema, Name: f.text("name"), ModifiedHint: f.text("modify_date")}
		visible[id] = object
		objects = append(objects, object)
		return nil
	})
	return visible, objects, err
}

func decodeDatabaseTriggers(db model.DatabaseID, set resultSet) ([]model.Object, error) {
	seen := map[int64]bool{}
	triggers := []model.Object{}
	err := each("database_triggers", set, func(f *fields) error {
		id := f.integer("object_id")
		if seen[id] {
			return invalidRead("database_triggers: trigger %d repeats", id)
		}
		seen[id] = true
		triggers = append(triggers, model.Object{Key: databaseTriggerKey(db, id), Name: f.text("name"), ModifiedHint: f.text("modify_date")})
		return nil
	})
	return triggers, err
}

// decodeEdges builds the foreign keys with both ends (§4.3). An end whose
// object is not in the visible list is "not accessible" when coverage is
// unproven; with full coverage that cannot happen in a consistent read, so
// it is reported as a mismatch.
func decodeEdges(db model.DatabaseID, keysSet, columnsSet resultSet, visible map[int64]model.Object, fullCoverage bool) ([]model.Edge, string, error) {
	type columnPair struct{ from, to string }
	columnsByKey := map[int64][]columnPair{}
	err := each("foreign_key_columns", columnsSet, func(f *fields) error {
		id := f.integer("foreign_key_id")
		// "" stands for a column this login cannot read (model.EdgeEnd).
		columnsByKey[id] = append(columnsByKey[id], columnPair{from: f.text("from_column"), to: f.text("to_column")})
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	mismatch := ""
	resolveEnd := func(edgeName string, objectID int64, columns []string) model.EdgeEnd {
		end := model.EdgeEnd{ObjectID: idText(objectID), Columns: columns}
		if object, ok := visible[objectID]; ok {
			end.State, end.Key, end.Schema, end.Name = model.EndResolved, object.Key, object.Schema, object.Name
			return end
		}
		if fullCoverage {
			end.State, end.Reason = model.EndUnknown, "not in the object list although coverage is full"
			if mismatch == "" {
				mismatch = fmt.Sprintf("foreign_keys: %s refers to object %d, which is not in the object list although coverage is full", edgeName, objectID)
			}
			return end
		}
		end.State, end.Reason = model.EndNotAccessible, "a table this login cannot see"
		return end
	}

	edges := []model.Edge{}
	listed := map[int64]bool{}
	err = each("foreign_keys", keysSet, func(f *fields) error {
		id := f.integer("object_id")
		if listed[id] {
			return invalidRead("foreign_keys: %d repeats", id)
		}
		listed[id] = true
		fromColumns, toColumns := []string{}, []string{}
		for _, pair := range columnsByKey[id] {
			fromColumns = append(fromColumns, pair.from)
			toColumns = append(toColumns, pair.to)
		}
		name := f.text("name")
		edges = append(edges, model.Edge{
			Key:      model.ObjectKey{DB: db, Class: model.ClassConstraint, ID: idText(id), Parent: idText(f.integer("parent_object_id")), Created: f.text("create_date")},
			Name:     name,
			From:     resolveEnd(name, f.integer("parent_object_id"), fromColumns),
			To:       resolveEnd(name, f.integer("referenced_object_id"), toColumns),
			OnDelete: f.text("on_delete"),
			OnUpdate: f.text("on_update"),
			Disabled: f.flag("is_disabled"),
			Trusted:  !f.flag("is_not_trusted"),
		})
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	for id := range columnsByKey {
		if !listed[id] {
			return nil, "", invalidRead("foreign_key_columns: columns for foreign key %d, which is not listed", id)
		}
	}
	return edges, mismatch, nil
}

// decodeNotRead lists the kinds of objects the adapter does not read, with
// their counts (§4.4). Kinds with none are left out; kinds whose view is
// missing on this server are listed with count -1.
func decodeNotRead(set resultSet, presentViews map[string]bool) ([]model.UnreadKind, error) {
	kinds := []model.UnreadKind{}
	err := each("not_read", set, func(f *fields) error {
		if count := f.integer("n"); count > 0 {
			kinds = append(kinds, model.UnreadKind{Kind: f.text("kind"), Count: int(count)})
		}
		return nil
	})
	for _, view := range optionalViews {
		if !presentViews[view.view] {
			kinds = append(kinds, model.UnreadKind{Kind: view.kind, Count: -1, Note: "catalog view sys." + view.view + " is not present on this server"})
		}
	}
	return kinds, err
}

// ---------------------------------------------------------------- keys

// classOf maps sys.objects.type to a catalog class (readObjectTypes).
func classOf(objectType string) (model.Class, bool) {
	switch strings.TrimSpace(objectType) {
	case "U":
		return model.ClassTable, true
	case "V":
		return model.ClassView, true
	case "P", "PC", "X", "RF":
		return model.ClassProcedure, true
	case "FN", "IF", "TF", "FS", "FT", "AF":
		return model.ClassFunction, true
	case "SN":
		return model.ClassSynonym, true
	case "SO":
		return model.ClassSequence, true
	case "TR", "TA":
		return model.ClassTrigger, true
	case "PK", "UQ", "F", "C", "D":
		return model.ClassConstraint, true
	}
	return "", false
}

func idText(n int64) string { return strconv.FormatInt(n, 10) }

// objectKey builds the key of a schema-scoped object: class, object_id and
// create_date, with the parent for triggers and constraints (§4.1).
func objectKey(db model.DatabaseID, objectType string, id, parentID int64, created string) (model.ObjectKey, bool) {
	class, ok := classOf(objectType)
	if !ok {
		return model.ObjectKey{}, false
	}
	key := model.ObjectKey{DB: db, Class: class, ID: idText(id), Created: created}
	if parentID != 0 {
		key.Parent = idText(parentID)
	}
	return key, true
}

// databaseTriggerKey is class and object_id only (§4.1).
func databaseTriggerKey(db model.DatabaseID, id int64) model.ObjectKey {
	return model.ObjectKey{DB: db, Class: model.ClassDBTrigger, ID: idText(id)}
}
