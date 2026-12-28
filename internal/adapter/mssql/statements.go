package mssql

import (
	"fmt"
	"sort"
	"strings"
)

// Every statement this adapter sends is in this file or, for the detail of
// objects, in statements_detail.go, as fixed text (design §1: stage 1 sends
// only its own fixed catalog statements; row X4). The only variable parts
// are the lock timeout from Options, the size of an object read (one of
// objectReadSizes) and which optional catalog views and columns exist on the
// server (§1: Azure SQL Edge lacks some).
//
// Conventions in every SELECT:
//   - Every column has an alias. The decoders look columns up by that alias,
//     so a reviewer can check each decoder against the SELECT it reads.
//   - Values are cast to int, bit or nvarchar so that the driver returns the
//     same Go types on every server version and the two passes compare as
//     typed values (§5.2).
//   - Dates are rendered on the server as exact text with milliseconds:
//     REPLACE(CONVERT(varchar(23), <date>, 121), ' ', 'T'). Style 121 never
//     drops the milliseconds, unlike style 126.
//   - Rows are ordered by ids, so the two passes are compared row by row.
//
// Statements about objects are written with "IN (@ids)". Before a batch is sent,
// forObjects puts the parameters @id1, @id2... there, one per object. To run one
// in a query window, replace @ids with OBJECT_ID(N'dbo.Orders').

// sessionSettingsSQL is sent on its own before every use of a session
// (withSession), because a session from the pool has been reset by the driver.
// It must not be part of the batch that reads: changing ARITHABORT or DATEFORMAT
// there makes the server compile every statement after it again, every time,
// which made reading 200 tables take six times as long.
// LOCK_TIMEOUT: the server's default is to wait forever (§5.1); live test
// C7b shows it also bounds waits in catalog reads. XACT_ABORT ON makes the
// first error end the batch, so nothing is read after a failure.
func sessionSettingsSQL(lockTimeoutMS int) string {
	return fmt.Sprintf(`SET NOCOUNT ON;
SET XACT_ABORT ON;
SET LOCK_TIMEOUT %d;
SET DEADLOCK_PRIORITY LOW;
SET TRANSACTION ISOLATION LEVEL READ COMMITTED;
SET IMPLICIT_TRANSACTIONS OFF;
SET ANSI_NULLS ON;
SET ANSI_PADDING ON;
SET ANSI_WARNINGS ON;
SET ARITHABORT ON;
SET CONCAT_NULL_YIELDS_NULL ON;
SET QUOTED_IDENTIFIER ON;
SET NUMERIC_ROUNDABORT OFF;
SET DATEFORMAT ymd;
SET TEXTSIZE 2147483647;
`, lockTimeoutMS)
}

// stampSQL returns one row describing the session and its database. It is
// read at the head and the tail of every batch (§5.1). database_guid can be
// NULL (§3.2). Coverage is full only for sysadmin members or a session whose
// user is dbo, database principal 1 (§4.2); db_owner membership does not
// count. The database is found by its name: on Azure SQL Database DB_ID() need
// not be the database_id that sys.databases lists.
const stampSQL = `SELECT
  CAST(DB_NAME() AS nvarchar(128)) AS database_name,
  CONVERT(nchar(36), r.database_guid) AS database_guid,
  REPLACE(CONVERT(varchar(23), d.create_date, 121), ' ', 'T') AS create_date,
  CAST(d.state_desc AS nvarchar(60)) AS state,
  CAST(SERVERPROPERTY('ServerName') AS nvarchar(256)) AS server_name,
  CAST(SUSER_SNAME() AS nvarchar(256)) AS principal,
  CAST(@@SPID AS int) AS session_id,
  CAST(CASE WHEN IS_SRVROLEMEMBER('sysadmin') = 1 OR DATABASE_PRINCIPAL_ID() = 1 THEN 1 ELSE 0 END AS bit) AS full_coverage
FROM (SELECT 1 AS one) AS x
LEFT JOIN sys.databases AS d ON d.name = DB_NAME()
LEFT JOIN sys.database_recovery_status AS r ON r.database_id = d.database_id`

// ---------------------------------------------------------------- server

// serverInfoSQL returns one row about the server and the login.
const serverInfoSQL = `SELECT
  CAST(SERVERPROPERTY('ServerName') AS nvarchar(256)) AS server_name,
  CAST(SERVERPROPERTY('ProductVersion') AS nvarchar(128)) AS version,
  CAST(SERVERPROPERTY('Edition') AS nvarchar(256)) AS edition,
  CAST(SERVERPROPERTY('EngineEdition') AS int) AS engine_edition,
  CAST(SUSER_SNAME() AS nvarchar(256)) AS principal,
  CAST(IS_SRVROLEMEMBER('sysadmin') AS int) AS is_sysadmin`

