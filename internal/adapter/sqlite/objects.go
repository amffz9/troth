package sqlite

import (
	"context"
	"fmt"

	"troth/internal/model"
)

// Reading objects: their detail or their source. Many objects can be read in
// one transaction; each gets its own result and its own error, and all share
// the read's evidence. One read is one consistent state of the file
// (read.go), so every object's PassesMatched is true.

// Detail reads one object (§4.4). The returned object carries the key and
// name this read found.
func (c *conn) Detail(ctx context.Context, db model.DatabaseRef, key model.ObjectKey) (model.ObjectDetail, model.ReadEvidence, error) {
	results, evidence, err := c.Details(ctx, db, []model.ObjectKey{key})
	if err != nil {
		return model.ObjectDetail{}, evidence, err
	}
	return results[0].Detail, results[0].Evidence, results[0].Err
}

// Details reads tables, views and triggers.
func (c *conn) Details(ctx context.Context, db model.DatabaseRef, keys []model.ObjectKey) ([]model.DetailResult, model.ReadEvidence, error) {
	if err := checkKeys(keys, model.ClassTable, model.ClassView, model.ClassTrigger); err != nil {
		return nil, model.ReadEvidence{}, err
	}
	results := make([]model.DetailResult, len(keys))
	evidence, err := c.read(ctx, db, "detail", func(r *reader) error {
		s, err := r.readSchema()
		if err != nil {
			return err
		}
		for i, key := range keys {
			object, ok := s.lookup(key.ID)
			switch {
			case !ok || object.kind == "index":
				results[i].Err = errNotFound(key)
			case object.kind == "trigger":
				results[i].Detail = decodeTriggerDetail(db.ID, s, object)
			default:
				facts, err := r.readObject(s, object)
				if err != nil {
					return err
				}
				results[i].Detail, results[i].Err = decodeDetail(db.ID, s, facts)
			}
		}
		return nil
	})
	if err != nil {
		return nil, evidence, err
	}
	for i := range results {
		results[i].Evidence = evidence
	}
	return results, evidence, nil
}

// Source reads one object's CREATE text (§4.2).
func (c *conn) Source(ctx context.Context, db model.DatabaseRef, key model.ObjectKey) (model.SourceText, model.ReadEvidence, error) {
	results, evidence, err := c.Sources(ctx, db, []model.ObjectKey{key})
	if err != nil {
		return model.SourceText{}, evidence, err
	}
	return results[0].Source, results[0].Evidence, results[0].Err
}

// Sources reads the sql column of sqlite_schema, exactly as stored, of
// tables, views, triggers and indexes. An index SQLite made for a UNIQUE or
// PRIMARY KEY constraint has no text: its definition is absent.
func (c *conn) Sources(ctx context.Context, db model.DatabaseRef, keys []model.ObjectKey) ([]model.SourceResult, model.ReadEvidence, error) {
	if err := checkKeys(keys, model.ClassTable, model.ClassView, model.ClassTrigger, model.ClassIndex); err != nil {
		return nil, model.ReadEvidence{}, err
	}
	results := make([]model.SourceResult, len(keys))
	evidence, err := c.read(ctx, db, "source", func(r *reader) error {
		s, err := r.readSchema()
		if err != nil {
			return err
		}
		for i, key := range keys {
			object, ok := s.lookup(key.ID)
			if !ok {
				results[i].Err = errNotFound(key)
				continue
			}
			source := model.SourceText{Object: objectOf(db.ID, s, object), Definition: absent}
			if object.sql != nil {
				source.Definition = model.Definition{State: model.DefPresent, Text: *object.sql}
			}
			results[i].Source = source
		}
		return nil
	})
	if err != nil {
		return nil, evidence, err
	}
	for i := range results {
		results[i].Evidence = evidence
	}
	return results, evidence, nil
}

// checkKeys refuses a read of more objects than one read takes, or of a key
// of another class: a column or a constraint is read with its table.
func checkKeys(keys []model.ObjectKey, classes ...model.Class) *model.Error {
	if len(keys) == 0 || len(keys) > model.MaxObjectsPerRead {
		return &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("one read takes 1 to %d objects, not %d", model.MaxObjectsPerRead, len(keys))}
	}
	for _, key := range keys {
		known := false
		for _, class := range classes {
			known = known || key.Class == class
		}
		if !known || key.ID == "" {
			return &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("a %q key does not name an object this call reads", key.Class)}
		}
	}
	return nil
}

func errNotFound(key model.ObjectKey) *model.Error {
	return &model.Error{Kind: model.ErrNotFound, Message: fmt.Sprintf("the file has no %s named %s", key.Class, key.ID)}
}
