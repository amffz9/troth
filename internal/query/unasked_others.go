package query

import (
	"troth/internal/sqltext"
)

// Transactions in PostgreSQL, MySQL and SQLite (unasked.go has T-SQL's). Their
// batches have no blocks or jumps, so the walk goes straight through. A
// PostgreSQL session has one level of transaction: BEGIN inside one changes
// nothing, and COMMIT ends it all. SQLite's SAVEPOINT begins a transaction
// when none is open. MySQL commits what is open before some statements, such
// as CREATE TABLE, and keeps those at once: no transaction can hold them.

func otherTransactionsIn(batch sqltext.Batch) transactionUse {
	w := &transactionWalk{savepoints: map[string]bool{}}
	for _, statement := range batch.Statements {
		w.other(statement)
	}
	return w.found
}

func (w *transactionWalk) other(statement sqltext.Statement) {
	switch {
	case commitsAtOnce(statement):
		if w.found.atOnce == nil {
			w.found.atOnce = &statement
		}
		if (w.begun > 0 || w.found.uncovered) && w.found.inOpen == nil {
			w.found.inOpen = &statement
		}
		w.begun, w.ended = 0, &statement
		clear(w.savepoints)
	case beginsTransaction(statement):
		if statement.Dialect() == sqltext.MySQL {
			// MySQL commits the open transaction first.
			if w.found.restart == nil {
				w.found.restart = &statement
			}
			if (w.begun > 0 || w.found.uncovered) && w.found.inOpen == nil {
				w.found.inOpen = &statement
			}
			w.ended = &statement
			clear(w.savepoints)
		}
		w.begun = 1
	case statement.First == "SAVEPOINT":
		if name, isFixed := savepointIn(statement); isFixed {
			w.savepoints[name] = true
		}
		if statement.Dialect() == sqltext.SQLite {
			w.begun = max(w.begun, 1)
		}
	case statement.First == "ROLLBACK" && statement.Has("TO"), statement.First == "RELEASE":
		// The transaction stays open.
	case endsTransaction(statement):
		w.begun, w.ended = 0, &statement
		clear(w.savepoints)
	case w.begun == 0 && statement.MayChange():
		w.found.uncovered = true
		if w.ended != nil && len(w.found.late) == 0 {
			w.found.late = append(w.found.late, lateChange{change: statement, end: *w.ended})
		}
	}
}

// otherBegins reports BEGIN and START TRANSACTION. In these dialects BEGIN at
// the start of a statement always begins a transaction.
func otherBegins(statement sqltext.Statement) bool {
	return statement.First == "BEGIN" || statement.First == "START" && len(statement.Tokens) > 1 && statement.Tokens[1].Is("TRANSACTION")
}

// otherEnds reports COMMIT, END, ABORT, PREPARE TRANSACTION and ROLLBACK that
// does not go back to a savepoint; in MySQL also what commits by itself.
func otherEnds(statement sqltext.Statement) bool {
	switch statement.First {
	case "COMMIT", "END", "ABORT":
		return true
	case "ROLLBACK":
		return !statement.Has("TO")
	case "PREPARE":
		return len(statement.Tokens) > 1 && statement.Tokens[1].Is("TRANSACTION")
	}
	return commitsAtOnce(statement) || statement.Dialect() == sqltext.MySQL && otherBegins(statement)
}

// implicitCommits are the first words of MySQL statements that commit the
// open transaction before they run and are kept at once.
var implicitCommits = map[string]bool{"CREATE": true, "ALTER": true, "DROP": true, "RENAME": true, "TRUNCATE": true,
	"GRANT": true, "REVOKE": true, "ANALYZE": true, "OPTIMIZE": true, "REPAIR": true, "CHECK": true, "FLUSH": true,
	"INSTALL": true, "UNINSTALL": true, "CACHE": true}

// commitsAtOnce reports a MySQL statement that commits: DDL other than of a
// temporary table, LOCK TABLES and the like, and SET autocommit = 1. BEGIN
// also commits, and begins another transaction (otherTransactionsIn).
func commitsAtOnce(statement sqltext.Statement) bool {
	if statement.Dialect() != sqltext.MySQL {
		return false
	}
	tokens := statement.Tokens
	switch {
	case implicitCommits[statement.First]:
		return !(len(tokens) > 1 && tokens[1].Is("TEMPORARY"))
	case statement.First == "LOCK":
		return len(tokens) > 1 && tokens[1].Is("TABLES", "TABLE")
	case statement.First == "SET":
		for i := 1; i+2 < len(tokens); i++ {
			if tokens[i].Is("AUTOCOMMIT") && tokens[i+1].IsOp("=") && (tokens[i+2].Text == "1" || tokens[i+2].Is("ON")) {
				return true
			}
		}
	}
	return false
}
