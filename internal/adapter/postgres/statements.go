package postgres

import "fmt"

// The fixed statements of the catalog reads. Every read is one message
// (read.go): the opening below, the stamp, the sections, COMMIT. After the
// opening only pg_catalog is on the search path, so these statements name
// catalog objects without a schema and no object of the user's can stand in
// for one. Every column is cast to text, int8 or bool, so that the text the
// server sends parses one way (fields.go).
//
// Ids are oids. Rows that belong to an object carry owner_id, the object's
// family letter and oid ("r" relation, "p" routine, "t" trigger, "k"
// constraint): oids are unique within one catalog, not across catalogs.

// readOpening starts the read's transaction. REPEATABLE READ gives every
// statement of the read the same snapshot; READ ONLY makes sure the read
// changes nothing. The lock timeout makes a statement that waits for a lock
// fail with 55P03 (only pg_get_viewdef and, on newer servers, pg_get_expr
// take one, read.go); the statement timeout ends the read on the server just
// before the call's deadline. The session's default schema is asked before
// the search path is replaced.
func readOpening(lockTimeoutMS, statementTimeoutMS int) string {
	return fmt.Sprintf(`BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = %d;
SET LOCAL lock_timeout = %d;
-- context
SELECT pg_catalog.current_schema()::text AS default_schema;
SET LOCAL search_path = pg_catalog, pg_temp;
`, statementTimeoutMS, lockTimeoutMS)
}

// featuresSQL asks what the server behind a session has, once per session
// (read.go). It runs outside a read's transaction, and so names everything
// with its schema.
const featuresSQL = `SELECT pg_catalog.current_setting('server_version_num')::int8 AS version,
       pg_catalog.has_function_privilege('pg_catalog.pg_control_system()', 'EXECUTE') AS can_read_system_identifier`

// stampSQL is the identity stamp (§3.2): which database answered and as
// whom. It is also sent by a query session, whose search path is the user's,
// so every name in it is qualified, the comparison included. The system
// identifier is read only when the login may: without that right the call
// would fail the read.
func stampSQL(features serverFeatures) string {
	systemID := "NULL::text"
	if features.canReadSystemID {
		systemID = "(SELECT s.system_identifier::text FROM pg_catalog.pg_control_system() AS s)"
	}
	return `SELECT d.datname::text AS database_name, d.oid::text AS database_oid, ` + systemID + ` AS system_identifier,
       d.datallowconn AS allows_connections, current_user::text AS principal, pg_catalog.pg_backend_pid()::int8 AS session_id
FROM pg_catalog.pg_database AS d
WHERE d.datname OPERATOR(pg_catalog.=) pg_catalog.current_database()`
}

// ---------------------------------------------------------------- server

// serverInfoSQL: the server and the login. is_superuser is the setting
// PostgreSQL keeps for the current role.
const serverInfoSQL = `SELECT version() AS version, current_setting('server_version') AS version_number,
       current_user::text AS principal, current_setting('is_superuser') = 'on' AS is_superuser`

// databasesSQL lists the databases a session can be opened in: every login
// can read pg_database, so the list is complete. Templates are left out
// (template1 is where new databases are copied from, not a place for work).
const databasesSQL = `SELECT d.datname::text AS name, d.oid::text AS database_oid, d.datallowconn AS allows_connections
FROM pg_database AS d
WHERE d.datallowconn AND NOT d.datistemplate
ORDER BY d.datname`

// serverSections reads the server unit.
func serverSections(serverFeatures) []section {
	return []section{{"server", serverInfoSQL}, {"databases", databasesSQL}}
}

// ---------------------------------------------------------------- names

