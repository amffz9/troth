package mysql

import (
	"fmt"
	"strings"
	"time"
)

// The catalog statements. Every value is cast to text (CAST ... AS CHAR) or
// to a whole number (CAST ... AS SIGNED), so that the decoders see one type
// per column whatever the server version (fields.go). Every row names the
// database it belongs to (schema_name), and the decoders refuse a row for
// another one: one session reads every database, so nothing may be filed
// under the database that was asked for unless the server says it is that
// one. Names are ordered by their bytes, which is stable whatever the
// collation.
//
// A ? stands for a value the driver writes into the text before sending it,
// escaped for the session's settings (session.go). No other ? may appear in
// these texts, not even in a comment.

// factsSQL is asked once per session (serverFacts).
const factsSQL = `SELECT CAST(VERSION() AS CHAR) AS version, CAST(@@version_comment AS CHAR) AS version_comment,
 CAST(@@hostname AS CHAR) AS hostname, CAST(@@port AS SIGNED) AS port, CAST(@@datadir AS CHAR) AS datadir,
 CAST(CONNECTION_ID() AS SIGNED) AS connection_id`

// serverUUIDSQL exists on MySQL only.
const serverUUIDSQL = `SELECT CAST(@@server_uuid AS CHAR) AS server_uuid`

// catalogSettingsSQL is sent before every use of a catalog session:
//   - sql_mode ” makes SHOW CREATE quote names with backticks and makes the
//     escaping of the driver's values the default one, whatever the server's
//     default mode;
//   - the lock waits are bounded (lock_wait_timeout for metadata locks,
//     innodb_lock_wait_timeout for row locks), so a read fails with error
//     1205 instead of waiting;
//   - the server stops a statement at the call's own limit (MySQL
//     max_execution_time, milliseconds, SELECT only; MariaDB
//     max_statement_time, seconds, every statement);
//   - the session's transactions are read-only: the catalog never writes;
//   - they are REPEATABLE READ, whatever the server's own level is: at any
//     other level MySQL starts no consistent snapshot (startSnapshotSQL) and
//     only warns, so the sections of one read would see different moments.
func catalogSettingsSQL(mariaDB bool, lockSeconds int, callTimeout time.Duration) string {
	limit := fmt.Sprintf("max_execution_time = %d", callTimeout.Milliseconds())
	if mariaDB {
		limit = fmt.Sprintf("max_statement_time = %d", int(callTimeout.Seconds()))
	}
	return fmt.Sprintf("SET SESSION sql_mode = '', SESSION lock_wait_timeout = %d, SESSION innodb_lock_wait_timeout = %d, SESSION %s;\n"+
		"SET SESSION TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY", lockSeconds, lockSeconds, limit)
}

// startSnapshotSQL begins a read on MySQL (read.go).
const startSnapshotSQL = "START TRANSACTION WITH CONSISTENT SNAPSHOT, READ ONLY"

// stampSQL is the identity stamp of a read: the database's own row, as the
// server finds it by its own comparison of names, and the session that read
// it. No row: the database is gone, or this login cannot see it.
const stampSQL = `SELECT CAST(SCHEMA_NAME AS CHAR) AS database_name, CAST(@@hostname AS CHAR) AS server_name,
 CAST(CURRENT_USER() AS CHAR) AS principal, CAST(CONNECTION_ID() AS SIGNED) AS session_id
 FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = ?`

// grantsSQL lists the login's privileges, with its active roles (grants.go).
const grantsSQL = "SHOW GRANTS"

// serverSQL is Server's batch: the login, its grants and every database it
// can list.
const serverSQL = `SELECT CAST(CURRENT_USER() AS CHAR) AS principal;
SHOW GRANTS;
SELECT CAST(SCHEMA_NAME AS CHAR) AS database_name, CAST(@@hostname AS CHAR) AS server_name
 FROM information_schema.SCHEMATA ORDER BY CAST(SCHEMA_NAME AS BINARY)`

// ---------------------------------------------------------------- sections

// param is what one ? of a section stands for.
type param int

