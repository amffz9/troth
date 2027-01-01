package shell

import (
	"context"
	"errors"
	"fmt"

	"troth/internal/api"
	m "troth/internal/model"
)

// recorder is a core that does nothing but write down each call with its
// arguments, and answer with a value that names the method. A test can then
// check both what reached the core and what came back.
type recorder struct {
	calls []string
	fail  bool // methods that can fail answer with an error as well
}

var _ api.Core = (*recorder)(nil)

// note records one call, for example "Names(p, d)".
func (r *recorder) note(method string, args ...any) error {
	call := method + "("
	for i, arg := range args {
		if i > 0 {
			call += ", "
		}
		call += fmt.Sprint(arg)
	}
	r.calls = append(r.calls, call+")")
	if r.fail {
		return errors.New(method + " refused")
	}
	return nil
}

// labelled is a connection view whose label names the method that made it.
func labelled(method string) api.ConnectionView {
	return api.ConnectionView{Profile: m.Profile{Label: method}}
}

func (r *recorder) Connections(context.Context) []api.ConnectionView {
	_ = r.note("Connections")
	return []api.ConnectionView{labelled("Connections")}
}

func (r *recorder) Engines(context.Context) []m.EngineInfo {
	_ = r.note("Engines")
	return []m.EngineInfo{{ID: "Engines"}}
}

func (r *recorder) SaveConnection(_ context.Context, in api.ProfileInput) (api.ConnectionView, error) {
	return labelled("SaveConnection"), r.note("SaveConnection", in.Profile.Label, in.Password, in.SavePassword)
}

func (r *recorder) DeleteConnection(_ context.Context, id m.ProfileID) error {
	return r.note("DeleteConnection", id)
}

func (r *recorder) Connect(_ context.Context, id m.ProfileID, password string) (api.ConnectionView, error) {
	return labelled("Connect"), r.note("Connect", id, password)
}

func (r *recorder) ConnectAtStart(context.Context) int { return 0 } // for the program, not the window

func (r *recorder) Disconnect(_ context.Context, id m.ProfileID) error {
	return r.note("Disconnect", id)
}

func (r *recorder) RefreshServer(_ context.Context, id m.ProfileID) (api.ConnectionView, error) {
	return labelled("RefreshServer"), r.note("RefreshServer", id)
}

func (r *recorder) AcceptCertificate(_ context.Context, id m.ProfileID, presented string) (api.ConnectionView, error) {
	return labelled("AcceptCertificate"), r.note("AcceptCertificate", id, presented)
}

func (r *recorder) AcceptDatabases(_ context.Context, id m.ProfileID, items []api.AcceptItem) (api.ConnectionView, error) {
	return labelled("AcceptDatabases"), r.note("AcceptDatabases", id, items)
}

func (r *recorder) SetDatabaseSettings(_ context.Context, id m.ProfileID, db m.DatabaseID, settings api.DatabaseSettings) error {
	return r.note("SetDatabaseSettings", id, db, settings)
}

func (r *recorder) Names(_ context.Context, id m.ProfileID, db m.DatabaseID) (api.NamesView, error) {
	return api.NamesView{Database: api.DatabaseView{Name: "Names"}}, r.note("Names", id, db)
}

func (r *recorder) LoadNames(_ context.Context, id m.ProfileID, db m.DatabaseID) (api.NamesView, error) {
	return api.NamesView{Database: api.DatabaseView{Name: "LoadNames"}}, r.note("LoadNames", id, db)
}

func (r *recorder) FocusGained(context.Context) { _ = r.note("FocusGained") }

func (r *recorder) OpenObject(_ context.Context, id m.ProfileID, key m.ObjectKey) (api.ObjectView, error) {
	return api.ObjectView{ReferencedByWording: "OpenObject"}, r.note("OpenObject", id, key.ID)
}

func (r *recorder) Object(_ context.Context, id m.ProfileID, key m.ObjectKey) (api.ObjectView, error) {
	return api.ObjectView{ReferencedByWording: "Object"}, r.note("Object", id, key.ID)
}

func (r *recorder) CloseObject(_ context.Context, id m.ProfileID, key m.ObjectKey) {
	_ = r.note("CloseObject", id, key.ID)
}

func (r *recorder) Source(_ context.Context, id m.ProfileID, key m.ObjectKey) (api.SourceView, error) {
	return api.SourceView{Definition: m.Definition{Text: "Source"}}, r.note("Source", id, key.ID)
}

func (r *recorder) LoadDetails(_ context.Context, id m.ProfileID, db m.DatabaseID) (api.DetailsLoaded, error) {
	return api.DetailsLoaded{Reason: "LoadDetails"}, r.note("LoadDetails", id, db)
}

func (r *recorder) StopLoadingDetails(_ context.Context, id m.ProfileID, db m.DatabaseID) error {
	return r.note("StopLoadingDetails", id, db)
}

func (r *recorder) Search(_ context.Context, query string, limit int) api.SearchView {
	_ = r.note("Search", query, limit)
	return api.SearchView{Coverage: "Search"}
}

func (r *recorder) Details(_ context.Context, id m.ProfileID, db m.DatabaseID, key *m.ObjectKey) (api.DetailsView, error) {
	return api.DetailsView{Title: "Details"}, r.note("Details", id, db, key.ID)
}

func (r *recorder) Verify(_ context.Context, id m.ProfileID, db m.DatabaseID) (api.VerifyView, error) {
	return api.VerifyView{Checks: []api.VerifyCheck{{ID: "Verify"}}}, r.note("Verify", id, db)
}

func (r *recorder) Warnings(context.Context) []string {
	_ = r.note("Warnings")
	return []string{"Warnings"}
}

func (r *recorder) Subscribe(func(api.Event)) func() { return func() {} }
func (r *recorder) Close() error                     { return nil }
