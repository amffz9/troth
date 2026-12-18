package query

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
)

// applyEdit sends a planned change and finds out what became of it. Nothing
// is sent unless every statement of it passes the gate.
func (e *Engine) applyEdit(ctx context.Context, tab *tab, plan *editPlan) {
	on := plan.run
	e.addToRun(on, api.RunMessage{Text: plan.shown, Code: true})
	target, err := e.host.Target(tab.profile, tab.database)
	if err != nil {
		e.addToRun(on, api.RunMessage{Text: wordsOf(err), Error: true})
		return
	}
	e.mu.Lock()
	mode, open := tab.mode, tab.transaction
	e.mu.Unlock()
	texts := []string{plan.change.Text, plan.reread}
	if open != nil {
		texts = append(texts, "SAVE TRANSACTION "+savepointName+";", "ROLLBACK TRANSACTION "+savepointName+";")
	}
	if e.editRefused(on, target, mode, texts) {
		return
	}
	if open != nil && open.onlyRollback {
		e.addToRun(on, api.RunMessage{Text: "An error has left the open transaction one that can only be rolled back. Roll it back first; nothing was sent.", Error: true})
		return
	}
	session, err := e.acquire(ctx, tab, target)
	if err != nil {
		e.addToRun(on, api.RunMessage{Text: wordsOf(err) + " Nothing was sent.", Error: true})
		e.afterFailure(tab, session, err)
		return
	}
	if _, ok := session.QuerySession.(m.ParameterRunner); !ok {
		e.addToRun(on, api.RunMessage{Text: "This connection cannot change rows here yet. Nothing was sent.", Error: true})
		return
	}
	edit := &editRun{engine: e, tab: tab, plan: plan, session: session, ctx: ctx, own: open == nil, mode: mode}
	if err := edit.start(); err != nil {
		e.addToRun(on, api.RunMessage{Text: wordsOf(err) + " Nothing was changed.", Error: true})
		e.afterFailure(tab, session, err)
		return
	}
	edit.change()
	if !isLost(edit.lost) {
		e.settleEdit(ctx, tab, on, session)
	}
}

// editRun is one change under way.
type editRun struct {
	engine  *Engine
	tab     *tab
	plan    *editPlan
	session *openSession
	ctx     context.Context
	own     bool // Troth began a transaction for this change alone
	mode    api.TransactionMode
	lost    error
}

// start begins a transaction of the change's own, or marks a savepoint in
// the one that is open, so that the change can be undone alone.
func (r *editRun) start() error {
	if r.own {
		return r.session.Begin(r.ctx)
	}
	_, err := r.send(m.QueryBatch{Text: "SAVE TRANSACTION " + savepointName + ";"})
	return err
}

// change sends the change and keeps it only if it changed one row.
func (r *editRun) change() {
	plan, e := r.plan, r.engine
	heard, err := r.send(plan.change)
	rows, identity := heard.count()
	shown := plan.source.shown()
	switch {
	case err != nil:
		r.lost = err
		e.addToRun(plan.run, api.RunMessage{Text: wordsOf(err), Error: true})
		r.undo("")
	case heard.failed:
		r.undo("Nothing was changed.")
	case rows == 0 && plan.kind == api.EditInsert:
		r.undo("The server added no row.")
	case rows == 0:
		r.undo(fmt.Sprintf("No row of %s has this key any more, so nothing was changed.", shown))
	case rows > 1:
		r.undo(fmt.Sprintf("%d rows of %s have this key, not one, so Troth undid the change.", rows, shown))
	default:
		r.keep(identity)
	}
}

// undo takes the change back: the whole transaction if Troth began it for
// the change, else back to the savepoint, which leaves earlier work alone.
func (r *editRun) undo(why string) {
	if isLost(r.lost) {
		r.engine.afterFailure(r.tab, r.session, r.lost)
		return
	}
	// Also after a cancel: what was sent must be taken back.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), settleWithin)
	defer cancel()
	var err error
	if r.own {
		err = r.session.Rollback(ctx)
	} else {
		_, err = r.sendWithin(ctx, m.QueryBatch{Text: "ROLLBACK TRANSACTION " + savepointName + ";"})
	}
	if err != nil {
		why = strings.TrimSpace(why + " Troth could not undo it: " + wordsOf(err) + " Look at the open transaction before you commit it.")
	}
	if why != "" {
		r.engine.addToRun(r.plan.run, api.RunMessage{Text: why, Error: true})
	}
}

