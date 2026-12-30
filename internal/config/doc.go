// Package config keeps the program's own files in one folder: the profiles
// and what is remembered of each database in state.json, and a log of every
// change to them in approvals.log (the name is version 0.1's).
//
// What it guarantees:
//
//   - Profiles and databases change together: one document, replaced
//     atomically by writing a new file, flushing it and renaming it over the
//     old one. A database's revision advances by exactly one.
//   - Every document is validated when written and when opened. Evidence must
//     have a name and a creation date, and a GUID that is present is never
//     empty.
//   - The log is append-only. An append cut short leaves an incomplete last
//     line, which opening moves aside and reports through Warnings; damage
//     anywhere else is an error.
//   - The texts of query tabs are in queries.json, unless the user turned that
//     off; then no file holds any of them. Damage there stops nothing.
//   - Whether Troth goes on when its window closes is in background.json.
//   - A password is never stored here, and an error about a damaged file never
//     quotes its content.
//
// Reading order: store.go (the Store and the commits), validate.go, log.go,
// queries.go, document.go (reading and replacing files), clone.go.
package config
