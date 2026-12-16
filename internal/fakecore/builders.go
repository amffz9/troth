// Small constructors the data set uses to build connections, databases,
// objects and their details.

package fakecore

import (
	"fmt"
	"strings"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

func (f *Fake) addConn(p m.Profile, t api.Transport, since time.Time, msg string, srv *m.ServerInfo) *fakeConnection {
	if p.Engine == "" {
		p.Engine = "sqlserver"
	}
	c := &fakeConnection{profile: p, transport: t, since: since, message: msg, server: srv}
	f.conns = append(f.conns, c)
	return c
}

// addDB adds an approved, matching, online database unless changed afterwards.
func (c *fakeConnection) addDB(id, name string, env m.Environment, cov m.Coverage, approvedAt time.Time) *fakeDatabase {
	evidence := evidenceOf(name, fmt.Sprintf("%08x-1d2e-4f00-9a1b-%012x", len(c.dbs)+0x6f1d0000, len(name)*7919), "2026-12-01T09:14:03.120", "ONLINE", c.serverName())
	db := &fakeDatabase{
		id: m.DatabaseID(string(c.profile.ID) + "/" + id), name: name, env: env,
		identity: api.Matching, group: api.GroupUnchanged, availability: api.AvailOnline, engineState: "ONLINE",
		coverage: cov, approved: evidence, observed: evidence, strength: "strong: GUID, name and creation date",
		approvedAt: timeAt(approvedAt), revision: 1, nextObjID: 245575913 + len(c.dbs)*100000,
		names: api.Unit{State: api.UnitNotLoaded},
	}
	db.token = "tok-" + string(db.id) + "-1"
	c.dbs = append(c.dbs, db)
	return db
}

func (c *fakeConnection) serverName() string {
	if c.server != nil {
		return c.server.ServerName
	}
	return ""
}

// evidenceOf is the identity evidence of a database as the server reports it.
func evidenceOf(name, guid, created, state, server string) *m.DatabaseEvidence {
	e := &m.DatabaseEvidence{Name: name, CreateDate: created, State: state, ServerName: server}
	if guid != "" {
		e.GUID = stringPtr(guid)
	}
	return e
}

func (d *fakeDatabase) schema(name string) {
	for _, s := range d.schemas {
		if s.Name == name {
			return
		}
	}
	d.schemas = append(d.schemas, m.Schema{Key: m.ObjectKey{DB: d.id, Class: m.ClassSchema, ID: fmt.Sprint(len(d.schemas) + 1)}, Name: name})
}

// add creates an object that is listed but not yet read.
func (d *fakeDatabase) add(schema, name string, class m.Class) *fakeObject {
	if class != m.ClassDBTrigger { // the only kind outside every schema
		d.schema(schema)
	}
	d.nextObjID += 16
	key := m.ObjectKey{DB: d.id, Class: class, ID: fmt.Sprint(d.nextObjID), Created: "2026-11-02T10:14:03.120"}
	obj := &fakeObject{obj: m.Object{Key: key, Schema: schema, Name: name, ModifiedHint: "2026-12-10T08:00:00.000"},
		state: api.UnitNotLoaded}
	switch class {
	case m.ClassView, m.ClassProcedure, m.ClassFunction, m.ClassTrigger:
		obj.def = m.Definition{State: m.DefPresent, Text: fmt.Sprintf("CREATE %s [%s].[%s]\nAS\n  -- body of %s.%s\n  RETURN;\n", strings.ToUpper(string(class)), schema, name, schema, name)}
	}
	d.objects = append(d.objects, obj)
	return obj
}

// read marks an object as read at t with its detail already loaded.
func (o *fakeObject) read(d *fakeDatabase, t time.Time) *fakeObject {
	o.state = api.UnitRead
	o.shown = true
	if o.detail == nil {
		o.detail = genericDetail(d, o)
	}
	o.readAt = t
	o.mark = objMark(d, o, t)
	return o
}

// loadedAt marks the names of a database as read at t.
func (d *fakeDatabase) loadedAt(t time.Time) {
	d.loaded = true
	d.listAsServer()
	d.names = api.Unit{State: api.UnitRead, Mark: namesMark(d, t)}
}

func (d *fakeDatabase) addForeignKey(name string, from m.EdgeEnd, to m.EdgeEnd) {
	d.edges = append(d.edges, m.Edge{Key: d.partKey(m.ClassConstraint, from.ObjectID),
		Name: name, From: from, To: to, OnDelete: "NO_ACTION", OnUpdate: "NO_ACTION", Trusted: true})
}

func (o *fakeObject) setDetail(columns []m.Column, indexes []m.Index, checks []m.Check, triggers []m.Trigger) {
	o.detail = &m.ObjectDetail{Object: o.obj, Columns: columns, Indexes: indexes, Checks: checks, Triggers: triggers}
}

type columnSpec struct {
	name, typ string
	null      bool
	ident     bool
	def       *m.Definition
	defName   string
	computed  *m.Definition
	collation string
}

func columnsOf(obj *fakeObject, specs ...columnSpec) []m.Column {
	out := make([]m.Column, 0, len(specs))
	for i, spec := range specs {
		column := m.Column{Key: columnKey(obj, i+1), Ordinal: i + 1, Name: spec.name, Type: spec.typ, Nullable: spec.null,
			Collation: spec.collation, Default: m.Definition{State: m.DefAbsent}, Computed: m.Definition{State: m.DefAbsent}}
		if spec.ident {
			column.Identity = &m.Identity{Seed: "1", Increment: "1"}
		}
		if spec.def != nil {
			column.Default = *spec.def
			column.DefaultName = spec.defName
		}
		if spec.computed != nil {
			column.Computed = *spec.computed
			column.Persisted = true
		}
		out = append(out, column)
	}
	return out
}

func columnKey(o *fakeObject, ord int) m.ObjectKey {
	return m.ObjectKey{DB: o.obj.Key.DB, Class: m.ClassColumn, ID: fmt.Sprint(ord), Parent: o.obj.Key.ID}
}

func present(t string) *m.Definition { return &m.Definition{State: m.DefPresent, Text: t} }

func hidden() *m.Definition { return &m.Definition{State: m.DefHidden} }

func newIndex(o *fakeObject, id int, name, typ string, unique, pk, uq bool, parts ...m.IndexPart) m.Index {
	return m.Index{Key: m.ObjectKey{DB: o.obj.Key.DB, Class: m.ClassIndex, ID: fmt.Sprint(id), Parent: o.obj.Key.ID},
		Name: name, Type: typ, Unique: unique, PrimaryKey: pk, UniqueConstraint: uq, Parts: parts,
		Filter: m.Definition{State: m.DefAbsent}}
}

func columnPart(name string) m.IndexPart { return m.IndexPart{Kind: m.PartColumn, Text: name} }

func descendingColumn(name string) m.IndexPart {
	return m.IndexPart{Kind: m.PartColumn, Text: name, Descending: true}
}

func includedColumn(name string) m.IndexPart {
	return m.IndexPart{Kind: m.PartColumn, Text: name, Included: true}
}

func newCheck(o *fakeObject, name string, def m.Definition) m.Check {
	return m.Check{Key: m.ObjectKey{DB: o.obj.Key.DB, Class: m.ClassConstraint, ID: fmt.Sprint(o.obj.Key.ID, "9"), Parent: o.obj.Key.ID}, Name: name, Definition: def}
}

func newTrigger(o *fakeObject, name, timing string, events ...string) m.Trigger {
	return m.Trigger{Key: m.ObjectKey{DB: o.obj.Key.DB, Class: m.ClassTrigger, ID: fmt.Sprint(o.obj.Key.ID, "7"), Parent: o.obj.Key.ID, Created: o.obj.Key.Created},
		Name: name, Timing: timing, Events: events}
}

func resolvedEnd(o *fakeObject, columns ...string) m.EdgeEnd {
	return m.EdgeEnd{State: m.EndResolved, ObjectID: o.obj.Key.ID, Key: o.obj.Key, Schema: o.obj.Schema, Name: o.obj.Name, Columns: columns}
}

func stringPtr(s string) *string { return &s }

// genericDetail invents a plausible detail for objects without a hand-made one.
func genericDetail(db *fakeDatabase, object *fakeObject) *m.ObjectDetail {
	det := &m.ObjectDetail{Object: object.obj}
	switch object.obj.Key.Class {
	case m.ClassTable:
		columnCount := 4
		if strings.HasPrefix(db.name, "Warehouse") {
			columnCount = 20
		}
		specs := []columnSpec{{name: "Id", typ: "int", ident: true}}
		for i := 2; i <= columnCount; i++ {
			switch i {
			case 2:
				specs = append(specs, columnSpec{name: "Name", typ: "nvarchar(100)", collation: "SQL_Latin1_General_CP1_CI_AS"})
			case 3:
				specs = append(specs, columnSpec{name: "CreatedAt", typ: "datetime2(3)", def: present("(sysutcdatetime())"), defName: "DF_" + object.obj.Name + "_CreatedAt"})
			default:
				specs = append(specs, columnSpec{name: fmt.Sprintf("Attribute%02d", i), typ: "varchar(40)", null: true, collation: "SQL_Latin1_General_CP1_CI_AS"})
			}
		}
		det.Columns = columnsOf(object, specs...)
		det.Indexes = []m.Index{newIndex(object, 1, "PK_"+object.obj.Name, "CLUSTERED", true, true, false, columnPart("Id"))}
	case m.ClassView:
		det.Columns = columnsOf(object, columnSpec{name: "Id", typ: "int"}, columnSpec{name: "Label", typ: "nvarchar(200)", null: true})
	case m.ClassProcedure:
		det.Parameters = []m.Parameter{{Ordinal: 1, Name: "@Id", Type: "int"}, {Ordinal: 2, Name: "@Result", Type: "int", Output: true}}
	case m.ClassFunction:
		det.Parameters = []m.Parameter{{Ordinal: 0, Type: "decimal(12,2)"}, {Ordinal: 1, Name: "@OrderId", Type: "bigint"}}
	case m.ClassSynonym:
		det.SynonymFor = "[Billing].[dbo].[Customers]"
	}
	return det
}
