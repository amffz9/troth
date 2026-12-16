// Package fake is a scriptable catalog adapter for tests and for building the
// window without a server. It behaves like the SQL Server adapter's contract:
// every read is header, content, content again, trailer, and the two passes
// are compared. A read can be paused or interfered with at named points:
//
//	names:after-header, names:between-passes, names:before-trailer
//	detail:..., source:..., second:... (the same three),
//	probe:before, server:before, open:before
//
// A point can be narrowed to one database with "@Name", for example
// "detail:between-passes@Billing". Every change made through the Server's
// methods is recorded, so a test can ask whether an object was in a given
// database and schema at some moment of an interval.
//
// Reading order: server.go (a server, its databases and its faults),
// database.go and objects.go (what a test can change), pause.go (the named
// points), conn.go (the adapter contract), clock.go.
package fake
