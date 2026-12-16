package mssql

import "troth/internal/model"

// decodeSource returns an object's definition (§4.2) from the first pass of
// sourceSections, choosing the section by the object's type.
func decodeSource(db model.DatabaseID, sets sectionSets) (model.SourceText, error) {
	object, objectType, found, err := decodeObjectRow(db, sets["object"])
	if err != nil {
		return model.SourceText{}, err
	}
	if !found {
		return model.SourceText{}, errObjectNotVisible()
	}
	source := model.SourceText{Object: object}
	moduleSet, checkSet, defaultSet := sets["module"], sets["check"], sets["default"]
	switch objectType {
	case "V", "P", "FN", "IF", "TF", "TR", "RF", "R":
		// No row at all means the module's row is withheld from this login.
		source.Definition, err = definitionFromSection("module", moduleSet)
	case "C":
		source.Definition, err = definitionFromSection("check", checkSet)
	case "D":
		source.Definition, err = definitionFromSection("default", defaultSet)
		if err == nil && len(defaultSet.rows) == 0 && len(moduleSet.rows) == 1 {
			// A default created with CREATE DEFAULT is a module, not a
			// default constraint.
			source.Definition, err = definitionFromSection("module", moduleSet)
		}
	default:
		// Tables, synonyms, sequences, keys and CLR objects have no stored
		// T-SQL definition; their DDL is generated from the detail.
		source.Definition = absent
	}
	if err != nil {
		return model.SourceText{}, err
	}
	return source, nil
}

// definitionFromSection reads the definition column of a section that has at
// most one row. No row, like a NULL definition, means hidden.
func definitionFromSection(section string, set resultSet) (model.Definition, error) {
	switch len(set.rows) {
	case 0:
		return model.Definition{State: model.DefHidden}, nil
	case 1:
		f := fieldsOf(section, set, 0)
		definition := definitionIn(f, "definition")
		return definition, f.err
	}
	return model.Definition{}, invalidRead("%s: %d rows for one object", section, len(set.rows))
}

// decodeSecondSource reads secondSourceColumnsSQL. Types are formatted the
// same way as in the detail so that Verify can compare them (§7 V1).
func decodeSecondSource(sets sectionSets) ([]model.NamedColumn, error) {
	columns := []model.NamedColumn{}
	err := each("information_schema_columns", sets["information_schema_columns"], func(f *fields) error {
		column := model.NamedColumn{
			Schema:     f.text("table_schema"),
			Object:     f.text("table_name"),
			Column:     f.text("column_name"),
			Ordinal:    int(f.integer("ordinal")),
			ObjectType: f.text("table_type"),
		}
		dataType := f.text("data_type")
		switch {
		case !f.isNull("domain_name") && f.text("domain_schema") != "sys":
			column.Type = f.text("domain_schema") + "." + f.text("domain_name")
		case !f.isNull("domain_name"):
			column.Type = f.text("domain_name")
		default:
			scale := f.integer("numeric_scale")
			if dataType == "datetime2" || dataType == "time" || dataType == "datetimeoffset" {
				scale = f.integer("datetime_precision")
			}
			column.Type = formatType(dataType, f.integer("char_length"), f.integer("numeric_precision"), scale)
		}
		columns = append(columns, column)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return columns, nil
}
