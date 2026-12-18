package postgres

import (
	"strconv"
	"strings"
)

// The statements of detail and source reads. Each takes the oids of the
// objects asked for, by catalog, written in as an oid[] literal of digits
// (objectIDs); every row starts with owner_id, the family letter and oid of
// the object it belongs to (statements.go).

// idsByFamily are the oids of one read, by catalog.
type idsByFamily struct {
	relations, routines, triggers, constraints []uint32
}

// oidArray writes oids as an array literal. The values are numbers parsed by
// the adapter, so nothing of the caller's text reaches the statement.
func oidArray(ids []uint32) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatUint(uint64(id), 10)
	}
	return "'{" + strings.Join(parts, ",") + "}'::oid[]"
}

// withIDs puts the oid lists into a statement.
func withIDs(statement string, ids idsByFamily) string {
	return strings.NewReplacer(
		"{relations}", oidArray(ids.relations),
		"{routines}", oidArray(ids.routines),
		"{triggers}", oidArray(ids.triggers),
		"{constraints}", oidArray(ids.constraints),
	).Replace(statement)
}

// objectSQL is the object itself, as it is now: one row per object found.
const objectSQL = `SELECT 'r' || c.oid::text AS owner_id, c.oid::text AS object_id, ` + relationClass + ` AS class, c.relkind::text AS kind,
       n.nspname::text AS schema_name, c.relname::text AS name, '' AS signature, NULL::text AS parent_id, c.xmin::text AS modified_hint
FROM pg_class AS c JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE c.oid = ANY ({relations}) AND c.relkind IN ('r', 'p', 'f', 'v', 'm', 'S')
UNION ALL
SELECT 'p' || p.oid::text, p.oid::text, ` + routineClass + `, p.prokind::text,
       n.nspname::text, p.proname::text, pg_get_function_identity_arguments(p.oid), NULL, p.xmin::text
FROM pg_proc AS p JOIN pg_namespace AS n ON n.oid = p.pronamespace
WHERE p.oid = ANY ({routines}) AND p.prokind IN ('f', 'p', 'w')
UNION ALL
SELECT 't' || t.oid::text, t.oid::text, 'trigger', '', n.nspname::text, t.tgname::text, '', t.tgrelid::text, t.xmin::text
FROM pg_trigger AS t JOIN pg_class AS c ON c.oid = t.tgrelid JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE t.oid = ANY ({triggers})
UNION ALL
SELECT 'k' || k.oid::text, k.oid::text, 'constraint', k.contype::text, n.nspname::text, k.conname::text, '', k.conrelid::text, k.xmin::text
FROM pg_constraint AS k JOIN pg_class AS c ON c.oid = k.conrelid JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE k.oid = ANY ({constraints})`

// extensionOf names the extension an object belongs to, if any.
func extensionOf(catalog, oid string) string {
	return `(SELECT e.extname::text FROM pg_depend AS d JOIN pg_extension AS e ON e.oid = d.refobjid
  WHERE d.classid = '` + catalog + `'::regclass AND d.objid = ` + oid + ` AND d.refclassid = 'pg_extension'::regclass AND d.deptype = 'e' LIMIT 1)`
}

// relationSQL: what kind of table or view it is, and the settings the
// detail has no field for. pg_get_expr and pg_get_partkeydef read the newest
// catalog state (read.go).
var relationSQL = `SELECT 'r' || c.oid::text AS owner_id, c.relkind::text AS kind, c.relpersistence::text AS persistence,
       c.relispartition AS is_partition,
       CASE WHEN c.relispartition THEN pg_get_expr(c.relpartbound, c.oid, true) END AS partition_bound,
       (SELECT string_agg(i.inhparent::regclass::text, ', ' ORDER BY i.inhseqno) FROM pg_inherits AS i WHERE i.inhrelid = c.oid) AS parents,
       CASE WHEN c.relkind = 'p' THEN pg_get_partkeydef(c.oid) END AS partition_key,
       (SELECT s.srvname::text FROM pg_foreign_table AS ft JOIN pg_foreign_server AS s ON s.oid = ft.ftserver WHERE ft.ftrelid = c.oid) AS foreign_server,
       (SELECT array_to_string(ft.ftoptions, ', ') FROM pg_foreign_table AS ft WHERE ft.ftrelid = c.oid) AS foreign_options,
       c.relispopulated AS is_populated, array_to_string(c.reloptions, ', ') AS options,
       c.relrowsecurity AS row_security, c.relforcerowsecurity AS force_row_security,
       (SELECT s.spcname::text FROM pg_tablespace AS s WHERE s.oid = c.reltablespace) AS tablespace,
       c.relreplident::text AS replica_identity, pg_get_userbyid(c.relowner)::text AS owner,
       ` + extensionOf("pg_class", "c.oid") + ` AS extension,
       obj_description(c.oid, 'pg_class') AS comment
FROM pg_class AS c
WHERE c.oid = ANY ({relations})`

