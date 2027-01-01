// Package core decides what may be shown. It owns connections, the database
// registry, what is remembered of each database, units and their publication. It has no SQL: every read
// goes through model.Conn, and every result passes the gate in gate.go before
// it can change anything the window sees.
//
// # What it guarantees
//
//   - A late, mismatched or partial read never appears as current
//     structure. Every read captures a ticket before its I/O and is judged
//     against the state at the moment it finishes (gate.go, section 5.3).
//   - A database is read only while its evidence matches what was remembered
//     when it was first seen; a different server name alone is shown as a
//     note, not as a changed identity (evidence.go, section 3.2).
//   - Content that is no longer listed or no longer visible is withheld, not
//     shown; content dropped under full visibility stays, marked dropped.
//   - Every view says why its content may be stale or incomplete, from one
//     place (completeness.go). Generated DDL lists everything it cannot
//     recreate.
//   - Search and the decisions about live databases do no I/O.
//   - No password and no error text of an unknown type is ever logged.
//
// # Memory
//
// Detail and source units are read when an object is opened, and bounded
// (Limits.MaxHeldUnits). A database whose details were all read on request
// (loaddetails.go) is outside that limit and keeps them. The name list of each
// database, with the outline of every object, is deliberately not bounded: the
// tree displays it, and search, completion and every object view need it (see
// evictLocked in unit.go).
//
// # Reading order
//
//   - core.go: the Core, its limits, Close and Warnings; events.go: change
//     notices; state.go: what is held for each connection and database.
//   - gate.go: the publication gate, the heart of the package; evidence.go:
//     comparing database evidence and checking the stamps of a read.
//   - profiles.go, connect.go, certificate.go, registry.go, probe.go:
//     connections, a changed certificate, the server list, and readiness.
//   - remember.go, open.go and decide.go: what is remembered of a database and
//     accepting another one, what happens after connecting, and what each
//     state allows (section 6.2).
//   - unit.go, read.go, validate.go, publish.go: a unit's life, one read from
//     request to verdict, the checks on its content, and what each verdict
//     changes.
//   - names.go, objects.go, generate.go, views.go, search.go, details.go,
//     completeness.go: what the window asks for and what it is shown.
//   - loaddetails.go: reading every detail and source of a database at once.
//   - verify.go and verify_checks.go: the six checks of section 7;
//     manyobjects.go: reading many objects in one call for them.
//   - clone.go: deep copies, so no caller shares the core's state.
//
// Tests use the in-memory server in the fake package.
package core
