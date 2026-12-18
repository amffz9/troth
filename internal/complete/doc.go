// Package complete suggests what can stand at the cursor in a query. It works
// on the text and on the structure that Troth holds, and sends nothing.
//
// A wrong suggestion is worse than none. Where the text cannot be placed, only
// keywords are offered; where a table is not known for certain, its columns are
// left out and the answer says why.
//
// Files, in reading order:
//
//	catalog.go   what is known of the databases
//	complete.go  At, and collecting suggestions in order
//	cursor.go    where the cursor is, and what can stand there
//	scope.go     what the tables and queries of a statement are
//	columns.go   columns and aliases
//	joins.go     joins and their conditions, from foreign keys
//	tables.go    databases, schemas, tables, procedures
//	names_others.go  how names are qualified on the other engines
//	overloads.go routines with several argument lists, offered once
//	words.go     keywords, data types and quoted names
//	words_dialects.go  each engine's keywords and types
package complete
