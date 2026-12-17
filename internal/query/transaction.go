package query

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// transaction is what the tab's session holds open.
type transaction struct {
	since        time.Time
	rows         int64
	onlyRollback bool
	ending       string // commit | rollback
	look         string // SQL that shows what the last change touched
}

func (e *Engine) SetTransactionMode(ctx context.Context, id api.QueryID, mode api.TransactionMode) (api.QueryView, error) {
	switch mode {
	case api.AskBeforeKeeping, api.KeepAtOnce, api.ManualTransaction:
	default:
		return api.QueryView{}, errors.New("there is no such transaction mode")
	}
	target, tab, err := e.find(id)
	if err != nil {
		return api.QueryView{}, err
	}
	defer e.mu.Unlock()
	if err := tab.mustBeFree(); err != nil {
		return tab.view(target), err
	}
	if tab.transaction != nil {
		return tab.view(target), errOpenChange
	}
	tab.mode = mode
	return tab.view(target), nil
}

// beginIfWanted opens a transaction before a batch when the tab's mode asks for
// one and none is open. On live nothing is sent that could need it.
func (e *Engine) beginIfWanted(ctx context.Context, session *openSession, receiver *receiver) error {
	tab, batch := receiver.tab, receiver.batch
	e.mu.Lock()
	mode, open := tab.mode, tab.transaction != nil
	e.mu.Unlock()
	if open || isLive(session.target.Environment) {
		return nil
	}
	why := ""
	switch {
	case mode == api.AskBeforeKeeping && needsTransaction(batch):
		why = "This can change data, so Troth opened a transaction."
	case mode == api.ManualTransaction && !beginsTransaction(batch.Statements[0]):
		why = "Transaction opened."
	default:
		return nil
	}
	if err := session.Begin(ctx); err != nil {
		return err
	}
	opened := &transaction{since: e.host.Now()}
	e.mu.Lock()
	if tab.session == session {
		tab.transaction = opened
	}
	receiver.run.add(api.RunMessage{Text: why + " Nothing is kept until you commit."})
	e.mu.Unlock()
	return nil
}

// adopt records what the session holds after a run, as the server tells it.
func (e *Engine) adopt(tab *tab, on *run, session *openSession, place m.QueryPlace) {
	e.mu.Lock()
	defer e.mu.Unlock()
	session.place = place
	if tab.session != session {
		return // it was closed meanwhile
	}
	held := tab.transaction
	switch {
	case place.Transactions == 0 && held != nil:
		tab.transaction = nil
		words := "The transaction has ended: the text ended it, or the server undid it because of an error."
		if on.ends != "" && !on.failed {
			words = held.endedWords(on.ends == "COMMIT", e.host.Now())
		}
		on.add(api.RunMessage{Text: words})
	case place.Transactions > 0:
		if held == nil {
			held = &transaction{since: on.began}
			tab.transaction = held
			on.add(api.RunMessage{Text: "The text left a transaction open. Nothing in it is kept until you commit."})
		}
		held.onlyRollback = place.OnlyRollback
		if place.OnlyRollback {
			on.add(api.RunMessage{Text: "Because of the error, this transaction can only be rolled back."})
		}
	}
}

// EndTransaction sends COMMIT or ROLLBACK and returns. The view says when the
// server has confirmed it.
func (e *Engine) EndTransaction(ctx context.Context, id api.QueryID, commit bool) (api.QueryView, error) {
	target, tab, err := e.find(id)
	if err != nil {
		return api.QueryView{}, err
	}
	defer e.mu.Unlock()
	if err := tab.mustBeFree(); err != nil {
		return tab.view(target), err
	}
	open := tab.transaction
	if open == nil || tab.session == nil {
		return tab.view(target), errors.New("there is no open transaction")
	}
	if commit && open.onlyRollback {
		return tab.view(target), errors.New("an error has made this transaction one that can only be rolled back")
	}
	open.ending = "rollback"
	if commit {
		open.ending = "commit"
	}
	session := tab.session
	endCtx, cancel := context.WithCancel(e.root)
	tab.busy, tab.cancel = endingTransaction, cancel
	e.work.Go(func() {
		defer cancel()
		e.end(endCtx, tab, session, open, commit)
		e.changed(tab)
	})
	return tab.view(target), nil
}

