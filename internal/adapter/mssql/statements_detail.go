package mssql

import "strings"

// The detail read of one or more objects (§4.4), conventions as in statements.go.
// Every row says which object it belongs to (owner_id), and rows are ordered by
// that first, so that the read can be taken apart object by object (objects.go).
//
// Besides what model.ObjectDetail can show, these statements read every
// catalog setting that changes what the object is, so that the decoder can
// name each one in NotShown (§5: a feature found but not shown is always
// named) and so that a change to any of them between the two passes is
// caught by the comparison. Settings with their default value produce no
// line.
//
// Columns that only some servers have are read only after the capability
// check found them (capabilitySQL); otherwise the same alias is filled with
// NULL, so the decoders do not depend on the server version.

// Catalog columns that exist only on some servers; see optionalColumnSQL.
const (
	featureColumnstoreOrder     = "index_columns.column_store_order_ordinal"
	featureLedgerTables         = "tables.ledger_type_desc"
	featureDroppedLedgerColumns = "columns.is_dropped_ledger_column"
	featureDataRetention        = "tables.data_retention_period"
	featureXMLSchemaCollections = "xml_schema_collections" // an optional view
)

// Catalog columns and views that came with a version of SQL Server. Where a
// setting has several columns that came together, one of them stands for all.
const (
	featureFileTables       = "tables.is_filetable"                   // 2012
	featureMemoryOptimized  = "tables.is_memory_optimized"            // 2014, with durability_desc
	featureHashIndexes      = "hash_indexes"                          // 2014, a view
	featureTemporalTables   = "tables.temporal_type_desc"             // 2016, with history_table_id
	featureExternalTables   = "tables.is_external"                    // 2016
	featureStretchTables    = "tables.is_remote_data_archive_enabled" // 2016
	featureHiddenColumns    = "columns.is_hidden"                     // 2016
	featureGeneratedAlways  = "columns.generated_always_type_desc"    // 2016
	featureColumnEncryption = "columns.encryption_type_desc"          // 2016
	featureMaskedFlag       = "columns.is_masked"                     // 2016
	featureMaskedColumns    = "masked_columns"                        // 2016, a view
	featureCompressionDelay = "indexes.compression_delay"             // 2016
	featureHistoryRetention = "tables.history_retention_period"       // 2017, with its unit
	featureGraphTables      = "tables.is_node"                        // 2017, with is_edge
	featureGraphColumns     = "columns.graph_type_desc"               // 2017
	featureSuppressDupKey   = "indexes.suppress_dup_key_messages"     // 2017
	featureAutoCreated      = "indexes.auto_created"                  // 2017
	featureSequentialKey    = "indexes.optimize_for_sequential_key"   // 2019
)

// versionFeatures lists those by the version they came with, oldest first.
// A server is asked for each one by itself (capabilitySQL), so a wrong year
// here does not break a read. The order only says which sets of them the
// statement audit expects to meet (detailFeatureCombinations).
var versionFeatures = [][]string{
	{featureFileTables},
	{featureMemoryOptimized, featureHashIndexes},
	{featureTemporalTables, featureExternalTables, featureStretchTables, featureHiddenColumns, featureGeneratedAlways,
		featureColumnEncryption, featureMaskedFlag, featureMaskedColumns, featureCompressionDelay},
	{featureHistoryRetention, featureGraphTables, featureGraphColumns, featureSuppressDupKey, featureAutoCreated},
	{featureSequentialKey},
}

// editionColumns exist or not whatever the version: on some editions, or
// only on the newest servers.
var editionColumns = []string{featureColumnstoreOrder, featureLedgerTables, featureDroppedLedgerColumns, featureDataRetention}

// optionalColumns are all catalog columns that capabilitySQL asks for.
// joinedViews are the views it asks for besides those of optionalViews:
// views a detail statement joins when they exist.
var (
	optionalColumns = versionColumns()
	joinedViews     = []string{featureXMLSchemaCollections, featureHashIndexes, featureMaskedColumns}
)

