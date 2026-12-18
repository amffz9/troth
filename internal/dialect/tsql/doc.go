// Package tsql writes SQL Server text: quoted names, and the CREATE TABLE
// statement generated from a detail read.
//
// What it guarantees:
//
//   - Generated text always states the subset it reproduces (Subset), and
//     Result.Incomplete lists every reason it does not fully recreate the
//     table: hidden definitions, unproven coverage, untrusted foreign keys,
//     features the read found but could not describe.
//   - Nothing read from a server can end a comment line or leave a name
//     unquoted: names go through QuoteIdent, comments through commentLine.
//   - It decides nothing about whether the content may be shown; the core does.
//
// Reading order: quote.go, then table.go (the statement, columns and checks),
// indexes.go and foreignkeys.go. literal.go writes values that a query
// returned back as literals, for queries and INSERT statements that Troth
// writes.
package tsql