const (
	pDatabase param = iota
	pRelations
	pRoutines
	pTriggers
	pConstraints
)

// section is one SELECT of a read. Sections of an object read name their
// group and the columns that tell which object a row belongs to (objects.go).
type section struct {
	name   string
	sql    string
	once   bool    // read once, outside the comparison of passes
	params []param // in the order of the ? in sql; a list stands for as many ? as it has names
	group  objectGroup
	owner  []string // columns naming the object, after the group
}

// arguments gives the values of a section's ?, in order.
func (s section) arguments(database string, args readArgs) []any {
	var out []any
	for _, p := range s.params {
		switch p {
		case pDatabase:
			out = append(out, database)
		case pRelations:
			out = appendNames(out, args.relations)
		case pRoutines:
			out = appendNames(out, args.routines)
		case pTriggers:
			out = appendNames(out, args.triggers)
		case pConstraints:
			out = appendNames(out, args.constraints)
		}
	}
	return out
}

func appendNames(out []any, names []string) []any {
	for _, name := range names {
		out = append(out, name)
	}
	return out
}

// placeholders is "?, ?, ..." for a list of n names.
func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// ---------------------------------------------------------------- names

// namesSections are the names-and-edges read (§4.4). The outlines are read
// once: on MariaDB, between the two passes of the others, like on SQL Server.
func namesSections(facts *serverFacts) []section {
	db := []param{pDatabase}
	return []section{
		{name: "relations", params: db, sql: `SELECT CAST(TABLE_SCHEMA AS CHAR) AS schema_name, CAST(TABLE_NAME AS CHAR) AS name,
 CAST(TABLE_TYPE AS CHAR) AS table_type, CAST(CREATE_TIME AS CHAR) AS create_time
 FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? ORDER BY CAST(TABLE_NAME AS BINARY)`},
		{name: "routines", params: db, sql: `SELECT CAST(ROUTINE_SCHEMA AS CHAR) AS schema_name, CAST(ROUTINE_NAME AS CHAR) AS name,
 CAST(ROUTINE_TYPE AS CHAR) AS routine_type, CAST(CREATED AS CHAR) AS created, CAST(LAST_ALTERED AS CHAR) AS last_altered
 FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ? ORDER BY CAST(ROUTINE_TYPE AS BINARY), CAST(ROUTINE_NAME AS BINARY)`},
		{name: "triggers", params: db, sql: `SELECT CAST(TRIGGER_SCHEMA AS CHAR) AS schema_name, CAST(TRIGGER_NAME AS CHAR) AS name,
 CAST(EVENT_OBJECT_SCHEMA AS CHAR) AS table_schema, CAST(EVENT_OBJECT_TABLE AS CHAR) AS table_name, CAST(CREATED AS CHAR) AS created
 FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = ? ORDER BY CAST(TRIGGER_NAME AS BINARY)`},
		{name: "constraints", params: db, sql: `SELECT CAST(TABLE_SCHEMA AS CHAR) AS schema_name, CAST(CONSTRAINT_SCHEMA AS CHAR) AS constraint_schema,
 CAST(TABLE_NAME AS CHAR) AS table_name, CAST(CONSTRAINT_NAME AS CHAR) AS name, CAST(CONSTRAINT_TYPE AS CHAR) AS constraint_type
 FROM information_schema.TABLE_CONSTRAINTS WHERE TABLE_SCHEMA = ?
 ORDER BY CAST(TABLE_NAME AS BINARY), CAST(CONSTRAINT_TYPE AS BINARY), CAST(CONSTRAINT_NAME AS BINARY)`},
		{name: "foreign_keys", params: db, sql: `SELECT CAST(CONSTRAINT_SCHEMA AS CHAR) AS schema_name, CAST(TABLE_NAME AS CHAR) AS table_name,
 CAST(CONSTRAINT_NAME AS CHAR) AS name, CAST(UNIQUE_CONSTRAINT_SCHEMA AS CHAR) AS referenced_schema,
 CAST(REFERENCED_TABLE_NAME AS CHAR) AS referenced_table, CAST(UNIQUE_CONSTRAINT_NAME AS CHAR) AS referenced_key,
 CAST(DELETE_RULE AS CHAR) AS on_delete, CAST(UPDATE_RULE AS CHAR) AS on_update
 FROM information_schema.REFERENTIAL_CONSTRAINTS WHERE CONSTRAINT_SCHEMA = ?
 ORDER BY CAST(TABLE_NAME AS BINARY), CAST(CONSTRAINT_NAME AS BINARY)`},
		{name: "foreign_key_columns", params: db, sql: `SELECT CAST(TABLE_SCHEMA AS CHAR) AS schema_name, CAST(TABLE_NAME AS CHAR) AS table_name,
 CAST(CONSTRAINT_NAME AS CHAR) AS name, CAST(ORDINAL_POSITION AS SIGNED) AS ordinal, CAST(COLUMN_NAME AS CHAR) AS from_column,
 CAST(REFERENCED_TABLE_SCHEMA AS CHAR) AS referenced_schema, CAST(REFERENCED_TABLE_NAME AS CHAR) AS referenced_table,
 CAST(REFERENCED_COLUMN_NAME AS CHAR) AS to_column
 FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA = ? AND REFERENCED_TABLE_NAME IS NOT NULL
 ORDER BY CAST(TABLE_NAME AS BINARY), CAST(CONSTRAINT_NAME AS BINARY), ORDINAL_POSITION`},
		{name: "events", params: db, sql: `SELECT CAST(EVENT_SCHEMA AS CHAR) AS schema_name, CAST(COUNT(*) AS SIGNED) AS n
 FROM information_schema.EVENTS WHERE EVENT_SCHEMA = ? GROUP BY EVENT_SCHEMA`},
		{name: "outline_columns", once: true, params: db, sql: columnsSelect + ` WHERE TABLE_SCHEMA = ?
 ORDER BY CAST(TABLE_NAME AS BINARY), ORDINAL_POSITION`},
		{name: "outline_keys", once: true, params: db, sql: indexesSelect(facts.mariaDB) + ` WHERE TABLE_SCHEMA = ? AND NON_UNIQUE = 0
 ORDER BY CAST(TABLE_NAME AS BINARY), CAST(INDEX_NAME AS BINARY), SEQ_IN_INDEX`},
		{name: "outline_parameters", once: true, params: db, sql: parametersSelect + ` WHERE SPECIFIC_SCHEMA = ?
 ORDER BY CAST(ROUTINE_TYPE AS BINARY), CAST(SPECIFIC_NAME AS BINARY), ORDINAL_POSITION`},
	}
}