// databasesSQL returns one row per database the login can list, with the
// evidence used for a database's identity (§3.2).
const databasesSQL = `SELECT
  CAST(d.name AS nvarchar(128)) AS name,
  CONVERT(nchar(36), r.database_guid) AS database_guid,
  REPLACE(CONVERT(varchar(23), d.create_date, 121), ' ', 'T') AS create_date,
  CAST(d.state_desc AS nvarchar(60)) AS state,
  CAST(SERVERPROPERTY('ServerName') AS nvarchar(256)) AS server_name
FROM sys.databases AS d
LEFT JOIN sys.database_recovery_status AS r ON r.database_id = d.database_id
ORDER BY d.database_id`

// optionalView is a catalog view used only after capabilitySQL has found it,
// with the statement that counts its objects for the "not read" list (§4.4).
type optionalView struct {
	view     string // name under sys
	kind     string // words shown in the "not read" list
	countSQL string // returns kind, n
}

var optionalViews = []optionalView{
	{"xml_schema_collections", "XML schema collections",
		`SELECT N'XML schema collections' AS kind, COUNT_BIG(*) AS n FROM sys.xml_schema_collections AS x WHERE x.schema_id <> 4`},
	{"assemblies", "user assemblies",
		`SELECT N'user assemblies' AS kind, COUNT_BIG(*) AS n FROM sys.assemblies AS a WHERE a.is_user_defined = 1`},
	{"partition_functions", "partition functions",
		`SELECT N'partition functions' AS kind, COUNT_BIG(*) AS n FROM sys.partition_functions`},
	{"partition_schemes", "partition schemes",
		`SELECT N'partition schemes' AS kind, COUNT_BIG(*) AS n FROM sys.partition_schemes`},
	{"fulltext_catalogs", "full-text catalogs",
		`SELECT N'full-text catalogs' AS kind, COUNT_BIG(*) AS n FROM sys.fulltext_catalogs`},
	{"plan_guides", "plan guides",
		`SELECT N'plan guides' AS kind, COUNT_BIG(*) AS n FROM sys.plan_guides`},
}

// capabilitySQL returns which optional catalog views and catalog columns
// exist on this server (§1): a view by its name, a column as view.column.
var capabilitySQL = `SELECT CAST(o.name AS nvarchar(260)) AS feature
FROM sys.all_objects AS o
WHERE o.schema_id = 4 AND o.type = 'V'
  AND o.name IN (N'xml_schema_collections', N'assemblies', N'partition_functions',
                 N'partition_schemes', N'fulltext_catalogs', N'plan_guides',
                 N'hash_indexes', N'masked_columns')
UNION ALL
SELECT CAST(o.name + N'.' + c.name AS nvarchar(260))
FROM sys.all_columns AS c
JOIN sys.all_objects AS o ON o.object_id = c.object_id
WHERE o.schema_id = 4 AND o.type = 'V'
  AND o.name + N'.' + c.name IN (` + optionalColumnList() + `)
ORDER BY feature`

// ---------------------------------------------------------------- names

// Object types read as names; classOf in decode_names.go maps each to a
// class. 'TT' (table types) is also left out of the "other object types"
// count because table types are counted from sys.types.
const (
	readObjectTypes    = `'U', 'V', 'P', 'PC', 'X', 'RF', 'FN', 'IF', 'TF', 'FS', 'FT', 'AF', 'SN', 'SO', 'TR', 'TA', 'PK', 'UQ', 'F', 'C', 'D'`
	notReadObjectTypes = readObjectTypes + `, 'TT'`
)

// namesContextSQL returns the login's default schema.
const namesContextSQL = `SELECT CAST(SCHEMA_NAME() AS nvarchar(128)) AS default_schema`

// namesSchemasSQL returns every schema this login can see.
const namesSchemasSQL = `SELECT CAST(s.schema_id AS int) AS schema_id, CAST(s.name AS nvarchar(128)) AS name
FROM sys.schemas AS s
ORDER BY s.schema_id`

