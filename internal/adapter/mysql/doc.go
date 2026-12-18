// Package mysql reads the structure of MySQL and MariaDB servers and runs the
// user's SQL on them, through github.com/go-sql-driver/mysql. Measured on
// MySQL 8.4.13 (mysql:8.4) and MariaDB 11.8.10 (mariadb:11); it relies on
// information_schema columns present from MySQL 8.0.16 and MariaDB 10.6.
//
// # Databases and schemas
//
// A MySQL database is what other engines call a schema; there is no level
// above it inside a server. So each database is a model database, Names
// returns no model.Schema, and every object's Schema is "". The database's
// name is the Namespace of every key, so the same table name in two
// databases gives two keys that never meet. Every catalog row carries its
// own schema name and is checked against the database asked for; a row of
// another database fails the read with ErrInvalidRead.
//
// # Evidence
//
// MySQL records no creation time and no identity for a database. CreateDate
// is "not recorded by MySQL" and State is ONLINE. GUID is
// "<identity>/<database>", where the identity is @@server_uuid on MySQL
// (written at the server's first start, kept across restarts, new for a
// copied data directory only if auto.cnf is not copied too) and
// "mariadb:<hostname>:<port>:<datadir>" on MariaDB, which has no server
// UUID. The MariaDB identity is weak: a server rebuilt with the same name,
// port and directory has the same one, and a database dropped and created
// again under the same name keeps its GUID on both engines. It tells servers
// apart; it does not tell incarnations apart.
//
// Coverage is full only when SHOW GRANTS proves global rights to read every
// kind of object (ALL, or SELECT with SHOW VIEW, TRIGGER and EVENT, and on
// MySQL SHOW_ROUTINE). A line the parser does not understand, or a partial
// revoke, leaves it unproven (grants.go).
//
// # Consistency
//
// Measured: inside START TRANSACTION WITH CONSISTENT SNAPSHOT, READ ONLY,
// MySQL 8.4.13's information_schema did not see DDL committed by another
// session after the transaction started (columns, indexes, tables created
// and dropped), but SHOW CREATE did see it. MariaDB 11.8.10's
// information_schema saw the changes at once: the snapshot does not hold
// for its catalog. So:
//
//   - On MySQL, Names, Detail and SecondSource read once, inside that
//     transaction. TestLiveConsistency changes the database in the middle of
//     a read and checks that the read sees none of it.
//   - On MariaDB they read twice in one batch and compare; when the passes
//     differ the read gives no data and says what differed, as on SQL Server.
//     The same test shows the passes differ there.
//   - Source reads SHOW CREATE twice on both engines and compares.
//
// These readings hold for the versions measured; an engine version that
// changes them changes what this adapter can promise, so the live test runs
// against each image.
//
// # Keys
//
// A key is class and name: ID and Name are the object's name, Namespace is
// the database. Triggers, constraints, columns and indexes carry their
// table's name in Parent. A constraint also carries its type in Signature,
// since MySQL lets a unique key and a foreign key share a name, and MariaDB
// a check and a unique key. Routines and triggers carry their CREATED time;
// tables and views do not, because CREATE_TIME moves with every ALTER (it
// is their ModifiedHint instead), and MariaDB records none for views.
// Events and MariaDB sequences and packages are counted in NotRead.
//
// # What is not shown
//
// AUTO_INCREMENT columns are identity columns, but MySQL does not give the
// seed and step per column, so Identity has neither and its Numbering says
// where the values come from. A column prefix in an index (name(10)) is a
// column part with its PrefixLength; a functional part is its expression in
// parentheses.
// A foreign key into another database ends EndOutsideScope with that
// database as its Database; one whose target table does not exist (it was
// dropped with foreign_key_checks off) ends EndMissing, on the positive
// evidence that information_schema names no unique constraint for it.
// Foreign keys are never Trusted: MySQL does not record whether the rows were
// checked. Partitioning, view check options, invisible indexes, on-update
// columns and comments are NotShown lines or Properties.
//
// # Connections and TLS
//
// One small pool of catalog sessions serves every database of a profile and
// is closed after ten idle minutes. Each query tab has its own connection.
// TLS follows the profile's policy as the SQL Server adapter does: verify,
// pin on first use, or trust unverified. The certificate is checked during
// the TLS handshake, which comes before the login packet, so a wrong
// certificate stops the login before the user name or the password's answer
// is sent. A server that does not offer TLS is refused under verify and pin
// and allowed only under trust-unverified, where the TLS state says the
// connection is not encrypted. Cleartext and old-password authentication and
// LOAD DATA LOCAL INFILE are never allowed.
//
// # Query tabs
//
// The text is cut into statements here (split.go), honouring DELIMITER as
// the mysql client does, so that every statement's row count, results,
// warnings and error arrive in order and an error stops the rest. Values are
// the server's own text: the driver's raw bytes are read through reflection
// (driver_state.go), since the driver turns floats into Go numbers; a change
// in the driver makes the run fail rather than show other text. Stopping
// sends KILL QUERY from a catalog session. Careful tabs set the session's
// transactions read-only and short lock waits. Parameters are user
// variables: @Name in the text.
//
// # Files
//
//   - adapter.go: Options, New, Open, the profile checks.
//   - transport.go, tls.go: dialling, the TLS policy and the login's evidence.
//   - session.go: the driver's configuration, the catalog pool, server facts.
//   - errors.go: error numbers to model error kinds, without server text.
//   - statements.go: the catalog SQL.
//   - read.go: one read: batch, passes, stamp and comparison.
//   - grants.go: SHOW GRANTS, coverage and rights.
//   - keys.go, objects.go, fields.go: keys, object reads, row access.
//   - decode_names.go, decode_detail.go: catalog rows to model types.
//   - sources.go: SHOW CREATE.
//   - methods.go: Server, Probe, Names, SecondSource, Resolve.
//   - query.go, query_run.go, query_values.go, split.go: query tabs.
//   - driver_state.go: what is read from the driver's unexported state.
//   - hook.go: points where tests can act.
package mysql
