package mssql

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"troth/internal/dialect/tsql"
	"troth/internal/model"
)

// sectionSets is one pass of a read, by section name. A section a server
// did not return rows for is an empty result set.
type sectionSets map[string]resultSet

func bySection(sections []section, pass []resultSet) sectionSets {
	sets := sectionSets{}
	for i, s := range sections {
		sets[s.name] = pass[i]
	}
	return sets
}

// errObjectNotVisible is returned when the object section has no row: the
// object was dropped, or this login cannot see it.
func errObjectNotVisible() error {
	return &model.Error{Kind: model.ErrNotFound, Message: "the object was not found or is not visible to this login"}
}

// notShown collects the NotShown sentences of one detail read (§5): every
// feature the read found that model.ObjectDetail has no field for.
type notShown struct{ lines []string }

func (n *notShown) add(format string, args ...any) {
	n.lines = append(n.lines, fmt.Sprintf(format, args...))
}

// decodeDetail builds an object's detail (§4.4) from the first pass of
// detailSections. The object's key, schema and name are the ones the server
// reported in this read, not the ones requested (§5.1).
func decodeDetail(db model.DatabaseID, sets sectionSets) (model.ObjectDetail, error) {
	object, objectType, found, err := decodeObjectRow(db, sets["object"])
	if err != nil {
		return model.ObjectDetail{}, err
	}
	if !found {
		return model.ObjectDetail{}, errObjectNotVisible()
	}
	detail := model.ObjectDetail{Object: object, Properties: []model.Property{}}
	parentID := object.Key.ID
	lines := &notShown{lines: []string{}}

	steps := []func() error{
		func() error { return decodeTableSettings(sets["table"], lines) },
		func() (err error) { detail.Columns, err = decodeColumns(db, parentID, sets["columns"], lines); return },
		func() error {
			// Row C14: SQL Server has no table or view without columns, so an
			// empty column list means the read lost rows; it is never shown.
			if (objectType == "U" || objectType == "V") && len(detail.Columns) == 0 {
				return invalidRead("%s.%s is a %s with no columns returned; SQL Server has no such object, so the read is not used", object.Schema, object.Name, object.Key.Class)
			}
			return nil
		},
		func() (err error) {
			detail.Indexes, err = decodeIndexes(db, parentID, sets["indexes"], sets["index_columns"], lines)
			return
		},
		func() error { return decodeStorage(sets["storage"], lines) },
		func() (err error) { detail.Checks, err = decodeChecks(db, parentID, sets["checks"], lines); return },
		func() (err error) { detail.ForeignKeys, err = decodeForeignKeys(sets["foreign_keys"], lines); return },
		func() (err error) {
			detail.Triggers, err = decodeTriggers(db, parentID, sets["triggers"], sets["trigger_events"], lines)
			return
		},
		func() (err error) { detail.Parameters, err = decodeParameters(sets["parameters"], lines); return },
		func() (err error) { detail.SynonymFor, err = decodeSynonym(sets["synonym"]); return },
		func() (err error) { detail.Properties, err = decodeSequence(sets["sequence"], lines); return },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return model.ObjectDetail{}, err
		}
	}
	detail.NotShown = lines.lines
	return detail, nil
}

// decodeObjectRow reads objectSQL's row. found is false when the server
// returned no row for the id. objectType is sys.objects.type.
func decodeObjectRow(db model.DatabaseID, set resultSet) (object model.Object, objectType string, found bool, err error) {
	switch len(set.rows) {
	case 0:
		return model.Object{}, "", false, nil
	case 1:
	default:
		return model.Object{}, "", false, invalidRead("object: %d rows for one id", len(set.rows))
	}
	f := fieldsOf("object", set, 0)
	id := f.integer("object_id")
	objectType = f.text("type")
	if f.isNull("schema_name") {
		// Only database-level triggers come without a schema (objectSQL).
		object = model.Object{Key: databaseTriggerKey(db, id), Name: f.text("name"), ModifiedHint: f.text("modify_date")}
		return object, objectType, true, f.err
	}
	key, ok := objectKey(db, objectType, id, f.integer("parent_object_id"), f.text("create_date"))
	if f.err != nil {
		return model.Object{}, "", false, f.err
	}
	if !ok {
		return model.Object{}, objectType, true, &model.Error{Kind: model.ErrNotFound, Message: fmt.Sprintf("object %d is of type %s, which this adapter does not read", id, objectType)}
	}
	object = model.Object{Key: key, Schema: f.text("schema_name"), Name: f.text("name"), ModifiedHint: f.text("modify_date")}
	return object, objectType, true, f.err
}