// end ends a transaction and finds out what became of it. Nobody can take a
// commit back that is under way: when the server does not answer, it is not
// known whether the changes were kept, and that is what the window says.
func (e *Engine) end(ctx context.Context, tab *tab, session *openSession, open *transaction, commit bool) {
	endIt := session.Rollback
	if commit {
		endIt = session.Commit
	}
	err := endIt(ctx)
	var place m.QueryPlace
	answered := !isLost(err)
	if answered {
		askCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleWithin)
		var askErr error
		place, askErr = session.Place(askCtx)
		cancel()
		answered = askErr == nil
	}
	if !answered {
		e.dropSession(tab, session) // notes what is not known
		e.host.SessionLost(session.target)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if tab.busy == endingTransaction {
		tab.busy, tab.cancel = idle, nil
	}
	if !answered || tab.transaction != open {
		return
	}
	session.place = place
	if place.Transactions > 0 {
		open.ending = ""
		open.onlyRollback = place.OnlyRollback
		reason := "The server did not end it."
		if err != nil {
			reason = wordsOf(err)
		}
		tab.notice = &api.QueryNotice{Title: "The transaction is still open", Text: reason}
		return
	}
	tab.transaction = nil
	if tab.run == nil {
		return
	}
	if err != nil && commit && ctx.Err() == nil {
		// The server refused the commit and undid the transaction.
		tab.run.add(api.RunMessage{Text: wordsOf(err) + " Nothing was kept.", Error: true})
		return
	}
	tab.run.add(api.RunMessage{Text: open.endedWords(commit, e.host.Now())})
}

func (t *transaction) endedWords(commit bool, now time.Time) string {
	took := now.Sub(t.since).Round(time.Second)
	words, what := "Rolled back", "undone"
	if commit {
		words, what = "Committed", "kept"
	}
	text := fmt.Sprintf("%s, after %s", words, took)
	if t.rows > 0 {
		text += fmt.Sprintf(": %s %s", counted(int(t.rows), "changed row", "changed rows"), what)
	}
	return text + "."
}

// transactionLost is what the window says when the session ended while a
// transaction was open.
func (t *tab) transactionLost(duringCommit bool) *api.QueryNotice {
	rows := "the transaction"
	if t.transaction.rows > 0 {
		rows = counted(int(t.transaction.rows), "changed row", "changed rows")
	}
	if duringCommit {
		return &api.QueryNotice{Bad: true, Title: "Not known whether the changes were kept", Look: t.transaction.look,
			Text: fmt.Sprintf("The commit was sent, and the session ended before the server answered. %s has kept %s, or undone it. Look at the data before you run this again.", t.homeName(), rows)}
	}
	return &api.QueryNotice{Title: "The transaction is gone",
		Text: fmt.Sprintf("The session ended while it was open, so the server rolls back %s.", rows)}
}

// changedRows writes a SELECT with the table and the condition of a change, to
// look at what became of it. It is empty for a change that is not that simple.
func changedRows(text string, statement sqltext.Statement) string {
	tokens := statement.Tokens
	first := 1
	if len(tokens) > 1 && tokens[1].Is("FROM", "INTO") {
		first = 2
	}
	simple := statement.First == "INSERT" || (statement.First == "UPDATE" || statement.First == "DELETE") && statement.Find("FROM") < first && !statement.Has("JOIN", "OUTPUT", "TOP")
	if !simple || first >= len(tokens) || !tokens[first].IsName() {
		return ""
	}
	last := first
	for last+2 < len(tokens) && tokens[last+1].IsOp(".") && tokens[last+2].IsName() {
		last += 2
	}
	look := "-- The table and the condition of the change that was not confirmed.\n" +
		"-- A row that the change took out of the condition does not appear here.\n" +
		"SELECT *\nFROM " + text[tokens[first].Start:tokens[last].End]
	if where := statement.Find("WHERE"); where >= 0 && statement.First != "INSERT" {
		look += "\n" + strings.TrimSuffix(strings.TrimSpace(text[tokens[where].Start:statement.End]), ";")
	}
	return look + ";\n"
}
