package core

import (
	"context"
	"errors"
	"maps"

	"troth/internal/api"
	m "troth/internal/model"
)

// Reading all details of a database, because the user asked for it. Each
// object is read as if the user had opened it (readDetail, readSource), so every
// rule of such a read holds here too. They are read one after the other: most
// engines keep one catalog session for a database, and an object that the user
// opens meanwhile then waits for one read at most.

// detailsLoad is one LoadDetails in progress. c.mu guards what changes.
type detailsLoad struct {
	profile    *profileState
	database   *databaseState
	generation uint64 // of the database when this began
	// Their ids, which never change, for what is read without c.mu.
	profileID  m.ProfileID
	databaseID m.DatabaseID

	cancel   context.CancelFunc
	listed   int
	outcomes map[m.ObjectKey]loadOutcome // of the objects that had their turn
	why      string                      // why the database cannot be read any further
}

// loadOutcome is what came of one object.
type loadOutcome int

const (
	loadRead loadOutcome = iota + 1
	loadAlreadyHeld
	loadFailed
)

// loadRounds is how often the objects are gone through. The second round
// mostly finds nothing to do. It is for what became stale while the others were
// read: a lock on one object, for example, makes all that is held stale.
const loadRounds = 2

// LoadDetails reads every detail and source of a database that is not held and
// current. A failure of one object is counted and does not end the rest.
func (c *Core) LoadDetails(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID) (api.DetailsLoaded, error) {
	if err := c.enter(); err != nil {
		return api.DetailsLoaded{}, err
	}
	defer c.leave()
	ctx, cancel := c.opCtx(ctx)
	defer cancel()

	load, err := c.beginLoad(profileID, databaseID, cancel)
	if err != nil {
		return api.DetailsLoaded{}, err
	}
	for range loadRounds {
		if !c.loadRound(ctx, load) {
			break
		}
	}
	return c.endLoad(load, ctx.Err() != nil), nil
}

// StopLoadingDetails ends the LoadDetails of a database, if one runs.
func (c *Core) StopLoadingDetails(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, database, err := c.dbLocked(profileID, databaseID)
	if err != nil {
		return err
	}
	if database.detailsLoad != nil {
		database.detailsLoad.cancel()
	}
	return nil
}

func (c *Core) beginLoad(profileID m.ProfileID, databaseID m.DatabaseID, cancel context.CancelFunc) (*detailsLoad, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	profile, database, err := c.dbLocked(profileID, databaseID)
	if err != nil {
		return nil, err
	}
	if database.detailsLoad != nil {
		return nil, errors.New("the details of this database are being read already")
	}
	load := &detailsLoad{profile: profile, database: database, generation: database.generation,
		profileID: profileID, databaseID: databaseID, cancel: cancel, outcomes: map[m.ObjectKey]loadOutcome{}}
	database.detailsLoad = load
	c.emitLocked(profileID, databaseID, nil)
	return load, nil
}

func (c *Core) endLoad(load *detailsLoad, stopped bool) api.DetailsLoaded {
	c.mu.Lock()
	defer c.mu.Unlock()
	load.database.detailsLoad = nil
	c.emitLocked(load.profileID, load.databaseID, nil)
	result := api.DetailsLoaded{Listed: load.listed, Reason: load.why, Stopped: stopped}
	for _, outcome := range load.outcomes {
		switch outcome {
		case loadRead:
			result.Read++
		case loadAlreadyHeld:
			result.AlreadyHeld++
		case loadFailed:
			result.Failed++
		}
	}
	return result
}

func (load *detailsLoad) progress() *api.DetailsProgress {
	return &api.DetailsProgress{Done: len(load.outcomes), Listed: load.listed}
}

// loadRound goes through the listed objects once. It reports whether it came to
// the end.
func (c *Core) loadRound(ctx context.Context, load *detailsLoad) bool {
	if !c.mayGoOn(ctx, load) {
		return false
	}
	c.loadNamesUnlessCurrent(ctx, load)
	if !c.mayGoOn(ctx, load) {
		return false
	}
	keys, listed := c.objectsToLoad(load)
	if !listed {
		return false
	}
	for _, key := range keys {
		if !c.mayGoOn(ctx, load) {
			return false
		}
		c.loadObject(ctx, load, key)
	}
	return true
}