// Which objects are listed. A schema of the user's is any but PostgreSQL's
// own and the temporary schemas of sessions (whose tables belong to another
// session and vanish with it). Objects in PostgreSQL's own schemas are listed
// only when somebody added them after the database was made: oids below
// 16384 (FirstNormalObjectId) are assigned while the cluster is initialised.
const (
	inUserSchema   = `(n.nspname NOT IN ('pg_catalog', 'information_schema', 'pg_toast') AND n.nspname !~ '^pg_(toast_)?temp_')`
	inSystemSchema = `n.nspname IN ('pg_catalog', 'information_schema')`
	listedRelation = `c.relkind IN ('r', 'p', 'f', 'v', 'm', 'S') AND (` + inUserSchema + ` OR c.oid >= 16384 AND ` + inSystemSchema + `)`
	listedRoutine  = `p.prokind IN ('f', 'p', 'w') AND (` + inUserSchema + ` OR p.oid >= 16384 AND ` + inSystemSchema + `)`
	// A partition's copy of its parent's trigger is listed. Triggers that
	// PostgreSQL makes for foreign keys are not, and since version 15 those
	// of a partition have a parent too, so they are told by their constraint.
	listedTrigger   = `(NOT t.tgisinternal OR t.tgparentid <> 0 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_constraint AS made_for WHERE made_for.oid = t.tgconstraint AND made_for.contype = 'f'))`
	notInternalCopy = `NOT EXISTS (SELECT 1 FROM pg_constraint AS parent WHERE parent.oid = k.conparentid AND parent.conrelid = k.conrelid)`
	// A foreign key that refers to a partitioned table has a copy on the same
	// table for every partition it refers to; only the original is listed.
	listedConstraint = `k.contype IN ('c', 'f', 'p', 'u', 'x') AND ` + notInternalCopy
)

// relationClass maps relkind to the class the tree shows.
const relationClass = `CASE WHEN c.relkind IN ('v', 'm') THEN 'view' WHEN c.relkind = 'S' THEN 'sequence' ELSE 'table' END`

const routineClass = `CASE p.prokind WHEN 'p' THEN 'procedure' ELSE 'function' END`

// schemasSQL lists the user's schemas, and PostgreSQL's own when they hold
// a listed object.
const schemasSQL = `SELECT n.oid::text AS schema_id, n.nspname::text AS name
FROM pg_namespace AS n
WHERE ` + inUserSchema + `
   OR EXISTS (SELECT 1 FROM pg_class AS c WHERE c.relnamespace = n.oid AND ` + listedRelation + `)
   OR EXISTS (SELECT 1 FROM pg_proc AS p WHERE p.pronamespace = n.oid AND ` + listedRoutine + `)
ORDER BY n.nspname`

// objectsSQL lists every object, with its owner_id (family and oid). A
// routine's signature is its identity arguments, which tell overloads apart.
// modified_hint is the transaction id that last wrote the catalog row.
const objectsSQL = `SELECT 'r' || c.oid::text AS owner_id, c.oid::text AS object_id, ` + relationClass + ` AS class,
       n.nspname::text AS schema_name, c.relname::text AS name, '' AS signature, NULL::text AS parent_id, c.xmin::text AS modified_hint
FROM pg_class AS c JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE ` + listedRelation + `
UNION ALL
SELECT 'p' || p.oid::text, p.oid::text, ` + routineClass + `,
       n.nspname::text, p.proname::text, pg_get_function_identity_arguments(p.oid), NULL, p.xmin::text
FROM pg_proc AS p JOIN pg_namespace AS n ON n.oid = p.pronamespace
WHERE ` + listedRoutine + `
UNION ALL
SELECT 't' || t.oid::text, t.oid::text, 'trigger', n.nspname::text, t.tgname::text, '', t.tgrelid::text, t.xmin::text
FROM pg_trigger AS t JOIN pg_class AS c ON c.oid = t.tgrelid JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE ` + listedTrigger + ` AND ` + listedRelation + `
UNION ALL
SELECT 'k' || k.oid::text, k.oid::text, 'constraint', n.nspname::text, k.conname::text, '', k.conrelid::text, k.xmin::text
FROM pg_constraint AS k JOIN pg_class AS c ON c.oid = k.conrelid JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE ` + listedConstraint + ` AND ` + listedRelation + `
ORDER BY 4, 5, 1`

