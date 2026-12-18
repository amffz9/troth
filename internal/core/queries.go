package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
	"troth/internal/query"
)

// queryHost tells the query engine what the core knows of connections. Its
// methods are called without c.mu held.
type queryHost struct{ core *Core }

var _ query.Host = queryHost{}

func (h queryHost) Now() time.Time { return h.core.clock.Now() }

func (h queryHost) QueryChanged(profileID m.ProfileID, queryID api.QueryID) {
	h.core.mu.Lock()
	defer h.core.mu.Unlock()
	h.core.queueLocked(api.Event{Profile: profileID, Query: queryID})
}

func (h queryHost) Target(profileID m.ProfileID, databaseID m.DatabaseID) (query.Target, error) {
	h.core.mu.Lock()
	defer h.core.mu.Unlock()
	profile, database, err := h.core.dbLocked(profileID, databaseID)
	if err != nil {
		return query.Target{}, err
	}
	target := query.Target{
		Connection: profile.settings.Label,
		Ref:        database.ref(profileID),
		ReadOnly:   profile.readOnly(database),
		User:       profile.settings.User,
		Principal:  profile.principal(),
		Session:    profile.session,
		Generation: database.generation,
		Engine:     profile.settings.Engine,
	}
	// A catalog that is blocked by a lock does not stop a query.
	if row, why := classify(profile, database); row != rowOK && row != rowBlocked {
		target.Unusable = why
	}
	for _, other := range profile.databases {
		neighbour := query.Neighbour{ID: other.id, Name: other.name, ReadOnly: profile.readOnly(other)}
		// Whether another database can be read is the server's to say. Which
		// one it is has to be known here.
		if row, why := classify(profile, other); row == rowIdentity || row == rowUnknown {
			neighbour.Unusable = why
		}
		target.Neighbours = append(target.Neighbours, neighbour)
	}
	if profile.settings.Engine == m.EngineSQLite {
		target.Files = h.core.sqliteFilesLocked()
	}
	return target, nil
}

// sqliteFilesLocked lists the files of the SQLite connections, with whether
// Troth holds them read-only. The caller holds c.mu.
func (c *Core) sqliteFilesLocked() []query.KnownFile {
	var files []query.KnownFile
	for _, profile := range c.profiles {
		if profile.settings.Engine != m.EngineSQLite || profile.settings.File == "" {
			continue
		}
		readOnly := !profile.settings.AllowChanges
		for _, database := range profile.databases {
			readOnly = readOnly || profile.readOnly(database)
		}
		files = append(files, query.KnownFile{Path: profile.settings.File, ReadOnly: readOnly})
	}
	return files
}

// Held returns the names that are held for each database. For one that has
// become another database, or was not checked yet, there are none.
func (h queryHost) Held(profileID m.ProfileID) map[m.DatabaseID]query.Held {
	h.core.mu.Lock()
	defer h.core.mu.Unlock()
	held := map[m.DatabaseID]query.Held{}
	profile, ok := h.core.profiles[profileID]
	if !ok {
		return held
	}
	for _, database := range profile.databases {
		row, _ := classify(profile, database)
		unit := database.names
		if row == rowIdentity || row == rowUnknown || unit == nil || !unit.hasData {
			continue
		}
		known := query.Held{Names: unit.names, OnlyVisible: unit.coverage != m.CoverageFull}
		if len(unit.stale)+len(unit.verify)+len(staleForRow(profile, database)) > 0 {
			known.Old = fmt.Sprintf("The names in %s may have changed since they were read.", database.name)
		}
		held[database.id] = known
	}
	return held
}

// OpenSession logs in for a query tab and, before anything else is sent, checks
// which database answered (X2).
func (h queryHost) OpenSession(ctx context.Context, target query.Target, options m.QueryOptions) (m.QuerySession, m.QueryPlace, error) {
	c := h.core
	c.mu.Lock()
	profile, database, err := c.dbLocked(target.Ref.Profile, target.Ref.ID)
	if err == nil && (profile.session != target.Session || profile.conn == nil) {
		err = errors.New("the connection has changed")
	}
	if err == nil && database.known == nil {
		err = errors.New("nothing is known of this database yet")
	}
	if err != nil {
		c.mu.Unlock()
		return nil, m.QueryPlace{}, err
	}
	conn, known, principal := profile.conn, config.CloneEvidence(database.known.Evidence), profile.principal()
	c.mu.Unlock()

	openCtx, cancel := context.WithTimeout(ctx, c.limits.OpenTimeout)
	defer cancel()
	session, err := conn.OpenQuery(openCtx, target.Ref, options)
	if err != nil {
		return nil, m.QueryPlace{}, c.normalise(openCtx, err)
	}
	place, err := session.Place(openCtx)
	if err != nil {
		session.Close()
		return nil, m.QueryPlace{}, c.normalise(openCtx, err)
	}
	if problem := checkStamp(place.Stamp, &known, target.Ref, principal); problem != nil {
		session.Close()
		return nil, m.QueryPlace{}, h.otherDatabase(target, problem)
	}
	return session, place, nil
}

// otherDatabase reports that a database is not the one it was. The server is
// asked again, so that the tree shows it too.
func (h queryHost) otherDatabase(target query.Target, problem *evidenceProblem) error {
	h.SessionLost(target)
	return fmt.Errorf("another database answered than expected: %s", problem.reason)
}

// CheckPlace compares the place of an open session with what is remembered.
func (h queryHost) CheckPlace(target query.Target, place m.QueryPlace) error {
	c := h.core
	c.mu.Lock()
	profile, database, err := c.dbLocked(target.Ref.Profile, target.Ref.ID)
	if err == nil && database.known == nil {
		err = errors.New("nothing is known of this database yet")
	}
	if err != nil {
		c.mu.Unlock()
		return err
	}
	known, principal := config.CloneEvidence(database.known.Evidence), profile.principal()
	c.mu.Unlock()
	if problem := checkStamp(place.Stamp, &known, target.Ref, principal); problem != nil {
		return h.otherDatabase(target, problem)
	}
	return nil
}

// SessionLost finds out, in the background, what a lost query session says
// about the connection.
func (h queryHost) SessionLost(target query.Target) {
	c := h.core
	if c.enter() != nil {
		return
	}
	c.mu.Lock()
	profile := c.profiles[target.Ref.Profile]
	c.mu.Unlock()
	go func() {
		defer c.leave()
		if profile != nil {
			c.afterSessionEnded(profile, target.Session, target.Ref.ID)
		}
	}()
}

// queriesEndedLocked tells the query tabs that the connection's sessions are
// gone.
func (c *Core) queriesEndedLocked(profile *profileState) {
	for _, id := range c.Engine.ConnectionEnded(profile.settings.ID) {
		c.queueLocked(api.Event{Profile: profile.settings.ID, Query: id})
	}
}

func (c *Core) SavedQueries(ctx context.Context) (m.SavedQueries, error) {
	return c.store.SavedQueries()
}

// SaveQueries keeps the texts, except those of connections that are set to
// keep none (Profile.DontKeepQueries). The window leaves them out too; this
// holds even if it did not.
func (c *Core) SaveQueries(ctx context.Context, saved m.SavedQueries) error {
	c.mu.Lock()
	kept := []m.SavedQuery{}
	for _, query := range saved.Queries {
		if profile, ok := c.profiles[query.Profile]; !ok || !profile.settings.DontKeepQueries {
			kept = append(kept, query)
		}
	}
	c.mu.Unlock()
	saved.Queries = kept
	return c.store.SaveQueries(saved)
}