// definitionIn reads a definition column: NULL means this login cannot read
// it (§4.2: HIDDEN, never an empty string).
func definitionIn(f *fields, column string) model.Definition {
	if f.isNull(column) {
		return model.Definition{State: model.DefHidden}
	}
	return model.Definition{State: model.DefPresent, Text: f.text(column)}
}

var absent = model.Definition{State: model.DefAbsent}

// engineWords turns a catalog description such as AS_ROW_START into the
// words of the DDL, AS ROW START.
func engineWords(description string) string { return strings.ReplaceAll(description, "_", " ") }

// decodeTableSettings reads detailTableSQL; there is no row for objects
// that are not tables.
func decodeTableSettings(set resultSet, lines *notShown) error {
	if len(set.rows) > 1 {
		return invalidRead("table: %d rows for one object", len(set.rows))
	}
	return each("table", set, func(f *fields) error {
		switch f.text("temporal_type") {
		case "SYSTEM_VERSIONED_TEMPORAL_TABLE":
			history := "history table " + f.text("history_table")
			if f.isNull("history_table") {
				history = "a history table this login cannot see"
			}
			retention := "INFINITE"
			if period := f.integer("history_retention_period"); period > 0 {
				retention = fmt.Sprintf("%d %s", period, f.text("history_retention_unit"))
			}
			lines.add("Table is SYSTEM_VERSIONED with %s and HISTORY_RETENTION_PERIOD = %s.", history, retention)
		case "HISTORY_TABLE":
			lines.add("Table is the history table of a system-versioned table.")
		}
		if f.flag("is_memory_optimized") {
			lines.add("Table is MEMORY_OPTIMIZED with DURABILITY = %s.", f.text("durability"))
		}
		if f.flag("is_node") {
			lines.add("Table is a graph AS NODE table.")
		}
		if f.flag("is_edge") {
			lines.add("Table is a graph AS EDGE table.")
		}
		if f.flag("is_external") {
			lines.add("Table is an external table.")
		}
		if f.flag("is_filetable") {
			lines.add("Table is a FileTable.")
		}
		if escalation := f.text("lock_escalation"); escalation != "TABLE" {
			lines.add("Table has LOCK_ESCALATION = %s.", escalation)
		}
		if limit := f.integer("text_in_row_limit"); limit > 0 {
			lines.add("Table has the 'text in row' option set to %d bytes.", limit)
		}
		if f.flag("large_value_types_out_of_row") {
			lines.add("Table has the 'large value types out of row' option set.")
		}
		if !f.flag("uses_ansi_nulls") {
			lines.add("Table was created with ANSI_NULLS OFF.")
		}
		if f.flag("lock_on_bulk_load") {
			lines.add("Table has the 'table lock on bulk load' option set.")
		}
		if f.flag("is_change_tracked") {
			lines.add("Table has CHANGE_TRACKING enabled.")
		}
		if f.flag("is_tracked_by_cdc") {
			lines.add("Table is captured by change data capture.")
		}
		if f.flag("is_published") {
			lines.add("Table is published for replication.")
		}
		if f.flag("is_stretched") {
			lines.add("Table uses Stretch Database (REMOTE_DATA_ARCHIVE).")
		}
		if !f.isNull("lob_data_space") && !f.flag("lob_data_space_is_default") {
			lines.add("Table stores large values on %s (TEXTIMAGE_ON).", f.text("lob_data_space"))
		}
		if !f.isNull("filestream_data_space") {
			lines.add("Table stores FILESTREAM data on %s (FILESTREAM_ON).", f.text("filestream_data_space"))
		}
		if ledger := f.text("ledger_type"); ledger != "" && ledger != "NON_LEDGER_TABLE" {
			lines.add("Table is a ledger table (%s).", ledger)
		}
		if period := f.integer("data_retention_period"); !f.isNull("data_retention_period") && period != -1 {
			lines.add("Table has DATA_DELETION with a retention period of %d %s.", period, f.text("data_retention_unit"))
		}
		return nil
	})
}