// versionColumns returns editionColumns and the columns of versionFeatures.
// A column is written as view.column, a view without a dot.
func versionColumns() []string {
	columns := append([]string{}, editionColumns...)
	for _, version := range versionFeatures {
		for _, feature := range version {
			if strings.Contains(feature, ".") {
				columns = append(columns, feature)
			}
		}
	}
	return columns
}

// optionalColumnSQL returns expression when the server has feature, and a
// typed NULL otherwise.
func optionalColumnSQL(features map[string]bool, feature, expression, nullType string) string {
	if features[feature] {
		return expression
	}
	return "CAST(NULL AS " + nullType + ")"
}

// objectSQL returns the objects from sys.objects or, for a
// database-level trigger, from sys.triggers (schema_name is then NULL).
// Detail and source report this row, never the requested key (§5.1).
const objectSQL = `SELECT
  CAST(o.object_id AS int) AS owner_id,
  CAST(o.object_id AS int) AS object_id,
  CAST(SCHEMA_NAME(o.schema_id) AS nvarchar(128)) AS schema_name,
  CAST(o.name AS nvarchar(128)) AS name,
  CAST(RTRIM(o.type) AS varchar(2)) AS type,
  CAST(o.parent_object_id AS int) AS parent_object_id,
  REPLACE(CONVERT(varchar(23), o.create_date, 121), ' ', 'T') AS create_date,
  REPLACE(CONVERT(varchar(23), o.modify_date, 121), ' ', 'T') AS modify_date
FROM sys.objects AS o
WHERE o.object_id IN (@ids)
UNION ALL
SELECT
  CAST(t.object_id AS int),
  CAST(t.object_id AS int),
  CAST(NULL AS nvarchar(128)),
  CAST(t.name AS nvarchar(128)),
  CAST(RTRIM(t.type) AS varchar(2)),
  CAST(0 AS int),
  REPLACE(CONVERT(varchar(23), t.create_date, 121), ' ', 'T'),
  REPLACE(CONVERT(varchar(23), t.modify_date, 121), ' ', 'T')
FROM sys.triggers AS t
WHERE t.parent_class = 0 AND t.object_id IN (@ids)
ORDER BY owner_id`

