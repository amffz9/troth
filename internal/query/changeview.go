package query

import (
	"slices"
	"strings"

	"troth/internal/api"
	"troth/internal/change"
	m "troth/internal/model"
)

// What the window sees of structure changes, made alike for the real core and
// the demo.

// ChangePlace is the database a change is for, in words.
type ChangePlace struct {
	Engine     m.EngineInfo
	Connection string
	Server     string
	Database   string
	// Refused says why no change runs there now (ChangeRefusal).
	Refused string
	// Runs is set when Troth runs this engine's plans.
	Runs bool
}

// ChangeOptionsOf writes the choices of the change forms.
func ChangeOptionsOf(d change.Dialect, place ChangePlace, names *m.NamesAndEdges) api.ChangeOptions {
	options := api.ChangeOptions{
		Engine: place.Engine.ID, EngineName: place.Engine.Name, Connection: place.Connection, Database: place.Database,
		Refused: place.Refused, Runs: place.Runs, Types: d.Types(), Features: d.Features(),
		Schemas: []string{}, Tables: []api.ChangeTable{},
	}
	for _, support := range d.Operations() {
		support.Title = change.Words[support.Kind]
		options.Operations = append(options.Operations, support)
	}
	if names == nil {
		return options
	}
	options.DefaultSchema = names.DefaultSchema
	for _, schema := range names.Schemas {
		options.Schemas = append(options.Schemas, schema.Name)
	}
	for _, object := range names.Objects {
		if object.Key.Class != m.ClassTable {
			continue
		}
		table := api.ChangeTable{Schema: object.Schema, Name: object.Name, Columns: []string{}, Primary: []string{}}
		outline := names.Outlines[object.Key]
		for _, column := range outline.Columns {
			table.Columns = append(table.Columns, column.Name)
		}
		for _, key := range outline.Keys {
			if key.Primary {
				table.Primary = slices.Clone(key.Columns)
			}
		}
		options.Tables = append(options.Tables, table)
	}
	slices.SortFunc(options.Tables, func(a, b api.ChangeTable) int {
		return strings.Compare(strings.ToLower(a.Schema+"."+a.Name), strings.ToLower(b.Schema+"."+b.Name))
	})
	return options
}

// PlanViewOf shows a plan, or the problems with its inputs, for review.
func PlanViewOf(plan change.Plan, problems []change.Problem, place ChangePlace, id api.PlanID) api.PlanView {
	view := api.PlanView{
		ID: id, Title: plan.Title, Connection: place.Connection, Server: place.Server, Database: place.Database,
		Engine: place.Engine.Name, Mark: plan.Mark, Why: plan.Why, Warnings: plan.Warnings, Steps: plan.Steps,
		Script: plan.Script, Reverse: plan.Reverse, ReverseNote: plan.ReverseNote, Problems: problems,
	}
	if view.Warnings == nil {
		view.Warnings = []string{}
	}
	if view.Steps == nil {
		view.Steps = []change.Step{}
	}
	if view.Problems == nil {
		view.Problems = []change.Problem{}
	}
	switch {
	case len(problems) > 0:
		view.NoRun = "Some inputs cannot be used; they are marked."
	case plan.Mark == change.ScriptOnly:
		view.NoRun = plan.Why
	case plan.Mark == change.Unsupported:
		view.NoRun = plan.Why
	case !place.Runs:
		view.NoRun = "Troth runs changes on SQL Server only in this version. Copy the script, or open it in a query tab."
	case place.Refused != "":
		view.NoRun = place.Refused
	case id == "":
		view.NoRun = "This plan cannot be kept to run."
	default:
		view.CanRun = true
	}
	return view
}