// columnsSQL: every column, with its type as written in SQL. The expression
// of a default or of a generated column is in pg_attrdef. The collation is
// given only when it is not the one of the column's type.
const columnsSQL = `SELECT 'r' || a.attrelid::text AS owner_id, a.attnum::int8 AS column_id, a.attname::text AS name,
       format_type(a.atttypid, a.atttypmod) AS type, NOT a.attnotnull AS is_nullable,
       CASE WHEN a.attcollation <> 0 AND a.attcollation <> t.typcollation THEN
         (SELECT CASE WHEN cn.nspname = 'pg_catalog' THEN quote_ident(co.collname::text) ELSE quote_ident(cn.nspname::text) || '.' || quote_ident(co.collname::text) END
          FROM pg_collation AS co JOIN pg_namespace AS cn ON cn.oid = co.collnamespace WHERE co.oid = a.attcollation) END AS collation_name,
       a.attidentity::text AS identity, a.attgenerated::text AS generated, a.atthasdef AS has_expression,
       CASE WHEN a.atthasdef THEN pg_get_expr(d.adbin, d.adrelid, true) END AS expression,
       q.seqstart::text AS identity_start, q.seqincrement::text AS identity_increment,
       a.attislocal AS is_local, a.attinhcount::int8 AS inherited_from, a.attndims::int8 AS dimensions,
       col_description(a.attrelid, a.attnum) AS comment
FROM pg_attribute AS a JOIN pg_type AS t ON t.oid = a.atttypid
LEFT JOIN pg_attrdef AS d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
LEFT JOIN pg_depend AS dep ON a.attidentity <> '' AND dep.classid = 'pg_class'::regclass AND dep.refclassid = 'pg_class'::regclass
     AND dep.refobjid = a.attrelid AND dep.refobjsubid = a.attnum AND dep.deptype = 'i'
LEFT JOIN pg_sequence AS q ON q.seqrelid = dep.objid
WHERE a.attrelid = ANY ({relations}) AND a.attnum > 0 AND NOT a.attisdropped
ORDER BY a.attrelid, a.attnum`

// indexesSQL: every index, with the constraint it serves.
func indexesSQL(features serverFeatures) string {
	nullsNotDistinct := "false"
	if features.version >= 150000 {
		nullsNotDistinct = "i.indnullsnotdistinct"
	}
	return `SELECT 'r' || i.indrelid::text AS owner_id, i.indexrelid::text AS index_id, ic.relname::text AS name, am.amname::text AS method,
       i.indisunique AS is_unique, i.indisprimary AS is_primary_key, COALESCE(k.contype::text, '') AS constraint_type,
       i.indisvalid AS is_valid, i.indisclustered AS is_clustered, ` + nullsNotDistinct + ` AS nulls_not_distinct,
       i.indpred IS NOT NULL AS is_partial, CASE WHEN i.indpred IS NOT NULL THEN pg_get_expr(i.indpred, i.indrelid, true) END AS filter,
       array_to_string(ic.reloptions, ', ') AS options,
       (SELECT s.spcname::text FROM pg_tablespace AS s WHERE s.oid = ic.reltablespace) AS tablespace,
       k.condeferrable AS is_deferrable
FROM pg_index AS i JOIN pg_class AS ic ON ic.oid = i.indexrelid JOIN pg_am AS am ON am.oid = ic.relam
LEFT JOIN pg_constraint AS k ON k.conindid = i.indexrelid AND k.conrelid = i.indrelid AND k.contype IN ('p', 'u', 'x')
WHERE i.indrelid = ANY ({relations})
ORDER BY i.indrelid, ic.relname, i.indexrelid`
}