// foreignKeysSQL lists every foreign key with both tables. A foreign key in
// PostgreSQL always refers to a table of the same database.
const foreignKeysSQL = `SELECT k.oid::text AS object_id, k.conname::text AS name, k.conrelid::text AS from_id, k.confrelid::text AS to_id,
       k.confdeltype::text AS on_delete, k.confupdtype::text AS on_update, k.convalidated AS is_validated
FROM pg_constraint AS k JOIN pg_class AS c ON c.oid = k.conrelid JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE k.contype = 'f' AND ` + notInternalCopy + ` AND ` + listedRelation + `
ORDER BY k.oid`

// foreignKeyColumnsSQL pairs the columns of every foreign key, in order.
const foreignKeyColumnsSQL = `SELECT k.oid::text AS foreign_key_id, COALESCE(a.attname::text, '') AS from_column, COALESCE(b.attname::text, '') AS to_column
FROM pg_constraint AS k JOIN pg_class AS c ON c.oid = k.conrelid JOIN pg_namespace AS n ON n.oid = c.relnamespace
CROSS JOIN LATERAL unnest(k.conkey, k.confkey) WITH ORDINALITY AS u(from_number, to_number, position)
LEFT JOIN pg_attribute AS a ON a.attrelid = k.conrelid AND a.attnum = u.from_number
LEFT JOIN pg_attribute AS b ON b.attrelid = k.confrelid AND b.attnum = u.to_number
WHERE k.contype = 'f' AND ` + notInternalCopy + ` AND ` + listedRelation + `
ORDER BY k.oid, u.position`

// notReadSQL counts the kinds of objects the adapter does not read (§4.4).
// Row types of tables and the array type every type has are made by
// PostgreSQL itself and are not counted; nor are the rules that make views.
const notReadSQL = `SELECT kind, n FROM (
SELECT 1 AS sort, 'type' AS kind, count(*)::int8 AS n FROM pg_type AS t JOIN pg_namespace AS n ON n.oid = t.typnamespace
 WHERE (` + inUserSchema + ` OR t.oid >= 16384 AND ` + inSystemSchema + `)
   AND (t.typtype IN ('b', 'e', 'r') OR t.typtype = 'c' AND EXISTS (SELECT 1 FROM pg_class AS r WHERE r.oid = t.typrelid AND r.relkind = 'c'))
   AND NOT EXISTS (SELECT 1 FROM pg_type AS e WHERE e.typarray = t.oid)
UNION ALL
SELECT 2, 'domain', count(*) FROM pg_type AS t JOIN pg_namespace AS n ON n.oid = t.typnamespace
 WHERE t.typtype = 'd' AND (` + inUserSchema + ` OR t.oid >= 16384 AND ` + inSystemSchema + `)
UNION ALL
SELECT 3, 'aggregate', count(*) FROM pg_proc AS p JOIN pg_namespace AS n ON n.oid = p.pronamespace
 WHERE p.prokind = 'a' AND (` + inUserSchema + ` OR p.oid >= 16384 AND ` + inSystemSchema + `)
UNION ALL
SELECT 4, 'extension', count(*) FROM pg_extension
UNION ALL
SELECT 5, 'policy', count(*) FROM pg_policy
UNION ALL
SELECT 6, 'rule', count(*) FROM pg_rewrite AS w JOIN pg_class AS c ON c.oid = w.ev_class JOIN pg_namespace AS n ON n.oid = c.relnamespace
 WHERE w.rulename <> '_RETURN' AND ` + listedRelation + `
UNION ALL
SELECT 7, 'publication', count(*) FROM pg_publication
UNION ALL
SELECT 8, 'event trigger', count(*) FROM pg_event_trigger
UNION ALL
SELECT 9, 'operator', count(*) FROM pg_operator WHERE oid >= 16384
UNION ALL
SELECT 10, 'collation', count(*) FROM pg_collation WHERE oid >= 16384
UNION ALL
SELECT 11, 'statistics object', count(*) FROM pg_statistic_ext
UNION ALL
SELECT 12, 'text search configuration', count(*) FROM pg_ts_config WHERE oid >= 16384
UNION ALL
SELECT 13, 'foreign server', count(*) FROM pg_foreign_server
) AS kinds
ORDER BY sort`

