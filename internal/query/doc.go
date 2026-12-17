// Package query runs the user's own SQL: query tabs, their sessions, what may
// be sent where, results, cancelling and transactions. It is used by the core
// with real connections and by the demo with made-up ones, so both follow the
// same rules.
//
// It knows connections only through Host. Files, in reading order:
//
//	engine.go       the tabs, and the calls of api.Queries
//	right.go        whether a tab may run at all: environment, login, permission
//	refuse.go       what in a text is refused; every run passes it
//	run.go          one run, from the text to its end
//	receive.go      taking in the server's answer
//	transaction.go  transactions, and what becomes of them
//	view.go         what the window sees
//	complete.go     suggestions while typing
//
// Locks: Engine.mu guards every tab. It is never held while calling Host or a
// session, so the host may hold its own lock when it calls the engine.
package query
