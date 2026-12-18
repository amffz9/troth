package postgres

import (
	"fmt"
	"strings"

	"troth/internal/model"
)

// errObjectNotVisible is returned when the object section has no row. Every
// login sees every catalog row in PostgreSQL, so the object is gone.
func errObjectNotVisible() error {
	return &model.Error{Kind: model.ErrNotFound, Message: "the object was not found; it may have been dropped"}
}

// notShown collects the NotShown sentences of one detail read (§5): every
// feature the read found that model.ObjectDetail has no field for.
type notShown struct{ lines []string }

func (n *notShown) add(format string, args ...any) {
	n.lines = append(n.lines, fmt.Sprintf(format, args...))
}

// properties collects an object's Properties.
type properties struct{ list []model.Property }

func (p *properties) add(name, value string) {
	p.list = append(p.list, model.Property{Name: name, Value: value})
}

// droppedDuring is the mismatch of a catalog function that found nothing for
// an object the snapshot still has: it was dropped while the read ran
// (read.go).
type droppedDuring struct{ first string }

func (d *droppedDuring) note(format string, args ...any) {
	if d.first == "" {
		d.first = fmt.Sprintf(format, args...) + "; it changed while the read ran"
	}
}

var absent = model.Definition{State: model.DefAbsent}

func present(text string) model.Definition {
	return model.Definition{State: model.DefPresent, Text: text}
}

// decodeObjectRow reads objectSQL's row for one object. found is false when
// the server returned none.
func decodeObjectRow(db model.DatabaseID, set resultSet) (object model.Object, kind string, found bool, dropped string, err error) {
	switch len(set.rows) {
	case 0:
		return model.Object{}, "", false, "", nil
	case 1:
	default:
		return model.Object{}, "", false, "", invalidRead("object: %d rows for one id", len(set.rows))
	}
	f := fieldsOf("object", set, 0)
	object, dropped, err = objectFromRow(db, f)
	return object, f.text("kind"), true, dropped, err
}

// decodeDetail builds an object's detail (§4.4) from its rows of
// detailSections. The object's key, schema and name are the ones the server
// reported in this read, not the ones requested (§5.1). A non-empty mismatch
// means that the object changed while the read ran.
func decodeDetail(db model.DatabaseID, sets sectionSets) (model.ObjectDetail, string, error) {
	object, kind, found, dropped, err := decodeObjectRow(db, sets["object"])
	if err != nil || dropped != "" {
		return model.ObjectDetail{}, dropped, err
	}
	if !found {
		return model.ObjectDetail{}, "", errObjectNotVisible()
	}
	d := &detailDecoder{db: db, object: object, kind: kind, sets: sets, lines: &notShown{lines: []string{}}, props: &properties{list: []model.Property{}}, dropped: &droppedDuring{}}
	detail := model.ObjectDetail{Object: object}
	switch object.Key.Class {
	case model.ClassTable, model.ClassView:
		err = d.relation(&detail)
	case model.ClassSequence:
		err = d.sequence()
	case model.ClassFunction, model.ClassProcedure:
		err = d.routine(&detail)
	case model.ClassTrigger:
		err = d.triggerObject()
	case model.ClassConstraint:
		err = d.constraintObject()
	}
	if err != nil {
		return model.ObjectDetail{}, "", err
	}
	if d.dropped.first != "" {
		return model.ObjectDetail{}, d.dropped.first, nil
	}
	detail.Properties = d.props.list
	detail.NotShown = d.lines.lines
	return detail, "", nil
}

type detailDecoder struct {
	db      model.DatabaseID
	object  model.Object
	kind    string // relkind, prokind or contype
	sets    sectionSets
	lines   *notShown
	props   *properties
	dropped *droppedDuring
}

// ---------------------------------------------------------------- tables and views

