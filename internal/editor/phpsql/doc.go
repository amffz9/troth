// Package phpsql finds the SQL in PHP source around a cursor, maps offsets
// between the source and the SQL in both directions, and builds edits that
// stay inside one string literal. It never evaluates PHP and does no I/O.
//
// All offsets are byte offsets into the UTF-8 source; callers convert from and
// to UTF-16. Where the source cannot be read with certainty the package says
// so (Fragment.Complete, Hole) and does not guess: a value that is only known
// at run time is never replaced by a made-up one.
//
// Files, in reading order:
//
//	lex.go       PHP tokens outside strings; comments and tags are dropped
//	strings.go   the four string forms, their escapes and interpolations
//	chain.go     where a chain of "." operands starts and ends
//	join.go      straight-line appends to one variable
//	fragment.go  At, Fragment and the offset maps
//	holes.go     what a dynamic value stands for in the SQL
//	sqlscan.go   a small SQL scanner for hole context, Classify and tables
//	classify.go  whether an unmarked string looks like SQL
//	edit.go      escaped, verified edits inside one literal
//	builder.go   query builder calls such as ->where('...')
package phpsql