// outlineColumnsSQL: the columns of every listed table and view, as the
// detail shows them. format_type gives the type as it is written in SQL.
const outlineColumnsSQL = `SELECT 'r' || a.attrelid::text AS owner_id, a.attname::text AS name, format_type(a.atttypid, a.atttypmod) AS type,
       NOT a.attnotnull AS is_nullable, a.attidentity <> '' AS is_identity, a.attgenerated <> '' AS is_computed,
       a.atthasdef AND a.attgenerated = '' AS has_default
FROM pg_attribute AS a JOIN pg_class AS c ON c.oid = a.attrelid JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE a.attnum > 0 AND NOT a.attisdropped AND c.relkind <> 'S' AND ` + listedRelation + `
ORDER BY a.attrelid, a.attnum`

// outlineKeysSQL: every index's key columns in order; an expression is
// shown as its text.
const outlineKeysSQL = `SELECT 'r' || i.indrelid::text AS owner_id, i.indexrelid::text AS index_id, ic.relname::text AS name,
       i.indisprimary AS is_primary_key, i.indisunique AS is_unique,
       CASE WHEN x.attnum = 0 THEN pg_get_indexdef(i.indexrelid, x.position::int, true) ELSE a.attname::text END AS column_name
FROM pg_index AS i JOIN pg_class AS ic ON ic.oid = i.indexrelid
JOIN pg_class AS c ON c.oid = i.indrelid JOIN pg_namespace AS n ON n.oid = c.relnamespace
CROSS JOIN LATERAL unnest(i.indkey::int2[]) WITH ORDINALITY AS x(attnum, position)
LEFT JOIN pg_attribute AS a ON a.attrelid = i.indrelid AND a.attnum = x.attnum
WHERE x.position <= i.indnkeyatts AND ` + listedRelation + `
ORDER BY i.indrelid, ic.relname, i.indexrelid, x.position`

// routineParameters lists the parameters of routines; ordinal 0 is what a
// function returns. where selects the routines (alias p, namespace n).
func routineParameters(where string) string {
	return `SELECT 'p' || p.oid::text AS owner_id, x.position::int8 AS ordinal, COALESCE(x.name, '')::text AS name,
       format_type(x.type_id, NULL) AS type, COALESCE(x.mode::text, 'i') AS mode
FROM pg_proc AS p JOIN pg_namespace AS n ON n.oid = p.pronamespace
CROSS JOIN LATERAL unnest(COALESCE(p.proallargtypes, p.proargtypes::oid[]), p.proargmodes, p.proargnames) WITH ORDINALITY AS x(type_id, mode, name, position)
WHERE x.type_id IS NOT NULL AND ` + where + `
UNION ALL
SELECT 'p' || p.oid::text, 0, '', pg_get_function_result(p.oid), 'r'
FROM pg_proc AS p JOIN pg_namespace AS n ON n.oid = p.pronamespace
WHERE p.prokind <> 'p' AND ` + where + `
ORDER BY 1, 2`
}

var outlineParametersSQL = routineParameters(listedRoutine)

// namesSections reads the names-and-edges unit with its outlines (§4.4).
func namesSections(serverFeatures) []section {
	return []section{
		{"schemas", schemasSQL},
		{"objects", objectsSQL},
		{"foreign_keys", foreignKeysSQL},
		{"foreign_key_columns", foreignKeyColumnsSQL},
		{"not_read", notReadSQL},
		{"outline_columns", outlineColumnsSQL},
		{"outline_keys", outlineKeysSQL},
		{"outline_parameters", outlineParametersSQL},
	}
}

// ---------------------------------------------------------------- second source

