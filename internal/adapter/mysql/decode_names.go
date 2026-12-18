package mysql

import (
	"fmt"
	"strings"

	"troth/internal/model"
)

// namesReader builds the names-and-edges unit (§4.4) from the first pass of
// namesSections. Every row must name the database that was read; a row of
// another one makes the read invalid, so nothing is filed under the wrong
// database.
type namesReader struct {
	db           model.DatabaseID
	database     string
	mariaDB      bool
	fullCoverage bool
	sets         map[string]resultSet

	relations       map[string]model.Object            // by name
	unreadRelations map[string]bool                    // relations counted, not read (sequences)
	routines        map[string]model.Object            // by type and name
	notRead         map[string]*model.UnreadKind       // by kind
	order           []string                           // of notRead
	outlines        map[model.ObjectKey]*model.Outline // filled by decodeOutlines
}

// ownRow refuses a row that belongs to another database.
func (r *namesReader) ownRow(section string, f *fields, columns ...string) error {
	for _, column := range append([]string{"schema_name"}, columns...) {
		if got := f.text(column); got != r.database && f.err == nil {
			return invalidRead("%s: a row of database %q came back in the read of %q", section, got, r.database)
		}
	}
	return f.err
}

func (r *namesReader) countNotRead(kind, note string) {
	if r.notRead == nil {
		r.notRead = map[string]*model.UnreadKind{}
	}
	if unread, ok := r.notRead[kind]; ok {
		unread.Count++
		return
	}
	r.notRead[kind] = &model.UnreadKind{Kind: kind, Count: 1, Note: note}
	r.order = append(r.order, kind)
}

// decode returns the unit, or a mismatch when the read was inconsistent: an
// outline or trigger of an object that is not listed, or a foreign key end
// missing although every object is visible (§4.3).
func (r *namesReader) decode() (model.NamesAndEdges, string, error) {
	out := model.NamesAndEdges{Schemas: []model.Schema{}, Objects: []model.Object{}, DefaultSchema: ""}
	steps := []func() (string, error){
		func() (string, error) { return "", r.decodeRelations(&out) },
		func() (string, error) { return "", r.decodeRoutines(&out) },
		func() (string, error) { return r.decodeTriggers(&out) },
		func() (string, error) { return r.decodeConstraints(&out) },
		func() (mismatch string, err error) { out.Edges, mismatch, err = r.decodeEdges(); return },
		func() (string, error) { return "", r.decodeEvents() },
		func() (mismatch string, err error) { out.Outlines, mismatch, err = r.decodeOutlines(); return },
	}
	for _, step := range steps {
		mismatch, err := step()
		if err != nil || mismatch != "" {
			return model.NamesAndEdges{}, mismatch, err
		}
	}
	out.NotRead = []model.UnreadKind{}
	for _, kind := range r.order {
		out.NotRead = append(out.NotRead, *r.notRead[kind])
	}
	return out, "", nil
}

func (r *namesReader) decodeRelations(out *model.NamesAndEdges) error {
	r.relations = map[string]model.Object{}
	r.unreadRelations = map[string]bool{}
	return each("relations", r.sets["relations"], func(f *fields) error {
		if err := r.ownRow("relations", f); err != nil {
			return err
		}
		name, tableType := f.text("name"), f.text("table_type")
		class, ok := relationClass(tableType)
		if !ok {
			r.unreadRelations[name] = true
			if strings.EqualFold(tableType, "SEQUENCE") {
				r.countNotRead("sequence", "MariaDB sequences are counted, not read")
			} else {
				r.countNotRead("table of type "+tableType, "a kind of table this adapter does not know")
			}
			return nil
		}
		if _, repeated := r.relations[name]; repeated {
			return invalidRead("relations: %q is listed twice", name)
		}
		object := model.Object{Key: relationKey(r.db, r.database, class, name), Name: name, ModifiedHint: f.text("create_time")}
		r.relations[name] = object
		out.Objects = append(out.Objects, object)
		return nil
	})
}