// mayGoOn reports whether the next read may be made, and notes why not. Like
// every read by the user, it asks a database again that was not ready.
func (c *Core) mayGoOn(ctx context.Context, load *detailsLoad) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	ready := !c.isReplacedLocked(load) && c.readyForReadLocked(ctx, load.profile, load.database)
	switch {
	case ctx.Err() != nil:
		return false // stopped, which needs no reason
	case c.isReplacedLocked(load):
		load.why = "This is no longer the database it was when the reading began."
		return false
	case !ready:
		_, load.why = classify(load.profile, load.database)
		return false
	}
	return true
}

// isReplacedLocked reports whether the database was removed, or another one was
// accepted in its place, since the load began.
func (c *Core) isReplacedLocked(load *detailsLoad) bool {
	_, database, err := c.dbLocked(load.profileID, load.databaseID)
	return err != nil || database != load.database || database.generation != load.generation
}

func (c *Core) loadNamesUnlessCurrent(ctx context.Context, load *detailsLoad) {
	c.mu.Lock()
	current := heldAndCurrent(load.database.names)
	c.mu.Unlock()
	if !current {
		// A failure is kept with the names; an earlier list still serves.
		_, _ = c.loadNames(ctx, load.profileID, load.databaseID, byUser, false, false)
	}
}

// objectsToLoad lists the objects of a round and brings the outcomes of the
// round before in line with it. It reports whether there is a list at all.
// Constraints are left out: each is part of its table's detail.
func (c *Core) objectsToLoad(load *detailsLoad) ([]m.ObjectKey, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	names := load.database.names
	if names == nil || !names.hasData {
		load.why = "The names could not be read."
		if names != nil && names.errorText != "" {
			load.why = "The names could not be read: " + names.errorText + "."
		}
		return nil, false
	}
	var keys []m.ObjectKey
	for _, object := range names.names.Objects {
		if object.Key.Class != m.ClassConstraint {
			keys = append(keys, object.Key)
		}
	}
	load.listed = len(keys)
	maps.DeleteFunc(load.outcomes, func(key m.ObjectKey, outcome loadOutcome) bool {
		_, listed := load.database.lookup(key)
		detail, source := load.missingLocked(key)
		becameStale := outcome != loadFailed && (detail || source)
		return !listed || becameStale
	})
	// From here on nothing read is evicted, also if this is stopped half way.
	load.database.keepsDetails = true
	return keys, true
}

// missingLocked says which of an object's two units are not held and current.
// Source that is generated from the detail is not read.
func (load *detailsLoad) missingLocked(key m.ObjectKey) (detail, source bool) {
	hasOwnSource := !sourceIsGenerated(load.profile.settings.Engine, key.Class)
	return !heldAndCurrent(load.database.details[key]), hasOwnSource && !heldAndCurrent(load.database.sources[key])
}

// loadObject reads what is missing of one object and notes what came of it.
func (c *Core) loadObject(ctx context.Context, load *detailsLoad, key m.ObjectKey) {
	profileID := load.profileID
	c.touch(profileID) // a long load is use: the connection must not end as idle

	c.mu.Lock()
	hadItsTurn := load.outcomes[key] != 0
	detail, source := load.missingLocked(key)
	c.mu.Unlock()
	if hadItsTurn {
		return
	}
	if !detail && !source {
		c.noteOutcome(load, key, loadAlreadyHeld)
		return
	}
	// What goes wrong is kept with the object and shown there.
	if detail {
		_, _ = c.readDetail(ctx, profileID, key, false, byUser)
	}
	if source && ctx.Err() == nil { // a stop during the detail starts no further read
		_, _ = c.readSource(ctx, profileID, key, byUser)
	}

	c.mu.Lock()
	detail, source = load.missingLocked(key)
	c.mu.Unlock()
	switch {
	case !detail && !source:
		c.noteOutcome(load, key, loadRead)
	case ctx.Err() == nil:
		c.noteOutcome(load, key, loadFailed)
	}
}

func (c *Core) noteOutcome(load *detailsLoad, key m.ObjectKey, outcome loadOutcome) {
	c.mu.Lock()
	defer c.mu.Unlock()
	load.outcomes[key] = outcome
	c.emitLocked(load.profileID, load.databaseID, &key)
}