// detailTableSQL returns the table-level settings; no row for an object
// that is not a table. The history table's name is NULL when it is not visible.
func detailTableSQL(features map[string]bool) string {
	optional := func(feature, expression, nullType string) string {
		return optionalColumnSQL(features, feature, expression, nullType)
	}
	return `SELECT
  CAST(t.object_id AS int) AS owner_id,
  ` + optional(featureTemporalTables, "CAST(t.temporal_type_desc AS nvarchar(60))", "nvarchar(60)") + ` AS temporal_type,
  ` + optional(featureTemporalTables, "CAST(OBJECT_SCHEMA_NAME(t.history_table_id) + N'.' + OBJECT_NAME(t.history_table_id) AS nvarchar(300))", "nvarchar(300)") + ` AS history_table,
  ` + optional(featureHistoryRetention, "CAST(t.history_retention_period AS int)", "int") + ` AS history_retention_period,
  ` + optional(featureHistoryRetention, "CAST(t.history_retention_period_unit_desc AS nvarchar(60))", "nvarchar(60)") + ` AS history_retention_unit,
  ` + optional(featureMemoryOptimized, "CAST(t.is_memory_optimized AS bit)", "bit") + ` AS is_memory_optimized,
  ` + optional(featureMemoryOptimized, "CAST(t.durability_desc AS nvarchar(60))", "nvarchar(60)") + ` AS durability,
  ` + optional(featureGraphTables, "CAST(t.is_node AS bit)", "bit") + ` AS is_node,
  ` + optional(featureGraphTables, "CAST(t.is_edge AS bit)", "bit") + ` AS is_edge,
  ` + optional(featureExternalTables, "CAST(t.is_external AS bit)", "bit") + ` AS is_external,
  ` + optional(featureFileTables, "CAST(t.is_filetable AS bit)", "bit") + ` AS is_filetable,

  CAST(t.lock_escalation_desc AS nvarchar(60)) AS lock_escalation,
  CAST(t.text_in_row_limit AS int) AS text_in_row_limit,
  CAST(t.large_value_types_out_of_row AS bit) AS large_value_types_out_of_row,
  CAST(t.uses_ansi_nulls AS bit) AS uses_ansi_nulls,
  CAST(t.lock_on_bulk_load AS bit) AS lock_on_bulk_load,
  CAST(t.is_tracked_by_cdc AS bit) AS is_tracked_by_cdc,
  CAST(CASE WHEN t.is_published = 1 OR t.is_merge_published = 1 THEN 1 ELSE 0 END AS bit) AS is_published,
  ` + optional(featureStretchTables, "CAST(t.is_remote_data_archive_enabled AS bit)", "bit") + ` AS is_stretched,
  CAST(CASE WHEN EXISTS (SELECT 1 FROM sys.change_tracking_tables AS ct WHERE ct.object_id = t.object_id) THEN 1 ELSE 0 END AS bit) AS is_change_tracked,
  CAST(lob.name AS nvarchar(128)) AS lob_data_space,
  CAST(lob.is_default AS bit) AS lob_data_space_is_default,
  CAST(fs.name AS nvarchar(128)) AS filestream_data_space,
  ` + optional(featureLedgerTables, "CAST(t.ledger_type_desc AS nvarchar(60))", "nvarchar(60)") + ` AS ledger_type,
  ` + optional(featureDataRetention, "CAST(t.data_retention_period AS int)", "int") + ` AS data_retention_period,
  ` + optional(featureDataRetention, "CAST(t.data_retention_period_unit_desc AS nvarchar(60))", "nvarchar(60)") + ` AS data_retention_unit
FROM sys.tables AS t
LEFT JOIN sys.data_spaces AS lob ON lob.data_space_id = t.lob_data_space_id
LEFT JOIN sys.data_spaces AS fs ON fs.data_space_id = t.filestream_data_space_id
WHERE t.object_id IN (@ids)
ORDER BY t.object_id`
}