// keep commits a change that was to be kept at once, or leaves it in the
// open transaction, and shows the row as the server now has it.
func (r *editRun) keep(identity string) {
	plan, e := r.plan, r.engine
	done := map[api.RowEditKind]string{api.EditUpdate: "changed", api.EditDelete: "deleted", api.EditInsert: "added"}[plan.kind]
	said := fmt.Sprintf("1 row of %s %s", plan.source.shown(), done)
	switch {
	case r.own && r.mode == api.KeepAtOnce:
		if err := r.session.Commit(context.WithoutCancel(r.ctx)); err != nil {
			e.addToRun(plan.run, api.RunMessage{Text: "The server did not commit the change: " + wordsOf(err) + " Look at the row before you change it again.", Error: true})
			return
		}
		said += " and kept."
	case r.own:
		e.mu.Lock()
		if r.tab.session == r.session {
			r.tab.transaction = &transaction{since: e.host.Now(), rows: 1, look: plan.look}
		}
		e.mu.Unlock()
		said += ". Troth opened a transaction for it: nothing is kept until you commit."
	default:
		e.mu.Lock()
		if open := r.tab.transaction; open != nil {
			open.rows++
			open.look = plan.look
		}
		e.mu.Unlock()
		said += ", not kept before you commit."
	}
	e.addToRun(plan.run, api.RunMessage{Text: said})
	r.showNow(identity)
}

// showNow updates the held result: it reads the row back by its key.
func (r *editRun) showNow(identity string) {
	plan, e := r.plan, r.engine
	if plan.kind == api.EditDelete {
		e.mu.Lock()
		plan.held.removeRow(plan.row)
		e.mu.Unlock()
		return
	}
	if plan.reread == "" || (plan.identity >= 0 && identity == "") {
		e.addToRun(plan.run, api.RunMessage{Text: "Troth cannot find the row again by its key, so the result does not show it as it is now. Run the query again to see it."})
		return
	}
	var params []m.QueryParameter
	for i, key := range plan.key {
		if i == plan.identity {
			key.param.Text = identity
		}
		params = append(params, key.param)
	}
	heard, err := r.send(m.QueryBatch{Text: plan.reread, Parameters: params})
	if err != nil || heard.failed || len(heard.rows) != 1 {
		e.addToRun(plan.run, api.RunMessage{Text: "Troth could not read the row back, so the result does not show it as it is now."})
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	values := make([]m.QueryValue, len(plan.held.columns))
	read := map[string]m.QueryValue{}
	for i, column := range heard.columns {
		read[strings.ToLower(column.Name)] = heard.rows[0][i]
	}
	for i, column := range plan.source.columns {
		switch {
		case column != nil:
			values[i] = read[strings.ToLower(column.Name)]
		case plan.kind == api.EditUpdate:
			values[i] = plan.held.rows[plan.row][i] // not the table's, so not read again
		}
	}
	if plan.kind == api.EditInsert {
		plan.held.addRow(values)
	} else {
		plan.held.setRow(plan.row, values)
	}
}

// send runs one statement of the change, checked by the gate beforehand.
func (r *editRun) send(batch m.QueryBatch) (*editHeard, error) { return r.sendWithin(r.ctx, batch) }

func (r *editRun) sendWithin(ctx context.Context, batch m.QueryBatch) (*editHeard, error) {
	heard := &editHeard{engine: r.engine, run: r.plan.run}
	err := r.session.runBatch(ctx, batch, heard)
	return heard, err
}

// editRefused checks every statement of a change at the gate, before any is
// sent.
func (e *Engine) editRefused(on *run, target Target, mode api.TransactionMode, texts []string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if right := e.right(target); !right.Allow {
		on.add(api.RunMessage{Text: right.Reason, Error: true, Refused: true})
		return true
	}
	refused := false
	for _, text := range texts {
		if text == "" {
			continue
		}
		for _, finding := range refusals(target, mode, text) {
			on.add(api.RunMessage{Text: finding.Message, Error: true, Refused: true})
			refused = true
		}
	}
	return refused
}

// settleEdit asks the server where the session stands after a change.
func (e *Engine) settleEdit(ctx context.Context, tab *tab, on *run, session *openSession) {
	askCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleWithin)
	place, err := session.Place(askCtx)
	cancel()
	if err != nil {
		e.addToRun(on, api.RunMessage{Text: wordsOf(err) + " The session was closed.", Error: true})
		e.afterFailure(tab, session, &m.Error{Kind: m.ErrInterrupted, Message: err.Error()})
		return
	}
	e.adopt(tab, on, session, place)
	e.tellOfOpen(tab, on)
}

