package core

import (
	"sort"
	"sync"

	"troth/internal/api"
	m "troth/internal/model"
)

// After a server has answered, each of its databases is checked and then loaded
// in the background, several at once. What arrives is sent as an event for its
// database, so one slow or locked database keeps nobody waiting for the others.

// databasesAtOnce is how many databases of one server are worked on together. A
// server with a live database gets one at a time.
const databasesAtOnce = 3

// atOnce returns how many databases of the connection may be read together.
func (profile *profileState) atOnce() int {
	for _, database := range profile.databases {
		if database.known != nil && !profile.environmentOf(database).AutoRefreshAllowed() {
			return 1
		}
	}
	return databasesAtOnce
}

// openAllLocked opens every database that is the one seen before, and those
// named by hand that the server did not list.
func (c *Core) openAllLocked(profile *profileState) {
	var ids []m.DatabaseID
	for databaseID, database := range profile.databases {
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
	session := profile.session
	c.inBackgroundLocked(profile.atOnce(), ids, func(databaseID m.DatabaseID) {
		if unlisted[databaseID] {
			c.probeEvidence(c.root, profile, session, databaseID)
		}
		if sessionEnded := c.probe(c.root, profile, session, databaseID, false); sessionEnded {
			c.afterSessionEnded(profile, session, databaseID)
		}
		if c.loadsNames {
			c.loadAfterConnecting(profile, session, databaseID)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if database, exists := profile.databases[databaseID]; exists && database.opening > 0 {
			database.opening--
			c.emitLocked(profile.settings.ID, databaseID, nil)
		}
	})
}

// loadAfterConnecting reads the names of a database, unless current ones are
// held already. It is the one read that a live database gets without being
// asked for.
func (c *Core) loadAfterConnecting(profile *profileState, session uint64, databaseID m.DatabaseID) {
	c.mu.Lock()
	database, exists := profile.databases[databaseID]
	wanted := exists && profile.session == session && !heldAndCurrent(database.names)
	c.mu.Unlock()
	if wanted {
		// A failure is kept with the names and shown there.
		_, _ = c.loadNames(c.root, profile.settings.ID, databaseID, afterConnecting, false, true)
	}
}

func heldAndCurrent(unit *unitState) bool {
	return unit != nil && unit.hasData && unit.state == api.UnitRead && len(unit.stale) == 0 && len(unit.verify) == 0
}

// inBackgroundLocked calls work for each database, in order and at most limit
// at once. It returns at once. Close waits for all of it, and every read started
// after Close has begun ends immediately.
func (c *Core) inBackgroundLocked(limit int, ids []m.DatabaseID, work func(m.DatabaseID)) {
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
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
	}()
}