// indexPartsSQL: the columns and expressions of every index, in order. The
// columns after indnkeyatts are INCLUDE columns. indoption, indclass and
// indcollation have one entry per key column, counted from 0. An operator
// class or collation is given only when it is not the default.
const indexPartsSQL = `SELECT 'r' || i.indrelid::text AS owner_id, i.indexrelid::text AS index_id, x.position::int8 AS position,
       x.attnum::int8 AS column_number, a.attname::text AS column_name,
       CASE WHEN x.attnum = 0 THEN pg_get_indexdef(i.indexrelid, x.position::int, true) END AS expression,
       x.position > i.indnkeyatts AS is_included,
       x.position <= i.indnkeyatts AND (i.indoption[(x.position - 1)::int] & 1) <> 0 AS is_descending,
       x.position <= i.indnkeyatts AND (i.indoption[(x.position - 1)::int] & 2) <> 0 AS nulls_first,
       CASE WHEN x.position <= i.indnkeyatts THEN
         (SELECT o.opcname::text FROM pg_opclass AS o WHERE o.oid = i.indclass[(x.position - 1)::int] AND NOT o.opcdefault) END AS operator_class,
       CASE WHEN x.position <= i.indnkeyatts AND i.indcollation[(x.position - 1)::int] <> 0
                 AND i.indcollation[(x.position - 1)::int] <> COALESCE(a.attcollation, 100::oid) THEN
         (SELECT co.collname::text FROM pg_collation AS co WHERE co.oid = i.indcollation[(x.position - 1)::int]) END AS collation_name
FROM pg_index AS i
CROSS JOIN LATERAL unnest(i.indkey::int2[]) WITH ORDINALITY AS x(attnum, position)
LEFT JOIN pg_attribute AS a ON a.attrelid = i.indrelid AND a.attnum = x.attnum AND x.attnum > 0
WHERE i.indrelid = ANY ({relations})
ORDER BY i.indrelid, i.indexrelid, x.position`

// constraintsSQL: the constraints of every table asked for, and the
// constraints asked for themselves.
const constraintColumns = `k.oid::text AS object_id, k.conname::text AS name, k.contype::text AS type,
       pg_get_constraintdef(k.oid, true) AS definition, k.convalidated AS is_validated,
       k.condeferrable AS is_deferrable, k.condeferred AS is_deferred, k.conislocal AS is_local,
       k.connoinherit AS no_inherit, k.conindid::text AS index_id`

const constraintsSQL = `SELECT 'r' || k.conrelid::text AS owner_id, ` + constraintColumns + `
FROM pg_constraint AS k WHERE k.conrelid = ANY ({relations}) AND ` + listedConstraint + `
UNION ALL
SELECT 'k' || k.oid::text, ` + constraintColumns + `
FROM pg_constraint AS k WHERE k.oid = ANY ({constraints})
ORDER BY 1, 3`

// triggersSQL: the triggers of every table or view asked for, and the
// triggers asked for themselves. tgtype holds the timing, level and events
// as bits (TRIGGER_TYPE_* in PostgreSQL's pg_trigger.h).
const triggerColumns = `t.oid::text AS object_id, t.tgname::text AS name, t.tgtype::int8 AS type_bits, t.tgenabled::text AS enabled,
       t.tgconstraint <> 0 AS is_constraint_trigger, t.tgqual IS NOT NULL AS has_condition,
       COALESCE(array_length(t.tgattr::int2[], 1), 0) > 0 AS has_columns, t.tgparentid <> 0 AS is_partition_copy,
       t.tgoldtable IS NOT NULL OR t.tgnewtable IS NOT NULL AS has_transition_tables,
       t.tgfoid::regprocedure::text AS function_name`

const triggersSQL = `SELECT 'r' || t.tgrelid::text AS owner_id, ` + triggerColumns + `
FROM pg_trigger AS t WHERE t.tgrelid = ANY ({relations}) AND ` + listedTrigger + `
UNION ALL
SELECT 't' || t.oid::text, ` + triggerColumns + `
FROM pg_trigger AS t WHERE t.oid = ANY ({triggers})
ORDER BY 1, 3`

var parametersSQL = routineParameters("p.oid = ANY ({routines})")

// routineSQL: a routine's settings, which the detail shows as properties.
var routineSQL = `SELECT 'p' || p.oid::text AS owner_id, l.lanname::text AS language, p.prokind::text AS kind,
       p.provolatile::text AS volatility, p.proisstrict AS is_strict, p.prosecdef AS security_definer,
       p.proleakproof AS is_leakproof, p.proparallel::text AS parallel, p.procost::text AS cost, p.prorows::text AS estimated_rows,
       p.proretset AS returns_set, array_to_string(p.proconfig, ', ') AS settings, p.pronargdefaults::int8 AS defaults,
       pg_get_userbyid(p.proowner)::text AS owner, ` + extensionOf("pg_proc", "p.oid") + ` AS extension,
       obj_description(p.oid, 'pg_proc') AS comment
FROM pg_proc AS p JOIN pg_language AS l ON l.oid = p.prolang
WHERE p.oid = ANY ({routines})`