// namesObjectsSQL returns every visible schema-scoped object of a read type.
// Objects marked as shipped by Microsoft are left out and counted instead.
// schema_name comes from SCHEMA_NAME so that an object whose schema row is
// not visible still says where it lives.
const namesObjectsSQL = `SELECT
  CAST(o.object_id AS int) AS object_id,
  CAST(o.schema_id AS int) AS schema_id,
  CAST(SCHEMA_NAME(o.schema_id) AS nvarchar(128)) AS schema_name,
  CAST(o.name AS nvarchar(128)) AS name,
  CAST(RTRIM(o.type) AS varchar(2)) AS type,
  CAST(o.parent_object_id AS int) AS parent_object_id,
  REPLACE(CONVERT(varchar(23), o.create_date, 121), ' ', 'T') AS create_date,
  REPLACE(CONVERT(varchar(23), o.modify_date, 121), ' ', 'T') AS modify_date
FROM sys.objects AS o
WHERE o.is_ms_shipped = 0
  AND o.type IN (` + readObjectTypes + `)
ORDER BY o.object_id`

// namesDatabaseTriggersSQL returns database-level triggers, which are not in
// sys.objects.
const namesDatabaseTriggersSQL = `SELECT
  CAST(t.object_id AS int) AS object_id,
  CAST(t.name AS nvarchar(128)) AS name,
  CAST(RTRIM(t.type) AS varchar(2)) AS type,
  REPLACE(CONVERT(varchar(23), t.create_date, 121), ' ', 'T') AS create_date,
  REPLACE(CONVERT(varchar(23), t.modify_date, 121), ' ', 'T') AS modify_date
FROM sys.triggers AS t
WHERE t.parent_class = 0 AND t.is_ms_shipped = 0
ORDER BY t.object_id`

// namesForeignKeysSQL returns every visible foreign key. Its referenced
// table may be hidden: live test C19 shows the key is still listed with the
// real referenced_object_id (§4.3).
const namesForeignKeysSQL = `SELECT
  CAST(f.object_id AS int) AS object_id,
  CAST(f.name AS nvarchar(128)) AS name,
  CAST(f.parent_object_id AS int) AS parent_object_id,
  CAST(f.referenced_object_id AS int) AS referenced_object_id,
  REPLACE(CONVERT(varchar(23), f.create_date, 121), ' ', 'T') AS create_date,
  CAST(f.delete_referential_action_desc AS nvarchar(60)) AS on_delete,
  CAST(f.update_referential_action_desc AS nvarchar(60)) AS on_update,
  CAST(f.is_disabled AS bit) AS is_disabled,
  CAST(f.is_not_trusted AS bit) AS is_not_trusted
FROM sys.foreign_keys AS f
WHERE f.is_ms_shipped = 0
ORDER BY f.object_id`

// namesForeignKeyColumnsSQL returns the column pairs of each foreign key.
// COL_NAME returns NULL for a column of a table this login cannot see. The
// column ids are not decoded; they are read so that the pass comparison sees
// a column that was swapped between passes.
const namesForeignKeyColumnsSQL = `SELECT
  CAST(c.constraint_object_id AS int) AS foreign_key_id,
  CAST(c.constraint_column_id AS int) AS ordinal,
  CAST(c.parent_column_id AS int) AS from_column_id,
  CAST(COL_NAME(c.parent_object_id, c.parent_column_id) AS nvarchar(128)) AS from_column,
  CAST(c.referenced_column_id AS int) AS to_column_id,
  CAST(COL_NAME(c.referenced_object_id, c.referenced_column_id) AS nvarchar(128)) AS to_column
FROM sys.foreign_key_columns AS c
JOIN sys.foreign_keys AS f ON f.object_id = c.constraint_object_id
WHERE f.is_ms_shipped = 0
ORDER BY c.constraint_object_id, c.constraint_column_id`

// The outline lists say what every table, view and routine looks like, for the
// whole database at once: enough for completion and for the tree, without the
// settings that make the detail read expensive. They are read once, between the
// two reads of the object list (section.once).

// outlineTypeColumns are the columns typeDisplay needs. sys.columns and
// sys.parameters both have them; c is either.
const outlineTypeColumns = `
  CAST(t.name AS nvarchar(128)) AS type_name,
  CAST(SCHEMA_NAME(t.schema_id) AS nvarchar(128)) AS type_schema,
  CAST(t.is_user_defined AS bit) AS type_user_defined,
  CAST(TYPE_NAME(c.user_type_id) AS nvarchar(128)) AS type_name_fallback,
  CAST(c.system_type_id AS int) AS system_type_id,
  CAST(c.user_type_id AS int) AS user_type_id,
  CAST(c.max_length AS int) AS max_length,
  CAST(c.precision AS int) AS num_precision,
  CAST(c.scale AS int) AS scale,`

