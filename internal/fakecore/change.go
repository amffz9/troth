// Structure changes in the demo: plans are written by the real dialects from
// the demo's tables, and Run pretends to run them by making the change to the
// demo's structure, so that the window and its tests see the result.

package fakecore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"troth/internal/api"
	"troth/internal/change"
	"troth/internal/dialect/dialects"
	m "troth/internal/model"
	"troth/internal/query"
)

var _ api.Changes = (*Fake)(nil)

// changePlace is the dialect and the place in words, with what is held.
func (f *Fake) changePlace(id m.ProfileID, dbID m.DatabaseID) (change.Dialect, query.ChangePlace, *fakeDatabase, error) {
	f.mu.Lock()
	conn, err := f.conn(id)
	if err != nil {
		f.mu.Unlock()
		return nil, query.ChangePlace{}, nil, err
	}
	db, err := conn.db(dbID)
	if err != nil {
		f.mu.Unlock()
		return nil, query.ChangePlace{}, nil, err
	}
	engine, _ := m.EngineOf(conn.profile.Engine)
	place := query.ChangePlace{Engine: engine, Connection: conn.profile.Label, Server: conn.serverName(), Database: db.name, Runs: dialects.Runs(engine.ID)}
	f.mu.Unlock()
	dialect, ok := dialects.For(engine.ID)
	if !ok {
		return nil, place, nil, fmt.Errorf("Troth cannot write changes for %s", engine.Name)
	}
	place.Refused = f.Engine.ChangeRefusal(id, dbID)
	return dialect, place, db, nil
}

func (f *Fake) ChangeOptions(ctx context.Context, id m.ProfileID, dbID m.DatabaseID) (api.ChangeOptions, error) {
	dialect, place, db, err := f.changePlace(id, dbID)
	if err != nil {
		return api.ChangeOptions{}, err
	}
	f.mu.Lock()
	var names *m.NamesAndEdges
	if db.loaded {
		names = namesOf(db)
	}
	f.mu.Unlock()
	return query.ChangeOptionsOf(dialect, place, names), nil
}

func (f *Fake) PlanChange(ctx context.Context, id m.ProfileID, dbID m.DatabaseID, wanted change.Change) (api.PlanView, error) {
	dialect, place, db, err := f.changePlace(id, dbID)
	if err != nil {
		return api.PlanView{}, err
	}
	f.sleep(ctx, 1)
	f.mu.Lock()
	at := change.Current{Database: db.name, Coverage: db.coverage}
	stamp := ""
	if wanted.Kind != change.CreateTable && wanted.Table != nil {
		object := db.object(*wanted.Table)
		if object == nil || object.isGone() {
			f.mu.Unlock()
			return api.PlanView{}, errors.New("This table is not in the current name list. It may have been renamed or deleted since the names were read.")
		}
		if object.detail == nil {
			object.detail = genericDetail(db, object)
		}
		detail := *object.detail
		at.Detail = &detail
		for _, edge := range db.edges {
			if edge.From.State == m.EndResolved && edge.From.Key == object.obj.Key {
				at.ForeignKeys = append(at.ForeignKeys, edge)
			}
			if edge.To.State == m.EndResolved && edge.To.Key == object.obj.Key {
				at.ReferencedBy = append(at.ReferencedBy, edge)
			}
		}
		stamp = object.obj.ModifiedHint
	}
	f.mu.Unlock()
	plan, problems := dialect.Plan(wanted, at)
	if len(problems) > 0 {
		plan.Title = change.Title(wanted, at)
		return query.PlanViewOf(plan, problems, place, ""), nil
	}
	var planID api.PlanID
	if plan.Mark == change.Direct && place.Runs && place.Refused == "" {
		if planID, err = f.Engine.KeepPlan(id, dbID, wanted, plan, stamp, nil); err != nil {
			return api.PlanView{}, err
		}
	}
	return query.PlanViewOf(plan, nil, place, planID), nil
}

