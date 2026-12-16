// Package config keeps the program's own files in one folder: the profiles
// and approvals in state.json, and the approval log in approvals.log.
//
// What it guarantees:
//
//   - Profiles and approvals change together: one document, replaced
//     atomically by writing a new file, flushing it and renaming it over the
//     old one. An approval's revision advances by exactly one.
//   - Every document is validated when written and when opened. Evidence must
//     have a name and a creation date, and a GUID that is present is never
//     empty.
//   - The log is append-only. An append cut short leaves an incomplete last
//     line, which opening moves aside and reports through Warnings; damage
//     anywhere else is an error.
//   - A password is never stored here, and an error about a damaged file never
//     quotes its content.
//
// Reading order: store.go (the Store and the commits), validate.go, log.go,
// document.go (reading and replacing files), clone.go.
package config
