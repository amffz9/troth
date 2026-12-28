package query

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// DefaultLimit is how many rows of each result are kept when the window does
// not say; MaxLimit is the most it can ask for.
const (
	DefaultLimit = 500
	MaxLimit     = 100_000
)

// run is one run of a tab. Engine.mu guards it.
type run struct {
	number   int
	state    api.RunState
	waiting  string
	stopping bool
	began    time.Time
	ended    *time.Time
	limit    int
	results  []*result
	messages []api.RunMessage
	failed   bool   // the server reported an error
	held     int    // bytes of values that are kept
	editing  string // what change of a row is under way (edit.go)

	// Whether COMMIT, ROLLBACK and a CATCH stand in what was sent since the
	// server was last asked about the transaction.
	commits, rollsBack, catches bool

	// probing is set while Troth holds a transaction open around a text that
	// does not look like a change, to see whether it is one (unseen.go).
	probing bool

	// What the statements that ran changed of structure, and where
	// (structure.go).
	target    Target
	structure []ChangedObject
}

// chosenText is what the user runs: a text, or the selected part of it.
type chosenText struct {
	whole string
	start int // byte position of the chosen part in whole
	text  string
}

func chosenFrom(input api.QueryInput) chosenText {
	if input.From >= input.To {
		return chosenText{whole: input.Text, text: input.Text}
	}
	start, end := sqltext.ByteAt(input.Text, input.From), sqltext.ByteAt(input.Text, input.To)
	return chosenText{whole: input.Text, start: start, text: input.Text[start:end]}
}

// locate turns a place in the chosen part into one of the whole text, as the
// window counts.
func (c chosenText) locate(message api.RunMessage, start, end int) api.RunMessage {
	start, end = start+c.start, end+c.start
	message.From, message.To = sqltext.UnitsAt(c.whole, start), sqltext.UnitsAt(c.whole, end)
	message.Line = 1 + strings.Count(c.whole[:start], "\n")
	return message
}

// RunQuery starts a run and returns. It fails when the tab may not run; what
// the text does wrong is told in the run itself.
func (e *Engine) RunQuery(ctx context.Context, id api.QueryID, input api.QueryInput) (api.QueryView, error) {
	target, tab, err := e.find(id)
	if err != nil {
		return api.QueryView{}, err
	}
	defer e.mu.Unlock()
	if err := tab.mustBeFree(); err != nil {
		return tab.view(e, target), err
	}
	if right := e.right(target); !right.Allow {
		e.checkRightsLocked(tab, target)
		return tab.view(e, target), errors.New(strings.TrimSuffix(right.Reason, "."))
	}
	if tab.busy != idle {
		return tab.view(e, target), errors.New("Troth is still asking the server about this login; try again in a moment")
	}
	chosen := chosenFrom(input)
	if len(target.dialect().Text().Statements(chosen.text)) == 0 {
		return tab.view(e, target), errors.New("there is nothing to run")
	}
	sent, parameters := withValues(target.dialect().Text(), chosen.text, input.Values)
	if parameters.Missing != "" {
		return tab.view(e, target), errors.New(strings.TrimSuffix(parameters.Missing, "."))
	}
	limit := input.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	tab.runs++
	started := &run{number: tab.runs, state: api.RunRunning, began: e.host.Now(), limit: min(limit, MaxLimit), waiting: "Checking the text"}
	runCtx, cancel := context.WithCancel(e.root)
	tab.run, tab.busy, tab.cancel = started, running, cancel
	e.work.Go(func() {
		defer cancel()
		state := e.execute(runCtx, tab, started, chosen, sent)
		e.finish(tab, started, state)
		e.structureAfterRun(tab, started, state)
	})
	return tab.view(e, target), nil
}

func (e *Engine) finish(tab *tab, ended *run, state api.RunState) {
	now := e.host.Now()
	e.mu.Lock()
	ended.state, ended.ended, ended.waiting, ended.stopping = state, &now, "", false
	if tab.run == ended {
		tab.busy, tab.cancel = idle, nil
	}
	e.mu.Unlock()
	e.changed(tab)
}

// StopQuery asks the server to stop the run. The answer tells how it ended.
func (e *Engine) StopQuery(ctx context.Context, id api.QueryID) (api.QueryView, error) {
	target, tab, err := e.find(id)
	if err != nil {
		return api.QueryView{}, err
	}
	defer e.mu.Unlock()
	if (tab.busy == running || tab.busy == endingTransaction || tab.busy == editing) && tab.cancel != nil {
		if tab.busy == running {
			tab.run.stopping = true
		}
		tab.cancel()
	}
	return tab.view(e, target), nil
}

