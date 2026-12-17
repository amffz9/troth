// Accepting a database that became another one, and setting an environment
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

// SetEnvironment sets a database's own environment; an empty one makes it
// follow its connection again.
func (f *Fake) SetEnvironment(ctx context.Context, id m.ProfileID, dbID m.DatabaseID, env m.Environment) error {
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
	if !env.Valid() {
		return errors.New("Unknown environment.")
	}
	db.ownEnvironment = env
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

func environmentOf(conn *fakeConnection, db *fakeDatabase) m.Environment {
	if db.ownEnvironment != m.EnvUnset {
		return db.ownEnvironment
	}
	return conn.profile.Environment
}
