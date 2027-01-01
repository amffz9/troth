// Opening, showing, closing and the source of one object.

package fakecore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// OpenObject simulates the read of one object. Objects with a scripted
// outcome show it: a retry that ends stale with the earlier read kept, a
// failed read, or an inconsistent one.
func (f *Fake) OpenObject(ctx context.Context, id m.ProfileID, key m.ObjectKey) (api.ObjectView, error) {
	f.mu.Lock()
	conn, db, obj, err := f.find(id, key)
	if err != nil {
		f.mu.Unlock()
		return api.ObjectView{}, err
	}
	obj.open = true
	_, read, _ := decide(conn, db)
	if !read.Allow || db.history || obj.isGone() {
		view := f.objectView(conn, db, obj)
		if !read.Allow {
			view.Unit.Error = read.Reason
		}
		f.mu.Unlock()
		return view, nil
	}
	obj.cancelRead()
	prev := *obj
	thisRead := &objectRead{before: prev}
	obj.reading = thisRead
	obj.state, obj.attempt, obj.err = api.UnitLoading, 1, ""
	obj.mark = api.Mark{Kind: api.MarkPartial, At: prev.mark.At, Reasons: []string{"Loading."}}
	f.emit(api.Event{Profile: id, Database: key.DB, Key: &key})
	f.mu.Unlock()

	f.sleep(ctx, 1)
	f.mu.Lock()
	if obj.reading == thisRead && (prev.outcome == "stale" || prev.outcome == "loading") {
		obj.attempt = 2
		obj.mark.Reasons = []string{"Catalog changing, retrying (attempt 2 of 3)."}
		f.emit(api.Event{Profile: id, Database: key.DB, Key: &key})
		f.mu.Unlock()
		f.sleep(ctx, 2)
		f.mu.Lock()
	}
	defer f.mu.Unlock()
	if obj.reading != thisRead {
		return f.objectView(conn, db, obj), nil // closed or cancelled meanwhile: publish nothing
	}
	obj.reading = nil
	switch prev.outcome {
	case "stale":
		*obj = prev
		obj.open = true
		obj.state, obj.attempt = api.UnitStale, 0
		obj.err = "Catalog changing, 3 attempts failed. Showing the earlier read." // also the reason, as in the real core
		obj.mark = api.Mark{Kind: api.MarkStale, At: prev.mark.At, Reasons: []string{"Catalog changing, 3 attempts failed. Showing the earlier read."}}
	case "failed":
		*obj = prev
		obj.open = true
	case "inconsistent":
		*obj = prev
		obj.open = true
	case "dropped", "no-longer-listed":
		*obj = prev
		obj.open = true
		obj.foundGone(db)
	default:
		obj.takeDetail(db, f.now())
	}
	f.emit(api.Event{Profile: id, Database: key.DB, Key: &key})
	return f.objectView(conn, db, obj), nil
}

// takeDetail makes the object's made-up detail the one just read.
func (o *fakeObject) takeDetail(db *fakeDatabase, at time.Time) {
	o.state, o.attempt, o.err = api.UnitRead, 0, ""
	o.shown = true
	o.readAt = at
	if o.detail == nil {
		o.detail = genericDetail(db, o)
	}
	o.mark = objMark(db, o, at)
	o.outcome = ""
}

// takeSource makes the definition the server stores the one just read.
func (o *fakeObject) takeSource(at time.Time) {
	mark := api.Mark{Kind: api.MarkRead, At: &at}
	if o.def.State == m.DefHidden {
		mark = api.Mark{Kind: api.MarkPartial, At: &at, Reasons: []string{"The server withholds this definition from this login."}}
	}
	o.source = &api.Unit{State: api.UnitRead, Mark: mark}
}

func (o *fakeObject) isGone() bool {
	return o.state == api.UnitDropped || o.state == api.UnitNoLongerListed
}

// foundGone marks an object that the server no longer has for this login. What
// was read before stays on its page. Only full coverage proves that it was
// dropped, and only then does it leave the names, with its parts.
func (o *fakeObject) foundGone(db *fakeDatabase) {
	if db.coverage != m.CoverageFull {
		o.state = api.UnitNoLongerListed
		o.err = "No longer listed. It may have been dropped, or this login may have lost access; coverage is not proven, so it is not called dropped."
		o.mark = staleSince(o.mark, "No longer listed by the server for this login.")
		return
	}
	o.state = api.UnitDropped
	o.err = "Dropped: absent from a read with full coverage."
	o.mark = staleSince(o.mark, "Dropped: absent from the last read, which had full coverage.")
	o.unlisted = true
	for _, part := range db.objects {
		if part.obj.Key.Parent == o.obj.Key.ID {
			part.unlisted = true
		}
	}
}

func (f *Fake) Object(ctx context.Context, id m.ProfileID, key m.ObjectKey) (api.ObjectView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, d, o, err := f.find(id, key)
	if err != nil {
		return api.ObjectView{}, err
	}
	return f.objectView(c, d, o), nil
}

// CloseObject stops showing an object. A read in progress publishes nothing.
func (f *Fake) CloseObject(ctx context.Context, id m.ProfileID, key m.ObjectKey) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, _, object, err := f.find(id, key); err == nil {
		object.open = false
		object.cancelRead()
	}
}

