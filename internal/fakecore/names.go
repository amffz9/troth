// Loading and showing the names of one database.

package fakecore

import (
	"context"

	"troth/internal/api"
	m "troth/internal/model"
)

func (f *Fake) Names(ctx context.Context, id m.ProfileID, dbID m.DatabaseID) (api.NamesView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(id)
	if err != nil {
		return api.NamesView{}, err
	}
	db, err := conn.db(dbID)
	if err != nil {
		return api.NamesView{}, err
	}
	return f.namesView(conn, db), nil
}

// LoadNames refuses what §6.2 refuses, fails with the database's scripted
// error when it has one (not ready, blocked), and otherwise generates or
// re-reads the names.
func (f *Fake) LoadNames(ctx context.Context, id m.ProfileID, dbID m.DatabaseID) (api.NamesView, error) {
	f.mu.Lock()
	conn, err := f.conn(id)
	if err != nil {
		f.mu.Unlock()
		return api.NamesView{}, err
	}
	db, err := conn.db(dbID)
	if err != nil {
		f.mu.Unlock()
		return api.NamesView{}, err
	}
	if _, read, _ := decide(conn, db); !read.Allow {
		view := f.namesView(conn, db)
		f.mu.Unlock()
		return view, nil
	}
	db.cancelRead()
	prev := db.names
	thisRead := &namesRead{before: prev}
	db.reading = thisRead
	db.names = api.Unit{State: api.UnitLoading, Mark: api.Mark{Kind: api.MarkPartial, Reasons: []string{"Names are loading."}}}
	f.emit(api.Event{Profile: id, Database: dbID})
	f.mu.Unlock()

	f.sleep(ctx, 2)

	f.mu.Lock()
	defer f.mu.Unlock()
	if db.reading != thisRead {
		return f.namesView(conn, db), nil // cancelled meanwhile: publish nothing
	}
	db.reading = nil
	switch {
	case db.namesErr != "":
		db.names = prev
		if db.loaded {
			db.names.State = api.UnitStale
			db.names.Mark = api.Mark{Kind: api.MarkStale, At: prev.Mark.At, Reasons: []string{db.namesErr}}
		} else {
			db.names = api.Unit{State: api.UnitFailed, Error: db.namesErr,
				Mark: api.Mark{Kind: api.MarkPartial, Reasons: []string{"Names could not be read."}}}
		}
		db.names.Error = db.namesErr
	default:
		f.readNames(db)
	}
	f.emit(api.Event{Profile: id, Database: dbID})
	return f.namesView(conn, db), nil
}

// readNames makes a database's names read now, generating them the first time.
func (f *Fake) readNames(db *fakeDatabase) {
	if !db.loaded && db.generate != nil {
		db.generate(f, db)
		db.listAsServer()
	}
	db.loaded = true
	db.names = api.Unit{State: api.UnitRead, Mark: namesMark(db, f.now())}
}

func (f *Fake) namesView(conn *fakeConnection, db *fakeDatabase) api.NamesView {
	view := api.NamesView{Database: f.dbView(conn, db), History: db.history}
	if !view.Database.Show.Allow && !db.history {
		return view
	}
	if !db.loaded {
		return view
	}
	view.Schemas = db.schemas
	view.NotRead = db.notRead
	view.Objects = make([]api.ObjectRow, 0, len(db.objects))
	for _, obj := range db.objects {
		if obj.unlisted {
			continue
		}
		row := f.objRow(obj)
		if db.history {
			row.Mark = api.Mark{Kind: api.MarkStale, At: row.Mark.At, Reasons: []string{"History: read before the identity changed."}}
		} else if view.Database.Names.State == api.UnitStale && row.State == api.UnitRead {
			row.State = api.UnitStale
			row.Mark = api.Mark{Kind: api.MarkStale, At: row.Mark.At, Reasons: view.Database.Names.Mark.Reasons}
		} else if view.Database.Names.State == api.UnitStale && row.State == api.UnitNotLoaded {
			// The real core marks these too: the name itself comes from a stale list.
			row.Mark = api.Mark{Kind: api.MarkStale, Reasons: view.Database.Names.Mark.Reasons}
		}
		view.Objects = append(view.Objects, row)
	}
	return view
}
