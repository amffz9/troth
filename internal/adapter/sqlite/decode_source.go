package sqlite

import (
	"fmt"
	"slices"
	"strings"

	sqlitedrv "modernc.org/sqlite"

	"troth/internal/model"
)

// The second source for Verify (§7 V1, V4). SQLite has no
// INFORMATION_SCHEMA, so the second source is its statement compiler: each
// table and view is named in a SELECT that is prepared, never run, and the
// compiler reports every column and its declared type. That proves each
// column the pragmas listed exists with that type. It does not find a column
// the pragmas left out, unless SELECT * shows it: when SELECT * and the
// pragmas disagree, SELECT * is what is returned, so Verify sees the
// difference. Hidden columns of virtual tables are named explicitly, because
// SELECT * leaves them out.

type columnInfoReader interface {
	ColumnInfo(query string) ([]sqlitedrv.ColumnInfo, error)
}

func (r *reader) secondSource() ([]model.NamedColumn, error) {
	s, err := r.readSchema()
	if err != nil {
		return nil, err
	}
	columns := []model.NamedColumn{}
	for _, object := range s.objects {
		if !hasColumns(object) {
			continue
		}
		listed, unreadable, err := r.readColumns(s, object)
		if err != nil {
			return nil, err
		}
		if unreadable != nil {
			continue // not in the second source either; Verify says so
		}
		named := make([]string, len(listed))
		var visible []string
		for i, column := range listed {
			named[i] = quoteName(column.name)
			if column.hidden != 1 {
				visible = append(visible, column.name)
			}
		}
		table := quoteName(object.name)
		compiled, err := r.columnInfo("SELECT " + strings.Join(named, ", ") + " FROM main." + table)
		if err != nil {
			return nil, err
		}
		star, err := r.columnInfo(fmt.Sprintf(secondSourceSQL, table))
		if err != nil {
			return nil, err
		}
		starNames := make([]string, len(star))
		for i, column := range star {
			starNames[i] = column.Name
		}
		if !slices.Equal(starNames, visible) {
			compiled = star
		}
		objectType := "BASE TABLE"
		if object.kind == "view" {
			objectType = "VIEW"
		}
		for i, column := range compiled {
			columns = append(columns, model.NamedColumn{Object: object.name, Column: column.Name, Type: column.DeclType, Ordinal: i + 1, ObjectType: objectType})
		}
	}
	return columns, nil
}

// columnInfo prepares a statement on the read's connection without running
// it, and returns what the compiler says of its columns.
func (r *reader) columnInfo(text string) ([]sqlitedrv.ColumnInfo, error) {
	r.note(text)
	var info []sqlitedrv.ColumnInfo
	err := r.session.Raw(func(driverConn any) error {
		reader, ok := driverConn.(columnInfoReader)
		if !ok {
			return &model.Error{Kind: model.ErrOther, Message: "the SQLite driver cannot describe a statement's columns"}
		}
		var err error
		info, err = reader.ColumnInfo(text)
		return err
	})
	return info, err
}
