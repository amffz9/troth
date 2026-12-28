package postgres

// The statements that the program itself sends on a query session, between
// the user's batches. They name everything with its schema and compare with
// pg_catalog's operators, so that nothing the user sets in the session (the
// search path, their own functions or operators) changes what they mean. They
// are plain SELECTs that cannot fail on a sound session, because a failed
// statement would spoil the user's open transaction.

// carefulSQL makes a session on live give way to others: a write must be
// asked for (default_transaction_read_only, which the user can switch off
// for a transaction with BEGIN READ WRITE, or for the session), a lock is
// waited for ten seconds at most, and a transaction left open is ended by the
// server after five idle minutes, so that its locks do not stay. PostgreSQL
// has no deadlock priority: which of two sessions loses a deadlock is not
// chosen by the sessions.
const carefulSQL = `SET default_transaction_read_only = on;
SET lock_timeout = '10s';
SET idle_in_transaction_session_timeout = '5min';`

// placeSQL is the stamp of a query session (stampSQL) without the
// system identifier, which is read once when the session opens: the right to
// read it may be gone after a SET ROLE, and the session cannot reach another
// cluster.
const placeSQL = `SELECT d.datname::text AS database_name, d.oid::text AS database_oid, NULL::text AS system_identifier,
       d.datallowconn AS allows_connections, current_user::text AS principal, pg_catalog.pg_backend_pid()::int8 AS session_id,
       pg_catalog.to_json(pg_catalog.current_schemas(true))::text AS search_path
FROM pg_catalog.pg_database AS d
WHERE d.datname OPERATOR(pg_catalog.=) pg_catalog.current_database()`

