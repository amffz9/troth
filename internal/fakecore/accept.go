// Accepting a database that became another one, and a database's own settings
// (design §3.3).

package fakecore

import (
	"context"
	"errors"
	"fmt"

	"troth/internal/api"
	m "troth/internal/model"
)

// AcceptDatabases checks all items first: if one is refused, nothing is accepted.
func (f *Fake) AcceptDatabases(ctx context.Context, id m.ProfileID, items []api.AcceptItem) (api.ConnectionView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(id)
	if err != nil {
		return api.ConnectionView{}, err
	}
	var chosen []*fakeDatabase
	for _, item := range items {
		db, err := conn.db(item.ID)
		if err != nil {
			return f.connView(conn), err
		}
		difference := differenceOf(conn, db)
		switch {
		case difference == nil:
			return f.connView(conn), errors.New("nothing was accepted: " + db.name + ": there is no difference to accept on a current connection")
		case difference.Token != item.Token:
			return f.connView(conn), errors.New("nothing was accepted: " + db.name + ": the evidence changed since it was shown; look at it again")
		}
		chosen = append(chosen, db)
	}
	for _, db := range chosen {
		db.known, db.differences, db.identity = db.observed, nil, api.Matching
		db.revision++
		db.knownSince = f.now()
		db.availability, db.engineState = api.AvailOnline, "ONLINE"
		// Nothing read from the other database is carried over.
		db.generation++
		db.history, db.loaded, db.objects, db.edges, db.schemas = false, false, nil, nil, nil
		db.names = api.Unit{State: api.UnitNotLoaded}
		f.emit(api.Event{Profile: id, Database: db.id})
	}
	f.emit(api.Event{Profile: id})
	return f.connView(conn), nil
}

// SetDatabaseSettings sets what a database has of its own; empty values make
// it follow its connection again.
func (f *Fake) SetDatabaseSettings(ctx context.Context, id m.ProfileID, dbID m.DatabaseID, settings api.DatabaseSettings) error {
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
	if !settings.Access.Valid() {
		return errors.New("Unknown access setting.")
	}
	db.ownAccess, db.ownTag = settings.Access, settings.Tag
	f.emit(api.Event{Profile: id, Database: dbID})
	return nil
}

// differenceOf describes a changed database, or is nil when there is nothing
// that could be accepted now.
func differenceOf(conn *fakeConnection, db *fakeDatabase) *api.DatabaseDifference {
	if db.identity != api.Changed || conn.transport != api.Connected {
		return nil
	}
	return &api.DatabaseDifference{
		Before: *db.known, BeforeSince: db.knownSince, Now: *db.observed, Differences: db.differences,
		Token: fmt.Sprintf("token-%s-%d", db.id, db.revision),
	}
}

func readOnly(conn *fakeConnection, db *fakeDatabase) bool {
	if db.ownAccess != m.AccessInherit {
		return db.ownAccess == m.AccessReadOnly
	}
	return !conn.profile.AllowChanges
}

func tagOf(conn *fakeConnection, db *fakeDatabase) string {
	if db.ownTag != "" {
		return db.ownTag
	}
	return conn.profile.Tag
}