// detailColumnsSQL returns the columns. A default exists when
// default_object_id is not 0; its definition is NULL when this login cannot
// read it, which keeps "no default" apart from "hidden default" (§4.2).
// OBJECT_DEFINITION covers a default bound with sp_bindefault, which is not
// in sys.default_constraints. The type columns are shared with
// detailParametersSQL and detailSequenceSQL (see typeDisplay).
func detailColumnsSQL(features map[string]bool) string {
	xmlCollection := "CAST(NULL AS nvarchar(300))"
	xmlJoin := ""
	if features[featureXMLSchemaCollections] {
		xmlCollection = "CAST(SCHEMA_NAME(x.schema_id) + N'.' + x.name AS nvarchar(300))"
		xmlJoin = "\nLEFT JOIN sys.xml_schema_collections AS x ON x.xml_collection_id = c.xml_collection_id"
	}
	maskJoin := ""
	if features[featureMaskedColumns] {
		maskJoin = "\nLEFT JOIN sys.masked_columns AS mc ON mc.object_id = c.object_id AND mc.column_id = c.column_id"
	}
	optional := func(feature, expression, nullType string) string {
		return optionalColumnSQL(features, feature, expression, nullType)
	}
	return `SELECT
  CAST(c.object_id AS int) AS owner_id,
  CAST(c.column_id AS int) AS column_id,
  CAST(c.name AS nvarchar(128)) AS name,
  CAST(t.name AS nvarchar(128)) AS type_name,
  CAST(SCHEMA_NAME(t.schema_id) AS nvarchar(128)) AS type_schema,
  CAST(t.is_user_defined AS bit) AS type_user_defined,
  CAST(t.is_table_type AS bit) AS type_is_table,
  CAST(TYPE_NAME(c.user_type_id) AS nvarchar(128)) AS type_name_fallback,
  CAST(c.system_type_id AS int) AS system_type_id,
  CAST(c.user_type_id AS int) AS user_type_id,
  CAST(c.max_length AS int) AS max_length,
  CAST(c.precision AS int) AS num_precision,
  CAST(c.scale AS int) AS scale,
  CAST(c.is_nullable AS bit) AS is_nullable,
  CAST(c.collation_name AS nvarchar(128)) AS collation_name,
  CAST(c.is_identity AS bit) AS is_identity,
  CONVERT(nvarchar(64), ic.seed_value) AS identity_seed,
  CONVERT(nvarchar(64), ic.increment_value) AS identity_increment,
  CAST(ic.is_not_for_replication AS bit) AS identity_not_for_replication,
  CAST(c.is_computed AS bit) AS is_computed,
  cc.definition AS computed_definition,
  CAST(cc.is_persisted AS bit) AS computed_persisted,
  CAST(c.default_object_id AS int) AS default_object_id,
  CAST(COALESCE(dc.name, OBJECT_NAME(NULLIF(c.default_object_id, 0))) AS nvarchar(128)) AS default_name,
  CASE WHEN dc.object_id IS NOT NULL THEN dc.definition
       ELSE OBJECT_DEFINITION(NULLIF(c.default_object_id, 0)) END AS default_definition,
  CAST(c.rule_object_id AS int) AS rule_object_id,
  CAST(OBJECT_SCHEMA_NAME(NULLIF(c.rule_object_id, 0)) + N'.' + OBJECT_NAME(NULLIF(c.rule_object_id, 0)) AS nvarchar(300)) AS rule_name,
  CAST(c.is_ansi_padded AS bit) AS is_ansi_padded,
  CAST(c.is_rowguidcol AS bit) AS is_rowguidcol,
  CAST(c.is_filestream AS bit) AS is_filestream,
  CAST(c.is_sparse AS bit) AS is_sparse,
  CAST(c.is_column_set AS bit) AS is_column_set,
  ` + optional(featureHiddenColumns, "CAST(c.is_hidden AS bit)", "bit") + ` AS is_hidden,
  ` + optional(featureGeneratedAlways, "CAST(c.generated_always_type_desc AS nvarchar(60))", "nvarchar(60)") + ` AS generated_always_type,
  ` + optional(featureColumnEncryption, "CAST(c.encryption_type_desc AS nvarchar(60))", "nvarchar(60)") + ` AS encryption_type,
  ` + optional(featureMaskedFlag, "CAST(c.is_masked AS bit)", "bit") + ` AS is_masked,
  ` + optional(featureMaskedColumns, "CAST(mc.masking_function AS nvarchar(4000))", "nvarchar(4000)") + ` AS masking_function,
  ` + optional(featureGraphColumns, "CAST(c.graph_type_desc AS nvarchar(60))", "nvarchar(60)") + ` AS graph_type,

  CAST(c.xml_collection_id AS int) AS xml_collection_id,
  ` + xmlCollection + ` AS xml_collection,
  CAST(c.is_xml_document AS bit) AS is_xml_document,
  ` + optional(featureDroppedLedgerColumns, "CAST(c.is_dropped_ledger_column AS bit)", "bit") + ` AS is_dropped_ledger_column
FROM sys.columns AS c
LEFT JOIN sys.types AS t ON t.user_type_id = c.user_type_id
LEFT JOIN sys.identity_columns AS ic ON ic.object_id = c.object_id AND ic.column_id = c.column_id
LEFT JOIN sys.computed_columns AS cc ON cc.object_id = c.object_id AND cc.column_id = c.column_id
LEFT JOIN sys.default_constraints AS dc ON dc.object_id = c.default_object_id` + maskJoin + xmlJoin + `
WHERE c.object_id IN (@ids)
ORDER BY c.object_id, c.column_id`
}

