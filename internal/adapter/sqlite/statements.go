package sqlite

// The fixed catalog statements. They read sqlite_schema and the pragma
// table-valued functions, always of the schema main, so a temporary table of
// the same name can never answer instead. The pragma functions that take an
// object name are run once per object with the name bound as ?1: a view over
// a table that is gone, or a virtual table whose module this build lacks,
// then fails alone instead of failing the read (schema.go).

const schemaVersionSQL = `PRAGMA schema_version`

const versionSQL = `SELECT sqlite_version() AS version`

// objectsSQL lists every table, view, index and trigger with its CREATE text.
// An index made for a constraint has no text (sql is NULL).
const objectsSQL = `SELECT type, name, tbl_name, sql FROM main.sqlite_schema
WHERE type IN ('table', 'view', 'index', 'trigger')
ORDER BY rowid`

// tableListSQL says what kind each table is: an ordinary, virtual or shadow
// table, WITHOUT ROWID, STRICT. sqlite_schema itself is listed there too and
// is left out.
const tableListSQL = `SELECT name, type, wr, strict FROM pragma_table_list
WHERE schema = 'main' AND name <> 'sqlite_schema'`

// modulesSQL lists the virtual table modules this build of SQLite has.
const modulesSQL = `SELECT name FROM pragma_module_list`

// columnsSQL: hidden is 1 for a hidden column of a virtual table, 2 for a
// generated VIRTUAL column and 3 for a generated STORED one.
const columnsSQL = `SELECT cid, name, type, "notnull" AS not_null, dflt_value, pk, hidden
FROM pragma_table_xinfo(?1, 'main') ORDER BY cid`

// indexListSQL: origin is c for CREATE INDEX, u for a UNIQUE constraint, pk
// for a PRIMARY KEY.
const indexListSQL = `SELECT seq, name, "unique" AS is_unique, origin, partial
FROM pragma_index_list(?1, 'main') ORDER BY seq`

// indexPartsSQL: cid is -2 for an expression and -1 for the rowid; key is 0
// for the columns SQLite appends to find the row.
const indexPartsSQL = `SELECT seqno, cid, name, "desc" AS descending, coll, "key" AS is_key
FROM pragma_index_xinfo(?1, 'main') ORDER BY seqno`

// foreignKeysSQL: "to" is NULL when the foreign key names no columns, which
// means the referenced table's primary key.
const foreignKeysSQL = `SELECT id, seq, "table" AS to_table, "from" AS from_column, "to" AS to_column,
  on_update, on_delete, "match" AS match_clause
FROM pragma_foreign_key_list(?1, 'main') ORDER BY id, seq`

// resolveSQL finds a name as SQLite does: without regard to the case of ASCII
// letters (NOCASE), among the objects that have a name of their own.
const resolveSQL = `SELECT type, name, tbl_name FROM main.sqlite_schema
WHERE name = ?1 COLLATE NOCASE AND type IN ('table', 'view', 'trigger', 'index')`

// secondSourceSQL is prepared, never run, for each table and view
// (decode_source.go): SQLite's statement compiler names the columns and their
// declared types, independently of the pragmas.
const secondSourceSQL = `SELECT * FROM main.%s`