func (r *namesReader) decodeRoutines(out *model.NamesAndEdges) error {
	r.routines = map[string]model.Object{}
	return each("routines", r.sets["routines"], func(f *fields) error {
		if err := r.ownRow("routines", f); err != nil {
			return err
		}
		name, routineType := f.text("name"), f.text("routine_type")
		class, ok := routineClass(routineType)
		if !ok {
			r.countNotRead(strings.ToLower(routineType), "MariaDB packages are counted, not read")
			return nil
		}
		owner := ownerText(routineType, name)
		if _, repeated := r.routines[owner]; repeated {
			return invalidRead("routines: %s %q is listed twice", routineType, name)
		}
		object := model.Object{Key: routineKey(r.db, r.database, class, name, f.text("created")), Name: name, ModifiedHint: f.text("last_altered")}
		r.routines[owner] = object
		out.Objects = append(out.Objects, object)
		return nil
	})
}

func (r *namesReader) decodeTriggers(out *model.NamesAndEdges) (string, error) {
	mismatch := ""
	err := each("triggers", r.sets["triggers"], func(f *fields) error {
		if err := r.ownRow("triggers", f, "table_schema"); err != nil {
			return err
		}
		name, table := f.text("name"), f.text("table_name")
		if parent, listed := r.relations[table]; !listed || parent.Key.Class != model.ClassTable {
			if mismatch == "" {
				mismatch = fmt.Sprintf("triggers: trigger %s belongs to %s, which is not a listed table", name, table)
			}
			return nil
		}
		out.Objects = append(out.Objects, model.Object{Key: triggerKey(r.db, r.database, table, name, f.text("created")), Name: name, ModifiedHint: f.text("created")})
		return nil
	})
	return mismatch, err
}

func (r *namesReader) decodeConstraints(out *model.NamesAndEdges) (string, error) {
	mismatch := ""
	err := each("constraints", r.sets["constraints"], func(f *fields) error {
		if err := r.ownRow("constraints", f, "constraint_schema"); err != nil {
			return err
		}
		name, table := f.text("name"), f.text("table_name")
		if _, listed := r.relations[table]; !listed {
			if mismatch == "" {
				mismatch = fmt.Sprintf("constraints: %s belongs to %s, which is not listed", name, table)
			}
			return nil
		}
		out.Objects = append(out.Objects, model.Object{Key: constraintKey(r.db, r.database, table, f.text("constraint_type"), name), Name: name})
		return nil
	})
	return mismatch, err
}

