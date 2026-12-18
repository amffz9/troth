package query

import (
	"context"
	"errors"
	"slices"

	"troth/internal/api"
	m "troth/internal/model"
)

// view is what the window sees of a tab. The caller holds e.mu.
func (t *tab) view(e *Engine, target Target) api.QueryView {
	view := api.QueryView{ID: t.id, Profile: t.profile, Database: t.database, DatabaseName: target.Ref.Name,
		Right: e.right(target), Transaction: api.TransactionView{Mode: t.mode}}
	if open := t.transaction; open != nil {
		since := open.since
		view.Transaction = api.TransactionView{Mode: t.mode, Open: true, Since: &since, Rows: open.rows, OnlyRollback: open.onlyRollback, Ending: open.ending}
	}
	if t.notice != nil {
		notice := *t.notice
		view.Notice = &notice
	}
	if t.run != nil {
		view.Run = t.run.view()
	}
	return view
}

func (r *run) view() *api.QueryRun {
	view := &api.QueryRun{Number: r.number, State: r.state, Waiting: r.waiting, Stopping: r.stopping, Began: r.began, Ended: r.ended,
		Limit: r.limit, Results: []api.QueryResult{}, Messages: append([]api.RunMessage{}, r.messages...)}
	for _, held := range r.results {
		shown := api.QueryResult{Columns: held.columns, Rows: len(held.rows), More: held.more,
			Database: held.database, MayBeElsewhere: held.mayBeElsewhere, NoSource: held.noSource, Changes: held.changes}
		if held.origin != nil {
			source := held.origin.view
			shown.Source = &source
		}
		view.Results = append(view.Results, shown)
	}
	view.Editing = r.editing
	return view
}

func (e *Engine) QueryRows(ctx context.Context, id api.QueryID, wanted api.RowsWanted) (api.QueryRows, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	tab, ok := e.tabs[id]
	if !ok {
		return api.QueryRows{}, errNoQuery
	}
	if tab.run == nil || tab.run.number != wanted.Run || wanted.Result < 0 || wanted.Result >= len(tab.run.results) {
		return api.QueryRows{}, errors.New("these rows are no longer held")
	}
	held := tab.run.results[wanted.Result]
	from := min(max(wanted.From, 0), len(held.rows))
	to := min(from+max(wanted.Count, 0), len(held.rows))
	rows := api.QueryRows{Rows: append([][]m.QueryValue{}, held.rows[from:to]...), Cut: []api.CutValue{}}
	rows.Cut = append(rows.Cut, slices.DeleteFunc(slices.Clone(held.cut), func(cut api.CutValue) bool { return cut.Row < from || cut.Row >= to })...)
	return rows, nil
}
