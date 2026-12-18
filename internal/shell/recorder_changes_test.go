package shell

import (
	"context"

	"troth/internal/api"
	"troth/internal/change"
	m "troth/internal/model"
)

// The recorder's structure-change methods. See recorder_test.go.

var _ api.Changes = (*recorder)(nil)

func (r *recorder) ChangeOptions(_ context.Context, id m.ProfileID, db m.DatabaseID) (api.ChangeOptions, error) {
	return api.ChangeOptions{Database: "ChangeOptions"}, r.note("ChangeOptions", id, db)
}

func (r *recorder) PlanChange(_ context.Context, id m.ProfileID, db m.DatabaseID, wanted change.Change) (api.PlanView, error) {
	table := ""
	if wanted.Table != nil {
		table = wanted.Table.ID
	}
	column := ""
	if wanted.AddColumn != nil {
		column = wanted.AddColumn.Name + " " + wanted.AddColumn.Type
	}
	return api.PlanView{Title: "PlanChange"}, r.note("PlanChange", id, db, wanted.Kind, table, column)
}

func (r *recorder) RunPlan(_ context.Context, plan api.PlanID) (api.PlanOutcome, error) {
	return api.PlanOutcome{Summary: "RunPlan"}, r.note("RunPlan", plan)
}

func (r *recorder) DiscardPlan(_ context.Context, plan api.PlanID) error {
	return r.note("DiscardPlan", plan)
}
