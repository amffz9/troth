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

func (r *recorder) QueryParameters(_ context.Context, id api.QueryID, input api.QueryInput) (api.ParameterView, error) {
	return api.ParameterView{Missing: "QueryParameters"}, r.note("QueryParameters", id, input.Text, input.From, input.To, len(input.Values))
}

func (r *recorder) RowActions(_ context.Context, id api.QueryID, row api.RowWanted) (api.RowActions, error) {
	return api.RowActions{Change: "RowActions"}, r.note("RowActions", id, row.Run, row.Result, row.Row)
}

func (r *recorder) FollowKey(_ context.Context, id api.QueryID, wanted api.FollowWanted) (api.FollowedKey, error) {
	return api.FollowedKey{Title: "FollowKey"}, r.note("FollowKey", id, wanted.Run, wanted.Result, wanted.Row, wanted.Link)
}

func (r *recorder) EditRow(_ context.Context, id api.QueryID, edit api.RowEdit) (api.QueryView, error) {
	return tabNamed("EditRow"), r.note("EditRow", id, edit.Run, edit.Result, edit.Row, edit.Kind, edit.Values)
}

func (r *recorder) ExportResult(_ context.Context, id api.QueryID, wanted api.ExportWanted) (api.Exported, error) {
	return api.Exported{Note: "ExportResult"}, r.note("ExportResult", id, wanted.Run, wanted.Result, wanted.Format, wanted.Path, wanted.Replace, wanted.BOM, wanted.Table)
}

func (r *recorder) ResultText(_ context.Context, id api.QueryID, wanted api.ExportWanted) (api.Exported, error) {
	return api.Exported{Note: "ResultText"}, r.note("ResultText", id, wanted.Run, wanted.Result, wanted.Format)
}