// columnsSelect reads columns, for outlines and details alike.
const columnsSelect = `SELECT CAST(TABLE_SCHEMA AS CHAR) AS schema_name, CAST(TABLE_NAME AS CHAR) AS table_name,
 CAST(COLUMN_NAME AS CHAR) AS name, CAST(ORDINAL_POSITION AS SIGNED) AS ordinal, CAST(COLUMN_TYPE AS CHAR) AS column_type,
 CAST(DATA_TYPE AS CHAR) AS data_type, CAST(IS_NULLABLE = 'YES' AS SIGNED) AS nullable,
 CAST(COLLATION_NAME AS CHAR) AS collation_name, CAST(EXTRA AS CHAR) AS extra, CAST(COLUMN_DEFAULT AS CHAR) AS column_default,
 CAST(GENERATION_EXPRESSION AS CHAR) AS generation_expression, CAST(COLUMN_COMMENT AS CHAR) AS column_comment
 FROM information_schema.COLUMNS`

// indexesSelect reads index parts. MySQL names a functional part's
// expression (EXPRESSION, 8.0.13) and whether the index is visible to the
// optimizer; MariaDB has no functional parts and says whether it is ignored.
func indexesSelect(mariaDB bool) string {
	extra := `CAST(EXPRESSION AS CHAR) AS expression, CAST(IS_VISIBLE = 'NO' AS SIGNED) AS invisible`
	if mariaDB {
		extra = `CAST(NULL AS CHAR) AS expression, CAST(IGNORED = 'YES' AS SIGNED) AS invisible`
	}
	return `SELECT CAST(TABLE_SCHEMA AS CHAR) AS schema_name, CAST(INDEX_SCHEMA AS CHAR) AS index_schema,
 CAST(TABLE_NAME AS CHAR) AS table_name, CAST(INDEX_NAME AS CHAR) AS name, CAST(NON_UNIQUE AS SIGNED) AS non_unique,
 CAST(SEQ_IN_INDEX AS SIGNED) AS position, CAST(COLUMN_NAME AS CHAR) AS column_name, CAST(SUB_PART AS SIGNED) AS sub_part,
 CAST(COLLATION AS CHAR) AS direction, CAST(INDEX_TYPE AS CHAR) AS index_type, CAST(COMMENT AS CHAR) AS comment,
 CAST(INDEX_COMMENT AS CHAR) AS index_comment, ` + extra + `
 FROM information_schema.STATISTICS`
}

