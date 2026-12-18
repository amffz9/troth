package postgres

import (
	"fmt"
	"strings"

	"troth/internal/model"
)

// decodeSource returns an object's definition (§4.2) from its rows of
// sourceSections, choosing the section by the object's class. PostgreSQL
// shows every definition to every login, so a definition is never HIDDEN: a
// missing one means the object changed while the read ran (mismatch).
func decodeSource(db model.DatabaseID, sets sectionSets) (model.SourceText, string, error) {
	object, _, found, dropped, err := decodeObjectRow(db, sets["object"])
	if err != nil || dropped != "" {
		return model.SourceText{}, dropped, err
	}
	if !found {
		return model.SourceText{}, "", errObjectNotVisible()
	}
	source := model.SourceText{Object: object}
	section := ""
	switch object.Key.Class {
	case model.ClassView:
		section = "view"
	case model.ClassFunction, model.ClassProcedure:
		section = "routine"
	case model.ClassTrigger:
		section = "trigger"
	case model.ClassConstraint:
		section = "constraint"
	default:
		// Tables and sequences have no stored definition; their DDL is
		// generated from the detail.
		source.Definition = absent
		return source, "", nil
	}
	set := sets[section]
	if len(set.rows) != 1 {
		return model.SourceText{}, "", invalidRead("%s: %d rows for one object", section, len(set.rows))
	}
	f := fieldsOf(section, set, 0)
	text := f.textOrNil("definition")
	if f.err != nil {
		return model.SourceText{}, "", f.err
	}
	if text == nil {
		return model.SourceText{}, fmt.Sprintf("%s: the definition of %s could not be written; it changed while the read ran", section, object.Name), nil
	}
	source.Definition = present(*text)
	return source, "", nil
}

// decodeSecondSource reads secondSourceColumnsSQL. Types are put together
// the way format_type writes them, which is how the detail shows them, so that
// Verify can compare the two (§7 V1).
func decodeSecondSource(set resultSet) ([]model.NamedColumn, error) {
	columns := []model.NamedColumn{}
	err := each("information_schema_columns", set, func(f *fields) error {
		column := model.NamedColumn{
			Schema:     f.text("table_schema"),
			Object:     f.text("table_name"),
			Column:     f.text("column_name"),
			Ordinal:    int(f.integer("ordinal")),
			ObjectType: f.text("table_type"),
		}
		switch column.ObjectType {
		case "FOREIGN":
			// A foreign table is a table in the list, as the model has only
			// tables and views to compare.
			column.ObjectType = "BASE TABLE"
		case "MATERIALIZED VIEW":
			column.ObjectType = "VIEW"
		}
		switch {
		case !f.isNull("known_type"):
			column.Type = f.text("known_type")
		case !f.isNull("domain_qualified"):
			column.Type = f.text("domain_qualified")
		case f.text("data_type") == "ARRAY":
			if f.isNull("element_data_type") {
				return invalidRead("information_schema_columns: %s.%s.%s is an array whose element type is not listed", column.Schema, column.Object, column.Column)
			}
			column.Type = infoSchemaType(typeParts{
				dataType: f.text("element_data_type"), charLength: f.integer("element_char_length"),
				precision: f.integer("element_numeric_precision"), scale: f.integer("element_numeric_scale"),
				hasPrecision: !f.isNull("element_numeric_precision"), datetimePrecision: f.integer("element_datetime_precision"),
				hasDatetimePrecision: !f.isNull("element_datetime_precision"), intervalType: f.text("element_interval_type"),
				udtQualified: f.text("element_udt_qualified"),
			}) + "[]"
		default:
			column.Type = infoSchemaType(typeParts{
				dataType: f.text("data_type"), charLength: f.integer("char_length"),
				precision: f.integer("numeric_precision"), scale: f.integer("numeric_scale"),
				hasPrecision: !f.isNull("numeric_precision"), datetimePrecision: f.integer("datetime_precision"),
				hasDatetimePrecision: !f.isNull("datetime_precision"), intervalType: f.text("interval_type"),
				udtQualified: f.text("udt_qualified"),
			})
		}
		columns = append(columns, column)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return columns, nil
}

// typeParts is one column type as the information schema describes it.
type typeParts struct {
	dataType             string
	charLength           int64
	precision, scale     int64
	hasPrecision         bool
	datetimePrecision    int64
	hasDatetimePrecision bool
	intervalType         string
	udtQualified         string // quoted schema.name of the type
}

// infoSchemaType writes a type the way format_type does. data_type is
// format_type without the modifier for PostgreSQL's own types, and
// USER-DEFINED for any other, which format_type writes with its schema
// because a read sets the search path to pg_catalog alone.
//
// A time type declared with precision 6 is written by format_type with "(6)"
// but cannot be told from one declared without precision here, whose
// precision the information schema also gives as 6; both are written without.
func infoSchemaType(t typeParts) string {
	switch t.dataType {
	case "USER-DEFINED":
		return t.udtQualified
	case "character varying", "character", "bit", "bit varying":
		if t.charLength > 0 {
			return fmt.Sprintf("%s(%d)", t.dataType, t.charLength)
		}
		return t.dataType
	case "numeric":
		if t.hasPrecision {
			return fmt.Sprintf("numeric(%d,%d)", t.precision, t.scale)
		}
		return t.dataType
	case "timestamp without time zone", "timestamp with time zone", "time without time zone", "time with time zone":
		if t.hasDatetimePrecision && t.datetimePrecision != 6 {
			base, zone, _ := strings.Cut(t.dataType, " ")
			return fmt.Sprintf("%s(%d) %s", base, t.datetimePrecision, zone)
		}
		return t.dataType
	case "interval":
		text := "interval"
		if t.intervalType != "" {
			text += " " + strings.ToLower(t.intervalType)
		}
		if t.hasDatetimePrecision && t.datetimePrecision != 6 {
			text += fmt.Sprintf("(%d)", t.datetimePrecision)
		}
		return text
	}
	return t.dataType
}
