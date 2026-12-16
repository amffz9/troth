// What a real server lists beside the tables, views and routines: every
// constraint and trigger is an object of its own, and every database has a
// dozen built-in schemas. The window must cope with both, so the demo has them.

package fakecore

import (
	"fmt"

	"troth/internal/api"
	m "troth/internal/model"
)

// builtInSchemas is what SQL Server creates in every database.
var builtInSchemas = []string{"dbo", "guest", "INFORMATION_SCHEMA", "sys", "db_owner", "db_accessadmin", "db_securityadmin",
	"db_ddladmin", "db_backupoperator", "db_datareader", "db_datawriter", "db_denydatareader", "db_denydatawriter"}

// listAsServer adds the built-in schemas and the parts of every table to a
// database whose objects are complete. It must run once for each name list.
func (d *fakeDatabase) listAsServer() {
	for _, name := range builtInSchemas {
		d.schema(name)
	}
	for _, object := range append([]*fakeObject(nil), d.objects...) {
		if object.state != api.UnitDropped && object.state != api.UnitNoLongerListed {
			d.listPartsOf(object)
		}
	}
	for _, edge := range d.edges {
		d.listPart(edge.From.Schema, edge.Name, edge.Key)
	}
	sortObjects(d)
}

// listPartsOf lists the constraints and triggers an object's page shows.
func (d *fakeDatabase) listPartsOf(object *fakeObject) {
	detail := object.detail
	if detail == nil {
		detail = genericDetail(d, object) // the same one a later read gives
	}
	schema, parent := object.obj.Schema, object.obj.Key.ID
	for _, index := range detail.Indexes {
		if index.PrimaryKey || index.UniqueConstraint {
			d.listPart(schema, index.Name, d.partKey(m.ClassConstraint, parent))
		}
	}
	for _, column := range detail.Columns {
		if column.DefaultName != "" {
			d.listPart(schema, column.DefaultName, d.partKey(m.ClassConstraint, parent))
		}
	}
	for _, check := range detail.Checks {
		d.listPart(schema, check.Name, check.Key)
	}
	for _, trigger := range detail.Triggers {
		d.listPart(schema, trigger.Name, trigger.Key)
	}
}

func (d *fakeDatabase) listPart(schema, name string, key m.ObjectKey) {
	d.objects = append(d.objects, &fakeObject{obj: m.Object{Key: key, Schema: schema, Name: name}, state: api.UnitNotLoaded})
}

// partKey makes the key of a constraint or trigger that belongs to an object.
func (d *fakeDatabase) partKey(class m.Class, parent string) m.ObjectKey {
	d.nextObjID += 3
	return m.ObjectKey{DB: d.id, Class: class, ID: fmt.Sprint(d.nextObjID), Parent: parent, Created: "2026-11-02T10:14:03.120"}
}
