// Package mssql is the SQL Server adapter: it implements model.Adapter and
// model.Conn with github.com/microsoft/go-mssqldb.
//
// For the structure it sends only the fixed catalog statements in
// statements*.go, keeps one session open per database, logged in to that
// database, and reports what the server returned with the evidence of how it
// was read. It never decides whether a result may be published; the core does.
//
// The statements are written for SQL Server 2012 and later. A catalog column
// or view that came with a later version is read only on a server that has
// it (capabilitySQL), and no statement uses a function newer than 2012, so
// the same read works on every version from there on and at every
// compatibility level. It is tested against SQL Server 2019 and 2022, and
// with TROTH_COMPAT=100 in databases at that compatibility level: there a
// statement that the server knows, such as STRING_AGG with WITHIN GROUP, is a
// syntax error (102, "Incorrect syntax near '('").
//
// A query tab has a session of its own (query.go), which is never used for the
// catalog. There the user's text is sent as it is. Whether it may be sent is
// decided before, by package query.
//
// A read (design §5.1) is one batch: a stamp that says which database answers,
// the content sections, and the same sections again in the same order. The two
// passes are compared field by field as typed values; when they differ, the
// read returns no data and evidence with PassesMatched=false. Nothing is
// retried. Failures are named only from positive evidence (§2 R2): an engine
// error number, our own certificate check, or what the socket did.
//
// Files, in reading order:
//
//	adapter.go        Options, New, Open, profile checks, the conn type
//	methods.go        the model.Conn methods: Server, Probe, Names, Detail,
//	                  Source, SecondSource, Resolve
//	statements.go     the SQL the adapter sends, and how batches are built
//	statements_detail.go  the SQL of one object's detail
//	batch.go          running a double-pass read, reading a batch to its end,
//	                  and comparing the passes
//	fields.go         reading result columns by name
//	decode_names.go   names, schemas, foreign keys and the "not read" list
//	decode_detail.go  an object's detail, with its NotShown sentences
//	decode_source.go  an object's source, and the second source
//	query.go          the session of a query tab: running a text, cancelling,
//	                  transactions, and where the session stands afterwards
//	query_values.go   the server's values as text
//	statements_query.go  the fixed statements for such a session
//	session.go        the kept sessions, driver settings, and a call's deadline
//	transport.go      the connector and dialer that own the socket, and the
//	                  evidence they record during a login
//	tls.go            the TLS policies
//	errors.go         mapping failures to model.ErrorKind
//	hook.go           the hooks that only this package's tests can set
//
// An object's detail shows what model.ObjectDetail has fields for. Every
// other setting the read finds becomes one sentence in NotShown
// (decode_detail.go), and takes part in the pass comparison like the rest.
//
// What was learned about a server stays with the session that learned it
// (watchedSocket in transport.go): the same address can lead to another
// server later.
//
// Tests: unit_*_test.go run without Docker. live_*_test.go run only with
// TROTH_LIVE=1 and are named after the design's test rows (C1 to C20, F1 to
// F11, X4) or after what they prove; live_main_test.go and
// live_pause_test.go hold their helpers.
package mssql
