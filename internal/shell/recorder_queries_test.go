package shell

import (
	"context"

	"troth/internal/api"
	m "troth/internal/model"
)

// The recorder's query methods. See recorder_test.go.

func tabNamed(method string) api.QueryView { return api.QueryView{DatabaseName: method} }

func (r *recorder) OpenQuery(_ context.Context, id m.ProfileID, db m.DatabaseID) (api.QueryView, error) {
	return tabNamed("OpenQuery"), r.note("OpenQuery", id, db)
}

func (r *recorder) Queries(context.Context) []api.QueryView {
	_ = r.note("Queries")
	return []api.QueryView{tabNamed("Queries")}
}

func (r *recorder) Query(_ context.Context, id api.QueryID) (api.QueryView, error) {
	return tabNamed("Query"), r.note("Query", id)
}

func (r *recorder) CloseQuery(_ context.Context, id api.QueryID, discard bool) error {
	return r.note("CloseQuery", id, discard)
}

func (r *recorder) MoveQuery(_ context.Context, id api.QueryID, profile m.ProfileID, db m.DatabaseID) (api.QueryView, error) {
	return tabNamed("MoveQuery"), r.note("MoveQuery", id, profile, db)
}

func (r *recorder) RunQuery(_ context.Context, id api.QueryID, input api.QueryInput) (api.QueryView, error) {
	return tabNamed("RunQuery"), r.note("RunQuery", id, input.Text, input.From, input.To, input.Limit)
}

func (r *recorder) StopQuery(_ context.Context, id api.QueryID) (api.QueryView, error) {
	return tabNamed("StopQuery"), r.note("StopQuery", id)
}

func (r *recorder) QueryRows(_ context.Context, id api.QueryID, wanted api.RowsWanted) (api.QueryRows, error) {
	return api.QueryRows{Cut: []api.CutValue{{Length: 77}}}, r.note("QueryRows", id, wanted.Run, wanted.Result, wanted.From, wanted.Count)
}

func (r *recorder) SetTransactionMode(_ context.Context, id api.QueryID, mode api.TransactionMode) (api.QueryView, error) {
	return tabNamed("SetTransactionMode"), r.note("SetTransactionMode", id, mode)
}

func (r *recorder) EndTransaction(_ context.Context, id api.QueryID, commit bool) (api.QueryView, error) {
	return tabNamed("EndTransaction"), r.note("EndTransaction", id, commit)
}

func (r *recorder) AllowQueries(_ context.Context, id api.QueryID) (api.QueryView, error) {
	return tabNamed("AllowQueries"), r.note("AllowQueries", id)
}

func (r *recorder) DismissNotice(_ context.Context, id api.QueryID) (api.QueryView, error) {
	return tabNamed("DismissNotice"), r.note("DismissNotice", id)
}

func (r *recorder) CompleteQuery(_ context.Context, id api.QueryID, wanted api.CompletionWanted) (api.Completion, error) {
	return api.Completion{Expected: "CompleteQuery"}, r.note("CompleteQuery", id, wanted.Text, wanted.At, wanted.FullNames)
}

func (r *recorder) SavedQueries(context.Context) (m.SavedQueries, error) {
	return m.SavedQueries{Queries: []m.SavedQuery{{Title: "SavedQueries"}}}, r.note("SavedQueries")
}

func (r *recorder) SaveQueries(_ context.Context, saved m.SavedQueries) error {
	return r.note("SaveQueries", saved.Off, saved.Queries[0].Text)
}