// say adds a message to a run.
func (e *Engine) say(on *run, format string, args ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	on.add(api.RunMessage{Text: fmt.Sprintf(format, args...)})
}

func (e *Engine) sayError(on *run, text string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	on.failed = true
	on.add(api.RunMessage{Text: text, Error: true})
}

func (e *Engine) waitFor(tab *tab, on *run, format string, args ...any) {
	e.mu.Lock()
	on.waiting = fmt.Sprintf(format, args...)
	e.mu.Unlock()
	e.changed(tab)
}

const maxMessages = 1000

func (r *run) add(message api.RunMessage) {
	if len(r.messages) == maxMessages {
		r.messages = append(r.messages, api.RunMessage{Text: "There were more messages. Only these are kept."})
	}
	if len(r.messages) < maxMessages {
		r.messages = append(r.messages, message)
	}
}

// outdate marks what the messages say about a transaction as no longer true.
func (r *run) outdate() {
	if r == nil {
		return
	}
	for i := range r.messages {
		if !r.messages[i].Error {
			r.messages[i].Outdated = true
		}
	}
}

// execute checks the text once more and sends it, batch by batch. It stops at
// the first batch with an error. sent is the chosen text as it is sent, with
// the values of its placeholders.
func (e *Engine) execute(ctx context.Context, tab *tab, on *run, chosen chosenText, sent valued) api.RunState {
	target, err := e.host.Target(tab.profile, tab.database)
	if err != nil {
		e.sayError(on, wordsOf(err))
		return api.RunFailed
	}
	// The settings may have changed since the window last looked, so this is
	// decided now, right before anything is sent.
	if e.refused(tab, on, target, chosen, sent) {
		return api.RunFailed
	}
	e.mu.Lock()
	on.target = target
	e.mu.Unlock()
	e.waitFor(tab, on, "Opening a session in %s", target.Ref.Name)
	session, err := e.acquire(ctx, tab, target)
	if err == nil && session.place.Stamp.Evidence.Name != target.Ref.Name {
		err = session.SetDatabase(ctx, target.Ref.Name)
	}
	if err != nil {
		if ctx.Err() != nil {
			e.say(on, "Stopped before anything was sent.")
			return api.RunCancelled
		}
		e.sayError(on, wordsOf(err)+" Nothing was sent.")
		e.afterFailure(tab, session, err)
		return api.RunFailed
	}

	e.waitFor(tab, on, "Waiting for %s to finish the statement", target.Connection)
	text := target.dialect().Text()
	batches, sentBatches := text.Batches(chosen.text), text.Batches(sent.text)
	database := target.Ref.Name
	var last *sqltext.Batch // the one sent before
	for i, batch := range batches {
		sentBatch := sentBatches[i]
		if len(sent.batches[i]) > 0 {
			e.tellOfParameters(on, sentBatch)
		}
		for range batch.Times {
			if last != nil {
				if err = e.askBetween(ctx, tab, on, session, *last); err != nil {
					break
				}
			}
			// The place was read when the last run ended. After a batch
			// of this run it is read again only for transactions, so the
			// search path is known for the first batch alone.
			var searchPath []string
			if last == nil {
				searchPath = session.place.SearchPath
			}
			last = &sentBatch
			receiver := &receiver{engine: e, tab: tab, run: on, batch: batch, sent: sentBatch, parameters: sent.batches[i], chosen: chosen, database: database, target: target, searchPath: searchPath}
			err = e.send(ctx, session, receiver)
			e.noteStructure(on, target.dialect(), ranInBatch(sentBatch, receiver.reached, err, receiver.errorLine, receiver.errorStart), database)
			database = receiver.database
			if err != nil || e.hasFailed(on) {
				break
			}
		}
		if err != nil || e.hasFailed(on) {
			if left := len(batches) - i - 1; left > 0 {
				e.say(on, "%s after this one not sent.", counted(left, "batch was", "batches were"))
			}
			break
		}
	}
	return e.settle(ctx, tab, on, session, err)
}

func counted(count int, one, many string) string {
	if count == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", count, many)
}

func (e *Engine) hasFailed(on *run) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return on.failed
}