// outlineColumnsSQL returns the columns of tables, views and table functions.
const outlineColumnsSQL = `SELECT
  CAST(c.object_id AS int) AS owner_id,
  CAST(c.name AS nvarchar(128)) AS name,` + outlineTypeColumns + `
  CAST(c.is_nullable AS bit) AS is_nullable,
  CAST(c.is_identity AS bit) AS is_identity,
  CAST(c.is_computed AS bit) AS is_computed,
  CAST(CASE WHEN c.default_object_id <> 0 THEN 1 ELSE 0 END AS bit) AS has_default
FROM sys.columns AS c
JOIN sys.objects AS o ON o.object_id = c.object_id
LEFT JOIN sys.types AS t ON t.user_type_id = c.user_type_id
WHERE o.is_ms_shipped = 0 AND o.type IN ('U', 'V', 'IF', 'TF', 'FT')
ORDER BY c.object_id, c.column_id`

// outlineKeysSQL returns the key columns of every index, in key order.
// Columnstore, XML and spatial indexes have no such key and are left to the
// detail.
const outlineKeysSQL = `SELECT
  CAST(i.object_id AS int) AS owner_id,
  CAST(i.index_id AS int) AS index_id,
  CAST(i.name AS nvarchar(128)) AS name,
  CAST(i.is_unique AS bit) AS is_unique,
  CAST(i.is_primary_key AS bit) AS is_primary_key,
  CAST(c.name AS nvarchar(128)) AS column_name
FROM sys.indexes AS i
JOIN sys.objects AS o ON o.object_id = i.object_id
JOIN sys.index_columns AS ic ON ic.object_id = i.object_id AND ic.index_id = i.index_id
JOIN sys.columns AS c ON c.object_id = ic.object_id AND c.column_id = ic.column_id
WHERE o.is_ms_shipped = 0 AND o.type IN ('U', 'V') AND i.is_hypothetical = 0 AND i.type IN (1, 2, 7) AND ic.key_ordinal > 0
ORDER BY i.object_id, i.index_id, ic.key_ordinal`

// outlineParametersSQL returns the parameters of routines; parameter 0 is a
// function's return value.
const outlineParametersSQL = `SELECT
  CAST(c.object_id AS int) AS owner_id,
  CAST(c.parameter_id AS int) AS parameter_id,
  CAST(c.name AS nvarchar(128)) AS name,` + outlineTypeColumns + `
  CAST(c.is_output AS bit) AS is_output
FROM sys.parameters AS c
JOIN sys.objects AS o ON o.object_id = c.object_id
LEFT JOIN sys.types AS t ON t.user_type_id = c.user_type_id
WHERE o.is_ms_shipped = 0
ORDER BY c.object_id, c.parameter_id`

// Counts for the "not read" list (§4.4). Each returns kind, n. The keys and
// checks of a table type are marked as shipped by Microsoft (seen on 2019
// and 2022); they belong to the table type, which is counted on its own.
const (
	notReadOtherObjectsSQL = `SELECT CAST(N'object type ' + o.type_desc AS nvarchar(200)) AS kind, COUNT_BIG(*) AS n
FROM sys.objects AS o WHERE o.is_ms_shipped = 0 AND o.type NOT IN (` + notReadObjectTypes + `) GROUP BY o.type_desc`
	notReadShippedSQL = `SELECT N'objects marked as shipped by Microsoft' AS kind, COUNT_BIG(*) AS n
FROM sys.objects AS o WHERE o.is_ms_shipped = 1 AND o.type IN (` + readObjectTypes + `)
  AND NOT EXISTS (SELECT 1 FROM sys.table_types AS tt WHERE tt.type_table_object_id = o.parent_object_id)`
	notReadAliasTypesSQL = `SELECT N'user-defined data types' AS kind, COUNT_BIG(*) AS n
FROM sys.types AS t WHERE t.is_user_defined = 1 AND t.is_table_type = 0`
	notReadTableTypesSQL = `SELECT N'user-defined table types' AS kind, COUNT_BIG(*) AS n
FROM sys.types AS t WHERE t.is_table_type = 1`
)