// RunPlan pretends to run a plan: it is refused as the real one would be, or
// its change is made to the demo's structure.
func (f *Fake) RunPlan(ctx context.Context, planID api.PlanID) (api.PlanOutcome, error) {
	kept, err := f.Engine.TakePlan(planID)
	if err != nil {
		return api.PlanOutcome{State: api.OutcomeRefused, Summary: "This plan has run, was put aside or is too old. Make it again.", Replan: true, Steps: []api.StepOutcome{}}, nil
	}
	outcome := api.PlanOutcome{Steps: make([]api.StepOutcome, len(kept.Plan.Steps))}
	for i, step := range kept.Plan.Steps {
		outcome.Steps[i] = api.StepOutcome{About: step.About, State: api.StepNotRun, Messages: []string{}}
	}
	refuse := func(why string, replan bool) (api.PlanOutcome, error) {
		outcome.State, outcome.Summary, outcome.Replan = api.OutcomeRefused, why, replan
		return outcome, nil
	}
	if why, replan := f.Engine.KeptRefusal(kept); why != "" {
		return refuse(why, replan)
	}
	f.sleep(ctx, 1)
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(kept.Profile)
	if err != nil {
		return refuse(err.Error(), false)
	}
	db, err := conn.db(kept.Database)
	if err != nil {
		return refuse(err.Error(), false)
	}
	outcome.Database = db.name
	var object *fakeObject
	if kept.Table != nil {
		object = db.object(*kept.Table)
		if object == nil || object.isGone() {
			return refuse("The table is not the table this plan was made from. Nothing was changed. Make the plan again.", true)
		}
		if object.obj.ModifiedHint != kept.Stamp {
			return refuse(fmt.Sprintf("%s has changed since this plan was made. Nothing was changed. Make the plan again.", change.Shown(object.obj.Schema, object.obj.Name)), true)
		}
	}
	if err := f.applyChange(db, object, kept.Change); err != nil {
		for i := range outcome.Steps {
			outcome.Steps[i].State = api.StepRolledBack
		}
		outcome.State, outcome.Summary = api.OutcomeRolledBack, err.Error()+" Everything was rolled back; nothing changed."
		return outcome, nil
	}
	for i := range outcome.Steps {
		outcome.Steps[i].State = api.StepDone
	}
	outcome.State = api.OutcomeCommitted
	outcome.Summary = fmt.Sprintf("Done and committed in %s: %s.", db.name, kept.Plan.Title)
	outcome.Refreshed = "The names of " + db.name + " and the table were read again."
	db.loadedAt(f.now())
	f.emit(api.Event{Profile: kept.Profile, Database: kept.Database})
	if object != nil {
		key := object.obj.Key
		f.emit(api.Event{Profile: kept.Profile, Database: kept.Database, Key: &key})
	}
	return outcome, nil
}