// sequenceSQL: a sequence's settings, and the column it belongs to: "a" for
// one made by serial or OWNED BY, "i" for an identity column's.
const sequenceSQL = `SELECT 'r' || q.seqrelid::text AS owner_id, format_type(q.seqtypid, NULL) AS data_type,
       q.seqstart::text AS start_value, q.seqincrement::text AS increment, q.seqmin::text AS minimum_value,
       q.seqmax::text AS maximum_value, q.seqcache::text AS cache_size, q.seqcycle AS cycles,
       o.owned_by, o.ownership
FROM pg_sequence AS q
LEFT JOIN LATERAL (
  SELECT d.refobjid::regclass::text || '.' || quote_ident(a.attname::text) AS owned_by, d.deptype::text AS ownership
  FROM pg_depend AS d JOIN pg_attribute AS a ON a.attrelid = d.refobjid AND a.attnum = d.refobjsubid
  WHERE d.classid = 'pg_class'::regclass AND d.objid = q.seqrelid AND d.refclassid = 'pg_class'::regclass AND d.deptype IN ('a', 'i')
  LIMIT 1) AS o ON true
WHERE q.seqrelid = ANY ({relations})`

// detailSections reads the detail of the objects in ids.
func detailSections(ids idsByFamily) sectionsFor {
	return func(features serverFeatures) []section {
		return []section{
			{"object", withIDs(objectSQL, ids)},
			{"relation", withIDs(relationSQL, ids)},
			{"columns", withIDs(columnsSQL, ids)},
			{"indexes", withIDs(indexesSQL(features), ids)},
			{"index_parts", withIDs(indexPartsSQL, ids)},
			{"constraints", withIDs(constraintsSQL, ids)},
			{"triggers", withIDs(triggersSQL, ids)},
			{"parameters", withIDs(parametersSQL, ids)},
			{"routine", withIDs(routineSQL, ids)},
			{"sequence", withIDs(sequenceSQL, ids)},
		}
	}
}

// ---------------------------------------------------------------- source

// viewSourceSQL writes a view's definition as the statement that makes it.
// pg_get_viewdef gives the query, ending in a semicolon; it opens the view
// with a share lock, so a view held exclusively by another session makes this
// wait up to the lock timeout.
const viewSourceSQL = `SELECT 'r' || c.oid::text AS owner_id,
       CASE WHEN c.relkind = 'm' THEN 'CREATE MATERIALIZED VIEW ' ELSE 'CREATE OR REPLACE VIEW ' END
       || quote_ident(n.nspname::text) || '.' || quote_ident(c.relname::text)
       || CASE WHEN c.reloptions IS NOT NULL THEN ' WITH (' || array_to_string(c.reloptions, ', ') || ')' ELSE '' END
       || E' AS\n' || rtrim(pg_get_viewdef(c.oid, true), ';')
       || CASE WHEN c.relkind = 'm' AND NOT c.relispopulated THEN E'\nWITH NO DATA' ELSE '' END || ';' AS definition
FROM pg_class AS c JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE c.oid = ANY ({relations}) AND c.relkind IN ('v', 'm')`

const routineSourceSQL = `SELECT 'p' || p.oid::text AS owner_id, pg_get_functiondef(p.oid) AS definition
FROM pg_proc AS p WHERE p.oid = ANY ({routines}) AND p.prokind IN ('f', 'p', 'w')`

const triggerSourceSQL = `SELECT 't' || t.oid::text AS owner_id, pg_get_triggerdef(t.oid, true) || ';' AS definition
FROM pg_trigger AS t WHERE t.oid = ANY ({triggers})`

const constraintSourceSQL = `SELECT 'k' || k.oid::text AS owner_id,
       'ALTER TABLE ' || k.conrelid::regclass::text || ' ADD CONSTRAINT ' || quote_ident(k.conname::text) || ' ' || pg_get_constraintdef(k.oid, true) || ';' AS definition
FROM pg_constraint AS k WHERE k.oid = ANY ({constraints})`

// sourceSections reads the definitions of the objects in ids.
func sourceSections(ids idsByFamily) sectionsFor {
	return func(serverFeatures) []section {
		return []section{
			{"object", withIDs(objectSQL, ids)},
			{"view", withIDs(viewSourceSQL, ids)},
			{"routine", withIDs(routineSourceSQL, ids)},
			{"trigger", withIDs(triggerSourceSQL, ids)},
			{"constraint", withIDs(constraintSourceSQL, ids)},
		}
	}
}
