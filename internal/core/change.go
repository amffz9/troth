package core

import (
	"context"
	"errors"
	"fmt"

	"troth/internal/api"
	"troth/internal/change"
	"troth/internal/dialect/dialects"
	m "troth/internal/model"
	"troth/internal/query"
)

// Changes of structure (api.Changes). A plan is written from the table as it
// is read at that moment, never from what was held before; the query engine
// keeps it and runs it (internal/query/plans.go). After a change that may
// have been kept, the names of the database and the table are read again,
// so that the tree and completion show what is there.

var _ api.Changes = (*Core)(nil)

// serverVersion returns the version the connection's server gave of itself,
// or "" when none is known.
func (c *Core) serverVersion(profileID m.ProfileID) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if profile := c.profiles[profileID]; profile != nil && profile.server != nil {
		return profile.server.Version
	}
	return ""
}

// changePlace finds the dialect of a database's engine, and the database in
// words. Its Refused is filled in by the caller, outside c.mu.
func (c *Core) changePlace(profileID m.ProfileID, databaseID m.DatabaseID) (change.Dialect, query.ChangePlace, *m.NamesAndEdges, m.Coverage, error) {
	c.mu.Lock()
	profile, database, err := c.dbLocked(profileID, databaseID)
	if err != nil {
		c.mu.Unlock()
		return nil, query.ChangePlace{}, nil, "", err
	}
	engine, _ := m.EngineOf(profile.settings.Engine)
	place := query.ChangePlace{Engine: engine, Connection: profile.settings.Label, Database: database.name, Runs: dialects.Runs(engine.ID)}
	if profile.server != nil {
		place.Server = profile.server.ServerName
	}
	var names *m.NamesAndEdges
	if row, _ := classify(profile, database); row != rowIdentity && row != rowUnknown && database.names != nil && database.names.hasData {
		names = database.names.names
	}
	coverage := database.coverage
	c.mu.Unlock()
	dialect, ok := dialects.For(engine.ID)
	if !ok {
		return nil, place, nil, "", fmt.Errorf("Troth cannot write changes for %s", engine.Name)
	}
	place.Refused = c.Engine.ChangeRefusal(profileID, databaseID)
	return dialect, place, names, coverage, nil
}

func (c *Core) ChangeOptions(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID) (api.ChangeOptions, error) {
	dialect, place, names, _, err := c.changePlace(profileID, databaseID)
	if err != nil {
		return api.ChangeOptions{}, err
	}
	return query.ChangeOptionsOf(dialect, place, names), nil
}

// PlanChange reads the table again and writes the change from what the server
// says now.
func (c *Core) PlanChange(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID, wanted change.Change) (api.PlanView, error) {
	dialect, place, _, coverage, err := c.changePlace(profileID, databaseID)
	if err != nil {
		return api.PlanView{}, err
	}
	at := change.Current{Database: place.Database, Coverage: coverage, ServerVersion: c.serverVersion(profileID)}
	readAt := ""
	if wanted.Kind != change.CreateTable && wanted.Table != nil {
		if wanted.Table.DB != databaseID {
			return api.PlanView{}, errors.New("the table is not in this database")
		}
		view, err := c.readDetail(ctx, profileID, *wanted.Table, false, byUser)
		if err != nil {
			return api.PlanView{}, err
		}
		if why := freshlyRead(view); why != "" && view.Detail != nil {
			// The table was read, but the names it is checked against are
			// older: read them, with the foreign keys, and the table again.
			if _, err := c.loadNames(ctx, profileID, databaseID, byUser, true, false); err != nil {
				return api.PlanView{}, err
			}
			if view, err = c.readDetail(ctx, profileID, *wanted.Table, false, byUser); err != nil {
				return api.PlanView{}, err
			}
		}
		if why := freshlyRead(view); why != "" {
			return query.PlanViewOf(change.Plan{Title: change.Words[wanted.Kind]}, []change.Problem{{Text: why}}, place, ""), nil
		}
		at.Detail, at.ForeignKeys, at.ReferencedBy = view.Detail, view.ForeignKeys, view.ReferencedBy
		if view.Unit.Mark.At != nil {
			readAt = view.Unit.Mark.At.Format("15:04:05")
		}
	}
	plan, problems := dialect.Plan(wanted, at)
	if len(problems) > 0 {
		plan.Title = change.Title(wanted, at)
		return query.PlanViewOf(plan, problems, place, ""), nil
	}
	var id api.PlanID
	if plan.Mark == change.Direct && place.Runs && place.Refused == "" {
		stamp := ""
		var check func(context.Context) string
		if at.Detail != nil {
			stamp = at.Detail.Object.ModifiedHint
			check = c.tableCheck(place.Engine.ID, profileID, *wanted.Table, at.Detail)
		}
		if id, err = c.Engine.KeepPlan(profileID, databaseID, wanted, plan, stamp, check); err != nil {
			return api.PlanView{}, err
		}
	}
	view := query.PlanViewOf(plan, nil, place, id)
	view.ReadAt = readAt
	return view, nil
}