// detailIndexesSQL returns the indexes with their options. The heap
// (index 0) is not an index; its storage is in detailStorageSQL.
// Hypothetical indexes are tuning artefacts, not indexes a user created.
// The bounding box is float: style 3 converts it without losing a digit, where the server has it.
func detailIndexesSQL(features map[string]bool) string {
	hashJoin := ""
	if features[featureHashIndexes] {
		hashJoin = "\nLEFT JOIN sys.hash_indexes AS hi ON hi.object_id = i.object_id AND hi.index_id = i.index_id"
	}
	optional := func(feature, expression, nullType string) string {
		return optionalColumnSQL(features, feature, expression, nullType)
	}
	// Style 3 came with SQL Server 2016; style 2, with 16 digits, is the most an older one gives.
	box := func(edge string) string {
		style := "2"
		if features[featureTemporalTables] {
			style = "3"
		}
		return "CONVERT(nvarchar(40), sp.bounding_box_" + edge + ", " + style + ") AS box_" + edge
	}
	return `SELECT
  CAST(i.object_id AS int) AS owner_id,
  CAST(i.index_id AS int) AS index_id,
  CAST(i.name AS nvarchar(128)) AS name,
  CAST(i.type AS int) AS type,
  CAST(i.type_desc AS nvarchar(60)) AS type_desc,
  CAST(i.is_unique AS bit) AS is_unique,
  CAST(i.is_primary_key AS bit) AS is_primary_key,
  CAST(i.is_unique_constraint AS bit) AS is_unique_constraint,
  CAST(i.is_disabled AS bit) AS is_disabled,
  CAST(i.has_filter AS bit) AS has_filter,
  i.filter_definition AS filter_definition,
  CAST(i.fill_factor AS int) AS fill_factor,
  CAST(i.is_padded AS bit) AS is_padded,
  CAST(i.ignore_dup_key AS bit) AS ignore_dup_key,
  CAST(i.allow_row_locks AS bit) AS allow_row_locks,
  CAST(i.allow_page_locks AS bit) AS allow_page_locks,
  ` + optional(featureSequentialKey, "CAST(i.optimize_for_sequential_key AS bit)", "bit") + ` AS optimize_for_sequential_key,
  ` + optional(featureSuppressDupKey, "CAST(i.suppress_dup_key_messages AS bit)", "bit") + ` AS suppress_dup_key_messages,
  ` + optional(featureCompressionDelay, "CAST(i.compression_delay AS int)", "int") + ` AS compression_delay,
  ` + optional(featureAutoCreated, "CAST(i.auto_created AS bit)", "bit") + ` AS auto_created,

  CAST(st.no_recompute AS bit) AS statistics_norecompute,
  CAST(xi.secondary_type_desc AS nvarchar(60)) AS xml_secondary_type,
  CAST(px.name AS nvarchar(128)) AS xml_primary_index,
  ` + optional(featureHashIndexes, "CAST(hi.bucket_count AS int)", "int") + ` AS bucket_count,
  CAST(sp.tessellation_scheme AS nvarchar(60)) AS tessellation_scheme,
  ` + box("xmin") + `,
  ` + box("ymin") + `,
  ` + box("xmax") + `,
  ` + box("ymax") + `,
  CAST(sp.level_1_grid_desc + N', ' + sp.level_2_grid_desc + N', ' + sp.level_3_grid_desc + N', ' + sp.level_4_grid_desc AS nvarchar(260)) AS grids,
  CAST(sp.cells_per_object AS int) AS cells_per_object
FROM sys.indexes AS i
LEFT JOIN sys.stats AS st ON st.object_id = i.object_id AND st.stats_id = i.index_id
LEFT JOIN sys.xml_indexes AS xi ON xi.object_id = i.object_id AND xi.index_id = i.index_id
LEFT JOIN sys.indexes AS px ON px.object_id = xi.object_id AND px.index_id = xi.using_xml_index_id` + hashJoin + `
LEFT JOIN sys.spatial_index_tessellations AS sp ON sp.object_id = i.object_id AND sp.index_id = i.index_id
WHERE i.object_id IN (@ids) AND i.index_id > 0 AND i.is_hypothetical = 0
ORDER BY i.object_id, i.index_id`
}

