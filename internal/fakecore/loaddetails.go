// Reading every detail and source of one database at once.

package fakecore

import (
	"context"
	"errors"

	"troth/internal/api"
	m "troth/internal/model"
)

// detailsLoad is one LoadDetails in progress.
type detailsLoad struct {
	cancel context.CancelFunc
	result api.DetailsLoaded
}

func (load *detailsLoad) progress() *api.DetailsProgress {
	if load == nil {
		return nil
	}
	done := load.result.Read + load.result.AlreadyHeld + load.result.Failed
	return &api.DetailsProgress{Done: done, Listed: load.result.Listed}
}

// detailsPerDelay is how many objects are read in the time one takes that is
// opened by hand, so that the demo's larger databases do not take all day.
const detailsPerDelay = 5

// LoadDetails goes through the listed objects one by one. Those with a
// scripted problem keep it and count as failed.
func (f *Fake) LoadDetails(ctx context.Context, id m.ProfileID, dbID m.DatabaseID) (api.DetailsLoaded, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, db, err := f.database(id, dbID)
	if err != nil {
		return api.DetailsLoaded{}, err
	}
	if db.detailsLoad != nil {
		return api.DetailsLoaded{}, errors.New("the details of this database are being read already")
	}
	load := &detailsLoad{cancel: cancel}
	db.detailsLoad = load
	f.emit(api.Event{Profile: id, Database: dbID})

	f.loadListed(ctx, conn, db, load)

	load.result.Stopped = ctx.Err() != nil
	db.detailsLoad = nil
	f.emit(api.Event{Profile: id, Database: dbID})
	return load.result, nil
}

// StopLoadingDetails ends the LoadDetails of a database, if one runs.
func (f *Fake) StopLoadingDetails(ctx context.Context, id m.ProfileID, dbID m.DatabaseID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, db, err := f.database(id, dbID)
	if err != nil {
		return err
	}
	if db.detailsLoad != nil {
		db.detailsLoad.cancel()
	}
	return nil
}

// loadListed is called and returns with f.mu held, which it gives up while a
// simulated read takes its time.
func (f *Fake) loadListed(ctx context.Context, conn *fakeConnection, db *fakeDatabase, load *detailsLoad) {
	if load.result.Reason = whyNotRead(conn, db); load.result.Reason != "" {
		return
	}
	if db.names.State != api.UnitRead {
		f.mu.Unlock()
		_, _ = f.LoadNames(ctx, conn.profile.ID, db.id)
		f.mu.Lock()
	}
	objects := db.listedObjects()
	load.result.Listed = len(objects)
	for _, object := range objects {
		if !object.isHeld() {
			f.mu.Unlock()
			sleepFor(ctx, f.Delay/detailsPerDelay)
			f.mu.Lock()
		}
		if ctx.Err() != nil {
			return
		}
		if load.result.Reason = whyNotRead(conn, db); load.result.Reason != "" {
			return
		}
		f.loadObject(db, object, load)
		f.emit(api.Event{Profile: conn.profile.ID, Database: db.id, Key: &object.obj.Key})
	}
}

// loadObject reads one object and counts what came of it.
func (f *Fake) loadObject(db *fakeDatabase, object *fakeObject, load *detailsLoad) {
	switch {
	case object.isHeld():
		load.result.AlreadyHeld++
	case object.failsToRead():
		load.result.Failed++
	default:
		object.cancelRead()
		object.takeDetail(db, f.now())
		if hasStoredSource(object.obj.Key.Class) {
			object.takeSource(f.now())
		}
		load.result.Read++
	}
}

// whyNotRead says why nothing can be read from a database, or nothing.
func whyNotRead(conn *fakeConnection, db *fakeDatabase) string {
	_, read, _ := decide(conn, db)
	if !read.Allow || db.availability != api.AvailOnline {
		return read.Reason
	}
	return db.namesErr
}

// listedObjects leaves out constraints, which are read with their table.
func (d *fakeDatabase) listedObjects() []*fakeObject {
	var listed []*fakeObject
	for _, object := range d.objects {
		if !object.unlisted && object.obj.Key.Class != m.ClassConstraint {
			listed = append(listed, object)
		}
	}
	return listed
}

// isHeld reports whether the detail is held and current, and the source where
// the server stores one.
func (o *fakeObject) isHeld() bool {
	detail := o.shown && o.state == api.UnitRead && o.mark.Kind != api.MarkInconsistent
	source := !hasStoredSource(o.obj.Key.Class) || (o.source != nil && o.source.State == api.UnitRead)
	return detail && source
}

// failsToRead reports whether the object's script ends its reads badly.
func (o *fakeObject) failsToRead() bool {
	switch o.outcome {
	case "", "loading": // the second of these succeeds after a while
		return o.isGone()
	}
	return true
}

// database returns the connection and the database that a call names.
func (f *Fake) database(id m.ProfileID, dbID m.DatabaseID) (*fakeConnection, *fakeDatabase, error) {
	conn, err := f.conn(id)
	if err != nil {
		return nil, nil, err
	}
	db, err := conn.db(dbID)
	return conn, db, err
}
