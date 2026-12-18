package postgres

import (
	"context"
	"fmt"
	"strconv"

	"troth/internal/model"
)

// Reading objects: their detail, or their source. One read takes many
// objects, which is what makes reading a whole database quick. The rows are
// then taken apart object by object, so an object that changed during the
// read does not spoil the others.

// Detail reads one object by its key (§4.4). The returned object carries the
// key, schema and name the server reported in this read.
func (c *conn) Detail(ctx context.Context, db model.DatabaseRef, key model.ObjectKey) (model.ObjectDetail, model.ReadEvidence, error) {
	results, evidence, err := c.Details(ctx, db, []model.ObjectKey{key})
	if err != nil {
		return model.ObjectDetail{}, evidence, err
	}
	return results[0].Detail, results[0].Evidence, results[0].Err
}

// Details reads several objects in one read. Results come in the order of
// keys. An error concerns the whole read; an object's own is in its result.
func (c *conn) Details(ctx context.Context, db model.DatabaseRef, keys []model.ObjectKey) ([]model.DetailResult, model.ReadEvidence, error) {
	objects, evidence, err := c.readObjects(ctx, db, "detail", detailSections, keys)
	if err != nil {
		return nil, evidence, err
	}
	results := make([]model.DetailResult, len(objects))
	for i, object := range objects {
		own := evidence
		detail, mismatch, err := decodeDetail(db.ID, object)
		if mismatch != "" {
			own.PassesMatched, own.Mismatch = false, mismatch
			detail, err = model.ObjectDetail{}, nil
		}
		results[i] = model.DetailResult{Detail: detail, Evidence: own, Err: err}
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

// Sources reads several definitions in one read, like Details.
func (c *conn) Sources(ctx context.Context, db model.DatabaseRef, keys []model.ObjectKey) ([]model.SourceResult, model.ReadEvidence, error) {
	objects, evidence, err := c.readObjects(ctx, db, "source", sourceSections, keys)
	if err != nil {
		return nil, evidence, err
	}
	results := make([]model.SourceResult, len(objects))
	for i, object := range objects {
		own := evidence
		source, mismatch, err := decodeSource(db.ID, object)
		if mismatch != "" {
			own.PassesMatched, own.Mismatch = false, mismatch
			source, err = model.SourceText{}, nil
		}
		results[i] = model.SourceResult{Source: source, Evidence: own, Err: err}
	}
	return results, evidence, nil
}

// readObjects runs one read over the objects and returns each object's rows,
// by section, in the order of keys.
func (c *conn) readObjects(ctx context.Context, db model.DatabaseRef, statementID string, sections func(idsByFamily) sectionsFor, keys []model.ObjectKey) ([]sectionSets, model.ReadEvidence, error) {
	owners, ids, err := objectIDs(keys)
	if err != nil {
		return nil, model.ReadEvidence{}, err
	}
	result, evidence, err := c.runRead(ctx, db.Name, statementID, sections(ids))
	if err != nil {
		return nil, evidence, err
	}
	byOwner, err := rowsByOwner(result.sets)
	if err != nil {
		return nil, evidence, err
	}
	objects := make([]sectionSets, len(owners))
	for i, owner := range owners {
		objects[i] = byOwner[owner]
		if objects[i] == nil {
			objects[i] = sectionSets{}
		}
	}
	return objects, evidence, nil
}

// rowsByOwner sorts a read's rows by owner_id, keeping the order of the rows.
func rowsByOwner(sets sectionSets) (map[string]sectionSets, error) {
	owned := map[string]sectionSets{}
	for name, set := range sets {
		if len(set.rows) == 0 {
			continue
		}
		if len(set.columns) == 0 || set.columns[0] != "owner_id" {
			return nil, invalidRead("%s: the first column is not the owner of the row", name)
		}
		for _, row := range set.rows {
			if len(row) == 0 || row[0] == nil {
				return nil, invalidRead("%s: a row without an owner", name)
			}
			owner := *row[0]
			if owned[owner] == nil {
				owned[owner] = sectionSets{}
			}
			ownSet := owned[owner][name]
			ownSet.columns = set.columns
			ownSet.rows = append(ownSet.rows, row)
			owned[owner][name] = ownSet
		}
	}
	return owned, nil
}

// objectIDs returns every key's owner_id, and the oids by catalog. Schemas,
// columns and indexes are not objects that a detail or source read takes on
// their own.
func objectIDs(keys []model.ObjectKey) ([]string, idsByFamily, error) {
	var ids idsByFamily
	if len(keys) == 0 || len(keys) > model.MaxObjectsPerRead {
		return nil, ids, &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("one read takes 1 to %d objects, not %d", model.MaxObjectsPerRead, len(keys))}
	}
	owners := make([]string, len(keys))
	for i, key := range keys {
		oid, err := strconv.ParseUint(key.ID, 10, 32)
		if err != nil || oid == 0 {
			return nil, ids, &model.Error{Kind: model.ErrOther, Message: "the key has no PostgreSQL oid"}
		}
		id := uint32(oid)
		var family string
		switch key.Class {
		case model.ClassTable, model.ClassView, model.ClassSequence:
			family, ids.relations = "r", append(ids.relations, id)
		case model.ClassFunction, model.ClassProcedure:
			family, ids.routines = "p", append(ids.routines, id)
		case model.ClassTrigger:
			family, ids.triggers = "t", append(ids.triggers, id)
		case model.ClassConstraint:
			family, ids.constraints = "k", append(ids.constraints, id)
		default:
			return nil, ids, &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("a %q key does not name an object this call reads", key.Class)}
		}
		owners[i] = family + strconv.FormatUint(oid, 10) // as the server writes it
	}
	return owners, ids, nil
}