// parametersSelect reads routine parameters; ordinal 0 is a function's
// return value.
const parametersSelect = `SELECT CAST(SPECIFIC_SCHEMA AS CHAR) AS schema_name, CAST(SPECIFIC_NAME AS CHAR) AS routine_name,
 CAST(ROUTINE_TYPE AS CHAR) AS routine_type, CAST(ORDINAL_POSITION AS SIGNED) AS ordinal, CAST(PARAMETER_NAME AS CHAR) AS name,
 CAST(PARAMETER_MODE AS CHAR) AS mode, CAST(DTD_IDENTIFIER AS CHAR) AS type
 FROM information_schema.PARAMETERS`

// ---------------------------------------------------------------- details

// detailSections read the objects named in readArgs; each list has size
// names (objectReadSizes).
func detailSections(facts *serverFacts, size int) []section {
	list := placeholders(size)
	relation := []param{pDatabase, pRelations}
	return []section{
		relationSection(facts.mariaDB, list),
		{name: "columns", group: groupRelation, owner: []string{"table_name"}, params: relation,
			sql: columnsSelect + ` WHERE TABLE_SCHEMA = ? AND TABLE_NAME IN (` + list + `)
 ORDER BY CAST(TABLE_NAME AS BINARY), ORDINAL_POSITION`},
		{name: "indexes", group: groupRelation, owner: []string{"table_name"}, params: relation,
			sql: indexesSelect(facts.mariaDB) + ` WHERE TABLE_SCHEMA = ? AND TABLE_NAME IN (` + list + `)
 ORDER BY CAST(TABLE_NAME AS BINARY), CAST(INDEX_NAME AS BINARY), SEQ_IN_INDEX`},
		checksSection(facts.mariaDB, list),
		{name: "table_triggers", group: groupRelation, owner: []string{"table_name"}, params: relation,
			sql: triggersSelect + ` WHERE EVENT_OBJECT_SCHEMA = ? AND EVENT_OBJECT_TABLE IN (` + list + `)
 ORDER BY CAST(EVENT_OBJECT_TABLE AS BINARY), ACTION_TIMING, EVENT_MANIPULATION, ACTION_ORDER`},
		{name: "table_foreign_keys", group: groupRelation, owner: []string{"table_name"}, params: relation,
			sql: `SELECT CAST(CONSTRAINT_SCHEMA AS CHAR) AS schema_name, CAST(TABLE_NAME AS CHAR) AS table_name,
 CAST(CONSTRAINT_NAME AS CHAR) AS name
 FROM information_schema.REFERENTIAL_CONSTRAINTS WHERE CONSTRAINT_SCHEMA = ? AND TABLE_NAME IN (` + list + `)
 ORDER BY CAST(TABLE_NAME AS BINARY), CAST(CONSTRAINT_NAME AS BINARY)`},
		routineSection(list),
		{name: "parameters", group: groupRoutine, owner: []string{"routine_type", "routine_name"}, params: []param{pDatabase, pRoutines},
			sql: parametersSelect + ` WHERE SPECIFIC_SCHEMA = ? AND SPECIFIC_NAME IN (` + list + `)
 ORDER BY CAST(ROUTINE_TYPE AS BINARY), CAST(SPECIFIC_NAME AS BINARY), ORDINAL_POSITION`},
		triggerSection(list),
		constraintSection(facts.mariaDB, list),
	}
}

