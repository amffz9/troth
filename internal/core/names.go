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

// LoadNames reads names, outlines and edges. Automatic refresh also
// updates displayed objects of the database (section 5.4).
func (c *Core) LoadNames(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID) (api.NamesView, error) {
	c.touch(profileID)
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

// Automatic reads recheck the profile before I/O. Initial loading has its
// own selection and does not depend on the refresh preference.
type origin int

const (
	byUser origin = iota + 1
	automatic
	afterConnecting
	afterStatement // the user's own statement changed structure (structure.go)
)

// readAllowedLocked says whether a read may go ahead now. A user's read may
// first retry readiness (rows 4 and 5); an automatic one never does.
func (c *Core) readAllowedLocked(ctx context.Context, profile *profileState, database *databaseState, from origin) bool {
	switch from {
	case automatic:
		return automaticReadAllowedLocked(profile, database)
	case afterConnecting, afterStatement:
		row, _ := classify(profile, database)
		return row == rowOK
	}
	return c.readyForReadLocked(ctx, profile, database)
}

// Background refresh never retries a database that is not ready.
func automaticReadAllowedLocked(profile *profileState, database *databaseState) bool {
	row, _ := classify(profile, database)
	return row == rowOK && profile.settings.RefreshesOnFocus(database.name)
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

// FocusGained refreshes eligible catalogs older than the configured age.
func (c *Core) FocusGained(ctx context.Context) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	now := c.clock.Now()
	before, after := c.beforeAutoRead, c.afterAutoRead
	for profileID, profile := range c.profiles {
		var due []m.DatabaseID
		for databaseID, database := range profile.databases {
			if c.dueForAutoRefreshLocked(profile, database, now) {
				due = append(due, databaseID)
			}
		}
		c.inBackgroundLocked(databasesAtOnce, due, func(databaseID m.DatabaseID) {
			if before != nil {
				before()
			}
			// loadNames rechecks the environment under the lock before any I/O.
			c.loadNames(c.root, profileID, databaseID, automatic, false, true)
			if after != nil {
				after()
			}
		})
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