// freshlyRead says why a table's detail cannot be planned from, or returns "".
// Only a read that has just succeeded counts: a plan from older content would
// show SQL for a table that may not be there any more.
func freshlyRead(view api.ObjectView) string {
	name := "the table"
	if view.Detail != nil {
		name = change.Shown(view.Detail.Object.Schema, view.Detail.Object.Name)
	}
	switch {
	case view.Detail == nil && view.Unit.Error != "":
		return fmt.Sprintf("Troth could not read %s just now: %s", name, view.Unit.Error)
	case view.Detail == nil:
		return fmt.Sprintf("Troth could not read %s just now.", name)
	case view.Unit.State != api.UnitRead || view.Unit.Mark.Kind == api.MarkStale || view.Unit.Mark.Kind == api.MarkInconsistent:
		why := view.Unit.Error
		if why == "" && len(view.Unit.Mark.Reasons) > 0 {
			why = view.Unit.Mark.Reasons[0]
		}
		return fmt.Sprintf("Troth could not read %s just now, so it does not plan from what it read before. %s", name, why)
	}
	return ""
}

// RunPlan runs a plan once, then reads again what it changed.
func (c *Core) RunPlan(ctx context.Context, id api.PlanID) (api.PlanOutcome, error) {
	if err := c.enter(); err != nil {
		return api.PlanOutcome{}, err
	}
	defer c.leave()
	kept, err := c.Engine.TakePlan(id)
	if err != nil {
		return api.PlanOutcome{State: api.OutcomeRefused, Summary: sentenceOf(err), Replan: true, Steps: []api.StepOutcome{}}, nil
	}
	outcome := c.Engine.RunKeptPlan(ctx, kept)
	switch outcome.State {
	case api.OutcomeCommitted, api.OutcomePartly, api.OutcomeUnknown:
		outcome.Refreshed = c.readAfterChange(ctx, kept)
	}
	return outcome, nil
}

// readAfterChange reads the names of the database again, and the table.
func (c *Core) readAfterChange(ctx context.Context, kept *query.KeptPlan) string {
	names, err := c.loadNames(ctx, kept.Profile, kept.Database, byUser, true, true)
	if err != nil {
		return "Troth could not read the names again: " + sentenceOf(err)
	}
	if names.Database.Names.State != api.UnitRead {
		return "Troth could not read the names again. " + names.Database.Names.Error
	}
	if kept.Table == nil {
		return "The names of " + names.Database.Name + " were read again."
	}
	view, err := c.readDetail(ctx, kept.Profile, *kept.Table, false, byUser)
	switch {
	case err != nil:
		return "The names were read again, but not the table: " + sentenceOf(err)
	case view.Detail == nil && view.Unit.Error != "":
		return "The names were read again. " + view.Unit.Error
	}
	return "The names of " + names.Database.Name + " and the table were read again."
}

func sentenceOf(err error) string {
	text := err.Error()
	if text == "" {
		return text
	}
	if last := text[len(text)-1]; last != '.' && last != '?' && last != '!' {
		text += "."
	}
	return upperFirst(text)
}

func upperFirst(text string) string {
	runes := []rune(text)
	if len(runes) > 0 && runes[0] >= 'a' && runes[0] <= 'z' {
		runes[0] -= 'a' - 'A'
	}
	return string(runes)
}