// relationSection is a table's or view's own row, with the view's settings.
func relationSection(mariaDB bool, list string) section {
	algorithm := "CAST(NULL AS CHAR)"
	if mariaDB {
		algorithm = "CAST(v.ALGORITHM AS CHAR)"
	}
	return section{name: "relation", group: groupRelation, owner: []string{"name"}, params: []param{pDatabase, pRelations},
		sql: `SELECT CAST(t.TABLE_SCHEMA AS CHAR) AS schema_name, CAST(t.TABLE_NAME AS CHAR) AS name,
 CAST(t.TABLE_TYPE AS CHAR) AS table_type, CAST(t.CREATE_TIME AS CHAR) AS create_time, CAST(t.ENGINE AS CHAR) AS engine,
 CAST(t.ROW_FORMAT AS CHAR) AS row_format, CAST(t.TABLE_COLLATION AS CHAR) AS table_collation,
 CAST(t.CREATE_OPTIONS AS CHAR) AS create_options, CAST(t.TABLE_COMMENT AS CHAR) AS table_comment,
 CAST(v.TABLE_NAME IS NOT NULL AS SIGNED) AS has_view, CAST(v.CHECK_OPTION AS CHAR) AS check_option,
 CAST(v.IS_UPDATABLE AS CHAR) AS is_updatable, CAST(v.DEFINER AS CHAR) AS definer, CAST(v.SECURITY_TYPE AS CHAR) AS security_type,
 ` + algorithm + ` AS algorithm, CAST(v.VIEW_DEFINITION AS CHAR) AS view_definition
 FROM information_schema.TABLES t
 LEFT JOIN information_schema.VIEWS v ON v.TABLE_SCHEMA = t.TABLE_SCHEMA AND v.TABLE_NAME = t.TABLE_NAME
 WHERE t.TABLE_SCHEMA = ? AND t.TABLE_NAME IN (` + list + `) ORDER BY CAST(t.TABLE_NAME AS BINARY)`}
}

// checksSection reads CHECK constraints with their table. MySQL keeps the
// table in TABLE_CONSTRAINTS only, with ENFORCED; MariaDB has the table in
// CHECK_CONSTRAINTS and enforces every check.
func checksSection(mariaDB bool, list string) section {
	text := `SELECT CAST(tc.TABLE_SCHEMA AS CHAR) AS schema_name, CAST(tc.TABLE_NAME AS CHAR) AS table_name,
 CAST(tc.CONSTRAINT_NAME AS CHAR) AS name, CAST(cc.CHECK_CLAUSE AS CHAR) AS check_clause, CAST(tc.ENFORCED = 'YES' AS SIGNED) AS enforced
 FROM information_schema.TABLE_CONSTRAINTS tc
 JOIN information_schema.CHECK_CONSTRAINTS cc ON cc.CONSTRAINT_SCHEMA = tc.CONSTRAINT_SCHEMA AND cc.CONSTRAINT_NAME = tc.CONSTRAINT_NAME
 WHERE tc.CONSTRAINT_TYPE = 'CHECK' AND tc.TABLE_SCHEMA = ? AND tc.TABLE_NAME IN (` + list + `)
 ORDER BY CAST(tc.TABLE_NAME AS BINARY), CAST(tc.CONSTRAINT_NAME AS BINARY)`
	if mariaDB {
		text = `SELECT CAST(CONSTRAINT_SCHEMA AS CHAR) AS schema_name, CAST(TABLE_NAME AS CHAR) AS table_name,
 CAST(CONSTRAINT_NAME AS CHAR) AS name, CAST(CHECK_CLAUSE AS CHAR) AS check_clause, CAST(1 AS SIGNED) AS enforced
 FROM information_schema.CHECK_CONSTRAINTS WHERE CONSTRAINT_SCHEMA = ? AND TABLE_NAME IN (` + list + `)
 ORDER BY CAST(TABLE_NAME AS BINARY), CAST(CONSTRAINT_NAME AS BINARY)`
	}
	return section{name: "checks", group: groupRelation, owner: []string{"table_name"}, params: []param{pDatabase, pRelations}, sql: text}
}