// Source returns the stored definition when there is one, else DDL generated
// from the detail read, labelled incomplete where the read was partial.
func (f *Fake) Source(ctx context.Context, id m.ProfileID, key m.ObjectKey) (api.SourceView, error) {
	f.mu.Lock()
	conn, db, object, err := f.find(id, key)
	f.mu.Unlock()
	if err != nil {
		return api.SourceView{}, err
	}
	f.sleep(ctx, 1)
	f.mu.Lock()
	defer f.mu.Unlock()
	_, read, _ := decide(conn, db)
	if !read.Allow || db.history {
		unit := api.Unit{State: api.UnitFailed, Error: read.Reason, Mark: api.Mark{Kind: api.MarkStale, Reasons: []string{read.Reason}}}
		if db.history {
			unit.Error = "Source is not read for a database whose identity changed."
		}
		return api.SourceView{Unit: unit, Definition: m.Definition{State: m.DefAbsent}}, nil
	}
	if hasStoredSource(object.obj.Key.Class) {
		object.takeSource(f.now())
		f.emit(api.Event{Profile: id, Database: key.DB, Key: &key})
	}
	if held := heldSource(db, object); held != nil {
		return *held, nil
	}
	return api.SourceView{Unit: api.Unit{State: api.UnitNotLoaded, Error: "Open the object first: DDL is generated from its detail."},
		Definition: m.Definition{State: m.DefAbsent}}, nil
}

// hasStoredSource reports whether the server stores the text of this class.
func hasStoredSource(class m.Class) bool {
	switch class {
	case m.ClassView, m.ClassProcedure, m.ClassFunction, m.ClassTrigger:
		return true
	}
	return false
}

// heldSource is the source as last read, or DDL generated from the detail
// held; nil while there is neither.
func heldSource(db *fakeDatabase, object *fakeObject) *api.SourceView {
	if hasStoredSource(object.obj.Key.Class) {
		if object.source == nil {
			return nil
		}
		unit := *object.source
		if db.history {
			unit = api.Unit{State: api.UnitStale, Mark: staleSince(unit.Mark, "History: read before the identity changed. Not current.")}
		}
		return &api.SourceView{Unit: unit, Definition: object.def}
	}
	if object.detail == nil || !object.shown {
		return nil
	}
	ddl, incomplete := generateDDL(db, object)
	mark := api.Mark{Kind: api.MarkRead, At: object.mark.At}
	if len(incomplete) > 0 {
		mark = api.Mark{Kind: api.MarkPartial, At: object.mark.At, Reasons: incomplete}
	}
	if object.state == api.UnitStale {
		mark = api.Mark{Kind: api.MarkStale, At: object.mark.At, Reasons: object.mark.Reasons}
	}
	return &api.SourceView{Unit: api.Unit{State: object.state, Mark: mark}, Definition: m.Definition{State: m.DefPresent, Text: ddl},
		Generated: true, Incomplete: incomplete}
}

// find returns the connection, database and object a key names.
func (f *Fake) find(id m.ProfileID, key m.ObjectKey) (*fakeConnection, *fakeDatabase, *fakeObject, error) {
	conn, err := f.conn(id)
	if err != nil {
		return nil, nil, nil, err
	}
	db, err := conn.db(key.DB)
	if err != nil {
		return nil, nil, nil, err
	}
	obj := db.object(key)
	if obj == nil {
		return nil, nil, nil, errors.New("This object is not in the current name list. It may have moved or been renamed since the names were read.")
	}
	return conn, db, obj, nil
}

func (f *Fake) objectView(conn *fakeConnection, db *fakeDatabase, object *fakeObject) api.ObjectView {
	database := f.dbView(conn, db)
	view := api.ObjectView{Profile: conn.profile.ID, Database: database, Key: object.obj.Key, History: db.history,
		Unit: api.Unit{State: object.state, Mark: object.mark, Attempt: object.attempt, Error: object.err}}
	if db.history {
		view.Unit.State = api.UnitStale
		view.Unit.Mark = api.Mark{Kind: api.MarkStale, At: object.mark.At, Reasons: []string{"History: read before the identity changed. Not current."}}
	} else if !database.Read.Allow || db.availability != api.AvailOnline {
		if view.Unit.State == api.UnitRead {
			view.Unit.State = api.UnitStale
			view.Unit.Mark = api.Mark{Kind: api.MarkStale, At: object.mark.At, Reasons: []string{database.Show.Reason}}
		}
	}
	if object.shown && object.detail != nil {
		view.Detail = object.detail
	}
	edgesAt := db.names.Mark.At
	view.EdgesReadAt = edgesAt
	count := 0
	for _, edge := range db.edges {
		if edge.From.State == m.EndResolved && edge.From.Key == object.obj.Key {
			view.ForeignKeys = append(view.ForeignKeys, edge)
		}
		if edge.To.State == m.EndResolved && edge.To.Key == object.obj.Key {
			view.ReferencedBy = append(view.ReferencedBy, edge)
			count++
		}
	}
	if db.coverage == m.CoverageFull {
		view.ReferencedByWording = fmt.Sprintf("%d", count)
	} else {
		view.ReferencedByWording = fmt.Sprintf("%d visible to this login", count)
	}
	view.Source = heldSource(db, object)
	return view
}
