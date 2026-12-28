package core

import (
	"sort"
	"sync"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// After a server has answered, each of its databases is checked and then loaded
// in the background, several at once. What arrives is sent as an event for its
// database, so one slow or locked database keeps nobody waiting for the others.

// databasesAtOnce is how many databases of one server are worked on together.
// Catalog reads take no locks that hold up other work and give up after a
// short wait, so this is the same for every connection.
const databasesAtOnce = 3

// openAllLocked opens selected matching databases and unlisted manual names.
func (c *Core) openAllLocked(profile *profileState) {
	var ids []m.DatabaseID
	for databaseID, database := range profile.databases {
		if !profile.settings.LoadsAutomatically(database.name) {
			continue
		}
		if database.comparison.identity == api.Matching || profile.isUnlisted(database) {
			ids = append(ids, databaseID)
		}
	}
	c.openDatabasesLocked(profile, ids)
}

// isUnlisted reports a database named by hand that the server did not list. Its
// evidence has to be read in the database itself.
func (profile *profileState) isUnlisted(database *databaseState) bool {
	return database.observed == nil && profile.names(database.name)
}

// openDatabasesLocked starts checking and loading databases, by name. It
// returns at once.
func (c *Core) openDatabasesLocked(profile *profileState, ids []m.DatabaseID) {
	sort.Slice(ids, func(i, j int) bool {
		return profile.databases[ids[i]].name < profile.databases[ids[j]].name
	})
	unlisted := map[m.DatabaseID]bool{}
	for _, databaseID := range ids {
		database := profile.databases[databaseID]
		unlisted[databaseID] = profile.isUnlisted(database)
		database.opening++
	}
	session, limit := profile.session, databasesAtOnce
	c.wg.Go(func() {
		forEachDatabase(limit, ids, func(databaseID m.DatabaseID) {
			if unlisted[databaseID] {
				c.probeEvidence(c.root, profile, session, databaseID)
			}
			c.openDatabase(profile, session, databaseID)
			c.mu.Lock()
			defer c.mu.Unlock()
			if database, exists := profile.databases[databaseID]; exists && database.opening > 0 {
				database.opening--
				c.emitLocked(profile.settings.ID, databaseID, nil)
			}
		})
		c.reopenLater(profile, session, limit, ids)
	})
}

// openDatabase checks one database and loads its names.
func (c *Core) openDatabase(profile *profileState, session uint64, databaseID m.DatabaseID) {
	if sessionEnded := c.probe(c.root, profile, session, databaseID, false); sessionEnded {
		c.afterSessionEnded(profile, session, databaseID)
	}
	if c.loadsNames {
		c.loadAfterConnecting(profile, session, databaseID)
	}
}

// reopenLater tries the databases again that were not open yet. A server that
// was just started lists a database as recovering, and then as online a
// moment before it lets anybody in, and the user is not to press Retry for
// either. Whether a database still recovers only the server's list says, so
// that is read again first.
func (c *Core) reopenLater(profile *profileState, session uint64, limit int, ids []m.DatabaseID) {
	for _, wait := range c.limits.ReopenAfter {
		var recovering bool
		ids, recovering = c.notOpenYet(profile, session, ids)
		if len(ids) == 0 {
			return
		}
		select {
		case <-time.After(wait):
		case <-c.root.Done():
			return
		}
		if recovering && !c.serverUnit(c.root, profile, session) {
			return // the server did not answer: the connection says so
		}
		forEachDatabase(limit, ids, func(databaseID m.DatabaseID) { c.openDatabase(profile, session, databaseID) })
	}
}

// stateRecovering is how SQL Server lists a database that it is still
// bringing up, which ends by itself.
const stateRecovering = "RECOVERING"

// notOpenYet returns those of the databases that will open by themselves:
// the ones the server lists as online but did not open, and the ones it
// lists as recovering, of which it says whether there are any. None, once
// the session they were tried in is over.
func (c *Core) notOpenYet(profile *profileState, session uint64, ids []m.DatabaseID) (closed []m.DatabaseID, recovering bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if profile.session != session {
		return nil, false
	}
	for _, databaseID := range ids {
		database, exists := profile.databases[databaseID]
		if !exists || database.comparison.identity != api.Matching || database.observed == nil {
			continue
		}
		switch {
		case database.observed.State == stateRecovering:
			closed, recovering = append(closed, databaseID), true
		case database.observed.State == "ONLINE" && database.availability == api.AvailNotReady:
			closed = append(closed, databaseID)
		}
	}
	return closed, recovering
}

// loadAfterConnecting reads the names of a database, unless current ones are
// held already.
func (c *Core) loadAfterConnecting(profile *profileState, session uint64, databaseID m.DatabaseID) {
	c.mu.Lock()
	database, exists := profile.databases[databaseID]
	wanted := exists && profile.session == session && database.availability != api.AvailNotReady && !heldAndCurrent(database.names)
	c.mu.Unlock()
	if wanted {
		// A failure is kept with the names and shown there.
		_, _ = c.loadNames(c.root, profile.settings.ID, databaseID, afterConnecting, false, true)
	}
}

func heldAndCurrent(unit *unitState) bool {
	return unit != nil && unit.hasData && unit.state == api.UnitRead && len(unit.stale) == 0 && len(unit.verify) == 0
}

// inBackgroundLocked does work for each database and returns at once. Close waits
// for all of it, and every read started after Close has begun ends immediately.
func (c *Core) inBackgroundLocked(limit int, ids []m.DatabaseID, work func(m.DatabaseID)) {
	c.wg.Go(func() { forEachDatabase(limit, ids, work) })
}

// forEachDatabase calls work for each database, in order and at most limit at
// once, and returns when all are done.
func forEachDatabase(limit int, ids []m.DatabaseID, work func(m.DatabaseID)) {
	var running sync.WaitGroup
	free := make(chan struct{}, limit)
	for _, databaseID := range ids {
		free <- struct{}{}
		running.Go(func() {
			work(databaseID)
			<-free
		})
	}
	running.Wait()
}