// applyChange makes a change to the demo's structure, as the server would.
// The caller holds f.mu.
func (f *Fake) applyChange(db *fakeDatabase, object *fakeObject, c change.Change) error {
	now := f.now()
	stamp := now.Format("2006-01-02T15:04:05.000")
	if c.Kind == change.CreateTable {
		table := c.CreateTable
		schema := table.Schema
		if schema == "" {
			schema = "dbo"
		}
		object = db.add(schema, table.Name, m.ClassTable)
		var specs []columnSpec
		for _, column := range table.Columns {
			spec := columnSpec{name: column.Name, typ: column.Type, null: column.Nullable, ident: column.Identity != nil}
			if column.Default != "" {
				spec.def, spec.defName = present("("+column.Default+")"), "DF_"+table.Name+"_"+column.Name
			}
			specs = append(specs, spec)
		}
		object.setDetail(columnsOf(object, specs...), nil, nil, nil)
		if len(table.PrimaryKey) > 0 {
			name := table.PrimaryKeyName
			if name == "" {
				name = "PK_" + table.Name
			}
			object.detail.Indexes = []m.Index{newIndex(object, 1, name, "CLUSTERED", true, true, false, parts(table.PrimaryKey)...)}
		}
		object.obj.ModifiedHint = stamp
		object.detail.Object = object.obj
		object.read(db, now)
		object.open = false
		return nil
	}
	if object.detail == nil {
		object.detail = genericDetail(db, object)
	}
	detail := *object.detail
	detail.Columns = slices.Clone(detail.Columns)
	detail.Indexes = slices.Clone(detail.Indexes)
	detail.Checks = slices.Clone(detail.Checks)
	columnAt := func(name string) int {
		return slices.IndexFunc(detail.Columns, func(column m.Column) bool { return strings.EqualFold(column.Name, name) })
	}
	exact := func(names []string) []string {
		out := make([]string, len(names))
		for i, name := range names {
			out[i] = name
			if at := columnAt(name); at >= 0 {
				out[i] = detail.Columns[at].Name
			}
		}
		return out
	}
	switch c.Kind {
	case change.RenameTable:
		object.obj.Name = c.RenameTable.NewName
		for i := range db.edges {
			for _, end := range []*m.EdgeEnd{&db.edges[i].From, &db.edges[i].To} {
				if end.State == m.EndResolved && end.Key == object.obj.Key {
					end.Name = c.RenameTable.NewName
				}
			}
		}
	case change.DropTable:
		db.edges = slices.DeleteFunc(db.edges, func(edge m.Edge) bool {
			return edge.From.Key == object.obj.Key || edge.To.Key == object.obj.Key
		})
		object.state = api.UnitDropped
		object.err = "Deleted by a change made in Troth."
		object.mark = staleSince(object.mark, "Deleted by a change made in Troth.")
		object.unlisted = true
		return nil
	case change.AddColumn:
		column := c.AddColumn
		ordinal := 0
		for _, each := range detail.Columns {
			ordinal = max(ordinal, each.Ordinal)
		}
		added := columnsOf(object, columnSpec{name: column.Name, typ: column.Type, null: column.Nullable, ident: column.Identity != nil})[0]
		added.Key, added.Ordinal = columnKey(object, ordinal+1), ordinal+1
		if column.Default != "" {
			added.Default, added.DefaultName = *present("(" + column.Default + ")"), "DF_"+object.obj.Name+"_"+column.Name
		}
		detail.Columns = append(detail.Columns, added)
	case change.AlterColumn:
		wanted := c.AlterColumn
		column := &detail.Columns[columnAt(wanted.Column)]
		column.Type, column.Nullable = wanted.Type, wanted.Nullable
		switch {
		case wanted.Default == "":
			column.Default, column.DefaultName = m.Definition{State: m.DefAbsent}, ""
		case !sameDefault(column.Default.Text, wanted.Default):
			if column.DefaultName == "" {
				column.DefaultName = "DF_" + object.obj.Name + "_" + column.Name
			}
			column.Default = *present("(" + wanted.Default + ")")
		}
		if wanted.AddIdentity != nil {
			column.Identity = &m.Identity{Seed: orOne(wanted.AddIdentity.Seed), Increment: orOne(wanted.AddIdentity.Increment)}
		}
	case change.RenameColumn:
		at := columnAt(c.RenameColumn.Column)
		old := detail.Columns[at].Name
		detail.Columns[at].Name = c.RenameColumn.NewName
		rename := func(names []string) {
			for i, name := range names {
				if name == old {
					names[i] = c.RenameColumn.NewName
				}
			}
		}
		for i := range detail.Indexes {
			detail.Indexes[i].Parts = slices.Clone(detail.Indexes[i].Parts)
			for j := range detail.Indexes[i].Parts {
				if part := &detail.Indexes[i].Parts[j]; part.Kind == m.PartColumn && part.Text == old {
					part.Text = c.RenameColumn.NewName
				}
			}
		}
		for i := range db.edges {
			if db.edges[i].From.Key == object.obj.Key {
				db.edges[i].From.Columns = slices.Clone(db.edges[i].From.Columns)
				rename(db.edges[i].From.Columns)
			}
			if db.edges[i].To.Key == object.obj.Key {
				db.edges[i].To.Columns = slices.Clone(db.edges[i].To.Columns)
				rename(db.edges[i].To.Columns)
			}
		}
	case change.DropColumn:
		detail.Columns = slices.Delete(detail.Columns, columnAt(c.DropColumn.Name), columnAt(c.DropColumn.Name)+1)
	case change.AddPrimaryKey, change.AddUnique:
		key := c.AddKey
		primary := c.Kind == change.AddPrimaryKey
		name := key.Name
		if name == "" {
			prefix := "UQ"
			if primary {
				prefix = "PK"
			}
			name = change.NameFor(prefix, change.Current{Detail: &detail}, object.obj.Name, exact(key.Columns), 128)
		}
		kind := "NONCLUSTERED"
		if primary && !slices.ContainsFunc(detail.Indexes, func(index m.Index) bool { return index.Type == "CLUSTERED" }) {
			kind = "CLUSTERED"
		}
		detail.Indexes = append(detail.Indexes, newIndex(object, nextIndex(detail), name, kind, true, primary, !primary, parts(exact(key.Columns))...))
	case change.AddForeignKey:
		key := c.AddForeignKey
		to := findTable(db, key.RefSchema, key.RefTable)
		if to == nil {
			return fmt.Errorf("The server refused the foreign key: %s.%s is not a table.", key.RefSchema, key.RefTable)
		}
		name := key.Name
		if name == "" {
			name = change.NameFor("FK", change.Current{Detail: &detail}, object.obj.Name+"_"+to.obj.Name, nil, 128)
		}
		db.addForeignKey(name, resolvedEnd(object, exact(key.Columns)...), resolvedEnd(to, key.RefColumns...))
		edge := &db.edges[len(db.edges)-1]
		edge.OnDelete, edge.OnUpdate = actionOf(key.OnDelete), actionOf(key.OnUpdate)
	case change.AddCheck:
		check := c.AddCheck
		name := check.Name
		if name == "" {
			name = change.NameFor("CK", change.Current{Detail: &detail}, object.obj.Name, nil, 128)
		}
		detail.Checks = append(detail.Checks, m.Check{Key: db.partKey(m.ClassConstraint, object.obj.Key.ID), Name: name,
			Definition: *present("(" + check.Expression + ")")})
	case change.CreateIndex:
		index := c.CreateIndex
		var indexParts []m.IndexPart
		for _, column := range index.Columns {
			indexParts = append(indexParts, m.IndexPart{Kind: m.PartColumn, Text: exact([]string{column.Name})[0], Descending: column.Descending})
		}
		for _, column := range exact(index.Include) {
			indexParts = append(indexParts, includedColumn(column))
		}
		name := index.Name
		if name == "" {
			var names []string
			for _, column := range index.Columns {
				names = append(names, column.Name)
			}
			name = change.NameFor("IX", change.Current{Detail: &detail}, object.obj.Name, exact(names), 128)
		}
		added := newIndex(object, nextIndex(detail), name, "NONCLUSTERED", index.Unique, false, false, indexParts...)
		if index.Filter != "" {
			added.Filter = *present("(" + index.Filter + ")")
		}
		detail.Indexes = append(detail.Indexes, added)
	case change.DropPrimaryKey, change.DropUnique, change.DropIndex:
		detail.Indexes = slices.DeleteFunc(detail.Indexes, func(index m.Index) bool { return index.Name == c.Drop.Name })
	case change.DropForeignKey:
		db.edges = slices.DeleteFunc(db.edges, func(edge m.Edge) bool { return edge.Name == c.Drop.Name && edge.From.Key == object.obj.Key })
	case change.DropCheck:
		detail.Checks = slices.DeleteFunc(detail.Checks, func(check m.Check) bool { return check.Name == c.Drop.Name })
	}
	object.obj.ModifiedHint = stamp
	detail.Object = object.obj
	object.detail = &detail
	object.state, object.err, object.outcome = api.UnitRead, "", ""
	object.shown = true
	object.readAt = now
	object.mark = objMark(db, object, now)
	return nil
}