// refused adds what stops the text to the run, and reports whether anything
// does.
func (e *Engine) refused(tab *tab, on *run, target Target, chosen chosenText, sent valued) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if right := e.right(target); !right.Allow {
		on.failed = true
		on.add(api.RunMessage{Text: right.Reason, Error: true, Refused: true})
		return true
	}
	findings := refusals(target, tab.mode, tab.transaction != nil, sent.text)
	for _, finding := range findings {
		on.failed = true
		start, end := sent.original(finding.Start), sent.original(finding.End)
		on.add(chosen.locate(api.RunMessage{Text: finding.Message, Error: true, Refused: true}, start, end))
	}
	return len(findings) > 0
}

// tellOfParameters says what changes when a batch is sent with parameters:
// the server runs it through sp_executesql, as a batch of its own inside the
// session's.
func (e *Engine) tellOfParameters(on *run, batch sqltext.Batch) {
	if !batch.Dialect().IsTSQL() {
		return // only SQL Server runs a batch with parameters as one of its own
	}
	for _, statement := range batch.Statements {
		setting := statement.First == "SET" && len(statement.Tokens) > 1 && statement.Tokens[1].Kind != sqltext.Variable
		temporary := statement.First == "CREATE" && slices.ContainsFunc(statement.Tokens, func(token sqltext.Token) bool { return strings.HasPrefix(token.Name, "#") })
		if statement.First == "USE" || setting || temporary || beginsTransaction(statement) || endsTransaction(statement) {
			e.say(on, "This batch is sent with parameters, so the server runs it through sp_executesql. A USE, a SET or a temporary table in it lasts only until the batch ends, and a transaction that it begins or ends makes the server report error 266.")
			return
		}
	}
}

// errEnoughRows is why a batch is cancelled when nothing of it is needed any
// more.
var errEnoughRows = errors.New("enough rows")

// send opens a transaction if the tab's mode wants one, and runs one batch.
func (e *Engine) send(ctx context.Context, session *openSession, receiver *receiver) error {
	if err := e.beginIfWanted(ctx, session, receiver); err != nil {
		return err
	}
	e.noteStatements(receiver)
	batchCtx, stopBatch := context.WithCancelCause(ctx)
	defer stopBatch(nil)
	if e.canBeCutShort(receiver.tab, session, receiver.sent) {
		receiver.enough = func() { stopBatch(errEnoughRows) }
	}
	err := session.runBatch(batchCtx, m.QueryBatch{Text: receiver.sent.Text, Parameters: receiver.parameters}, receiver)
	receiver.reached = err != errNoParameters
	receiver.end()
	if context.Cause(batchCtx) == errEnoughRows && !isLost(err) {
		return nil
	}
	return err
}

// errNoParameters is why a batch with parameters is not sent on a session
// that cannot send them.
var errNoParameters = errors.New("this connection cannot send parameters yet, so the batch was not sent")

// runBatch sends a batch, with its parameters if it has any.
func (s *openSession) runBatch(ctx context.Context, batch m.QueryBatch, receive m.QueryReceiver) error {
	if len(batch.Parameters) == 0 {
		return s.Run(ctx, batch.Text, receive)
	}
	runner, ok := s.QuerySession.(m.ParameterRunner)
	if !ok {
		return errNoParameters
	}
	return runner.RunWith(ctx, batch, receive)
}

// noteStatements remembers what a batch is about to do to the transaction.
func (e *Engine) noteStatements(receiver *receiver) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if receiver.tab.mode != api.KeepAtOnce && slices.ContainsFunc(receiver.batch.Statements, sqltext.Statement.MovesSequence) {
		receiver.run.add(api.RunMessage{Text: "NEXT VALUE FOR moves the sequence on at once. A rollback does not take that back."})
	}
	for _, statement := range receiver.batch.Statements {
		switch {
		case statement.First == "COMMIT", statement.First == "END" && !statement.Dialect().IsTSQL():
			receiver.run.commits = true
		case statement.First == "ROLLBACK" && !(statement.Has("TO") && !statement.Dialect().IsTSQL()), statement.First == "ABORT":
			receiver.run.rollsBack = true
		case isPartOf(statement, "CATCH"):
			receiver.run.catches = true
		case receiver.tab.transaction != nil && statement.MayChange():
			receiver.tab.transaction.look = changedRows(receiver.chosen.text, statement)
		}
	}
}