// detailIndexColumnsSQL returns the parts of those indexes in storage order;
// buildIndexParts puts key parts in key order. The heap's row (index 0),
// which a partitioned heap has for its partition column, is left out like
// the heap itself; partitioning is read by detailStorageSQL.
func detailIndexColumnsSQL(features map[string]bool) string {
	return `SELECT
  CAST(ic.object_id AS int) AS owner_id,
  CAST(ic.index_id AS int) AS index_id,
  CAST(ic.index_column_id AS int) AS index_column_id,
  CAST(ic.key_ordinal AS int) AS key_ordinal,
  CAST(ic.partition_ordinal AS int) AS partition_ordinal,
  CAST(ic.is_descending_key AS bit) AS is_descending_key,
  CAST(ic.is_included_column AS bit) AS is_included_column,
  CAST(ic.column_id AS int) AS column_id,
  CAST(COL_NAME(ic.object_id, ic.column_id) AS nvarchar(128)) AS column_name,
  ` + optionalColumnSQL(features, featureColumnstoreOrder, "CAST(ic.column_store_order_ordinal AS int)", "int") + ` AS columnstore_order
FROM sys.index_columns AS ic
JOIN sys.indexes AS i ON i.object_id = ic.object_id AND i.index_id = ic.index_id
WHERE ic.object_id IN (@ids) AND ic.index_id > 0 AND i.is_hypothetical = 0
ORDER BY ic.object_id, ic.index_id, ic.index_column_id`
}

// detailStorageSQL returns where the table (index 0 or 1) and each index are
// stored: filegroup or partition scheme with its columns, and the data
// compression used by any partition. Plain COLUMNSTORE compression is implied
// by the index type and is left out; COLUMNSTORE_ARCHIVE is not. Both lists
// are ordered, so both passes produce the same text. They are joined with
// FOR XML PATH, because STRING_AGG is a syntax error before SQL Server 2017
// and, with WITHIN GROUP, in a database below compatibility level 110.
const detailStorageSQL = `SELECT
  CAST(i.object_id AS int) AS owner_id,
  CAST(i.index_id AS int) AS index_id,
  CAST(i.name AS nvarchar(128)) AS index_name,
  CAST(ds.name AS nvarchar(128)) AS data_space,
  CAST(ds.type AS varchar(2)) AS data_space_type,
  CAST(ds.is_default AS bit) AS data_space_is_default,
  CAST(STUFF((SELECT N', ' + COL_NAME(pc.object_id, pc.column_id)
        FROM sys.index_columns AS pc
        WHERE pc.object_id = i.object_id AND pc.index_id = i.index_id AND pc.partition_ordinal > 0
        ORDER BY pc.partition_ordinal
        FOR XML PATH(''), TYPE).value('.', 'nvarchar(max)'), 1, 2, N'') AS nvarchar(4000)) AS partition_columns,
  CAST(STUFF((SELECT N', ' + pz.compression
        FROM (SELECT DISTINCT p.data_compression_desc AS compression
              FROM sys.partitions AS p
              WHERE p.object_id = i.object_id AND p.index_id = i.index_id AND p.data_compression_desc NOT IN (N'NONE', N'COLUMNSTORE')) AS pz
        ORDER BY pz.compression
        FOR XML PATH(''), TYPE).value('.', 'nvarchar(max)'), 1, 2, N'') AS nvarchar(400)) AS compression
FROM sys.indexes AS i
LEFT JOIN sys.data_spaces AS ds ON ds.data_space_id = i.data_space_id
WHERE i.object_id IN (@ids) AND i.is_hypothetical = 0
ORDER BY i.object_id, i.index_id`