// secondSourceColumnsSQL reads every column from the information schema
// (§7), which PostgreSQL builds from the catalog on its own terms: it shows
// only columns the login has some right on, or owns, and no materialized
// views. The type is taken apart there (data_type is format_type without the
// modifier for PostgreSQL's own types, and USER-DEFINED for others) and put
// together again in decode_source.go. Materialized views are read from
// pg_attribute, so for them this is not a second source; the decoder knows
// them by known_type.
const secondSourceColumnsSQL = `SELECT c.table_schema::text AS table_schema, c.table_name::text AS table_name, c.column_name::text AS column_name,
       c.ordinal_position::int8 AS ordinal, t.table_type::text AS table_type, NULL::text AS known_type,
       c.data_type::text AS data_type, c.character_maximum_length::int8 AS char_length,
       c.numeric_precision::int8 AS numeric_precision, c.numeric_scale::int8 AS numeric_scale,
       c.datetime_precision::int8 AS datetime_precision, c.interval_type::text AS interval_type,
       quote_ident(c.udt_schema::text) || '.' || quote_ident(c.udt_name::text) AS udt_qualified,
       CASE WHEN c.domain_name IS NOT NULL THEN quote_ident(c.domain_schema::text) || '.' || quote_ident(c.domain_name::text) END AS domain_qualified,
       e.data_type::text AS element_data_type, e.character_maximum_length::int8 AS element_char_length,
       e.numeric_precision::int8 AS element_numeric_precision, e.numeric_scale::int8 AS element_numeric_scale,
       e.datetime_precision::int8 AS element_datetime_precision, e.interval_type::text AS element_interval_type,
       quote_ident(e.udt_schema::text) || '.' || quote_ident(e.udt_name::text) AS element_udt_qualified
FROM information_schema.columns AS c
JOIN information_schema.tables AS t ON t.table_catalog = c.table_catalog AND t.table_schema = c.table_schema AND t.table_name = c.table_name
LEFT JOIN information_schema.element_types AS e ON e.object_catalog = c.table_catalog AND e.object_schema = c.table_schema
     AND e.object_name = c.table_name AND e.object_type = 'TABLE' AND e.collection_type_identifier = c.dtd_identifier
WHERE c.table_schema NOT IN ('pg_catalog', 'information_schema') AND c.table_schema !~ '^pg_(toast_)?temp_'
UNION ALL
SELECT n.nspname::text, c.relname::text, a.attname::text, a.attnum::int8, 'MATERIALIZED VIEW', format_type(a.atttypid, a.atttypmod),
       NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL
FROM pg_attribute AS a JOIN pg_class AS c ON c.oid = a.attrelid JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE c.relkind = 'm' AND a.attnum > 0 AND NOT a.attisdropped AND ` + inUserSchema + `
ORDER BY 1, 2, 4`

func secondSourceSections(serverFeatures) []section {
	return []section{{"information_schema_columns", secondSourceColumnsSQL}}
}

// ---------------------------------------------------------------- resolve

// resolveSQL finds an object by schema and name, compared by the server
// (§2 R7). A routine is found by its name followed by its identity arguments
// in parentheses, as the views show it, or by its bare name; a bare name of overloaded routines finds
// them all, and the caller cannot tell which is meant. The two values are
// written in as literals (quoteLiteral).
func resolveSQL(schema, name string) string {
	return `SELECT 'r' || c.oid::text AS owner_id, c.oid::text AS object_id, ` + relationClass + ` AS class, '' AS signature
FROM pg_class AS c JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE n.nspname = ` + schema + ` AND c.relname = ` + name + ` AND ` + listedRelation + `
UNION ALL
SELECT 'p' || p.oid::text, p.oid::text, ` + routineClass + `, pg_get_function_identity_arguments(p.oid)
FROM pg_proc AS p JOIN pg_namespace AS n ON n.oid = p.pronamespace
WHERE n.nspname = ` + schema + ` AND (p.proname = ` + name + ` OR p.proname::text || '(' || pg_get_function_identity_arguments(p.oid) || ')' = ` + name + `)
  AND ` + listedRoutine
}

func resolveSections(schema, name string) sectionsFor {
	return func(serverFeatures) []section { return []section{{"resolve", resolveSQL(schema, name)}} }
}
