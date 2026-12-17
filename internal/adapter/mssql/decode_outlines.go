package mssql

import (
	"fmt"

	"troth/internal/model"
)

// decodeOutlines builds the outline of every object that has columns, keys or
// parameters. Each row names its owner, and the outline is filed under that
// owner's key from the same read. An owner that is not in the object list means
// that something changed during the read: the returned mismatch says so.
func decodeOutlines(columns, keys, parameters resultSet, visible map[int64]model.Object) (outlines map[model.ObjectKey]model.Outline, mismatch string, err error) {
	byOwner := map[int64]*model.Outline{}
	outlineOf := func(f *fields) *model.Outline {
		id := f.integer("owner_id")
		outline, ok := byOwner[id]
		if !ok {
			outline = &model.Outline{}
			byOwner[id] = outline
		}
		return outline
	}

	err = each("outline_columns", columns, func(f *fields) error {
		typeText, _ := typeDisplay(f)
		outline := outlineOf(f)
		outline.Columns = append(outline.Columns, model.OutlineColumn{
			Name: f.text("name"), Type: typeText, Nullable: f.flag("is_nullable"),
			Identity: f.flag("is_identity"), Computed: f.flag("is_computed"), HasDefault: f.flag("has_default"),
		})
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	lastIndex := map[int64]int64{} // by owner: rows of one index follow each other
	err = each("outline_keys", keys, func(f *fields) error {
		owner, index := f.integer("owner_id"), f.integer("index_id")
		outline := outlineOf(f)
		if last, any := lastIndex[owner]; !any || last != index {
			lastIndex[owner] = index
			outline.Keys = append(outline.Keys, model.OutlineKey{Name: f.text("name"), Primary: f.flag("is_primary_key"), Unique: f.flag("is_unique")})
		}
		key := &outline.Keys[len(outline.Keys)-1]
		key.Columns = append(key.Columns, f.text("column_name"))
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	err = each("outline_parameters", parameters, func(f *fields) error {
		typeText, _ := typeDisplay(f)
		outline := outlineOf(f)
		outline.Parameters = append(outline.Parameters, model.Parameter{
			Ordinal: int(f.integer("parameter_id")), Name: f.text("name"), Type: typeText, Output: f.flag("is_output"),
		})
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	outlines = make(map[model.ObjectKey]model.Outline, len(byOwner))
	for id, outline := range byOwner {
		owner, listed := visible[id]
		if !listed {
			return nil, fmt.Sprintf("outlines: object %d has columns or parameters but is not in the object list", id), nil
		}
		outlines[owner.Key] = *outline
	}
	return outlines, "", nil
}