func parts(columns []string) []m.IndexPart {
	var out []m.IndexPart
	for _, column := range columns {
		out = append(out, columnPart(column))
	}
	return out
}

func nextIndex(detail m.ObjectDetail) int {
	most := 0
	for _, index := range detail.Indexes {
		if id, err := strconv.Atoi(index.Key.ID); err == nil {
			most = max(most, id)
		}
	}
	return most + 1
}

func findTable(db *fakeDatabase, schema, name string) *fakeObject {
	for _, object := range db.objects {
		if object.obj.Key.Class == m.ClassTable && !object.isGone() && strings.EqualFold(object.obj.Name, name) &&
			(schema == "" || strings.EqualFold(object.obj.Schema, schema)) {
			return object
		}
	}
	return nil
}

func actionOf(action string) string {
	if action == "" {
		return "NO_ACTION"
	}
	return strings.ReplaceAll(strings.ToUpper(action), " ", "_")
}

func orOne(number string) string {
	if number == "" {
		return "1"
	}
	return number
}

// sameDefault compares default texts without the brackets SQL Server adds.
func sameDefault(held, wanted string) bool {
	trim := func(text string) string {
		text = strings.TrimSpace(text)
		for strings.HasPrefix(text, "(") && strings.HasSuffix(text, ")") {
			text = strings.TrimSpace(text[1 : len(text)-1])
		}
		return text
	}
	return trim(held) == trim(wanted)
}