// namesNotReadSQL returns kind, n for every kind of object the adapter does
// not read, using only the optional views that exist.
func namesNotReadSQL(presentViews map[string]bool) string {
	parts := []string{notReadOtherObjectsSQL, notReadShippedSQL, notReadAliasTypesSQL, notReadTableTypesSQL}
	for _, view := range optionalViews {
		if presentViews[view.view] {
			parts = append(parts, view.countSQL)
		}
	}
	return "SELECT u.kind, u.n FROM (\n" + strings.Join(parts, "\nUNION ALL\n") + "\n) AS u\nORDER BY u.kind"
}

// ---------------------------------------------------------------- source

// sourceModuleSQL returns the T-SQL definition of a module. definition is
// NULL when hidden from this login or encrypted, and the row itself can be
// withheld; both are shown as HIDDEN (§4.2).
const sourceModuleSQL = `SELECT
  CAST(m.object_id AS int) AS owner_id,
  m.definition AS definition,
  CAST(OBJECTPROPERTY(m.object_id, 'IsEncrypted') AS int) AS is_encrypted
FROM sys.sql_modules AS m
WHERE m.object_id IN (@ids)
ORDER BY m.object_id`

// sourceCheckSQL and sourceDefaultSQL return a constraint's definition.
const (
	sourceCheckSQL = `SELECT CAST(k.object_id AS int) AS owner_id, k.definition AS definition
FROM sys.check_constraints AS k WHERE k.object_id IN (@ids) ORDER BY k.object_id`
	sourceDefaultSQL = `SELECT CAST(d.object_id AS int) AS owner_id, d.definition AS definition
FROM sys.default_constraints AS d WHERE d.object_id IN (@ids) ORDER BY d.object_id`
)

// ---------------------------------------------------------------- second source and resolve

// secondSourceColumnsSQL returns every visible column of tables and views
// from INFORMATION_SCHEMA, the independent source for Verify V1 and V4 (§7).
const secondSourceColumnsSQL = `SELECT
  CAST(c.TABLE_SCHEMA AS nvarchar(128)) AS table_schema,
  CAST(c.TABLE_NAME AS nvarchar(128)) AS table_name,
  CAST(c.COLUMN_NAME AS nvarchar(128)) AS column_name,
  CAST(c.ORDINAL_POSITION AS int) AS ordinal,
  CAST(c.DATA_TYPE AS nvarchar(128)) AS data_type,
  CAST(c.CHARACTER_MAXIMUM_LENGTH AS int) AS char_length,
  CAST(c.NUMERIC_PRECISION AS int) AS numeric_precision,
  CAST(c.NUMERIC_SCALE AS int) AS numeric_scale,
  CAST(c.DATETIME_PRECISION AS int) AS datetime_precision,
  CAST(c.DOMAIN_SCHEMA AS nvarchar(128)) AS domain_schema,
  CAST(c.DOMAIN_NAME AS nvarchar(128)) AS domain_name,
  CAST(t.TABLE_TYPE AS nvarchar(20)) AS table_type
FROM INFORMATION_SCHEMA.COLUMNS AS c
LEFT JOIN INFORMATION_SCHEMA.TABLES AS t
  ON t.TABLE_CATALOG = c.TABLE_CATALOG AND t.TABLE_SCHEMA = c.TABLE_SCHEMA AND t.TABLE_NAME = c.TABLE_NAME
ORDER BY c.TABLE_SCHEMA, c.TABLE_NAME, c.ORDINAL_POSITION`

// resolveSQL finds a schema-scoped object by name. The server compares the
// names with its own collation (§2 R7). Parameters @schema and @name.
const resolveSQL = `SELECT
  CAST(o.object_id AS int) AS object_id,
  CAST(RTRIM(o.type) AS varchar(2)) AS type,
  CAST(o.parent_object_id AS int) AS parent_object_id,
  REPLACE(CONVERT(varchar(23), o.create_date, 121), ' ', 'T') AS create_date,
  CAST(SCHEMA_NAME(o.schema_id) AS nvarchar(128)) AS schema_name,
  CAST(o.name AS nvarchar(128)) AS name
FROM sys.objects AS o
WHERE o.schema_id = SCHEMA_ID(@schema) AND o.name = @name
ORDER BY o.object_id`

// ---------------------------------------------------------------- sections and batches

// forObjects returns sections that read count objects: one parameter each.
func forObjects(count int, sections sectionsFor) sectionsFor {
	names := make([]string, count)
	for i := range names {
		names[i] = "@" + parameterName(i)
	}
	parameters := strings.Join(names, ", ")
	return func(features map[string]bool) []section {
		filled := sections(features)
		for i := range filled {
			filled[i].sql = strings.ReplaceAll(filled[i].sql, "@ids", parameters)
		}
		return filled
	}
}

