// Package postgres is the PostgreSQL adapter: it implements model.Adapter,
// model.Conn and model.QuerySession with github.com/jackc/pgx/v5/pgconn, the
// wire-protocol layer of pgx.
//
// For the structure it sends only the fixed catalog statements in
// statements*.go, keeps one session per database, logged in to that database
// (a PostgreSQL session cannot change its database), and reports what the
// server returned with the evidence of how it was read. It never decides
// whether a result may be published; the core does.
//
// A query tab has a session of its own (query.go), which is never used for the
// catalog. There the user's text is sent as it is, in one simple-protocol
// message. Whether it may be sent is decided before, by package query.
//
// A read (design §5.1) is one message: a REPEATABLE READ, READ ONLY
// transaction with a lock timeout and a statement timeout, a stamp that says
// which database answers, the content sections, and COMMIT. PostgreSQL keeps
// its catalog under MVCC like any table, so every section sees one snapshot
// and the read is consistent without being read twice; the evidence reports
// PassesMatched=true. The few catalog functions that read the newest state
// instead of the snapshot are listed in read.go, and a row they could no longer
// write is reported as a mismatch. Nothing is retried. Failures are named only
// from positive evidence (§2 R2): a SQLSTATE, our own certificate check, or
// what the socket did.
//
// Files, in reading order:
//
//	adapter.go        Options, New, Open, profile checks, the conn type
//	methods.go        Server, Probe, Names, SecondSource, Resolve
//	objects.go        Detail, Details, Source, Sources: reading many objects at once
//	read.go           running a read in one transaction, the stamp, and which
//	                  catalog functions do not follow the snapshot
//	statements.go     the SQL of the server, names and second-source reads
//	statements_detail.go  the SQL of objects' detail and source
//	fields.go         reading result columns by name
//	decode_names.go   names, schemas, foreign keys, outlines and the "not read" list
//	decode_detail.go  an object's detail, with its Properties and NotShown sentences
//	decode_source.go  an object's source, and the second source
//	query.go          the session of a query tab: running a text, cancelling,
//	                  transactions, and where the session stands afterwards
//	query_values.go   column types of the server's answer
//	query_lines.go    the line of the batch an error belongs to
//	statements_query.go  the fixed statements for such a session
//	session.go        the kept catalog sessions and a call's deadline
//	transport.go      the driver settings and the dialer that owns the socket,
//	                  and the evidence they record during a login
//	tls.go            the TLS policies
//	errors.go         mapping failures to model.ErrorKind
//	hook.go           the hooks that only this package's tests can set
//
// An object's detail shows what model.ObjectDetail has fields for. Every
// other setting the read finds becomes a Property or one sentence in NotShown
// (decode_detail.go).
//
// What was learned about a server stays with the session that learned it
// (linkEvidence in transport.go): the same address can lead to another
// server later.
//
// Tests: unit_*_test.go run without Docker. live_*_test.go run only with
// TROTH_LIVE=1 against throwaway postgres:17 and postgres:13 containers
// (testkit.StartPostgres); live_main_test.go holds their helpers.
package postgres
