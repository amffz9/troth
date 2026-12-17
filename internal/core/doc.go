// Package core decides what may be shown. It owns connections, the database
// registry, approvals, units and their publication. It has no SQL: every read
// goes through model.Conn, and every result passes the gate in gate.go before
// it can change anything the window sees.
//
// # What it guarantees
//
//   - A late, mismatched, unapproved or partial read never appears as current
//     structure. Every read captures a ticket before its I/O and is judged
//     against the state at the moment it finishes (gate.go, section 5.3).
//   - A database is read only after its evidence was approved, and only while
//     the evidence still matches; a different server name alone is shown as a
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
// Detail and source units are bounded (Limits.MaxHeldUnits), far above what a
// usual database has, because its whole structure is read and kept. The name list of
// each approved database is deliberately not bounded: the tree displays it, and
// search and every object view need it (see evictLocked in unit.go).
//
// # Reading order
//
//   - core.go: the Core, its limits, Close and Warnings; events.go: change
//     notices; state.go: what is held for each connection and database.
//   - gate.go: the publication gate, the heart of the package; evidence.go:
//     comparing database evidence and checking the stamps of a read.
//   - profiles.go, connect.go, certificate.go, registry.go, probe.go:
//     connections, a changed certificate, the server list, matching it to approvals, and readiness.
//   - approval.go and decide.go: approving a database, and what each state
//     allows (section 6.2).
//   - unit.go, read.go, validate.go, publish.go: a unit's life, one read from
//     request to verdict, the checks on its content, and what each verdict
//     changes.
//   - introspect.go: reading every object of a database in the background, many
//     in one call, each judged by the same gate.
//   - names.go, objects.go, generate.go, views.go, search.go, details.go,
//     completeness.go: what the window asks for and what it is shown.
//   - verify.go and verify_checks.go: the six checks of section 7.
//   - clone.go: deep copies, so no caller shares the core's state.
//
// Tests use the in-memory server in the fake package.
package core
