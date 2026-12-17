// Reading every object of a database in the background, after its names.

package fakecore

import (
	"context"
	"errors"

	"troth/internal/api"
	m "troth/internal/model"
)

// introspection is a simulated run; only the latest of a database goes on.
type introspection struct{ stopAsked bool }

// introspectionSteps is how many batches a simulated run takes.
const introspectionSteps = 8

// Introspect reads what is missing, as the real core does.
func (f *Fake) Introspect(ctx context.Context, id m.ProfileID, dbID m.DatabaseID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(id)
	if err != nil {
		return err
	}
	db, err := conn.db(dbID)
	if err != nil {
		return err
	}
	if _, read, _ := decide(conn, db); !read.Allow {
		return errors.New(read.Reason)
	}
	if !db.loaded {
		return errors.New("load the names first")
	}
	f.startIntrospection(conn, db)
	return nil
}

func (f *Fake) StopIntrospection(ctx context.Context, id m.ProfileID, dbID m.DatabaseID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(id)
	if err != nil {
		return err
	}
	db, err := conn.db(dbID)
	if err != nil {
		return err
	}
	if db.introspection != nil {
		db.introspection.stopAsked = true
		f.emit(api.Event{Profile: id, Database: dbID})
	}
	return nil
}

// startIntrospection is called with the lock held. Without a delay, as in most
// tests, there is no background: objects stay as they are until opened.
func (f *Fake) startIntrospection(conn *fakeConnection, db *fakeDatabase) {
	if f.Delay <= 0 {
		return
	}
	run := &introspection{}
	db.introspection, db.introspectionNote = run, ""
	go f.introspect(conn, db, run, conn.session)
}

func (f *Fake) introspect(conn *fakeConnection, db *fakeDatabase, run *introspection, session int) {
	for {
		f.sleep(context.Background(), 1)
		f.mu.Lock()
		if db.introspection != run {
			f.mu.Unlock()
			return // a newer run took over
		}
		why, finished := "", false
		_, read, _ := decide(conn, db)
		switch {
		case run.stopAsked:
			why, finished = "Stopped.", true
		case !read.Allow || conn.session != session:
			why, finished = "The connection ended.", true
		default:
			finished = f.readBatch(db)
		}
		if finished {
			db.introspection, db.introspectionNote = nil, why
		}
		f.emit(api.Event{Profile: conn.profile.ID, Database: db.id})
		f.mu.Unlock()
		if finished {
			return
		}
	}
}

// readBatch reads the next objects nobody has read yet, and reports whether
// none are left. Objects with a scripted outcome wait until they are opened.
func (f *Fake) readBatch(db *fakeDatabase) (finished bool) {
	batch := len(db.objects)/introspectionSteps + 1
	for _, object := range db.objects {
		if object.state != api.UnitNotLoaded || object.reading != nil || object.outcome != "" {
			continue
		}
		if batch == 0 {
			return false
		}
		batch--
		if object.detail == nil {
			object.detail = genericDetail(db, object)
		}
		object.state, object.shown, object.readAt = api.UnitRead, true, f.now()
		object.mark = objMark(db, object, object.readAt)
	}
	return true
}

// introspectionView counts what is held, as the real core does.
func introspectionView(db *fakeDatabase) api.Introspection {
	view := api.Introspection{Running: db.introspection != nil, Stopping: db.introspection != nil && db.introspection.stopAsked}
	if !db.loaded {
		return view
	}
	for _, object := range db.objects {
		if object.state == api.UnitDropped || object.state == api.UnitNoLongerListed {
			continue
		}
		view.Total++
		switch object.state {
		case api.UnitRead:
			view.Current++
		case api.UnitFailed:
			view.Failed++
		}
	}
	if view.Current < view.Total {
		view.Note = db.introspectionNote
	}
	return view
}
