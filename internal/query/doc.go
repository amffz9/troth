// Package query runs the user's own SQL: query tabs, their sessions, what may
// be sent where, results, cancelling and transactions. It is used by the core
// with real connections and by the demo with made-up ones, so both follow the
// same rules.
//
// It knows connections only through Host. Files, in reading order:
//
//	engine.go       the tabs, and the calls of api.Queries
//	dialect*.go     what differs by engine: names, values, counting rows, transactions
//	right.go        whether a tab may run at all: environment, login, permission
//	refuse.go       what in a text is refused; every run passes it
//	refuse_files.go SQLite files that another connection keeps read-only
//	params.go       placeholders, their values, and the text that is sent
//	run.go          one run, from the text to its end
//	receive.go      taking in the server's answer
//	transaction.go  transactions, and what becomes of them
//	unasked*.go     what a text does to the transaction, by engine
//	view.go         what the window sees
//	complete.go     suggestions while typing
//	source*.go      which table a result shows the rows of, if that is proven
//	rows.go         what can be done with a row: follow its keys, change it
//	edit.go         a change of a row, written out
//	edit_apply.go   sending it, and keeping it only if it changed one row
//	export.go       a result as CSV, TSV, JSON or INSERT statements
//	exportfile.go   writing that to the file the user chose
//	plans.go        plans of structure changes: kept once, run once, and how they ended
//	changeview.go   what the window sees of them, for the core and the demo
//	structure.go    what a text that ran changed of structure, and when the host is told
//
// Locks: Engine.mu guards every tab. It is never held while calling Host or a
// session, so the host may hold its own lock when it calls the engine.
package query