const triggersSelect = `SELECT CAST(TRIGGER_SCHEMA AS CHAR) AS schema_name, CAST(TRIGGER_NAME AS CHAR) AS name,
 CAST(EVENT_OBJECT_SCHEMA AS CHAR) AS table_schema, CAST(EVENT_OBJECT_TABLE AS CHAR) AS table_name,
 CAST(ACTION_TIMING AS CHAR) AS timing, CAST(EVENT_MANIPULATION AS CHAR) AS event, CAST(ACTION_ORDER AS SIGNED) AS action_order,
 CAST(CREATED AS CHAR) AS created, CAST(DEFINER AS CHAR) AS definer, CAST(SQL_MODE AS CHAR) AS sql_mode
 FROM information_schema.TRIGGERS`

func triggerSection(list string) section {
	return section{name: "trigger", group: groupTrigger, owner: []string{"name"}, params: []param{pDatabase, pTriggers},
		sql: triggersSelect + ` WHERE TRIGGER_SCHEMA = ? AND TRIGGER_NAME IN (` + list + `) ORDER BY CAST(TRIGGER_NAME AS BINARY)`}
}

func routineSection(list string) section {
	return section{name: "routine", group: groupRoutine, owner: []string{"routine_type", "name"}, params: []param{pDatabase, pRoutines},
		sql: `SELECT CAST(ROUTINE_SCHEMA AS CHAR) AS schema_name, CAST(ROUTINE_NAME AS CHAR) AS name,
 CAST(ROUTINE_TYPE AS CHAR) AS routine_type, CAST(DTD_IDENTIFIER AS CHAR) AS returns, CAST(IS_DETERMINISTIC AS CHAR) AS is_deterministic,
 CAST(SQL_DATA_ACCESS AS CHAR) AS sql_data_access, CAST(SECURITY_TYPE AS CHAR) AS security_type, CAST(DEFINER AS CHAR) AS definer,
 CAST(CREATED AS CHAR) AS created, CAST(LAST_ALTERED AS CHAR) AS last_altered, CAST(ROUTINE_COMMENT AS CHAR) AS routine_comment,
 CAST(SQL_MODE AS CHAR) AS sql_mode
 FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ? AND ROUTINE_NAME IN (` + list + `)
 ORDER BY CAST(ROUTINE_TYPE AS BINARY), CAST(ROUTINE_NAME AS BINARY)`}
}

