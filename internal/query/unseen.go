package query

import (
	"context"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// Changes that the text does not show. On PostgreSQL a function can write,
// and SELECT archive_old_orders() looks like a read. In the mode that asks
// before a change is kept, such a text would be kept at once.
//
// So a text that calls a function, and that Troth would otherwise send
// without a transaction, is sent inside one that Troth opens without a word.
// When the text has run, the server is asked whether the transaction wrote
// anything (m.WriteAsker). Mostly it did not: the transaction is committed
// and the user sees nothing of it. If it did, the transaction stays open and
// the user decides, as after any other change.
//
// Only PostgreSQL can be asked this, so the other engines stay as they were.

// readsFirst are the words a statement begins with that Troth takes for a
// read and that can call a function. Nothing else is probed: VACUUM, for
// one, cannot run inside a transaction at all.
var readsFirst = map[string]bool{"SELECT": true, "WITH": true, "VALUES": true}

// mayWriteUnseen reports a batch to probe: one on a session that can be
// asked, in which every statement looks like a read and one of them calls a
// function.
func mayWriteUnseen(session *openSession, batch sqltext.Batch, use transactionUse) bool {
	if _, canBeAsked := session.QuerySession.(m.WriteAsker); !canBeAsked {
		return false
	}
	if session.target.dialect().Text() != sqltext.PostgreSQL || use.uncovered || use.atOnce != nil {
		return false
	}
	calls := false
	for _, statement := range batch.Statements {
		if statement.MayChange() || !readsFirst[strings.ToUpper(statement.First)] {
			return false
		}
		calls = calls || callsAFunction(statement)
	}
	return calls
}

// callsAFunction reports a name followed by an opening bracket. That is also
// true of count(*) and of IN (...), which only costs a transaction that ends
// at once.
func callsAFunction(statement sqltext.Statement) bool {
	for i, token := range statement.Tokens[:max(len(statement.Tokens)-1, 0)] {
		isName := token.Kind == sqltext.Word || token.Kind == sqltext.Quoted
		if isName && statement.Tokens[i+1].IsOp("(") {
			return true
		}
	}
	return false
}

// beginProbe opens the transaction around a batch that may write unseen.
func (e *Engine) beginProbe(ctx context.Context, session *openSession, on *run) error {
	if err := session.Begin(ctx); err != nil {
		return err
	}
	e.mu.Lock()
	on.probing = true
	e.mu.Unlock()
	return nil
}

// endProbe ends the transaction that beginProbe opened, unless it wrote:
// then it becomes the tab's open transaction. It runs before the session is
// asked for its place, which so shows the transaction only if it stays.
// runFailed says that the text itself ended with an error.
func (e *Engine) endProbe(ctx context.Context, tab *tab, on *run, session *openSession, runFailed bool) {
	e.mu.Lock()
	// A later batch of the run can have opened the user's transaction on top
	// of this one. Then it is theirs to end.
	probing := on.probing && tab.transaction == nil
	on.probing = false
	e.mu.Unlock()
	asker, canBeAsked := session.QuerySession.(m.WriteAsker)
	if !probing || !canBeAsked {
		return
	}
	wrote, err := asker.WroteInTransaction(ctx)
	switch {
	case err != nil:
		// A transaction that failed or was stopped cannot be asked, and
		// keeps nothing whatever is sent next. Place finds out what is left.
		_ = session.Rollback(ctx)
		if !runFailed {
			// The text ran, and only the question after it failed. What it
			// may have written is gone, and the user has to know that.
			e.mu.Lock()
			on.add(api.RunMessage{Text: "Troth could not find out whether this text changed data, so it rolled back the transaction it had sent the text in. If a function it calls writes, nothing of that was kept: run it again."})
			e.mu.Unlock()
		}
	case !wrote:
		_ = session.Commit(ctx) // keeps what a SET in the text set
	default:
		e.mu.Lock()
		if tab.session == session && tab.transaction == nil {
			tab.transaction = &transaction{since: e.host.Now()}
			on.add(api.RunMessage{Text: "This text changed data or locked rows, which a function it calls can do. Troth had sent it in a transaction and left that open. Nothing is kept until you commit." + session.target.dialect().Opened()})
		}
		e.mu.Unlock()
	}
}
