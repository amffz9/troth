package query

import (
	"maps"
	"strings"

	"troth/internal/sqltext"
)

// In the mode "ask", Troth opens a transaction before something changes, and
// only the user ends it. The text can get in the way: a COMMIT in it ends that
// transaction too, and what it changes after that the server keeps at once. So
// the text is read before it is sent, to find changes that may end up outside
// any transaction. Where that is not certain, the answer is that they may.

// transactionUse is what a batch does with transactions.
type transactionUse struct {
	// uncovered is set when something changes where the batch has not certainly
	// begun a transaction itself.
	uncovered bool
	// late are changes that a COMMIT or ROLLBACK of the batch may leave without
	// a transaction, even if one was open when the batch began.
	late []lateChange
	// MySQL commits before and after some statements, such as CREATE TABLE
	// (unasked_others.go). atOnce is the first of them, and inOpen the first
	// that the batch itself sends inside a transaction it uses.
	atOnce, inOpen *sqltext.Statement
	restart        *sqltext.Statement // MySQL BEGIN or START TRANSACTION also commits prior work.
}

type lateChange struct{ change, end sqltext.Statement }

func transactionsIn(batch sqltext.Batch) transactionUse {
	if !batch.Dialect().IsTSQL() {
		return otherTransactionsIn(batch)
	}
	walk := &transactionWalk{savepoints: map[string]bool{}}
	walk.lookForJumps(batch.Statements)
	walk.through(batch.Statements)
	return walk.found
}

// transactionWalk goes through a batch in the order of its text. What may run
// only sometimes counts as it is worse: its BEGIN TRANSACTION as not run, its
// COMMIT as run.
type transactionWalk struct {
	begun      int                // transactions that the batch has begun itself and not ended, at least
	lowest     int                // the lowest that begun was in the current block
	ended      *sqltext.Statement // may have ended the transaction that was open before the batch
	savepoints map[string]bool    // the ones that certainly exist
	hasJumps   bool               // with GOTO, no BEGIN TRANSACTION is certain to have run
	inLoopOnce bool               // it only looks at what one round of a loop does
	found      transactionUse
}

func (w *transactionWalk) through(statements []sqltext.Statement) {
	for i := 0; i < len(statements); {
		statement, end := statements[i], endOf(statements, i)
		if opensBlock(statement) {
			end = endOfBlock(statements, i) // a CATCH is looked at after its TRY
		}
		inside := statements[i+1 : end]
		switch {
		case opensBlock(statement) && !isTryOrCatch(statement):
			w.through(inside)
		case opensBlock(statement), statement.First == "ELSE":
			w.sometimes(inside)
		case isOnlyCondition(statement):
			if statement.First == "WHILE" {
				w.beforeLoop(inside)
			}
			w.sometimes(inside)
		default:
			w.one(statement)
		}
		i = end
	}
}

// sometimes goes through statements that may not run, or not to their end.
func (w *transactionWalk) sometimes(statements []sqltext.Statement) {
	outside, before := w.lowest, maps.Clone(w.savepoints)
	w.lowest = w.begun
	w.through(statements)
	maps.DeleteFunc(w.savepoints, func(name string, _ bool) bool { return !before[name] })
	w.begun = w.lowest
	w.lowest = min(outside, w.lowest)
}

// beforeLoop finds out whether one round of a loop can end a transaction that
// was open before it. Then the next round begins without one.
func (w *transactionWalk) beforeLoop(body []sqltext.Statement) {
	clear(w.savepoints) // a round can end what the next one counts on
	if w.inLoopOnce {   // inside another loop: expect the worst instead of looking again
		w.begun, w.lowest = 0, 0
		return
	}
	round := &transactionWalk{savepoints: map[string]bool{}, hasJumps: w.hasJumps, inLoopOnce: true}
	round.through(body)
	if round.ended != nil {
		w.begun, w.lowest, w.ended = 0, 0, round.ended
	}
}

func (w *transactionWalk) one(statement sqltext.Statement) {
	switch {
	case beginsTransaction(statement):
		if !w.hasJumps {
			w.begun++
		}
	case statement.First == "SAVE":
		if name, isFixed := savepointIn(statement); isFixed && !w.hasJumps {
			w.savepoints[name] = true
		}
	case statement.First == "COMMIT" && w.begun > 0:
		w.begun--
		w.lowest = min(w.lowest, w.begun)
	case w.goesBackToSavepoint(statement):
		// The transaction stays open. Later savepoints are gone.
		name, _ := savepointIn(statement)
		clear(w.savepoints)
		w.savepoints[name] = true
	case endsTransaction(statement):
		w.begun, w.lowest, w.ended = 0, 0, &statement
		clear(w.savepoints)
	case w.begun == 0 && statement.MayChange() && !onlyReports(statement):
		w.found.uncovered = true
		if w.ended != nil && len(w.found.late) == 0 { // one is enough to say why
			w.found.late = append(w.found.late, lateChange{change: statement, end: *w.ended})
		}
	}
}

func (w *transactionWalk) goesBackToSavepoint(statement sqltext.Statement) bool {
	name, isFixed := savepointIn(statement)
	return statement.First == "ROLLBACK" && isFixed && w.savepoints[name]
}