// constraintSection is a constraint's own row, with what a foreign key
// refers to and a check's clause.
func constraintSection(mariaDB bool, list string) section {
	checkJoin := "cc.CONSTRAINT_SCHEMA = tc.CONSTRAINT_SCHEMA AND cc.CONSTRAINT_NAME = tc.CONSTRAINT_NAME"
	enforced := "CAST(tc.ENFORCED = 'YES' AS SIGNED)"
	if mariaDB {
		checkJoin += " AND cc.TABLE_NAME = tc.TABLE_NAME"
		enforced = "CAST(1 AS SIGNED)"
	}
	return section{name: "constraint", group: groupConstraint, owner: []string{"table_name", "constraint_type", "name"},
		params: []param{pDatabase, pConstraints},
		sql: `SELECT CAST(tc.TABLE_SCHEMA AS CHAR) AS schema_name, CAST(tc.TABLE_NAME AS CHAR) AS table_name,
 CAST(tc.CONSTRAINT_NAME AS CHAR) AS name, CAST(tc.CONSTRAINT_TYPE AS CHAR) AS constraint_type, ` + enforced + ` AS enforced,
 CAST(rc.UNIQUE_CONSTRAINT_SCHEMA AS CHAR) AS referenced_schema, CAST(rc.REFERENCED_TABLE_NAME AS CHAR) AS referenced_table,
 CAST(rc.DELETE_RULE AS CHAR) AS on_delete, CAST(rc.UPDATE_RULE AS CHAR) AS on_update,
 CAST(cc.CHECK_CLAUSE AS CHAR) AS check_clause
 FROM information_schema.TABLE_CONSTRAINTS tc
 LEFT JOIN information_schema.REFERENTIAL_CONSTRAINTS rc ON tc.CONSTRAINT_TYPE = 'FOREIGN KEY'
  AND rc.CONSTRAINT_SCHEMA = tc.CONSTRAINT_SCHEMA AND rc.CONSTRAINT_NAME = tc.CONSTRAINT_NAME AND rc.TABLE_NAME = tc.TABLE_NAME
 LEFT JOIN information_schema.CHECK_CONSTRAINTS cc ON tc.CONSTRAINT_TYPE = 'CHECK' AND ` + checkJoin + `
 WHERE tc.TABLE_SCHEMA = ? AND tc.CONSTRAINT_NAME IN (` + list + `)
 ORDER BY CAST(tc.TABLE_NAME AS BINARY), CAST(tc.CONSTRAINT_TYPE AS BINARY), CAST(tc.CONSTRAINT_NAME AS BINARY)`}
}

// identitySections are the objects' own rows, read before their definitions
// (Sources): they name the object as the server has it.
func identitySections(facts *serverFacts, size int) []section {
	list := placeholders(size)
	return []section{relationSection(facts.mariaDB, list), routineSection(list), triggerSection(list), constraintSection(facts.mariaDB, list)}
}

// ---------------------------------------------------------------- other reads

// secondSourceSections list every column of every table and view, for
// Verify. It is the same catalog as the names read, at another time: MySQL
// has no second catalog that a login can read (doc.go).
func secondSourceSections(*serverFacts) []section {
	return []section{{name: "columns", params: []param{pDatabase}, sql: `SELECT CAST(c.TABLE_SCHEMA AS CHAR) AS schema_name,
 CAST(c.TABLE_NAME AS CHAR) AS table_name, CAST(c.COLUMN_NAME AS CHAR) AS name, CAST(c.ORDINAL_POSITION AS SIGNED) AS ordinal,
 CAST(c.COLUMN_TYPE AS CHAR) AS column_type, CAST(t.TABLE_TYPE AS CHAR) AS table_type
 FROM information_schema.COLUMNS c
 JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = c.TABLE_SCHEMA AND t.TABLE_NAME = c.TABLE_NAME
 WHERE c.TABLE_SCHEMA = ? ORDER BY CAST(c.TABLE_NAME AS BINARY), c.ORDINAL_POSITION`}}
}

// resolveSections find a name as the server compares names: a table or
// view first, then a routine.
func resolveSections(*serverFacts) []section {
	return []section{
		{name: "relations", params: []param{pDatabase, pRelations}, sql: `SELECT CAST(TABLE_SCHEMA AS CHAR) AS schema_name,
 CAST(TABLE_NAME AS CHAR) AS name, CAST(TABLE_TYPE AS CHAR) AS table_type, CAST(CREATE_TIME AS CHAR) AS create_time
 FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`},
		{name: "routines", params: []param{pDatabase, pRoutines}, sql: `SELECT CAST(ROUTINE_SCHEMA AS CHAR) AS schema_name,
 CAST(ROUTINE_NAME AS CHAR) AS name, CAST(ROUTINE_TYPE AS CHAR) AS routine_type, CAST(CREATED AS CHAR) AS created,
 CAST(LAST_ALTERED AS CHAR) AS last_altered
 FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ? AND ROUTINE_NAME = ?
 ORDER BY CAST(ROUTINE_TYPE AS BINARY)`},
	}
}

// quoteName writes an identifier in backticks, as SHOW CREATE wants it.
func quoteName(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}
