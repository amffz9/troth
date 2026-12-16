package mssql

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"

	"troth/internal/model"
)

// Reading objects: their detail, or their source. One read can take many
// objects, which is what makes reading a whole database quick: most of the
// time goes into starting the thirteen statements, not into their rows. The
// rows are then taken apart object by object, and each object's two passes are
// compared on their own, so an object that changes during the read does not
// spoil the others.

// objectReadSizes are the two sizes an object read is sent in: one object, or
// a full read. A read between them repeats its last object, so the server sees
// two fixed texts and keeps a plan for each.
var objectReadSizes = []int{1, model.MaxObjectsPerRead}

// objectRows is what one read returned for one object.
type objectRows struct {
	sets     sectionSets        // first pass, only this object's rows
	evidence model.ReadEvidence // with PassesMatched for this object alone
}

// Detail reads one object by its id (§4.4). The returned object carries the
// key, schema and name the server reported in this read.
func (c *conn) Detail(ctx context.Context, db model.DatabaseRef, key model.ObjectKey) (model.ObjectDetail, model.ReadEvidence, error) {
	results, evidence, err := c.Details(ctx, db, []model.ObjectKey{key})
	if err != nil {
		return model.ObjectDetail{}, evidence, err
	}
	return results[0].Detail, results[0].Evidence, results[0].Err
}

// Details reads several objects in one batch. Results come in the order of
// keys. An error concerns the whole read; an object's own is in its result.
func (c *conn) Details(ctx context.Context, db model.DatabaseRef, keys []model.ObjectKey) ([]model.DetailResult, model.ReadEvidence, error) {
	objects, evidence, err := c.readObjects(ctx, db, "detail", detailSections, keys)
	if err != nil {
		return nil, evidence, err
	}
	results := make([]model.DetailResult, len(objects))
	for i, object := range objects {
		results[i].Evidence = object.evidence
		if object.evidence.PassesMatched {
			results[i].Detail, results[i].Err = decodeDetail(db.ID, object.sets)
		}
	}
	return results, evidence, nil
}

// Source reads one object's definition (§4.2).
func (c *conn) Source(ctx context.Context, db model.DatabaseRef, key model.ObjectKey) (model.SourceText, model.ReadEvidence, error) {
	results, evidence, err := c.Sources(ctx, db, []model.ObjectKey{key})
	if err != nil {
		return model.SourceText{}, evidence, err
	}
	return results[0].Source, results[0].Evidence, results[0].Err
}

// Sources reads several definitions in one batch, like Details.
func (c *conn) Sources(ctx context.Context, db model.DatabaseRef, keys []model.ObjectKey) ([]model.SourceResult, model.ReadEvidence, error) {
	objects, evidence, err := c.readObjects(ctx, db, "source", sourceSections, keys)
	if err != nil {
		return nil, evidence, err
	}
	results := make([]model.SourceResult, len(objects))
	for i, object := range objects {
		results[i].Evidence = object.evidence
		if object.evidence.PassesMatched {
			results[i].Source, results[i].Err = decodeSource(db.ID, object.sets)
		}
	}
	return results, evidence, nil
}

// readObjects runs one read over the objects and takes it apart.
func (c *conn) readObjects(ctx context.Context, db model.DatabaseRef, statementID string, sections sectionsFor, keys []model.ObjectKey) ([]objectRows, model.ReadEvidence, error) {
	ids, err := objectIDs(keys)
	if err != nil {
		return nil, model.ReadEvidence{}, err
	}
	arguments := objectArguments(ids)
	result, evidence, err := c.runRead(ctx, db.Name, statementID, forObjects(len(arguments), sections), arguments...)
	if err != nil {
		return nil, evidence, err
	}
	first, err := rowsByOwner(result.sections, result.firstPass)
	if err != nil {
		return nil, evidence, err
	}
	second, err := rowsByOwner(result.sections, result.secondPass)
	if err != nil {
		return nil, evidence, err
	}
	objects := make([]objectRows, len(ids))
	for i, id := range ids {
		own := evidence
		ownFirst, ownSecond := first.of(id), second.of(id)
		own.PassesMatched, own.Mismatch = comparePasses(result.sections, ownFirst, ownSecond)
		objects[i] = objectRows{sets: bySection(result.sections, ownFirst), evidence: own}
	}
	return objects, evidence, nil
}

// objectArguments gives every object its parameter. The number of parameters
// is one of objectReadSizes; the last object fills the ones left over.
func objectArguments(ids []int32) []any {
	count := len(ids)
	if count > 1 {
		count = model.MaxObjectsPerRead
	}
	arguments := make([]any, count)
	for i := range arguments {
		arguments[i] = sql.Named(parameterName(i), ids[min(i, len(ids)-1)])
	}
	return arguments
}

// ownedRows is one pass of a read, with the rows of every section kept by the
// object they belong to.
type ownedRows struct {
	columns [][]string          // by section
	rows    []map[int64][][]any // by section, then object id
}

// rowsByOwner sorts one pass by owner_id, keeping the order of the rows.
func rowsByOwner(sections []section, pass []resultSet) (ownedRows, error) {
	owned := ownedRows{columns: make([][]string, len(pass)), rows: make([]map[int64][][]any, len(pass))}
	for i, set := range pass {
		owned.columns[i] = set.columns
		owned.rows[i] = map[int64][][]any{}
		if len(set.rows) == 0 {
			continue
		}
		if set.columns[0] != "owner_id" {
			return ownedRows{}, invalidRead("%s: the first column is %q, not the owner of the row", sections[i].name, set.columns[0])
		}
		for _, row := range set.rows {
			owner, ok := row[0].(int64)
			if !ok {
				return ownedRows{}, invalidRead("%s: a row without an owner", sections[i].name)
			}
			owned.rows[i][owner] = append(owned.rows[i][owner], row)
		}
	}
	return owned, nil
}

// of returns one object's rows, section by section.
func (owned ownedRows) of(id int32) []resultSet {
	sets := make([]resultSet, len(owned.rows))
	for i := range sets {
		// Without rows the columns stay unknown, as in any empty result set:
		// whether another object had rows here says nothing about this one.
		if rows := owned.rows[i][int64(id)]; len(rows) > 0 {
			sets[i] = resultSet{columns: owned.columns[i], rows: rows}
		}
	}
	return sets
}

// objectIDs returns the object_id of every key.
func objectIDs(keys []model.ObjectKey) ([]int32, error) {
	if len(keys) == 0 || len(keys) > model.MaxObjectsPerRead {
		return nil, &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("one read takes 1 to %d objects, not %d", model.MaxObjectsPerRead, len(keys))}
	}
	ids := make([]int32, len(keys))
	for i, key := range keys {
		id, err := objectID(key)
		if err != nil {
			return nil, err
		}
		ids[i] = id
	}
	return ids, nil
}

// objectID returns the SQL Server object_id in a key. Schemas, columns and
// indexes are not objects that a detail or source read takes on their own.
func objectID(key model.ObjectKey) (int32, error) {
	switch key.Class {
	case model.ClassSchema, model.ClassColumn, model.ClassIndex, "":
		return 0, &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("a %q key does not name an object this call reads", key.Class)}
	}
	id, err := strconv.ParseInt(key.ID, 10, 32)
	if err != nil {
		return 0, &model.Error{Kind: model.ErrOther, Message: "the key has no SQL Server object id"}
	}
	return int32(id), nil
}