// savepointIn returns the name in SAVE or ROLLBACK TRANSACTION, if the text
// itself says it: a variable can have another value by then.
func savepointIn(statement sqltext.Statement) (name string, isFixed bool) {
	if len(statement.Tokens) != 3 || !statement.Tokens[2].IsName() {
		return "", false
	}
	return statement.Tokens[2].Name, true
}

// lookForJumps notes whether there is a GOTO. After one that goes back, all of
// the batch can run after any COMMIT in it.
func (w *transactionWalk) lookForJumps(statements []sqltext.Statement) {
	labels := map[string]bool{}
	goesBack := false
	var end *sqltext.Statement
	for _, statement := range statements {
		for i, token := range statement.Tokens[1:] {
			if token.IsOp(":") {
				labels[strings.ToLower(statement.Tokens[i].Name)] = true
			}
		}
		if statement.First == "GOTO" {
			w.hasJumps = true
			goesBack = goesBack || labels[lastName(statement)]
		}
		if endsTransaction(statement) {
			end = &statement
		}
	}
	if goesBack {
		w.ended = end
	}
}

// ---------------------------------------------------------------- the shape of a batch

// endOf returns the index after everything that belongs to statement i: the
// rest of a block, the CATCH of a TRY, and what an IF, ELSE or WHILE decides
// about.
func endOf(statements []sqltext.Statement, i int) int {
	if i >= len(statements) {
		return len(statements)
	}
	switch statement := statements[i]; {
	case opensBlock(statement):
		end := endOfBlock(statements, i)
		if isPartOf(statement, "TRY") && end < len(statements) && isPartOf(statements[end], "CATCH") {
			end = endOfBlock(statements, end)
		}
		return end
	case statement.First == "ELSE", isOnlyCondition(statement):
		end := endOf(statements, i+1)
		// The ELSE of an IF inside belongs to it, and so to this one.
		for end < len(statements) && statements[end].First == "ELSE" && statements[i+1].First == "IF" {
			end = endOf(statements, end)
		}
		return end
	}
	return i + 1
}

// endOfBlock returns the index after the END that belongs to the BEGIN at i.
func endOfBlock(statements []sqltext.Statement, i int) int {
	open := 0
	for ; i < len(statements); i++ {
		if opensBlock(statements[i]) {
			open++
		} else if closesBlock(statements[i]) {
			open--
		}
		if open == 0 {
			return i + 1
		}
	}
	return i
}

// isOnlyCondition reports IF or WHILE without the statement it decides about.
// A SELECT or a change that follows is part of the same statement.
func isOnlyCondition(statement sqltext.Statement) bool {
	if statement.First != "IF" && statement.First != "WHILE" {
		return false
	}
	depth := 0
	for _, token := range statement.Tokens {
		switch {
		case token.IsOp("("):
			depth++
		case token.IsOp(")"):
			depth--
		case depth == 0 && token.Is("SELECT", "INSERT", "UPDATE", "DELETE", "MERGE", "EXEC", "EXECUTE"):
			return false
		}
	}
	return true
}

// opensBlock reports BEGIN, BEGIN TRY and BEGIN CATCH.
func opensBlock(statement sqltext.Statement) bool {
	return statement.First == "BEGIN" && (len(statement.Tokens) == 1 || isTryOrCatch(statement))
}

func closesBlock(statement sqltext.Statement) bool {
	return statement.First == "END" && (len(statement.Tokens) == 1 || isTryOrCatch(statement))
}

func isTryOrCatch(statement sqltext.Statement) bool {
	return isPartOf(statement, "TRY") || isPartOf(statement, "CATCH")
}

// isPartOf reports the BEGIN or END of a TRY or a CATCH.
func isPartOf(statement sqltext.Statement, word string) bool {
	return len(statement.Tokens) > 1 && strings.EqualFold(statement.Tokens[1].Text, word)
}

// beginsTransaction reports BEGIN TRANSACTION, as opposed to BEGIN ... END.
func beginsTransaction(statement sqltext.Statement) bool {
	if !statement.Dialect().IsTSQL() {
		return otherBegins(statement)
	}
	return statement.First == "BEGIN" && len(statement.Tokens) > 1 && statement.Tokens[1].Is("TRAN", "TRANSACTION", "DISTRIBUTED")
}

func endsTransaction(statement sqltext.Statement) bool {
	if !statement.Dialect().IsTSQL() {
		return otherEnds(statement)
	}
	return statement.First == "COMMIT" || statement.First == "ROLLBACK"
}

// lastName is the last word of a statement in lower case: the label in GOTO x.
func lastName(statement sqltext.Statement) string {
	return strings.ToLower(statement.Tokens[len(statement.Tokens)-1].Name)
}

// reportingProcedures are procedures of SQL Server that only show something. No
// transaction is opened for them.
var reportingProcedures = map[string]bool{"sp_help": true, "sp_helptext": true, "sp_helpindex": true, "sp_helpconstraint": true,
	"sp_helpdb": true, "sp_helpfile": true, "sp_who": true, "sp_who2": true, "sp_lock": true, "sp_columns": true, "sp_tables": true,
	"sp_depends": true, "sp_spaceused": true, "sp_describe_first_result_set": true}

func onlyReports(statement sqltext.Statement) bool {
	for _, token := range statement.Tokens {
		if token.Is("EXEC", "EXECUTE") {
			continue
		}
		return reportingProcedures[strings.ToLower(token.Name)]
	}
	return false
}
