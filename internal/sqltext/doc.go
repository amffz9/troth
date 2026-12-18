// Package sqltext reads SQL as a person types it: complete or not, right or
// wrong. T-SQL by default; a Dialect reads PostgreSQL, MySQL or SQLite
// instead, with that engine's quotes, comments, separators and words. It finds the batches and statements of a text, and in a statement the
// query blocks with the tables they read and the names these go by.
//
// It is not a full parser and never says that a text is valid. Two parts of the
// program build on it: the gate, which decides whether a text may be sent to a
// live database (gate.go), and completion (package complete). Where it cannot
// place something, the gate refuses and completion offers keywords only.
//
// Files, in reading order:
//
//	dialect.go     the four dialects, quoting, and what differs between them
//	tokens.go      words, names, strings and comments, as each engine splits them
//	words.go       the keywords (words_others.go: of the other engines)
//	statements.go  batches (separated by GO in T-SQL) and statements
//	split.go       semicolons of the other engines, MySQL's DELIMITER, bodies
//	blocks.go      query blocks, their sources, aliases and select lists
//	gate.go        what may be sent where (gate_others.go: the other engines)
//	placeholders.go  values given apart from the text: @name, :name, ?, $1
//	positions.go   places in a text, as the program and the window count them
package sqltext
