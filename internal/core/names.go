package core

import (
	"context"
	"fmt"
	"sort"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// Names returns the held names of a database. No I/O.
func (c *Core) Names(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID) (api.NamesView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	profile, database, err := c.dbLocked(profileID, databaseID)
	if err != nil {
		return api.NamesView{}, err
	}
	return c.namesViewLocked(profile, database), nil
}

// LoadNames reads names and edges. On dev and staging, displayed objects of
// the database are re-read with them (section 5.4).
func (c *Core) LoadNames(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID) (api.NamesView, error) {
	return c.loadNames(ctx, profileID, databaseID, byUser, true, true)
}

// loadNames reads names and edges and then, if asked, re-reads the details of
// displayed objects, so what is on screen is as fresh as the tree.
func (c *Core) loadNames(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID, from origin, fresh, rereadDisplayed bool) (api.NamesView, error) {
	if err := c.enter(); err != nil {
		return api.NamesView{}, err
	}
	defer c.leave()
	ctx, cancel := c.opCtx(ctx)
	defer cancel()

	c.mu.Lock()
	profile, database, err := c.dbLocked(profileID, databaseID)
	if err != nil {
		c.mu.Unlock()
		return api.NamesView{}, err
	}
	if !c.readAllowedLocked(ctx, profile, database, from) {
		view := c.namesViewLocked(profile, database)
		c.mu.Unlock()
		return view, nil
	}
	if database.names == nil {
		database.names = c.newUnitLocked(unitRef{profile: profileID, database: databaseID, kind: kindNames})
	}
	inFlight := c.startReadLocked(profile, database, database.names, fresh)
	c.mu.Unlock()
	result := c.wait(ctx, inFlight)

	if rereadDisplayed && result == vPublish {
		for _, key := range c.displayedKeys(database) {
			c.readDetail(ctx, profileID, key, false, automatic)
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if profile.databases[databaseID] != database {
		return api.NamesView{}, fmt.Errorf("the database entry was removed")
	}
	if result == vPublish && database.names != nil && database.names.hasData {
		var rereadBefore time.Time
		if from == byUser {
			rereadBefore = database.names.readStart // the user asked for everything to be fresh
		}
		c.startIntrospectionLocked(profile, database, from, rereadBefore)
	}
	return c.namesViewLocked(profile, database), nil
}

// displayedKeys lists the objects of a database that are on screen, by id.
func (c *Core) displayedKeys(database *databaseState) []m.ObjectKey {
	c.mu.Lock()
	defer c.mu.Unlock()
	var keys []m.ObjectKey
	for key := range database.displayed {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].ID < keys[j].ID })
	return keys
}

// origin says who asked for a read. Automatic reads run only on dev and
// staging, and recheck that under the lock just before their I/O (section 5.4,
// review 17).
type origin int

const (
	byUser origin = iota + 1
	automatic
)

// readAllowedLocked says whether a read may go ahead now. A user's read may
// first retry readiness (rows 4 and 5); an automatic one never does.
func (c *Core) readAllowedLocked(ctx context.Context, profile *profileState, database *databaseState, from origin) bool {
	if from == automatic {
		return automaticReadAllowedLocked(profile, database)
	}
	return c.readyForReadLocked(ctx, profile, database)
}

// automaticReadAllowedLocked is the rule for every automatic read: the
// database is dev or staging, and the decision row allows reading now without
// a readiness retry.
func automaticReadAllowedLocked(profile *profileState, database *databaseState) bool {
	row, _ := classify(profile, database)
	return database.env().AutoRefreshAllowed() && row == rowOK
}

// readyForReadLocked applies the decision for reading. Rows 4 and 5 allow a
// retry: readiness is probed again, and the read goes ahead only if the
// database is now online. Called and returns with c.mu held.
func (c *Core) readyForReadLocked(ctx context.Context, profile *profileState, database *databaseState) bool {
	row, _ := classify(profile, database)
	switch row {
	case rowOK:
		return true
	case rowNotReady, rowBlocked:
		c.mu.Unlock()
		c.retryReadiness(ctx, profile, database)
		c.mu.Lock()
		row, _ = classify(profile, database)
		return row == rowOK && profile.databases[database.id] == database
	}
	return false
}

// FocusGained re-reads names older than the configured age, on dev and
// staging databases only. Live and unset databases are never touched.
func (c *Core) FocusGained(ctx context.Context) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	now := c.clock.Now()
	type job struct {
		profile  m.ProfileID
		database m.DatabaseID
	}
	var jobs []job
	for _, profile := range c.profiles {
		for _, database := range profile.databases {
			if c.dueForAutoRefreshLocked(profile, database, now) {
				jobs = append(jobs, job{profile.settings.ID, database.id})
			}
		}
	}
	before, after := c.beforeAutoRead, c.afterAutoRead
	for _, queued := range jobs {
		c.wg.Add(1)
		go func(queued job) {
			defer c.wg.Done()
			if before != nil {
				before()
			}
			// loadNames rechecks the environment under the lock before any I/O.
			c.loadNames(c.root, queued.profile, queued.database, automatic, false, true)
			if after != nil {
				after()
			}
		}(queued)
	}
	c.mu.Unlock()
}

// dueForAutoRefreshLocked reports whether a database's held names are old
// enough to be read again on focus, and may be (section 5.4).
func (c *Core) dueForAutoRefreshLocked(profile *profileState, database *databaseState, now time.Time) bool {
	if !automaticReadAllowedLocked(profile, database) {
		return false
	}
	unit := database.names
	namesHeldAndIdle := unit != nil && unit.hasData && len(unit.flights) == 0
	return namesHeldAndIdle && now.Sub(unit.readStart) >= c.limits.FocusRefreshAge
}