// canBeCutShort reports a batch that can be cancelled as soon as enough rows
// are there: nothing follows in it, it changes nothing, and the cancel would
// not undo an open transaction. Other batches are read to their end.
func (e *Engine) canBeCutShort(tab *tab, session *openSession, batch sqltext.Batch) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	onlyStatement := len(batch.Statements) == 1 && !batch.Statements[0].MayChange()
	return onlyStatement && (tab.transaction == nil || !session.place.CancelRollsBack)
}

// settleWithin is how long the server gets to say where a session stands after
// a run. Nothing it is asked needs a lock.
const settleWithin = 15 * time.Second

// settle finds out how the run ended and what the session holds now. The
// server is asked: a session that answers has finished everything before, also
// something that was cancelled.
func (e *Engine) settle(ctx context.Context, tab *tab, on *run, session *openSession, runErr error) api.RunState {
	stopped := ctx.Err() != nil
	var place m.QueryPlace
	err := runErr
	if !isLost(runErr) {
		askCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleWithin)
		e.endProbe(askCtx, tab, on, session, runErr != nil)
		place, err = session.Place(askCtx)
		cancel()
	}
	if err != nil {
		return e.settleWithoutAnswer(tab, on, session, stopped, err)
	}
	e.adopt(tab, on, session, place)
	e.tellOfOpen(tab, on)
	e.tellOfOtherLogin(on, session)
	if runErr != nil && !stopped {
		e.sayError(on, wordsOf(runErr))
	}
	e.followUse(tab, on, session, place)
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case stopped && runErr != nil:
		on.add(api.RunMessage{Text: "The server confirmed that nothing of this runs any more. What had finished before that stays as it is."})
		return api.RunCancelled
	case on.failed:
		return api.RunFailed
	case stopped:
		return api.RunFinishedFirst
	}
	return api.RunDone
}

// tellOfOtherLogin says when the text has made the session act as somebody else,
// with EXECUTE AS. Such a session is not used again (fits).
func (e *Engine) tellOfOtherLogin(on *run, session *openSession) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !session.actsAsAnother() {
		return
	}
	until := "The next run gets a new session as " + session.login + "."
	if session.place.Transactions > 0 {
		until = "That lasts until the transaction has ended. After that the next run gets a new session as " + session.login + "."
	}
	on.add(api.RunMessage{Text: fmt.Sprintf("This session now acts as %s. %s", session.place.Stamp.Principal, until)})
}

// followUse moves the tab to the database that the session is in after a USE,
// if it is one that the list knows. Otherwise the next run goes back.
func (e *Engine) followUse(tab *tab, on *run, session *openSession, place m.QueryPlace) {
	name := place.Stamp.Evidence.Name
	if name == session.target.Ref.Name {
		return
	}
	target, err := e.targetNamed(session.target, name)
	if err == nil {
		err = e.host.CheckPlace(target, place)
	}
	if err != nil {
		e.say(on, "The text ended in %s, where this tab cannot stay: %s The next run starts in %s again.", name, wordsOf(err), session.target.Ref.Name)
		return
	}
	e.mu.Lock()
	tab.database, session.target = target.Ref.ID, target
	e.mu.Unlock()
	e.say(on, "This tab is now in %s.", name)
}

// targetNamed returns a neighbour as a target.
func (e *Engine) targetNamed(from Target, name string) (Target, error) {
	for _, neighbour := range from.Neighbours {
		if neighbour.Name == name {
			return e.host.Target(from.Ref.Profile, neighbour.ID)
		}
	}
	return Target{}, errors.New("the list has no database of this name")
}

// settleWithoutAnswer ends a run whose session does not answer any more.
func (e *Engine) settleWithoutAnswer(tab *tab, on *run, session *openSession, stopped bool, err error) api.RunState {
	e.sayError(on, wordsOf(err)+" The session was closed.")
	e.afterFailure(tab, session, &m.Error{Kind: m.ErrInterrupted, Message: err.Error()})
	if stopped || isLost(err) {
		return api.RunUnknown
	}
	return api.RunFailed
}

// afterFailure closes the session if the error means that it is of no use, and
// lets the host look after the connection.
func (e *Engine) afterFailure(tab *tab, session *openSession, err error) {
	if session == nil || !isLost(err) {
		return
	}
	e.dropSession(tab, session)
	e.host.SessionLost(session.target)
}
