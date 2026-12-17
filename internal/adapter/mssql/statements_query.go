package mssql

// The statements that the program itself sends on a query session, between the
// user's batches. They depend on no setting that the user can change there.

// carefulSQL makes a session on live give way to others: an error after ten
// seconds instead of an endless wait for a lock.
const carefulSQL = `SET LOCK_TIMEOUT 10000;
SET DEADLOCK_PRIORITY LOW;`

// placeSQL reads the transactions before the stamp. The first SELECT has no
// FROM, so it opens no transaction itself, also with IMPLICIT_TRANSACTIONS on.
// Option 16384 is XACT_ABORT, with which a cancel undoes the transaction too.
const placeSQL = `SELECT @@TRANCOUNT AS open_transactions, CAST(XACT_STATE() AS int) AS state,
  CAST(CASE WHEN @@OPTIONS & 16384 <> 0 THEN 1 ELSE 0 END AS bit) AS cancel_rolls_back;
` + stampSQL + `;`

// rightsSQL lists what the login may do here besides reading. VIEW ... rights
// show definitions and state. EXECUTE counts as a right to change, because a
// procedure runs with its owner's rights; of functions it does not, because a
// function cannot change data. UPDATE on a sequence (SO) moves it on, RECEIVE on
// a queue (SQ) takes messages out.
//
// Objects and schemas are asked one by one, because a grant on a single table
// does not appear among the rights on the database. Schemas from 16384 on belong
// to the fixed roles: a member of db_datareader owns the schema of that name,
// which gives no right to make anything in it.
const rightsSQL = `SELECT N'on the server: ' + p.permission_name COLLATE DATABASE_DEFAULT AS what
FROM sys.fn_my_permissions(NULL, 'SERVER') AS p
WHERE p.permission_name NOT LIKE 'VIEW %' AND p.permission_name NOT IN ('CONNECT SQL', 'CONNECT ANY DATABASE', 'SELECT ALL USER SECURABLES')
UNION ALL
SELECT N'on the database: ' + p.permission_name COLLATE DATABASE_DEFAULT
FROM sys.fn_my_permissions(NULL, 'DATABASE') AS p
WHERE p.permission_name NOT LIKE 'VIEW %' AND p.permission_name NOT IN ('CONNECT', 'SELECT', 'SHOWPLAN', 'REFERENCES', 'UNMASK')
UNION ALL
SELECT N'on single objects: INSERT, UPDATE, DELETE, ALTER or EXECUTE'
WHERE EXISTS (
  SELECT 1
  FROM sys.objects AS o
  JOIN sys.schemas AS s ON s.schema_id = o.schema_id
  CROSS APPLY (SELECT QUOTENAME(s.name) + N'.' + QUOTENAME(o.name) AS name) AS q
  WHERE o.is_ms_shipped = 0 AND (
    (o.type IN ('U', 'V') AND (HAS_PERMS_BY_NAME(q.name, 'OBJECT', 'INSERT') = 1 OR HAS_PERMS_BY_NAME(q.name, 'OBJECT', 'UPDATE') = 1 OR HAS_PERMS_BY_NAME(q.name, 'OBJECT', 'DELETE') = 1))
    OR (o.type IN ('P', 'PC', 'X') AND HAS_PERMS_BY_NAME(q.name, 'OBJECT', 'EXECUTE') = 1)
    OR (o.type = 'SO' AND HAS_PERMS_BY_NAME(q.name, 'OBJECT', 'UPDATE') = 1)
    OR (o.type = 'SQ' AND HAS_PERMS_BY_NAME(q.name, 'OBJECT', 'RECEIVE') = 1)
    OR HAS_PERMS_BY_NAME(q.name, 'OBJECT', 'ALTER') = 1))
UNION ALL
SELECT N'on single columns: UPDATE'
WHERE EXISTS (
  SELECT 1
  FROM sys.database_permissions AS p
  WHERE p.class = 1 AND p.minor_id > 0 AND p.permission_name = 'UPDATE' AND p.state IN ('G', 'W')
    AND (p.grantee_principal_id = DATABASE_PRINCIPAL_ID() OR IS_MEMBER(USER_NAME(p.grantee_principal_id)) = 1))
UNION ALL
SELECT N'on single schemas: INSERT, UPDATE, DELETE or ALTER'
WHERE EXISTS (
  SELECT 1
  FROM sys.schemas AS s
  CROSS APPLY (SELECT QUOTENAME(s.name) AS name) AS q
  WHERE s.schema_id < 16384 AND (
    HAS_PERMS_BY_NAME(q.name, 'SCHEMA', 'INSERT') = 1 OR HAS_PERMS_BY_NAME(q.name, 'SCHEMA', 'UPDATE') = 1
    OR HAS_PERMS_BY_NAME(q.name, 'SCHEMA', 'DELETE') = 1 OR HAS_PERMS_BY_NAME(q.name, 'SCHEMA', 'ALTER') = 1));`