func (d *detailDecoder) relation(detail *model.ObjectDetail) error {
	steps := []func() error{
		d.relationSettings,
		func() (err error) { detail.Columns, err = d.columns(); return },
		func() (err error) { detail.Indexes, err = d.indexes(); return },
		func() (err error) { detail.Checks, detail.ForeignKeys, err = d.constraints(detail.Indexes); return },
		func() (err error) { detail.Triggers, err = d.triggers(); return },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	// A table without columns is legal in PostgreSQL (CREATE TABLE t ()), so an
	// empty list is shown as it is.
	return nil
}

var relationKinds = map[string]string{
	"r": "ordinary table", "p": "partitioned table", "f": "foreign table",
	"v": "view", "m": "materialized view", "S": "sequence",
}

func (d *detailDecoder) relationSettings() error {
	set := d.sets["relation"]
	if len(set.rows) != 1 {
		return invalidRead("relation: %d rows for one table or view", len(set.rows))
	}
	f := fieldsOf("relation", set, 0)
	kind := f.text("kind")
	words, known := relationKinds[kind]
	if !known {
		return invalidRead("relation: unexpected kind %q", kind)
	}
	d.props.add("Kind", words)
	name := d.object.Name
	switch f.text("persistence") {
	case "u":
		d.props.add("Persistence", "UNLOGGED: not written to the write-ahead log, emptied after a crash, not replicated")
	case "t":
		d.props.add("Persistence", "TEMPORARY")
	}
	if kind == "p" {
		if f.isNull("partition_key") {
			d.dropped.note("the partition key of %s could not be written", name)
		}
		d.props.add("Partitioned by", f.text("partition_key"))
	}
	if f.flag("is_partition") {
		if f.isNull("partition_bound") {
			d.dropped.note("the partition bound of %s could not be written", name)
		}
		d.props.add("Partition of", f.text("parents"))
		d.props.add("Partition bound", f.text("partition_bound"))
	} else if parents := f.text("parents"); parents != "" {
		d.props.add("Inherits from", parents)
	}
	if server := f.text("foreign_server"); server != "" {
		d.props.add("Foreign server", server)
	}
	if options := f.text("foreign_options"); options != "" {
		d.props.add("Foreign table options", options)
	}
	if kind == "m" && !f.flag("is_populated") {
		d.lines.add("Materialized view %s has not been populated (WITH NO DATA); it cannot be read until it is refreshed.", name)
	}
	if options := f.text("options"); options != "" {
		d.props.add("Storage parameters", options)
	}
	if f.flag("row_security") {
		if f.flag("force_row_security") {
			d.lines.add("Row-level security is enabled and forced on %s, also for its owner.", name)
		} else {
			d.lines.add("Row-level security is enabled on %s.", name)
		}
	}
	if tablespace := f.text("tablespace"); tablespace != "" {
		d.props.add("Tablespace", tablespace)
	}
	if kind == "r" || kind == "p" || kind == "m" {
		switch f.text("replica_identity") {
		case "n":
			d.props.add("Replica identity", "NOTHING")
		case "f":
			d.props.add("Replica identity", "FULL")
		case "i":
			d.props.add("Replica identity", "USING INDEX")
		}
	}
	d.props.add("Owner", f.text("owner"))
	if extension := f.text("extension"); extension != "" {
		d.props.add("Extension", extension)
	}
	if comment := f.textOrNil("comment"); comment != nil {
		d.props.add("Comment", *comment)
	}
	return f.err
}

func (d *detailDecoder) columns() ([]model.Column, error) {
	columns := []model.Column{}
	seen := map[int64]bool{}
	err := each("columns", d.sets["columns"], func(f *fields) error {
		id := f.integer("column_id")
		if seen[id] {
			return invalidRead("columns: column %d repeats", id)
		}
		seen[id] = true
		name := f.text("name")
		if f.isNull("type") {
			d.dropped.note("the type of column %s could not be written", name)
		}
		column := model.Column{
			Key:       model.ObjectKey{DB: d.db, Class: model.ClassColumn, ID: idText(id), Parent: d.object.Key.ID},
			Ordinal:   int(id),
			Name:      name,
			Type:      f.text("type"),
			Nullable:  f.flag("is_nullable"),
			Collation: f.text("collation_name"),
			Default:   absent,
			Computed:  absent,
		}
		switch f.text("identity") {
		case "a":
			column.Identity = &model.Identity{Seed: f.text("identity_start"), Increment: f.text("identity_increment")}
			d.lines.add("Column %s is GENERATED ALWAYS AS IDENTITY.", name)
		case "d":
			column.Identity = &model.Identity{Seed: f.text("identity_start"), Increment: f.text("identity_increment")}
			d.lines.add("Column %s is GENERATED BY DEFAULT AS IDENTITY.", name)
		}
		if f.flag("has_expression") {
			if f.isNull("expression") {
				d.dropped.note("the expression of column %s could not be written", name)
			}
			switch generated := f.text("generated"); generated {
			case "":
				column.Default = present(f.text("expression"))
			case "s":
				column.Computed, column.Persisted = present(f.text("expression")), true
			case "v":
				column.Computed = present(f.text("expression"))
			default:
				return invalidRead("columns: column %s is generated in a way this adapter does not know (%q)", name, generated)
			}
		}
		if !f.flag("is_local") {
			d.lines.add("Column %s is inherited from a parent table.", name)
		}
		if dimensions := f.integer("dimensions"); dimensions > 1 {
			d.lines.add("Column %s was declared with %d array dimensions.", name, dimensions)
		}
		if comment := f.textOrNil("comment"); comment != nil {
			d.lines.add("Column %s has the comment: %s", name, *comment)
		}
		columns = append(columns, column)
		return nil
	})
	return columns, err
}

func idText(n int64) string { return fmt.Sprint(n) }

func (d *detailDecoder) indexes() ([]model.Index, error) {
	parts, err := d.indexParts()
	if err != nil {
		return nil, err
	}
	indexes := []model.Index{}
	seen := map[string]bool{}
	err = each("indexes", d.sets["indexes"], func(f *fields) error {
		id, name := f.text("index_id"), f.text("name")
		if seen[id] {
			return invalidRead("indexes: index %s repeats", id)
		}
		seen[id] = true
		constraint := f.text("constraint_type")
		index := model.Index{
			Key:              model.ObjectKey{DB: d.db, Class: model.ClassIndex, ID: id, Parent: d.object.Key.ID},
			Name:             name,
			Type:             f.text("method"),
			Unique:           f.flag("is_unique"),
			PrimaryKey:       f.flag("is_primary_key"),
			UniqueConstraint: constraint == "u",
			// An index that is not valid (a CREATE INDEX CONCURRENTLY that failed
			// or has not finished) is not used by queries.
			Disabled: !f.flag("is_valid"),
			Parts:    parts[id],
			Filter:   absent,
		}
		if index.Parts == nil {
			return invalidRead("indexes: index %s has no columns or expressions", name)
		}
		if f.flag("is_partial") {
			if f.isNull("filter") {
				d.dropped.note("the predicate of index %s could not be written", name)
			}
			index.Filter = present(f.text("filter"))
		}
		if index.Disabled {
			d.lines.add("Index %s is not valid and is not used: it was made with CREATE INDEX CONCURRENTLY, which failed or has not finished.", name)
		}
		if constraint == "x" {
			d.lines.add("Index %s enforces an exclusion constraint.", name)
		}
		if f.flag("nulls_not_distinct") {
			d.lines.add("Index %s treats NULL values as equal (NULLS NOT DISTINCT).", name)
		}
		if f.flag("is_clustered") {
			d.lines.add("The table was last clustered on index %s.", name)
		}
		if options := f.text("options"); options != "" {
			d.lines.add("Index %s has the storage parameters %s.", name, options)
		}
		if tablespace := f.text("tablespace"); tablespace != "" {
			d.lines.add("Index %s is in tablespace %s.", name, tablespace)
		}
		indexes = append(indexes, index)
		return nil
	})
	return indexes, err
}

// indexParts reads indexPartsSQL, by index id.
func (d *detailDecoder) indexParts() (map[string][]model.IndexPart, error) {
	parts := map[string][]model.IndexPart{}
	err := each("index_parts", d.sets["index_parts"], func(f *fields) error {
		id := f.text("index_id")
		part := model.IndexPart{Descending: f.flag("is_descending"), Included: f.flag("is_included")}
		if f.integer("column_number") == 0 {
			part.Kind = model.PartExpression
			if f.isNull("expression") {
				d.dropped.note("an expression of index %s could not be written", id)
			}
			part.Text = f.text("expression")
		} else {
			part.Kind = model.PartColumn
			part.Text = f.text("column_name")
		}
		if !part.Included && f.flag("nulls_first") != part.Descending {
			// The default is NULLS LAST ascending and NULLS FIRST descending.
			order := "NULLS LAST"
			if f.flag("nulls_first") {
				order = "NULLS FIRST"
			}
			d.lines.add("An index on %s sorts %s %s.", d.object.Name, part.Text, order)
		}
		if class := f.text("operator_class"); class != "" {
			d.lines.add("An index on %s uses operator class %s for %s.", d.object.Name, class, part.Text)
		}
		if collation := f.text("collation_name"); collation != "" {
			d.lines.add("An index on %s uses collation %s for %s.", d.object.Name, collation, part.Text)
		}
		parts[id] = append(parts[id], part)
		return nil
	})
	return parts, err
}

// constraints reads the table's constraints: checks are shown as checks,
// foreign keys are named for the comparison with the edges, and keys and
// exclusion constraints belong to their index.
func (d *detailDecoder) constraints(indexes []model.Index) ([]model.Check, []model.ForeignKeyID, error) {
	checks := []model.Check{}
	foreignKeys := []model.ForeignKeyID{}
	err := each("constraints", d.sets["constraints"], func(f *fields) error {
		id, name, kind := f.text("object_id"), f.text("name"), f.text("type")
		definition := f.textOrNil("definition")
		if definition == nil {
			d.dropped.note("the definition of constraint %s could not be written", name)
			definition = new(string)
		}
		if !f.flag("is_validated") {
			d.lines.add("Constraint %s is NOT VALID: rows that were there when it was added have not been checked.", name)
		}
		if f.flag("is_deferrable") {
			when := "IMMEDIATE"
			if f.flag("is_deferred") {
				when = "DEFERRED"
			}
			d.lines.add("Constraint %s is DEFERRABLE INITIALLY %s.", name, when)
		}
		if !f.flag("is_local") {
			d.lines.add("Constraint %s is inherited from a parent table.", name)
		}
		if f.flag("no_inherit") {
			d.lines.add("Constraint %s is NO INHERIT: it does not apply to child tables.", name)
		}
		switch kind {
		case "c":
			checks = append(checks, model.Check{
				Key:        model.ObjectKey{DB: d.db, Class: model.ClassConstraint, ID: id, Parent: d.object.Key.ID},
				Name:       name,
				Definition: present(checkExpression(*definition)),
			})
		case "f":
			foreignKeys = append(foreignKeys, model.ForeignKeyID{ID: id, Name: name})
		case "x":
			d.lines.add("Constraint %s is %s.", name, *definition)
		case "p", "u":
			// Shown by its index (PrimaryKey, UniqueConstraint).
		default:
			return invalidRead("constraints: constraint %s is of a type this adapter does not know (%q)", name, kind)
		}
		return nil
	})
	return checks, foreignKeys, err
}

// checkExpression takes the condition out of pg_get_constraintdef's text,
// "CHECK ((price > 0)) NOT VALID", so that a check reads like its condition.
// What is cut off is said in a NotShown line (constraints).
func checkExpression(definition string) string {
	text := strings.TrimPrefix(definition, "CHECK ")
	for _, suffix := range []string{" NOT VALID", " NO INHERIT"} {
		text = strings.TrimSuffix(text, suffix)
	}
	return text
}

// triggerTypeBits are TRIGGER_TYPE_* in PostgreSQL's catalog/pg_trigger.h.
const (
	triggerRow      = 1 << 0
	triggerBefore   = 1 << 1
	triggerInsert   = 1 << 2
	triggerDelete   = 1 << 3
	triggerUpdate   = 1 << 4
	triggerTruncate = 1 << 5
	triggerInstead  = 1 << 6
)

func triggerTiming(bits int64) string {
	switch {
	case bits&triggerInstead != 0:
		return "INSTEAD OF"
	case bits&triggerBefore != 0:
		return "BEFORE"
	}
	return "AFTER"
}

func triggerEvents(bits int64) []string {
	events := []string{}
	for _, event := range []struct {
		bit  int64
		word string
	}{{triggerInsert, "INSERT"}, {triggerUpdate, "UPDATE"}, {triggerDelete, "DELETE"}, {triggerTruncate, "TRUNCATE"}} {
		if bits&event.bit != 0 {
			events = append(events, event.word)
		}
	}
	return events
}

func triggerLevel(bits int64) string {
	if bits&triggerRow != 0 {
		return "FOR EACH ROW"
	}
	return "FOR EACH STATEMENT"
}

// triggerLines says what a trigger does beyond its timing and events.
func (d *detailDecoder) triggerLines(f *fields, name string) {
	d.lines.add("Trigger %s fires %s and runs %s.", name, triggerLevel(f.integer("type_bits")), f.text("function_name"))
	switch f.text("enabled") {
	case "R":
		d.lines.add("Trigger %s fires only in sessions that replicate (ENABLE REPLICA).", name)
	case "A":
		d.lines.add("Trigger %s fires in every session, replicating or not (ENABLE ALWAYS).", name)
	}
	if f.flag("has_condition") {
		d.lines.add("Trigger %s fires only WHEN its condition holds.", name)
	}
	if f.flag("has_columns") {
		d.lines.add("Trigger %s fires on UPDATE OF some columns only.", name)
	}
	if f.flag("has_transition_tables") {
		d.lines.add("Trigger %s has transition tables (REFERENCING).", name)
	}
	if f.flag("is_constraint_trigger") {
		d.lines.add("Trigger %s is a CONSTRAINT TRIGGER.", name)
	}
	if f.flag("is_partition_copy") {
		d.lines.add("Trigger %s is a partition's copy of a trigger on its parent table.", name)
	}
}

func (d *detailDecoder) triggers() ([]model.Trigger, error) {
	triggers := []model.Trigger{}
	err := each("triggers", d.sets["triggers"], func(f *fields) error {
		name, bits := f.text("name"), f.integer("type_bits")
		triggers = append(triggers, model.Trigger{
			Key:      model.ObjectKey{DB: d.db, Class: model.ClassTrigger, ID: f.text("object_id"), Parent: d.object.Key.ID},
			Name:     name,
			Timing:   triggerTiming(bits),
			Events:   triggerEvents(bits),
			Disabled: f.text("enabled") == "D",
		})
		d.triggerLines(f, name)
		return nil
	})
	return triggers, err
}

// ---------------------------------------------------------------- other objects

func (d *detailDecoder) sequence() error {
	set := d.sets["sequence"]
	if len(set.rows) != 1 {
		return invalidRead("sequence: %d rows for one sequence", len(set.rows))
	}
	f := fieldsOf("sequence", set, 0)
	d.props.add("Data type", f.text("data_type"))
	d.props.add("Start", f.text("start_value"))
	d.props.add("Increment", f.text("increment"))
	d.props.add("Minimum", f.text("minimum_value"))
	d.props.add("Maximum", f.text("maximum_value"))
	d.props.add("Cache", f.text("cache_size"))
	d.props.add("Cycles", yesNo(f.flag("cycles")))
	if owner := f.text("owned_by"); owner != "" {
		if f.text("ownership") == "i" {
			owner += " (identity column)"
		}
		d.props.add("Owned by", owner)
	}
	return d.withRelationSettings(f.err)
}

// withRelationSettings adds the owner, extension and comment of a sequence,
// which come from the relation section.
func (d *detailDecoder) withRelationSettings(err error) error {
	if err != nil {
		return err
	}
	set := d.sets["relation"]
	if len(set.rows) != 1 {
		return invalidRead("relation: %d rows for one sequence", len(set.rows))
	}
	f := fieldsOf("relation", set, 0)
	if f.text("persistence") == "u" {
		d.props.add("Persistence", "UNLOGGED")
	}
	d.props.add("Owner", f.text("owner"))
	if extension := f.text("extension"); extension != "" {
		d.props.add("Extension", extension)
	}
	if comment := f.textOrNil("comment"); comment != nil {
		d.props.add("Comment", *comment)
	}
	return f.err
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

var volatility = map[string]string{"i": "IMMUTABLE", "s": "STABLE", "v": "VOLATILE"}
var parallelSafety = map[string]string{"s": "SAFE", "r": "RESTRICTED", "u": "UNSAFE"}

func (d *detailDecoder) routine(detail *model.ObjectDetail) error {
	parameters := []model.Parameter{}
	err := each("parameters", d.sets["parameters"], func(f *fields) error {
		if f.isNull("type") {
			d.dropped.note("the type of a parameter of %s could not be written", d.object.Name)
		}
		parameter := parameterFrom(f)
		if f.text("mode") == "v" {
			d.lines.add("Parameter %s is VARIADIC.", parameterLabel(parameter))
		}
		parameters = append(parameters, parameter)
		return nil
	})
	if err != nil {
		return err
	}
	detail.Parameters = parameters

	set := d.sets["routine"]
	if len(set.rows) != 1 {
		return invalidRead("routine: %d rows for one routine", len(set.rows))
	}
	f := fieldsOf("routine", set, 0)
	d.props.add("Language", f.text("language"))
	if f.text("kind") == "w" {
		d.props.add("Kind", "window function")
	}
	if d.object.Key.Class == model.ClassFunction {
		d.props.add("Volatility", volatility[f.text("volatility")])
		if f.flag("is_strict") {
			d.props.add("On NULL input", "RETURNS NULL ON NULL INPUT")
		} else {
			d.props.add("On NULL input", "CALLED ON NULL INPUT")
		}
		d.props.add("Parallel", parallelSafety[f.text("parallel")])
		if f.flag("is_leakproof") {
			d.props.add("Leakproof", "yes")
		}
		d.props.add("Cost", f.text("cost"))
		if f.flag("returns_set") {
			d.props.add("Rows", f.text("estimated_rows"))
		}
	}
	if f.flag("security_definer") {
		d.props.add("Security", "DEFINER: runs with the rights of its owner")
	} else {
		d.props.add("Security", "INVOKER")
	}
	if settings := f.text("settings"); settings != "" {
		d.props.add("Settings", settings)
	}
	if defaults := f.integer("defaults"); defaults > 0 {
		d.lines.add("The last %d input parameters of %s have default values.", defaults, d.object.Name)
	}
	d.props.add("Owner", f.text("owner"))
	if extension := f.text("extension"); extension != "" {
		d.props.add("Extension", extension)
	}
	if comment := f.textOrNil("comment"); comment != nil {
		d.props.add("Comment", *comment)
	}
	return f.err
}

func parameterLabel(p model.Parameter) string {
	if p.Name != "" {
		return p.Name
	}
	return fmt.Sprintf("number %d", p.Ordinal)
}

// triggerObject: a trigger opened on its own is described by properties.
func (d *detailDecoder) triggerObject() error {
	set := d.sets["triggers"]
	if len(set.rows) != 1 {
		return invalidRead("triggers: %d rows for one trigger", len(set.rows))
	}
	f := fieldsOf("triggers", set, 0)
	bits := f.integer("type_bits")
	d.props.add("Timing", triggerTiming(bits))
	d.props.add("Events", strings.Join(triggerEvents(bits), ", "))
	d.props.add("Level", triggerLevel(bits))
	d.props.add("Function", f.text("function_name"))
	if f.text("enabled") == "D" {
		d.props.add("Enabled", "no")
	} else {
		d.props.add("Enabled", "yes")
	}
	d.triggerLines(f, d.object.Name)
	return f.err
}

var constraintKinds = map[string]string{"c": "CHECK", "f": "FOREIGN KEY", "p": "PRIMARY KEY", "u": "UNIQUE", "x": "EXCLUDE", "t": "CONSTRAINT TRIGGER"}

// constraintObject: a constraint opened on its own is described by properties.
func (d *detailDecoder) constraintObject() error {
	set := d.sets["constraints"]
	if len(set.rows) != 1 {
		return invalidRead("constraints: %d rows for one constraint", len(set.rows))
	}
	f := fieldsOf("constraints", set, 0)
	if f.isNull("definition") {
		d.dropped.note("the definition of constraint %s could not be written", d.object.Name)
	}
	kind, known := constraintKinds[f.text("type")]
	if !known {
		kind = f.text("type")
	}
	d.props.add("Type", kind)
	d.props.add("Definition", f.text("definition"))
	d.props.add("Validated", yesNo(f.flag("is_validated")))
	d.props.add("Deferrable", yesNo(f.flag("is_deferrable")))
	if !f.flag("is_local") {
		d.lines.add("Constraint %s is inherited from a parent table.", d.object.Name)
	}
	return f.err
}