// detailChecksSQL returns the check constraints; definition is NULL
// when hidden from this login.
const detailChecksSQL = `SELECT
  CAST(k.parent_object_id AS int) AS owner_id,
  CAST(k.object_id AS int) AS object_id,
  CAST(k.name AS nvarchar(128)) AS name,
  k.definition AS definition,
  CAST(k.is_disabled AS bit) AS is_disabled,
  CAST(k.is_not_trusted AS bit) AS is_not_trusted,
  CAST(k.is_not_for_replication AS bit) AS is_not_for_replication,
  REPLACE(CONVERT(varchar(23), k.create_date, 121), ' ', 'T') AS create_date
FROM sys.check_constraints AS k
WHERE k.parent_object_id IN (@ids)
ORDER BY k.parent_object_id, k.object_id`

// detailForeignKeysSQL returns which foreign keys a table has, and the
// settings that the names read's edges do not carry. The edges themselves come
// from Names.
const detailForeignKeysSQL = `SELECT
  CAST(f.parent_object_id AS int) AS owner_id,
  CAST(f.object_id AS int) AS object_id,
  CAST(f.name AS nvarchar(128)) AS name,
  CAST(f.is_not_for_replication AS bit) AS is_not_for_replication
FROM sys.foreign_keys AS f
WHERE f.parent_object_id IN (@ids)
ORDER BY f.parent_object_id, f.object_id`

// detailTriggersSQL returns the triggers on the objects.
const detailTriggersSQL = `SELECT
  CAST(t.parent_id AS int) AS owner_id,
  CAST(t.object_id AS int) AS object_id,
  CAST(t.name AS nvarchar(128)) AS name,
  CAST(t.is_instead_of_trigger AS bit) AS is_instead_of,
  CAST(t.is_disabled AS bit) AS is_disabled,
  CAST(t.is_not_for_replication AS bit) AS is_not_for_replication,
  REPLACE(CONVERT(varchar(23), t.create_date, 121), ' ', 'T') AS create_date
FROM sys.triggers AS t
WHERE t.parent_class = 1 AND t.parent_id IN (@ids)
ORDER BY t.parent_id, t.object_id`

// detailTriggerEventsSQL returns the events (INSERT, UPDATE, DELETE) of
// those triggers, and whether the trigger is set to fire first or last.
const detailTriggerEventsSQL = `SELECT
  CAST(t.parent_id AS int) AS owner_id,
  CAST(e.object_id AS int) AS trigger_id,
  CAST(e.type AS int) AS type,
  CAST(e.type_desc AS nvarchar(60)) AS event,
  CAST(e.is_first AS bit) AS is_first,
  CAST(e.is_last AS bit) AS is_last
FROM sys.trigger_events AS e
JOIN sys.triggers AS t ON t.object_id = e.object_id
WHERE t.parent_class = 1 AND t.parent_id IN (@ids)
ORDER BY t.parent_id, e.object_id, e.type`

// detailParametersSQL returns the parameters of a routine; parameter 0 is a
// function's return value. The type columns match detailColumnsSQL.
const detailParametersSQL = `SELECT
  CAST(p.object_id AS int) AS owner_id,
  CAST(p.parameter_id AS int) AS parameter_id,
  CAST(p.name AS nvarchar(128)) AS name,
  CAST(t.name AS nvarchar(128)) AS type_name,
  CAST(SCHEMA_NAME(t.schema_id) AS nvarchar(128)) AS type_schema,
  CAST(t.is_user_defined AS bit) AS type_user_defined,
  CAST(t.is_table_type AS bit) AS type_is_table,
  CAST(TYPE_NAME(p.user_type_id) AS nvarchar(128)) AS type_name_fallback,
  CAST(p.system_type_id AS int) AS system_type_id,
  CAST(p.user_type_id AS int) AS user_type_id,
  CAST(p.max_length AS int) AS max_length,
  CAST(p.precision AS int) AS num_precision,
  CAST(p.scale AS int) AS scale,
  CAST(p.is_output AS bit) AS is_output
FROM sys.parameters AS p
LEFT JOIN sys.types AS t ON t.user_type_id = p.user_type_id
WHERE p.object_id IN (@ids)
ORDER BY p.object_id, p.parameter_id`