func parameterName(i int) string { return fmt.Sprintf("id%d", i+1) }

// section is one SELECT inside a double-pass read.
type section struct {
	name string
	sql  string
	// once: read in the first pass only. The sections around it are still read
	// before and after it, so a change of what they list is noticed.
	once bool
}

// The section lists of each read, in batch order. Each decoder reads the
// first pass in this same order.

func namesSections(presentViews map[string]bool) []section {
	return []section{
		{name: "context", sql: namesContextSQL},
		{name: "schemas", sql: namesSchemasSQL},
		{name: "objects", sql: namesObjectsSQL},
		{name: "database_triggers", sql: namesDatabaseTriggersSQL},
		{name: "foreign_keys", sql: namesForeignKeysSQL},
		{name: "foreign_key_columns", sql: namesForeignKeyColumnsSQL},
		{name: "not_read", sql: namesNotReadSQL(presentViews)},
		{name: "outline_columns", sql: outlineColumnsSQL, once: true},
		{name: "outline_keys", sql: outlineKeysSQL, once: true},
		{name: "outline_parameters", sql: outlineParametersSQL, once: true},
	}
}

// sourceSections and secondSourceSections need no optional feature; they
// take the argument so that every read is built the same way (sectionsFor).
func sourceSections(map[string]bool) []section {
	return []section{
		{name: "object", sql: objectSQL},
		{name: "module", sql: sourceModuleSQL},
		{name: "check", sql: sourceCheckSQL},
		{name: "default", sql: sourceDefaultSQL},
	}
}

func secondSourceSections(map[string]bool) []section {
	return []section{{name: "information_schema_columns", sql: secondSourceColumnsSQL}}
}

// hookPoint names a place between statements of a batch where the test-only
// pause hook (hook.go) may insert a statement: "pass1:<section>" or
// "pass2:<section>" (just before that section), or "end".
type hookPoint string

// buildReadBatch assembles one read (§5.1): the stamp, every section, and every
// section again in the same order except those read once. passes is 2 in production; the scale test C8 also times 1 to measure the cost of the
// second pass on its own.
func buildReadBatch(sections []section, passes int, hook func(hookPoint) string) string {
	var batch strings.Builder
	insertHook := func(point hookPoint) {
		if hook == nil {
			return
		}
		if statement := hook(point); statement != "" {
			batch.WriteString(statement + "\n")
		}
	}
	batch.WriteString("-- stamp\n" + stampSQL + ";\n")
	for pass := 1; pass <= passes; pass++ {
		for _, s := range sections {
			if s.once && pass > 1 {
				continue
			}
			insertHook(hookPoint(fmt.Sprintf("pass%d:%s", pass, s.name)))
			fmt.Fprintf(&batch, "-- pass %d: %s\n%s;\n", pass, s.name, s.sql)
		}
	}
	insertHook("end")
	return batch.String()
}

// The batches that are not double-pass reads.
var (
	serverBatch     = serverInfoSQL + ";\n" + databasesSQL + ";\n"
	capabilityBatch = capabilitySQL + ";\n"
	resolveBatch    = stampSQL + ";\n" + resolveSQL + ";\n"
)

// allStatements lists every text this adapter can send with the given lock
// timeout, for every combination of optional views and columns. Used by
// row X4.
func allStatements(lockTimeoutMS int) []string {
	out := []string{sessionSettingsSQL(lockTimeoutMS), capabilityBatch, resolveBatch, serverBatch}
	for mask := 0; mask < 1<<len(optionalViews); mask++ {
		present := map[string]bool{}
		for i, v := range optionalViews {
			if mask&(1<<i) != 0 {
				present[v.view] = true
			}
		}
		out = append(out, buildReadBatch(namesSections(present), 2, nil))
	}
	for _, features := range detailFeatureCombinations() {
		for _, count := range objectReadSizes {
			out = append(out, buildReadBatch(forObjects(count, detailSections)(features), 2, nil))
		}
	}
	for _, count := range objectReadSizes {
		out = append(out, buildReadBatch(forObjects(count, sourceSections)(nil), 2, nil))
	}
	out = append(out,
		buildReadBatch(nil, 2, nil), // probe: the stamp only
		buildReadBatch(secondSourceSections(nil), 2, nil),
	)
	sort.Strings(out)
	return out
}
