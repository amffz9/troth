// Package hostsql finds the SQL in the strings of a program around a cursor,
// maps offsets between the source and the SQL in both directions, and builds
// edits that stay inside one string literal. It reads the languages listed in
// language.go. It never evaluates code and does no I/O.
//
// All offsets are byte offsets into the UTF-8 source; callers convert from and
// to UTF-16. Where the source cannot be read with certainty the package says
// so (Fragment.Complete, Fragment.Partial, Hole) and does not guess: a value
// that is only known at run time is never replaced by a made-up one.
//
// Files, in reading order:
//
//	language.go      what the languages are and how they differ
//	lex.go           tokens, and how PHP is cut into them
//	php_strings.go   PHP's four string forms, their escapes and interpolations
//	code.go          how the other languages are cut into tokens
//	code_strings.go  their strings: escapes, values put in, formatting places
//	syntaxes.go      how each of them writes comments and strings
//	chain.go         where a chain of joined operands starts and ends
//	join.go          straight-line appends to one variable
//	fragment.go      At, Fragment and the offset maps
//	all.go           every fragment of a source
//	holes.go         what a dynamic value stands for in the SQL
//	sqlscan.go       a small SQL scanner for hole context, Classify and tables
//	classify.go      whether an unmarked string looks like SQL
//	edit.go          escaped, verified edits inside one literal
//	builder.go       query builder calls such as ->where('...')
package hostsql