// rightsSQL lists what the current role may change here, as (what, count,
// example) rows; query.go puts them into words. It is empty when the server
// refuses every change: a standby. A read-only transaction does not count:
// the careful session's default_transaction_read_only is Troth's own setting,
// which the role could switch off, so it says nothing of what the role may
// do (model.QuerySession.Rights). Rights
// that come from membership in another role are included (has_*_privilege
// and pg_has_role look through memberships).
const rightsSQL = `WITH writable AS (
  SELECT NOT pg_catalog.pg_is_in_recovery() AS yes
), me AS (
  SELECT r.rolsuper, r.rolcreatedb, r.rolcreaterole FROM pg_catalog.pg_roles AS r WHERE r.rolname OPERATOR(pg_catalog.=) current_user
), relations AS (
  SELECT c.oid, c.relkind, pg_catalog.quote_ident(n.nspname::text) OPERATOR(pg_catalog.||) '.' OPERATOR(pg_catalog.||) pg_catalog.quote_ident(c.relname::text) AS name, c.relowner
  FROM pg_catalog.pg_class AS c JOIN pg_catalog.pg_namespace AS n ON n.oid OPERATOR(pg_catalog.=) c.relnamespace
  WHERE c.relkind OPERATOR(pg_catalog.=) ANY ('{r,p,f,v,m,S}'::"char"[])
    AND n.nspname OPERATOR(pg_catalog.<>) ALL ('{pg_catalog,information_schema,pg_toast}'::name[])
    AND n.nspname::text OPERATOR(pg_catalog.!~) '^pg_(toast_)?temp_'
), rights AS (
  SELECT 1 AS sort, 'superuser' AS what, 1::int8 AS n, '' AS example FROM me WHERE me.rolsuper
  UNION ALL SELECT 2, 'create databases', 1, '' FROM me WHERE me.rolcreatedb AND NOT me.rolsuper
  UNION ALL SELECT 3, 'create roles', 1, '' FROM me WHERE me.rolcreaterole AND NOT me.rolsuper
  UNION ALL SELECT 4, 'own the database', 1, pg_catalog.current_database()::text FROM pg_catalog.pg_database AS d
    WHERE d.datname OPERATOR(pg_catalog.=) pg_catalog.current_database() AND pg_catalog.pg_has_role(d.datdba, 'USAGE')
  UNION ALL SELECT 5, 'create schemas', 1, '' WHERE pg_catalog.has_database_privilege(pg_catalog.current_database(), 'CREATE')
  UNION ALL SELECT 6, 'create objects in schemas', pg_catalog.count(*), pg_catalog.min(pg_catalog.quote_ident(n.nspname::text))
    FROM pg_catalog.pg_namespace AS n
    WHERE n.nspname OPERATOR(pg_catalog.<>) ALL ('{pg_catalog,information_schema,pg_toast}'::name[])
      AND n.nspname::text OPERATOR(pg_catalog.!~) '^pg_(toast_)?temp_' AND pg_catalog.has_schema_privilege(n.oid, 'CREATE')
    HAVING pg_catalog.count(*) OPERATOR(pg_catalog.>) 0
  UNION ALL SELECT 7, 'own tables, views or sequences (may alter or drop them)', pg_catalog.count(*), pg_catalog.min(r.name)
    FROM relations AS r WHERE pg_catalog.pg_has_role(r.relowner, 'USAGE') HAVING pg_catalog.count(*) OPERATOR(pg_catalog.>) 0
  UNION ALL SELECT 8, 'insert into tables', pg_catalog.count(*), pg_catalog.min(r.name)
    FROM relations AS r WHERE r.relkind OPERATOR(pg_catalog.<>) 'S' AND pg_catalog.has_any_column_privilege(r.oid, 'INSERT') HAVING pg_catalog.count(*) OPERATOR(pg_catalog.>) 0
  UNION ALL SELECT 9, 'update rows in tables', pg_catalog.count(*), pg_catalog.min(r.name)
    FROM relations AS r WHERE r.relkind OPERATOR(pg_catalog.<>) 'S' AND pg_catalog.has_any_column_privilege(r.oid, 'UPDATE') HAVING pg_catalog.count(*) OPERATOR(pg_catalog.>) 0
  UNION ALL SELECT 10, 'delete rows from tables', pg_catalog.count(*), pg_catalog.min(r.name)
    FROM relations AS r WHERE r.relkind OPERATOR(pg_catalog.<>) 'S' AND pg_catalog.has_table_privilege(r.oid, 'DELETE') HAVING pg_catalog.count(*) OPERATOR(pg_catalog.>) 0
  UNION ALL SELECT 11, 'empty tables with TRUNCATE', pg_catalog.count(*), pg_catalog.min(r.name)
    FROM relations AS r WHERE r.relkind OPERATOR(pg_catalog.<>) 'S' AND pg_catalog.has_table_privilege(r.oid, 'TRUNCATE') HAVING pg_catalog.count(*) OPERATOR(pg_catalog.>) 0
  UNION ALL SELECT 12, 'advance sequences', pg_catalog.count(*), pg_catalog.min(r.name)
    FROM relations AS r WHERE CASE WHEN r.relkind OPERATOR(pg_catalog.=) 'S' THEN pg_catalog.has_sequence_privilege(r.oid, 'USAGE, UPDATE') ELSE false END HAVING pg_catalog.count(*) OPERATOR(pg_catalog.>) 0
  UNION ALL SELECT 13, 'own routines (may replace or drop them)', pg_catalog.count(*), pg_catalog.min(p.proname::text)
    FROM pg_catalog.pg_proc AS p JOIN pg_catalog.pg_namespace AS n ON n.oid OPERATOR(pg_catalog.=) p.pronamespace
    WHERE n.nspname OPERATOR(pg_catalog.<>) ALL ('{pg_catalog,information_schema}'::name[]) AND pg_catalog.pg_has_role(p.proowner, 'USAGE')
    HAVING pg_catalog.count(*) OPERATOR(pg_catalog.>) 0
  UNION ALL SELECT 14, 'run SECURITY DEFINER routines of other roles, which act with their owners'' rights', pg_catalog.count(*), pg_catalog.min(p.proname::text)
    FROM pg_catalog.pg_proc AS p JOIN pg_catalog.pg_namespace AS n ON n.oid OPERATOR(pg_catalog.=) p.pronamespace
    WHERE p.prosecdef AND n.nspname OPERATOR(pg_catalog.<>) ALL ('{pg_catalog,information_schema}'::name[])
      AND NOT pg_catalog.pg_has_role(p.proowner, 'USAGE') AND pg_catalog.has_function_privilege(p.oid, 'EXECUTE')
    HAVING pg_catalog.count(*) OPERATOR(pg_catalog.>) 0
)
SELECT rights.what, rights.n, rights.example FROM rights, writable WHERE writable.yes ORDER BY rights.sort`