// decodeColumns reads detailColumnsSQL. A computed column or a default is
// absent, hidden or present; the flag columns tell absent from hidden.
func decodeColumns(db model.DatabaseID, parentID string, set resultSet, lines *notShown) ([]model.Column, error) {
	columns := []model.Column{}
	seen := map[int64]bool{}
	err := each("columns", set, func(f *fields) error {
		id := f.integer("column_id")
		if seen[id] {
			return invalidRead("columns: column %d repeats", id)
		}
		seen[id] = true
		name := f.text("name")
		typeName, typeVisible := typeDisplay(f)
		column := model.Column{
			Key:       model.ObjectKey{DB: db, Class: model.ClassColumn, ID: idText(id), Parent: parentID},
			Ordinal:   int(id),
			Name:      name,
			Type:      typeName,
			Nullable:  f.flag("is_nullable"),
			Collation: f.text("collation_name"),
			Computed:  absent,
			Default:   absent,
		}
		if !typeVisible {
			lines.add("Column %s's data type is not visible to this login.", name)
		}
		if f.flag("is_identity") {
			column.Identity = &model.Identity{Seed: f.text("identity_seed"), Increment: f.text("identity_increment")}
		}
		if f.flag("is_computed") {
			column.Computed = definitionIn(f, "computed_definition")
			column.Persisted = f.flag("computed_persisted")
		}
		if f.integer("default_object_id") != 0 {
			column.DefaultName = f.text("default_name")
			column.Default = definitionIn(f, "default_definition")
		}
		columnFeatures(f, name, lines)
		columns = append(columns, column)
		return nil
	})
	return columns, err
}

// columnFeatures adds a NotShown line for each column setting that
// model.Column cannot carry.
func columnFeatures(f *fields, name string, lines *notShown) {
	if generated := f.text("generated_always_type"); generated != "" && generated != "NOT_APPLICABLE" {
		lines.add("Column %s is GENERATED ALWAYS %s.", name, engineWords(generated))
	}
	if f.flag("is_hidden") {
		lines.add("Column %s is HIDDEN.", name)
	}
	if f.flag("is_sparse") {
		lines.add("Column %s is SPARSE.", name)
	}
	if f.flag("is_column_set") {
		lines.add("Column %s is a COLUMN_SET FOR ALL_SPARSE_COLUMNS.", name)
	}
	if encryption := f.text("encryption_type"); encryption != "" {
		lines.add("Column %s is encrypted with Always Encrypted (%s).", name, encryption)
	}
	if f.flag("is_masked") {
		if f.isNull("masking_function") {
			lines.add("Column %s is MASKED; the masking function is not visible to this login.", name)
		} else {
			lines.add("Column %s is MASKED WITH (FUNCTION = '%s').", name, f.text("masking_function"))
		}
	}
	if f.flag("is_rowguidcol") {
		lines.add("Column %s is ROWGUIDCOL.", name)
	}
	if f.flag("is_filestream") {
		lines.add("Column %s is FILESTREAM.", name)
	}
	if f.integer("xml_collection_id") != 0 {
		form := "CONTENT"
		if f.flag("is_xml_document") {
			form = "DOCUMENT"
		}
		if f.isNull("xml_collection") {
			lines.add("Column %s is typed XML (%s) with a schema collection this read cannot name.", name, form)
		} else {
			lines.add("Column %s is typed XML (%s %s).", name, form, f.text("xml_collection"))
		}
	}
	if graph := f.text("graph_type"); graph != "" {
		lines.add("Column %s is a graph column (%s).", name, graph)
	}
	if f.flag("identity_not_for_replication") {
		lines.add("Column %s's IDENTITY is NOT FOR REPLICATION.", name)
	}
	if f.integer("rule_object_id") != 0 {
		if f.isNull("rule_name") {
			lines.add("Column %s has a bound rule this login cannot see.", name)
		} else {
			lines.add("Column %s has the bound rule %s.", name, f.text("rule_name"))
		}
	}
	switch f.text("type_name_fallback") {
	case "char", "varchar", "binary", "varbinary":
		if !f.flag("is_ansi_padded") {
			lines.add("Column %s was created with ANSI_PADDING OFF.", name)
		}
	}
	if f.flag("is_dropped_ledger_column") {
		lines.add("Column %s is a dropped ledger column.", name)
	}
}

// indexPartRow is one row of detailIndexColumnsSQL.
type indexPartRow struct {
	indexColumnID    int64
	keyOrdinal       int64
	partitionOrdinal int64
	descending       bool
	included         bool
	columnName       *string // nil: a column this login cannot read
	columnstoreOrder int64   // 0 when not ordered, or not read on this server
}