func (e *Engine) finishEdit(tab *tab, on *run) {
	e.mu.Lock()
	on.editing = ""
	if tab.busy == editing {
		tab.busy, tab.cancel = idle, nil
	}
	e.mu.Unlock()
	e.changed(tab)
}

func (e *Engine) addToRun(on *run, message api.RunMessage) {
	e.mu.Lock()
	defer e.mu.Unlock()
	on.add(message)
}

// editHeard takes in the answer to a statement of a change: the server's
// messages go to the run, the rows are kept here.
type editHeard struct {
	engine  *Engine
	run     *run
	columns []m.QueryColumn
	rows    [][]m.QueryValue
	failed  bool
}

func (h *editHeard) Columns(columns []m.QueryColumn) { h.columns, h.rows = columns, nil }
func (h *editHeard) Row(values []m.QueryValue) bool {
	h.rows = append(h.rows, values)
	return len(h.rows) < 2
}
func (h *editHeard) Affected(int64)  {}
func (h *editHeard) Database(string) {}
func (h *editHeard) Message(message m.QueryMessage) {
	h.failed = h.failed || message.Error
	text := message.Text
	if message.Procedure != "" {
		text += " (in " + message.Procedure + ")"
	}
	h.engine.addToRun(h.run, api.RunMessage{Text: text, Error: message.Error})
}

// count reads the SELECT after a change: the rows it changed, and the
// identity value it made.
func (h *editHeard) count() (int64, string) {
	if len(h.rows) == 0 || len(h.rows[0]) < 2 || h.rows[0][0] == nil {
		return 0, ""
	}
	rows, _ := strconv.ParseInt(*h.rows[0][0], 10, 64)
	identity := ""
	if h.rows[0][1] != nil {
		identity = *h.rows[0][1]
	}
	return rows, identity
}

// setRow, addRow and removeRow change the held rows of a result. A value
// that is too long is cut, as when it was first read. The caller holds e.mu.
func (r *result) setRow(index int, values []m.QueryValue) {
	r.cut = deleteCut(r.cut, index)
	r.rows[index] = r.cutRow(index, values)
	r.changes++
}

func (r *result) addRow(values []m.QueryValue) {
	r.rows = append(r.rows, r.cutRow(len(r.rows), values))
	r.changes++
}

func (r *result) removeRow(index int) {
	r.cut = deleteCut(r.cut, index)
	for i := range r.cut {
		if r.cut[i].Row > index {
			r.cut[i].Row--
		}
	}
	r.rows = append(r.rows[:index:index], r.rows[index+1:]...)
	r.changes++
}

func deleteCut(cut []api.CutValue, row int) []api.CutValue {
	var kept []api.CutValue
	for _, value := range cut {
		if value.Row != row {
			kept = append(kept, value)
		}
	}
	return kept
}

func (r *result) cutRow(index int, values []m.QueryValue) []m.QueryValue {
	for column, value := range values {
		if value != nil && len(*value) > maxValueLength {
			r.cut = append(r.cut, api.CutValue{Row: index, Column: column, Length: len([]rune(*value))})
			short := strings.ToValidUTF8((*value)[:maxValueLength], "")
			values[column] = &short
		}
	}
	return values
}
