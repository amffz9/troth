package sqlite

import (
	"fmt"
	"strings"

	"troth/internal/model"
)

// decodeNames builds the names-and-edges unit (§4.4) with the outlines. There
// is no schema level: no model.Schema, and every object's Schema is "".
// Indexes are not listed as objects; they are in the outlines and the detail.
func decodeNames(db model.DatabaseID, s *schema, facts map[string]*objectFacts) model.NamesAndEdges {
	names := model.NamesAndEdges{
		Schemas:  []model.Schema{},
		Objects:  []model.Object{},
		Edges:    []model.Edge{},
		NotRead:  []model.UnreadKind{},
		Outlines: map[model.ObjectKey]model.Outline{},
	}
	var unreadableNames []string
	for _, object := range s.objects {
		if object.kind == "index" {
			continue
		}
		listed := objectOf(db, s, object)
		names.Objects = append(names.Objects, listed)
		found := facts[foldName(object.name)]
		if found == nil {
			continue
		}
		if found.unreadable != nil {
			unreadableNames = append(unreadableNames, object.name)
			continue
		}
		names.Outlines[listed.Key] = outlineOf(db, s, found)
		names.Edges = append(names.Edges, edgesOf(db, s, facts, found)...)
	}
	if len(unreadableNames) > 0 {
		names.NotRead = append(names.NotRead, model.UnreadKind{
			Kind:  "columns of tables and views that SQLite cannot read in this build",
			Count: len(unreadableNames),
			Note:  "they are listed without columns; opening one says why: " + strings.Join(unreadableNames, ", "),
		})
	}
	return names
}

// outlineOf is what completion needs of a table or view.
func outlineOf(db model.DatabaseID, s *schema, facts *objectFacts) model.Outline {
	ignored := &notShown{}
	text := tableTextOf(facts)
	outline := model.Outline{Columns: []model.OutlineColumn{}, Keys: []model.OutlineKey{}, Parameters: []model.Parameter{}}
	for _, column := range buildColumns(db, facts, text, ignored) {
		outline.Columns = append(outline.Columns, model.OutlineColumn{
			Name: column.Name, Type: column.Type, Nullable: column.Nullable, Identity: column.Identity != nil,
			Computed: column.Computed.State != model.DefAbsent, HasDefault: column.Default.State != model.DefAbsent,
		})
	}
	for _, index := range buildIndexes(db, s, facts, ignored) {
		key := model.OutlineKey{Name: index.Name, Primary: index.PrimaryKey, Unique: index.Unique, Columns: []string{}}
		columnsOnly := true
		for _, part := range index.Parts {
			columnsOnly = columnsOnly && part.Kind == model.PartColumn
			key.Columns = append(key.Columns, part.Text)
		}
		if columnsOnly && index.Filter.State == model.DefAbsent {
			outline.Keys = append(outline.Keys, key)
		}
	}
	return outline
}

// edgesOf builds a table's foreign keys (§4.3). SQLite lets a foreign key
// name a table or column that does not exist, and checks that only when a
// row is written with foreign keys on, so a broken foreign key is loaded with
// its end missing and never fails the list.
func edgesOf(db model.DatabaseID, s *schema, facts map[string]*objectFacts, from *objectFacts) []model.Edge {
	groups := groupForeignKeys(from.foreignKeys)
	ids := foreignKeyIDs(groups)
	fromObject := objectOf(db, s, from.object)
	edges := make([]model.Edge, 0, len(groups))
	for i, rows := range groups {
		fromColumns := make([]string, len(rows))
		for j, row := range rows {
			fromColumns[j] = row.from
		}
		edges = append(edges, model.Edge{
			Key:  model.ObjectKey{DB: db, Class: model.ClassConstraint, ID: ids[i], Name: ids[i], Parent: from.object.name},
			Name: ids[i],
			From: model.EdgeEnd{State: model.EndResolved, ObjectID: from.object.name, Key: fromObject.Key, Name: from.object.name, Columns: fromColumns},
			To:   targetEnd(db, s, facts, rows),
			// SQLite stores the actions in its own words, such as NO ACTION.
			OnDelete: rows[0].onDelete,
			OnUpdate: rows[0].onUpdate,
			// A foreign key is never checked against the rows already there,
			// and only enforced on connections that turn foreign_keys on, so
			// nothing proves that the data keeps it.
			Trusted: false,
		})
	}
	return edges
}

// targetEnd resolves the referenced end. A foreign key that names no columns
// refers to the referenced table's primary key, which is read from that
// table and said in the reason.
func targetEnd(db model.DatabaseID, s *schema, facts map[string]*objectFacts, rows []foreignKeyRow) model.EdgeEnd {
	written := rows[0].table
	object, ok := s.lookup(written)
	if !ok || (object.kind != "table" && object.kind != "view") {
		columns := make([]string, len(rows))
		for i, row := range rows {
			if row.to != nil {
				columns[i] = *row.to
			}
		}
		return model.EdgeEnd{State: model.EndMissing, ObjectID: written, Name: written, Columns: columns,
			Reason: "the table " + written + " does not exist"}
	}
	target := objectOf(db, s, object)
	end := model.EdgeEnd{State: model.EndResolved, ObjectID: object.name, Key: target.Key, Name: object.name, Columns: make([]string, len(rows))}
	var reasons []string
	if object.kind == "view" {
		reasons = append(reasons, "it refers to a view, which SQLite refuses when a row is checked")
	}
	targetFacts := facts[foldName(object.name)]
	namesColumns := rows[0].to != nil
	switch {
	case namesColumns:
		var missing []string
		for i, row := range rows {
			end.Columns[i] = *row.to
			if targetFacts != nil && targetFacts.unreadable == nil && !hasColumn(targetFacts, *row.to) {
				missing = append(missing, *row.to)
			}
		}
		if len(missing) > 0 {
			// The table is there, but what the key refers to is not.
			return model.EdgeEnd{State: model.EndMissing, ObjectID: object.name, Name: object.name, Columns: end.Columns,
				Reason: fmt.Sprintf("the table %s has no column %s", object.name, strings.Join(missing, ", "))}
		}
	case targetFacts == nil || targetFacts.unreadable != nil:
		reasons = append(reasons, "it names no columns, so it refers to the primary key of "+object.name+", whose columns cannot be read")
	default:
		primary := primaryKeyColumns(targetFacts)
		if len(primary) == len(rows) {
			copy(end.Columns, primary)
			reasons = append(reasons, "it names no columns, so it refers to the primary key of "+object.name)
		} else {
			reasons = append(reasons, fmt.Sprintf("it names no columns, and the primary key of %s has %d columns, not %d, so SQLite refuses it when a row is checked", object.name, len(primary), len(rows)))
		}
	}
	end.Reason = strings.Join(reasons, "; ")
	return end
}

func hasColumn(facts *objectFacts, name string) bool {
	for _, column := range facts.columns {
		if sameName(column.name, name) {
			return true
		}
	}
	return false
}

// primaryKeyColumns returns the declared primary key's columns in key order.
func primaryKeyColumns(facts *objectFacts) []string {
	var columns []string
	for position := 1; ; position++ {
		found := false
		for _, column := range facts.columns {
			if column.pk == position {
				columns = append(columns, column.name)
				found = true
			}
		}
		if !found {
			return columns
		}
	}
}