// sys.indexes.type values.
const (
	indexTypeXML                     = 3
	indexTypeSpatial                 = 4
	indexTypeClusteredColumnstore    = 5
	indexTypeNonclusteredColumnstore = 6
)

// decodeIndexes reads detailIndexesSQL and detailIndexColumnsSQL.
func decodeIndexes(db model.DatabaseID, parentID string, indexSet, partSet resultSet, lines *notShown) ([]model.Index, error) {
	type pendingIndex struct {
		index     model.Index
		indexType int64
		parts     []indexPartRow
	}
	byID := map[int64]*pendingIndex{}
	var order []int64
	err := each("indexes", indexSet, func(f *fields) error {
		id := f.integer("index_id")
		if byID[id] != nil {
			return invalidRead("indexes: index %d repeats", id)
		}
		index := model.Index{
			Key:              model.ObjectKey{DB: db, Class: model.ClassIndex, ID: idText(id), Parent: parentID},
			Name:             f.text("name"),
			Type:             f.text("type_desc"),
			Unique:           f.flag("is_unique"),
			PrimaryKey:       f.flag("is_primary_key"),
			UniqueConstraint: f.flag("is_unique_constraint"),
			Disabled:         f.flag("is_disabled"),
			Filter:           absent,
		}
		if f.flag("has_filter") {
			index.Filter = definitionIn(f, "filter_definition")
		}
		indexOptions(f, index.Name, f.integer("type"), lines)
		byID[id] = &pendingIndex{index: index, indexType: f.integer("type")}
		order = append(order, id)
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = each("index_columns", partSet, func(f *fields) error {
		indexID := f.integer("index_id")
		pending := byID[indexID]
		if pending == nil {
			return invalidRead("index_columns: part of index %d, which is not listed", indexID)
		}
		pending.parts = append(pending.parts, indexPartRow{
			indexColumnID:    f.integer("index_column_id"),
			keyOrdinal:       f.integer("key_ordinal"),
			partitionOrdinal: f.integer("partition_ordinal"),
			descending:       f.flag("is_descending_key"),
			included:         f.flag("is_included_column"),
			columnName:       f.textOrNil("column_name"),
			columnstoreOrder: f.integer("columnstore_order"),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	indexes := []model.Index{}
	for _, id := range order {
		pending := byID[id]
		parts, err := buildIndexParts(pending.indexType, pending.parts)
		if err != nil {
			return nil, err
		}
		pending.index.Parts = parts
		if ordered := columnstoreOrder(pending.parts); ordered != "" {
			lines.add("Index %s is a columnstore index ORDER (%s).", pending.index.Name, ordered)
		}
		indexes = append(indexes, pending.index)
	}
	return indexes, nil
}

// indexOptions adds a NotShown line for each index setting that
// model.Index cannot carry.
func indexOptions(f *fields, name string, indexType int64, lines *notShown) {
	if fill := f.integer("fill_factor"); fill > 0 {
		lines.add("Index %s has FILLFACTOR = %d.", name, fill)
	}
	if f.flag("is_padded") {
		lines.add("Index %s has PAD_INDEX = ON.", name)
	}
	if f.flag("ignore_dup_key") {
		lines.add("Index %s has IGNORE_DUP_KEY = ON.", name)
	}
	// Columnstore indexes always report both lock options off.
	columnstore := indexType == indexTypeClusteredColumnstore || indexType == indexTypeNonclusteredColumnstore
	if !columnstore && !f.isNull("allow_row_locks") && !f.flag("allow_row_locks") {
		lines.add("Index %s has ALLOW_ROW_LOCKS = OFF.", name)
	}
	if !columnstore && !f.isNull("allow_page_locks") && !f.flag("allow_page_locks") {
		lines.add("Index %s has ALLOW_PAGE_LOCKS = OFF.", name)
	}
	if f.flag("optimize_for_sequential_key") {
		lines.add("Index %s has OPTIMIZE_FOR_SEQUENTIAL_KEY = ON.", name)
	}
	if f.flag("suppress_dup_key_messages") {
		lines.add("Index %s has SUPPRESS_DUP_KEY_MESSAGES = ON.", name)
	}
	if delay := f.integer("compression_delay"); delay > 0 {
		lines.add("Index %s has COMPRESSION_DELAY = %d minutes.", name, delay)
	}
	if f.flag("statistics_norecompute") {
		lines.add("Index %s has STATISTICS_NORECOMPUTE = ON.", name)
	}
	if f.flag("auto_created") {
		lines.add("Index %s was created by automatic tuning.", name)
	}
	switch indexType {
	case indexTypeXML:
		if f.isNull("xml_secondary_type") {
			lines.add("Index %s is a PRIMARY XML index.", name)
		} else {
			lines.add("Index %s is a secondary XML index USING XML INDEX %s FOR %s.", name, f.text("xml_primary_index"), f.text("xml_secondary_type"))
		}
	case indexTypeSpatial:
		lines.add("Index %s is a spatial index with %s.", name, tessellation(f))
	}
	if !f.isNull("bucket_count") {
		lines.add("Index %s has BUCKET_COUNT = %d.", name, f.integer("bucket_count"))
	}
}

// tessellation words a spatial index's settings as in its DDL. A geography
// index has no bounding box, and an automatic grid has no grid levels.
func tessellation(f *fields) string {
	settings := []string{"USING " + f.text("tessellation_scheme")}
	if !f.isNull("box_xmin") {
		var box []string
		for _, column := range []string{"box_xmin", "box_ymin", "box_xmax", "box_ymax"} {
			box = append(box, plainNumber(f.text(column)))
		}
		settings = append(settings, "BOUNDING_BOX = ("+strings.Join(box, ", ")+")")
	}
	if !f.isNull("grids") {
		settings = append(settings, "GRIDS = ("+f.text("grids")+")")
	}
	settings = append(settings, fmt.Sprintf("CELLS_PER_OBJECT = %d", f.integer("cells_per_object")))
	return strings.Join(settings, ", ")
}

// plainNumber turns 1.0000000000000000e+002 into 100, keeping every digit
// that matters.
func plainNumber(text string) string {
	number, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return text
	}
	return strconv.FormatFloat(number, 'f', -1, 64)
}

// buildIndexParts orders key parts by key ordinal, then the other parts in
// storage order: included columns, the columns of a columnstore index, and
// the column of an XML or spatial index, none of which has a key ordinal.
// A column listed only because it partitions a rowstore index is not a part
// of it; decodeStorage names the partitioning.
func buildIndexParts(indexType int64, rows []indexPartRow) ([]model.IndexPart, error) {
	columnstore := indexType == indexTypeClusteredColumnstore || indexType == indexTypeNonclusteredColumnstore
	var keys, others []indexPartRow
	seen := map[int64]bool{}
	for _, row := range rows {
		if seen[row.indexColumnID] {
			return nil, invalidRead("index_columns: index column %d repeats", row.indexColumnID)
		}
		seen[row.indexColumnID] = true
		switch {
		case row.keyOrdinal > 0:
			keys = append(keys, row)
		case row.partitionOrdinal > 0 && !row.included && !columnstore:
			// partition column only
		default:
			others = append(others, row)
		}
	}
	sort.SliceStable(keys, func(a, b int) bool { return keys[a].keyOrdinal < keys[b].keyOrdinal })

	parts := []model.IndexPart{}
	add := func(row indexPartRow, included bool) {
		part := model.IndexPart{Kind: model.PartColumn, Descending: row.descending, Included: included}
		if row.columnName == nil {
			part.Kind = model.PartNotAccessible
		} else {
			part.Text = *row.columnName
		}
		parts = append(parts, part)
	}
	for i, row := range keys {
		if row.keyOrdinal != int64(i+1) {
			return nil, invalidRead("index_columns: key ordinals are not 1..n")
		}
		add(row, false)
	}
	for _, row := range others {
		add(row, row.included)
	}
	return parts, nil
}

// columnstoreOrder lists the ORDER columns of an ordered columnstore index.
func columnstoreOrder(rows []indexPartRow) string {
	var ordered []indexPartRow
	for _, row := range rows {
		if row.columnstoreOrder > 0 {
			ordered = append(ordered, row)
		}
	}
	sort.Slice(ordered, func(a, b int) bool { return ordered[a].columnstoreOrder < ordered[b].columnstoreOrder })
	names := make([]string, len(ordered))
	for i, row := range ordered {
		names[i] = "a column this login cannot read"
		if row.columnName != nil {
			names[i] = *row.columnName
		}
	}
	return strings.Join(names, ", ")
}

// decodeStorage reads detailStorageSQL: partitioning, a filegroup other than
// the default, and data compression, for the heap and each index.
func decodeStorage(set resultSet, lines *notShown) error {
	return each("storage", set, func(f *fields) error {
		subject := "Index " + f.text("index_name")
		if f.integer("index_id") == 0 {
			subject = "Table"
		}
		switch {
		case f.text("data_space_type") == "PS":
			lines.add("%s is partitioned by partition scheme %s on (%s).", subject, f.text("data_space"), f.text("partition_columns"))
		case !f.isNull("data_space") && !f.flag("data_space_is_default"):
			lines.add("%s is stored on filegroup %s.", subject, f.text("data_space"))
		}
		if compression := f.text("compression"); compression != "" {
			lines.add("%s uses DATA_COMPRESSION = %s.", subject, compression)
		}
		return nil
	})
}

func decodeChecks(db model.DatabaseID, parentID string, set resultSet, lines *notShown) ([]model.Check, error) {
	checks := []model.Check{}
	err := each("checks", set, func(f *fields) error {
		name := f.text("name")
		checks = append(checks, model.Check{
			Key:        model.ObjectKey{DB: db, Class: model.ClassConstraint, ID: idText(f.integer("object_id")), Parent: parentID, Created: f.text("create_date")},
			Name:       name,
			Definition: definitionIn(f, "definition"),
			Disabled:   f.flag("is_disabled"),
		})
		if f.flag("is_not_trusted") && !f.flag("is_disabled") {
			// True after WITH NOCHECK, and always for a NOT FOR REPLICATION
			// check, so the line names the state and not the cause.
			lines.add("Check constraint %s is not trusted by the server.", name)
		}
		if f.flag("is_not_for_replication") {
			lines.add("Check constraint %s is NOT FOR REPLICATION.", name)
		}
		return nil
	})
	return checks, err
}

// decodeForeignKeys reads detailForeignKeysSQL: which foreign keys there are,
// and what the edges of the names read cannot carry.
func decodeForeignKeys(set resultSet, lines *notShown) ([]model.ForeignKeyID, error) {
	var keys []model.ForeignKeyID
	err := each("foreign_keys", set, func(f *fields) error {
		keys = append(keys, model.ForeignKeyID{ID: idText(f.integer("object_id")), Name: f.text("name")})
		if f.flag("is_not_for_replication") {
			lines.add("Foreign key %s is NOT FOR REPLICATION.", f.text("name"))
		}
		return nil
	})
	return keys, err
}

// decodeTriggers reads detailTriggersSQL and attaches the events from
// detailTriggerEventsSQL.
func decodeTriggers(db model.DatabaseID, parentID string, triggerSet, eventSet resultSet, lines *notShown) ([]model.Trigger, error) {
	triggers := []model.Trigger{}
	positionByID := map[int64]int{}
	err := each("triggers", triggerSet, func(f *fields) error {
		id := f.integer("object_id")
		if _, repeated := positionByID[id]; repeated {
			return invalidRead("triggers: trigger %d repeats", id)
		}
		trigger := model.Trigger{
			Key:      model.ObjectKey{DB: db, Class: model.ClassTrigger, ID: idText(id), Parent: parentID, Created: f.text("create_date")},
			Name:     f.text("name"),
			Timing:   "AFTER",
			Events:   []string{},
			Disabled: f.flag("is_disabled"),
		}
		if f.flag("is_instead_of") {
			trigger.Timing = "INSTEAD OF"
		}
		if f.flag("is_not_for_replication") {
			lines.add("Trigger %s is NOT FOR REPLICATION.", trigger.Name)
		}
		positionByID[id] = len(triggers)
		triggers = append(triggers, trigger)
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = each("trigger_events", eventSet, func(f *fields) error {
		id := f.integer("trigger_id")
		position, ok := positionByID[id]
		if !ok {
			return invalidRead("trigger_events: event for trigger %d, which is not listed", id)
		}
		trigger := &triggers[position]
		event := f.text("event")
		trigger.Events = append(trigger.Events, event)
		if f.flag("is_first") {
			lines.add("Trigger %s is set to fire first for %s.", trigger.Name, event)
		}
		if f.flag("is_last") {
			lines.add("Trigger %s is set to fire last for %s.", trigger.Name, event)
		}
		return nil
	})
	return triggers, err
}

func decodeParameters(set resultSet, lines *notShown) ([]model.Parameter, error) {
	parameters := []model.Parameter{}
	err := each("parameters", set, func(f *fields) error {
		typeName, typeVisible := typeDisplay(f)
		parameter := model.Parameter{
			Ordinal: int(f.integer("parameter_id")),
			Name:    f.text("name"),
			Type:    typeName,
			Output:  f.flag("is_output"),
		}
		if !typeVisible {
			subject := "Parameter " + parameter.Name
			if parameter.Ordinal == 0 {
				subject = "The return value"
			}
			lines.add("%s's data type is not visible to this login.", subject)
		}
		parameters = append(parameters, parameter)
		return nil
	})
	return parameters, err
}

func decodeSynonym(set resultSet) (string, error) {
	if len(set.rows) > 1 {
		return "", invalidRead("synonym: %d rows", len(set.rows))
	}
	target := ""
	err := each("synonym", set, func(f *fields) error {
		target = f.text("base_object_name")
		return nil
	})
	return target, err
}

// decodeSequence reads detailSequenceSQL into Properties, with values in
// the engine's words.
func decodeSequence(set resultSet, lines *notShown) ([]model.Property, error) {
	properties := []model.Property{}
	if len(set.rows) > 1 {
		return nil, invalidRead("sequence: %d rows", len(set.rows))
	}
	err := each("sequence", set, func(f *fields) error {
		typeName, typeVisible := typeDisplay(f)
		if !typeVisible {
			lines.add("The sequence's data type is not visible to this login.")
		}
		cycle := "NO CYCLE"
		if f.flag("is_cycling") {
			cycle = "CYCLE"
		}
		cache := "NO CACHE"
		switch {
		case f.flag("is_cached") && f.isNull("cache_size"):
			cache = "CACHE" // the server chooses the size
		case f.flag("is_cached"):
			cache = fmt.Sprintf("CACHE %d", f.integer("cache_size"))
		}
		properties = append(properties,
			model.Property{Name: "data type", Value: typeName},
			model.Property{Name: "start", Value: f.text("start_value")},
			model.Property{Name: "increment", Value: f.text("increment")},
			model.Property{Name: "minimum", Value: f.text("minimum_value")},
			model.Property{Name: "maximum", Value: f.text("maximum_value")},
			model.Property{Name: "cycle", Value: cycle},
			model.Property{Name: "cache", Value: cache},
		)
		return nil
	})
	return properties, err
}

// plainName matches names that need no brackets in a statement.
var plainName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// quotedIfNeeded brackets a name that would not be read as one name without
// them. The type text goes into generated DDL as it is.
func quotedIfNeeded(name string) string {
	if plainName.MatchString(name) {
		return name
	}
	return tsql.QuoteIdent(name)
}

// typeDisplay formats the type of a column, parameter or sequence from the
// type columns their statements share. visible is false when this login
// cannot see the type's row and the type is not a system type: the result
// then says so in words rather than showing a name without its length (and
// the caller adds a NotShown line).
func typeDisplay(f *fields) (display string, visible bool) {
	name := f.text("type_name")
	if f.isNull("type_name") {
		isSystemType := f.integer("user_type_id") == f.integer("system_type_id")
		if isSystemType && !f.isNull("type_name_fallback") {
			name = f.text("type_name_fallback")
		} else {
			return "(type not visible to this login)", false
		}
	} else if f.flag("type_user_defined") {
		return quotedIfNeeded(f.text("type_schema")) + "." + quotedIfNeeded(name), true
	}
	if name == "sysname" {
		// The one system alias type. INFORMATION_SCHEMA reports it as its
		// base type, so the detail does too and the two sources agree (row C11).
		return "nvarchar(128)", true
	}
	maxLength := f.integer("max_length") // bytes; -1 for max
	length := maxLength
	if (name == "nchar" || name == "nvarchar") && maxLength > 0 {
		length = maxLength / 2
	}
	return formatType(name, length, f.integer("num_precision"), f.integer("scale")), true
}

// formatType gives the display type for a system type. length is in
// characters (bytes for binary types), -1 for max.
func formatType(name string, length, precision, scale int64) string {
	switch name {
	case "char", "varchar", "binary", "varbinary", "nchar", "nvarchar":
		if length == -1 {
			return name + "(max)"
		}
		return fmt.Sprintf("%s(%d)", name, length)
	case "decimal", "numeric":
		return fmt.Sprintf("%s(%d,%d)", name, precision, scale)
	case "datetime2", "time", "datetimeoffset":
		return fmt.Sprintf("%s(%d)", name, scale)
	}
	return name
}