// decodeEdges builds the foreign keys with both ends (§4.3).
//
//   - A key into another database is outside this database's scope; its end
//     names that database and table.
//   - A key whose referenced table does not exist (it was created, or the
//     table dropped, while foreign_key_checks was off) has no referenced key:
//     REFERENTIAL_CONSTRAINTS.UNIQUE_CONSTRAINT_NAME is NULL. That is
//     positive evidence, measured on both engines: for a table that exists
//     but this login cannot see, the server still names its key.
//   - Otherwise a referenced table missing from the list is not accessible
//     to this login, or, under full coverage, a sign that the read was
//     inconsistent.
//
// MySQL keeps no record of whether the rows that existed when a key was
// added were checked (they are not while foreign_key_checks is off), so no
// key is shown as trusted.
func (r *namesReader) decodeEdges() ([]model.Edge, string, error) {
	type columnPair struct{ from, to string }
	columnsByKey := map[string][]columnPair{}
	err := each("foreign_key_columns", r.sets["foreign_key_columns"], func(f *fields) error {
		if err := r.ownRow("foreign_key_columns", f); err != nil {
			return err
		}
		owner := ownerText(f.text("table_name"), f.text("name"))
		columnsByKey[owner] = append(columnsByKey[owner], columnPair{from: f.text("from_column"), to: f.text("to_column")})
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	mismatch := ""
	edges := []model.Edge{}
	listed := map[string]bool{}
	err = each("foreign_keys", r.sets["foreign_keys"], func(f *fields) error {
		if err := r.ownRow("foreign_keys", f); err != nil {
			return err
		}
		name, table := f.text("name"), f.text("table_name")
		owner := ownerText(table, name)
		if listed[owner] {
			return invalidRead("foreign_keys: %s on %s is listed twice", name, table)
		}
		listed[owner] = true
		fromColumns, toColumns := []string{}, []string{}
		for _, pair := range columnsByKey[owner] {
			fromColumns = append(fromColumns, pair.from)
			toColumns = append(toColumns, pair.to)
		}
		edge := model.Edge{
			Key:      constraintKey(r.db, r.database, table, "FOREIGN KEY", name),
			Name:     name,
			OnDelete: f.text("on_delete"),
			OnUpdate: f.text("on_update"),
		}
		from, ok := r.relations[table]
		if !ok {
			if mismatch == "" {
				mismatch = fmt.Sprintf("foreign_keys: %s belongs to %s, which is not listed", name, table)
			}
			return nil
		}
		edge.From = model.EdgeEnd{State: model.EndResolved, ObjectID: from.Key.ID, Key: from.Key, Name: from.Name, Columns: fromColumns}
		referencedSchema, referencedTable := f.text("referenced_schema"), f.text("referenced_table")
		edge.To = model.EdgeEnd{Columns: toColumns}
		switch target, visible := r.relations[referencedTable]; {
		case referencedSchema != r.database:
			// A MySQL database has no schemas, so the other database is
			// the end's Database and its Schema stays empty.
			edge.To.State, edge.To.Database, edge.To.Name = model.EndOutsideScope, referencedSchema, referencedTable
		case visible:
			edge.To.State, edge.To.ObjectID, edge.To.Key, edge.To.Name = model.EndResolved, target.Key.ID, target.Key, target.Name
		case f.isNull("referenced_key"):
			edge.To.State, edge.To.Name = model.EndMissing, referencedTable
			edge.To.Reason = "the server has no table " + referencedTable + " with a key for it; the key was made, or the table dropped, while foreign_key_checks was off"
		case r.fullCoverage:
			edge.To.State, edge.To.Name, edge.To.Reason = model.EndUnknown, referencedTable, "not in the object list although coverage is full"
			if mismatch == "" {
				mismatch = fmt.Sprintf("foreign_keys: %s refers to %s, which is not in the object list although coverage is full", name, referencedTable)
			}
		default:
			edge.To.State, edge.To.Name, edge.To.Reason = model.EndNotAccessible, referencedTable, "a table this login cannot see"
		}
		edges = append(edges, edge)
		return f.err
	})
	if err != nil || mismatch != "" {
		return nil, mismatch, err
	}
	for owner := range columnsByKey {
		if !listed[owner] {
			return nil, fmt.Sprintf("foreign_key_columns: columns of foreign key %q, which is not listed", strings.ReplaceAll(owner, "\x00", ".")), nil
		}
	}
	return edges, "", nil
}

func (r *namesReader) decodeEvents() error {
	note := "events of this database"
	if !r.fullCoverage {
		note = "only the events this login can see"
	}
	return each("events", r.sets["events"], func(f *fields) error {
		if err := r.ownRow("events", f); err != nil {
			return err
		}
		if count := f.integer("n"); count > 0 {
			if r.notRead == nil {
				r.notRead = map[string]*model.UnreadKind{}
			}
			r.notRead["event"] = &model.UnreadKind{Kind: "event", Count: int(count), Note: note}
			r.order = append(r.order, "event")
		}
		return nil
	})
}

// decodeOutlines builds the outline of every table, view and routine. Each
// row names its owner, and the outline is filed under that owner's key from
// the same read; an owner that is not listed means that something changed
// during the read.
func (r *namesReader) decodeOutlines() (map[model.ObjectKey]model.Outline, string, error) {
	outlines := map[model.ObjectKey]*model.Outline{}
	mismatch := ""
	outlineOf := func(owner model.Object) *model.Outline {
		outline, ok := outlines[owner.Key]
		if !ok {
			outline = &model.Outline{Columns: []model.OutlineColumn{}, Keys: []model.OutlineKey{}, Parameters: []model.Parameter{}}
			outlines[owner.Key] = outline
		}
		return outline
	}
	relation := func(section, table string) (model.Object, bool) {
		owner, ok := r.relations[table]
		if !ok && r.unreadRelations[table] {
			return owner, false // a sequence has columns too; it is counted, not read
		}
		if !ok && mismatch == "" {
			mismatch = fmt.Sprintf("%s: %s has columns or keys but is not in the object list", section, table)
		}
		return owner, ok
	}

	err := each("outline_columns", r.sets["outline_columns"], func(f *fields) error {
		if err := r.ownRow("outline_columns", f); err != nil {
			return err
		}
		owner, ok := relation("outline_columns", f.text("table_name"))
		if !ok {
			return nil
		}
		column := readColumn(f, r.mariaDB)
		outline := outlineOf(owner)
		outline.Columns = append(outline.Columns, model.OutlineColumn{
			Name: column.name, Type: column.columnType, Nullable: column.nullable,
			Identity: column.autoIncrement, Computed: column.generated, HasDefault: column.defaultValue.State == model.DefPresent,
		})
		return nil
	})
	if err != nil || mismatch != "" {
		return nil, mismatch, err
	}

	lastIndex := map[string]string{} // by table: rows of one index follow each other
	err = each("outline_keys", r.sets["outline_keys"], func(f *fields) error {
		if err := r.ownRow("outline_keys", f, "index_schema"); err != nil {
			return err
		}
		table, name := f.text("table_name"), f.text("name")
		owner, ok := relation("outline_keys", table)
		if !ok {
			return nil
		}
		outline := outlineOf(owner)
		if last, any := lastIndex[table]; !any || last != name {
			lastIndex[table] = name
			outline.Keys = append(outline.Keys, model.OutlineKey{Name: name, Primary: name == "PRIMARY", Unique: true, Columns: []string{}})
		}
		key := &outline.Keys[len(outline.Keys)-1]
		key.Columns = append(key.Columns, readIndexPart(f, r.mariaDB).Text)
		return nil
	})
	if err != nil || mismatch != "" {
		return nil, mismatch, err
	}

	err = each("outline_parameters", r.sets["outline_parameters"], func(f *fields) error {
		if err := r.ownRow("outline_parameters", f); err != nil {
			return err
		}
		routineType := f.text("routine_type")
		if _, ok := routineClass(routineType); !ok {
			return nil // a package's
		}
		owner, ok := r.routines[ownerText(routineType, f.text("routine_name"))]
		if !ok {
			if mismatch == "" {
				mismatch = fmt.Sprintf("outline_parameters: %s has parameters but is not in the object list", f.text("routine_name"))
			}
			return nil
		}
		outline := outlineOf(owner)
		outline.Parameters = append(outline.Parameters, readParameter(f))
		return nil
	})
	if err != nil || mismatch != "" {
		return nil, mismatch, err
	}
	out := make(map[model.ObjectKey]model.Outline, len(outlines))
	for key, outline := range outlines {
		out[key] = *outline
	}
	return out, "", nil
}

// readParameter reads one row of parametersSelect. Ordinal 0 is a function's
// return value, which has no name and is an output, as on SQL Server.
func readParameter(f *fields) model.Parameter {
	ordinal := int(f.integer("ordinal"))
	mode := strings.ToUpper(f.text("mode"))
	return model.Parameter{
		Ordinal: ordinal,
		Name:    f.text("name"),
		Type:    f.text("type"),
		Output:  ordinal == 0 || mode == "OUT" || mode == "INOUT",
	}
}
