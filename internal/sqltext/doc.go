// Package sqltext reads T-SQL as a person types it: complete or not, right or
// wrong. It finds the batches and statements of a text, and in a statement the
// query blocks with the tables they read and the names these go by.
//
// It is not a full parser and never says that a text is valid. Two parts of the
// program build on it: the gate, which decides whether a text may be sent to a
// live database (gate.go), and completion (package complete). Where it cannot
// place something, the gate refuses and completion offers keywords only.
//
// Files, in reading order:
//
//	tokens.go      words, names, strings and comments, as SQL Server splits them
//	words.go       the keywords
//	statements.go  batches (separated by GO) and statements
//	blocks.go      query blocks, their sources, aliases and select lists
//	gate.go        what may be sent where
//	placeholders.go  values given apart from the text: @name, :name and ?
//	positions.go   places in a text, as the program and the window count them
package sqltext