// detailSynonymSQL returns what a synonym points at.
const detailSynonymSQL = `SELECT
  CAST(s.object_id AS int) AS owner_id,
  CAST(s.base_object_name AS nvarchar(1035)) AS base_object_name
FROM sys.synonyms AS s
WHERE s.object_id IN (@ids)
ORDER BY s.object_id`

// detailSequenceSQL returns a sequence's settings. current_value is left
// out on purpose: it moves with every use and would make the passes differ.
// The type columns match detailColumnsSQL; a sequence's type has no length.
const detailSequenceSQL = `SELECT
  CAST(s.object_id AS int) AS owner_id,
  CAST(t.name AS nvarchar(128)) AS type_name,
  CAST(SCHEMA_NAME(t.schema_id) AS nvarchar(128)) AS type_schema,
  CAST(t.is_user_defined AS bit) AS type_user_defined,
  CAST(TYPE_NAME(s.user_type_id) AS nvarchar(128)) AS type_name_fallback,
  CAST(s.system_type_id AS int) AS system_type_id,
  CAST(s.user_type_id AS int) AS user_type_id,
  CAST(NULL AS int) AS max_length,
  CAST(s.precision AS int) AS num_precision,
  CAST(s.scale AS int) AS scale,
  CONVERT(nvarchar(64), s.start_value) AS start_value,
  CONVERT(nvarchar(64), s.increment) AS increment,
  CONVERT(nvarchar(64), s.minimum_value) AS minimum_value,
  CONVERT(nvarchar(64), s.maximum_value) AS maximum_value,
  CAST(s.is_cycling AS bit) AS is_cycling,
  CAST(s.is_cached AS bit) AS is_cached,
  CAST(s.cache_size AS int) AS cache_size
FROM sys.sequences AS s
LEFT JOIN sys.types AS t ON t.user_type_id = s.user_type_id
WHERE s.object_id IN (@ids)
ORDER BY s.object_id`

// detailSections lists the detail read's sections in batch order.
func detailSections(features map[string]bool) []section {
	return []section{
		{name: "object", sql: objectSQL},
		{name: "table", sql: detailTableSQL(features)},
		{name: "columns", sql: detailColumnsSQL(features)},
		{name: "indexes", sql: detailIndexesSQL(features)},
		{name: "index_columns", sql: detailIndexColumnsSQL(features)},
		{name: "storage", sql: detailStorageSQL},
		{name: "checks", sql: detailChecksSQL},
		{name: "foreign_keys", sql: detailForeignKeysSQL},
		{name: "triggers", sql: detailTriggersSQL},
		{name: "trigger_events", sql: detailTriggerEventsSQL},
		{name: "parameters", sql: detailParametersSQL},
		{name: "synonym", sql: detailSynonymSQL},
		{name: "sequence", sql: detailSequenceSQL},
	}
}

// detailFeatureCombinations lists the sets of optional features that the
// detail statements are expected to meet, for the statement audit (row X4):
// every version of versionFeatures with all that came before it, each with
// every set of the features that do not follow the version.
func detailFeatureCombinations() []map[string]bool {
	free := append([]string{featureXMLSchemaCollections}, editionColumns...)
	var combinations []map[string]bool
	for versions := 0; versions <= len(versionFeatures); versions++ {
		for mask := 0; mask < 1<<len(free); mask++ {
			features := map[string]bool{}
			for _, version := range versionFeatures[:versions] {
				for _, feature := range version {
					features[feature] = true
				}
			}
			for i, feature := range free {
				if mask&(1<<i) != 0 {
					features[feature] = true
				}
			}
			combinations = append(combinations, features)
		}
	}
	return combinations
}

// optionalColumnList is the IN list used by capabilitySQL.
func optionalColumnList() string {
	quoted := make([]string, len(optionalColumns))
	for i, feature := range optionalColumns {
		quoted[i] = "N'" + feature + "'"
	}
	return strings.Join(quoted, ", ")
}
