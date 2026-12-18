// Package sqlite reads the structure of a SQLite database file and runs the
// user's SQL on it, through modernc.org/sqlite, which is SQLite compiled to
// Go: no cgo, so the program builds for every target with CGO_ENABLED=0.
//
// # What a connection is
//
// A profile names one file by its full path. The connection's server is that
// file and its one database is named after the file's base name; ServerName
// is the full, cleaned path. Nothing is ever created: a missing file is
// unreachable, and the file is opened with mode=ro for reads and mode=rw for
// a writable query tab, neither of which creates one. A file that is not a
// SQLite database, or is encrypted, fails with ErrEngineSilent ("the file is
// not a SQLite database, or it is encrypted"): there is something there, but
// no database answers. A damaged database fails with ErrNotReady, as a suspect
// database does on SQL Server. Profile Host, Port, User, TLS and the password
// are not used.
//
// Files that a query tab ATTACHes are not part of the catalog. They exist only
// in that tab's session, as temporary tables do.
//
// # Evidence
//
// SQLite keeps no identity of a database inside the file. The evidence is the
// file's identity in the file system: on Windows the volume serial number and
// the file index, elsewhere the device and inode numbers (platform.FileIdentity), as
// text in CreateDate; GUID is nil and State is ONLINE. So a file changed in
// place, by SQLite or by anything else, is the same database, and a file
// replaced by a copy (a restore, a download, a rename over it) is another
// database, as a database restored over another is on SQL Server. Where the
// system gives no identity, the time the connection first saw the file stands
// in, which tells nothing across restarts.
//
// # How a read is consistent
//
// Every catalog read opens its own read-only connection, so no handle is held
// on the file between reads (on Windows an open handle stops the file being
// replaced or deleted). It then runs, in one transaction (read.go):
//
//	BEGIN; PRAGMA schema_version; ...the reads...; PRAGMA schema_version; ROLLBACK
//
// The first read takes SQLite's shared lock, which a writer cannot pass to
// commit in rollback-journal mode, and which in WAL mode fixes the snapshot
// the transaction sees. So every statement of the read sees one state of the
// file, and PassesMatched is always true. schema_version is read again at the
// end to prove it: if it differs, the read fails rather than return a mix.
// The file's identity is taken before and after; if the file was replaced in
// between, the read fails.
//
// A read waits for a lock at most Options.LockTimeout (busy_timeout) and then
// fails with ErrLockTimeout. Whether a writer makes a reader wait depends on
// the journal mode: in rollback mode only a writer that commits, or holds
// BEGIN EXCLUSIVE, does; in WAL mode a writer never does, unless it sets
// locking_mode=EXCLUSIVE.
//
// # What is read
//
// Objects come from sqlite_schema; columns, indexes and foreign keys from the
// pragma table-valued functions (pragma_table_xinfo, pragma_index_list,
// pragma_index_xinfo, pragma_foreign_key_list). What only the CREATE text
// holds (CHECK constraints, the expression of a generated column, collations
// of columns, AUTOINCREMENT, a trigger's timing and events, the expression
// parts and filter of an index) is read from it with a small tokenizer
// (tokens.go, createtext.go). Whenever the text does not match what the
// pragmas say, the fact is left out and a NotShown sentence says so.
//
// There is no schema level: Names returns no schemas and every object's
// Schema is "". Names are compared as SQLite compares them: without regard to
// the case of ASCII letters. Keys are the object's class and name: an object
// renamed is another object. Foreign keys have no names in SQLite; each is
// keyed by its columns and target, as ("a") REFERENCES "t" ("x"), so that it
// keeps its key when others are added. They are never shown as trusted:
// SQLite does not check existing rows when a key is declared, and checks new
// ones only on connections that turn foreign_keys on.
//
// Source is the sql column of sqlite_schema exactly as stored. An index that
// SQLite made for a PRIMARY KEY or UNIQUE constraint has none.
//
// SecondSource, for Verify, is SQLite's statement compiler: each table and
// view is named in a SELECT that is prepared, never run (decode_source.go).
//
// # Query tabs
//
// Each query tab has a connection of its own (query.go); see query_handle.go
// for why it runs statements through SQLite's C interface and how it reaches
// it. A careful tab, used for a database marked read-only, opens the file
// read-only with PRAGMA query_only on and refuses ATTACH.
//
// File contents are never logged: errors carry SQLite's message, which may
// quote a value, and are returned to the caller only.
package sqlite
