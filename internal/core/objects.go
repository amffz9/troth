package core

import (
	"context"
	"fmt"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// OpenObject reads the object live and marks it displayed.
func (c *Core) OpenObject(ctx context.Context, profileID m.ProfileID, key m.ObjectKey) (api.ObjectView, error) {
	c.touch(profileID)
	view, err := c.readDetail(ctx, profileID, key, true, byUser)
	waited := false
	for _, wait := range c.limits.ReopenAfter {
		if err != nil || !c.waitsForDatabase(profileID, key) {
			break
		}
		waited = true
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return view, nil
		case <-c.root.Done():
			return view, nil
		}
		view, err = c.readDetail(ctx, profileID, key, true, byUser)
	}
	if !waited || err != nil {
		return view, err
	}
	c.loadNamesOnceOpen(profileID, key.DB)
	return c.Object(ctx, profileID, key)
}

// waitsForDatabase reports whether an object that the user still has open could
// not be read only because its database did not open, although the server lists
// it as online. That passes by itself (reopenLater in open.go).
func (c *Core) waitsForDatabase(profileID m.ProfileID, key m.ObjectKey) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, database, err := c.dbLocked(profileID, key.DB)
	if err != nil || !database.displayed[key] || database.observed == nil || database.observed.State != "ONLINE" {
		return false
	}
	// Either the read failed, or it was not sent because the check before it did.
	unit := database.details[key]
	isClosed := database.availability == api.AvailNotReady || (unit != nil && unit.notOpen)
	return isClosed && database.comparison.identity == api.Matching
}

// loadNamesOnceOpen reads the names of a database that did not open at first:
// the failed attempt has made those that are held stale. It does nothing if
// they are current, or if the database is still closed.
func (c *Core) loadNamesOnceOpen(profileID m.ProfileID, databaseID m.DatabaseID) {
	c.mu.Lock()
	profile, _, err := c.dbLocked(profileID, databaseID)
	if err != nil || !c.loadsNames {
		c.mu.Unlock()
		return
	}
	session := profile.session
	c.mu.Unlock()
	c.loadAfterConnecting(profile, session, databaseID)
}

// Object returns the held view. No I/O.
func (c *Core) Object(ctx context.Context, profileID m.ProfileID, key m.ObjectKey) (api.ObjectView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	profile, database, err := c.dbLocked(profileID, key.DB)
	if err != nil {
		return api.ObjectView{}, err
	}
	return c.objectViewLocked(profile, database, key), nil
}

// CloseObject stops displaying an object. A read in flight is discarded and
// its result released; a held detail stays, to be re-read when next opened.
func (c *Core) CloseObject(ctx context.Context, profileID m.ProfileID, key m.ObjectKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	profile, database, err := c.dbLocked(profileID, key.DB)
	if err != nil {
		return
	}
	delete(database.displayed, key)
	for _, units := range []map[m.ObjectKey]*unitState{database.details, database.sources} {
		unit, ok := units[key]
		if !ok {
			continue
		}
		if len(unit.flights) > 0 {
			c.cancelUnitLocked(unit)
		}
		if !unit.hasData || unit.state == api.UnitDropped || unit.state == api.UnitNoLongerListed {
			c.cancelUnitLocked(unit)
			delete(units, key)
		}
	}
	c.evictLocked()
	c.emitLocked(profile.settings.ID, database.id, &key)
}

const notInNameList = "Not in the current name list. Refresh the names to see where it is now."

const movedNotReread = ". This database is not dev or staging, so the names are not re-read automatically: refresh them to see where it is now."

// readDetail reads one object's detail. display marks it displayed. A user's
// read may retry readiness; an automatic one runs only when automatic reads
// are allowed at the moment it starts.
func (c *Core) readDetail(ctx context.Context, profileID m.ProfileID, key m.ObjectKey, display bool, from origin) (api.ObjectView, error) {
	if err := c.enter(); err != nil {
		return api.ObjectView{}, err
	}
	defer c.leave()
	ctx, cancel := c.opCtx(ctx)
	defer cancel()

	c.mu.Lock()
	profile, database, err := c.dbLocked(profileID, key.DB)
	if err != nil {
		c.mu.Unlock()
		return api.ObjectView{}, err
	}
	if display {
		database.displayed[key] = true
	}
	if !c.readAllowedLocked(ctx, profile, database, from) {
		view := c.objectViewLocked(profile, database, key)
		c.mu.Unlock()
		return view, nil
	}
	if _, listed := database.lookup(key); !listed {
		view := c.objectViewLocked(profile, database, key)
		if view.Unit.Error == "" {
			view.Unit.Error = notInNameList
		}
		c.mu.Unlock()
		return view, nil
	}
	unit, ok := database.details[key]
	if !ok {
		unit = c.newUnitLocked(unitRef{profile: profileID, database: key.DB, kind: kindDetail, key: key})
		database.details[key] = unit
	}
	unit.lastUsed = c.clock.Now()
	// After a change, a read that began before it is not joined.
	inFlight := c.startReadLocked(profile, database, unit, from == afterStatement)
	c.mu.Unlock()
	result := c.wait(ctx, inFlight)

	c.rereadNamesAfterMove(ctx, profileID, key.DB, result)

	c.mu.Lock()
	defer c.mu.Unlock()
	if profile.databases[key.DB] != database {
		return api.ObjectView{}, fmt.Errorf("the database entry was removed")
	}
	return c.objectViewLocked(profile, database, key), nil
}

// rereadNamesAfterMove re-reads the names after a "moved or renamed" result,
// when automatic catalog refresh is enabled.
func (c *Core) rereadNamesAfterMove(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID, result verdict) {
	if result != vMoved {
		return
	}
	c.mu.Lock()
	profile, database, err := c.dbLocked(profileID, databaseID)
	allowed := err == nil && automaticReadAllowedLocked(profile, database)
	c.mu.Unlock()
	if allowed {
		c.loadNames(ctx, profileID, databaseID, automatic, false, false)
	}
}

// objectViewLocked shows one object from what is held: its detail, and its
// foreign keys from the name list, with every reason either is not current.
func (c *Core) objectViewLocked(profile *profileState, database *databaseState, key m.ObjectKey) api.ObjectView {
	view := api.ObjectView{Profile: profile.settings.ID, Database: c.databaseViewLocked(profile, database), Key: key}
	row, why := classify(profile, database)
	if row == rowUnknown {
		view.Unit = api.Unit{State: api.UnitNotLoaded, Mark: api.Mark{Kind: api.MarkNone}, Error: why}
		return view
	}
	view.History = row == rowIdentity
	unit := database.details[key]
	reasons := objectReasons(profile, database, key, unit)
	view.Unit = unitView(unit, reasons.stale, reasons.partial)
	if unit != nil && unit.hasData && unit.detail != nil {
		detail := cloneDetail(*unit.detail)
		view.Detail = &detail
	}
	if database.names != nil && database.names.hasData {
		addEdges(&view, database.names, key)
		if _, listed := database.lookup(key); !listed && view.Unit.Error == "" {
			view.Unit.Error = notInNameList
		}
	}
	view.Source = c.heldSourceLocked(profile, database, key)
	return view
}

// heldSourceLocked shows the source held for an object, without reading: the
// text of its last source read, or DDL generated from its detail. It is nil if
// neither was read.
func (c *Core) heldSourceLocked(profile *profileState, database *databaseState, key m.ObjectKey) *api.SourceView {
	var view api.SourceView
	if sourceIsGenerated(profile.settings.Engine, key.Class) {
		if unit := database.details[key]; unit == nil || !unit.hasData {
			return nil
		}
		view = c.generatedViewLocked(profile, database, key)
	} else {
		unit := database.sources[key]
		neverRead := unit == nil || (unit.state == api.UnitNotLoaded && !unit.loading())
		if neverRead {
			return nil
		}
		view = c.sourceViewLocked(profile, database, key)
	}
	return &view
}

// sourceIsGenerated reports whether the engine stores no text for this
// class, so that its source is generated from the detail. MySQL (SHOW CREATE)
// and SQLite (sqlite_schema) keep a table's text; SQL Server and PostgreSQL
// do not.
func sourceIsGenerated(engine string, class m.Class) bool {
	switch engine {
	case m.EngineMySQL, m.EngineSQLite:
		return false
	case m.EnginePostgres:
		return class == m.ClassTable || class == m.ClassSequence
	}
	switch class {
	case m.ClassTable, m.ClassSynonym, m.ClassSequence:
		return true
	}
	return false
}

// engineOf is the engine of a connection, or "" when there is none.
func (c *Core) engineOf(profileID m.ProfileID) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if profile, ok := c.profiles[profileID]; ok {
		return profile.settings.Engine
	}
	return ""
}

// addEdges adds the foreign keys of the name list that touch the object.
// Without full coverage the count of incoming keys is only a lower bound.
func addEdges(view *api.ObjectView, names *unitState, key m.ObjectKey) {
	for _, edge := range names.names.Edges {
		if edge.From.State == m.EndResolved && edge.From.Key == key {
			view.ForeignKeys = append(view.ForeignKeys, cloneEdge(edge))
		}
		if edge.To.State == m.EndResolved && edge.To.Key == key {
			view.ReferencedBy = append(view.ReferencedBy, cloneEdge(edge))
		}
	}
	count := len(view.ReferencedBy)
	if names.coverage == m.CoverageFull {
		view.ReferencedByWording = fmt.Sprintf("%d", count)
	} else {
		view.ReferencedByWording = fmt.Sprintf("%d visible to this login", count)
	}
	readAt := names.readStart
	view.EdgesReadAt = &readAt
}

// Source returns the object's definition, or DDL generated from its detail.
func (c *Core) Source(ctx context.Context, profileID m.ProfileID, key m.ObjectKey) (api.SourceView, error) {
	c.touch(profileID)
	if sourceIsGenerated(c.engineOf(profileID), key.Class) {
		return c.generatedSource(ctx, profileID, key)
	}
	return c.readSource(ctx, profileID, key, byUser)
}

// readSource reads the text an object is kept as. A user's read may retry
// readiness, as for a detail.
func (c *Core) readSource(ctx context.Context, profileID m.ProfileID, key m.ObjectKey, from origin) (api.SourceView, error) {
	if err := c.enter(); err != nil {
		return api.SourceView{}, err
	}
	defer c.leave()
	ctx, cancel := c.opCtx(ctx)
	defer cancel()

	c.mu.Lock()
	profile, database, err := c.dbLocked(profileID, key.DB)
	if err != nil {
		c.mu.Unlock()
		return api.SourceView{}, err
	}
	if !c.readAllowedLocked(ctx, profile, database, from) {
		view := c.sourceViewLocked(profile, database, key)
		c.mu.Unlock()
		return view, nil
	}
	if _, listed := database.lookup(key); !listed {
		// Review 30: the refusal says why, as for a detail.
		view := c.sourceViewLocked(profile, database, key)
		if view.Unit.Error == "" {
			view.Unit.Error = notInNameList
		}
		c.mu.Unlock()
		return view, nil
	}
	unit, ok := database.sources[key]
	if !ok {
		unit = c.newUnitLocked(unitRef{profile: profileID, database: key.DB, kind: kindSource, key: key})
		database.sources[key] = unit
	}
	unit.lastUsed = c.clock.Now()
	inFlight := c.startReadLocked(profile, database, unit, from == afterStatement)
	c.mu.Unlock()
	result := c.wait(ctx, inFlight)

	c.rereadNamesAfterMove(ctx, profileID, key.DB, result)

	c.mu.Lock()
	defer c.mu.Unlock()
	if profile.databases[key.DB] != database {
		return api.SourceView{}, fmt.Errorf("the database entry was removed")
	}
	return c.sourceViewLocked(profile, database, key), nil
}

func (c *Core) sourceViewLocked(profile *profileState, database *databaseState, key m.ObjectKey) api.SourceView {
	row, why := classify(profile, database)
	if row == rowUnknown {
		return api.SourceView{Unit: api.Unit{State: api.UnitNotLoaded, Error: why}}
	}
	unit := database.sources[key]
	reasons := viewReasons{stale: staleForRow(profile, database)}
	reasons.add(edgeReasons(database.names))
	reasons.partial = nil // a module's text does not depend on foreign keys
	view := api.SourceView{}
	if unit != nil && unit.hasData && unit.source != nil {
		view.Definition = unit.source.Definition
		if view.Definition.State == m.DefHidden {
			reasons.partial = append(reasons.partial, "The definition is hidden from this login.")
			view.Incomplete = append(view.Incomplete, "the definition is hidden from this login")
		}
	}
	view.Unit = unitView(unit, reasons.stale, reasons.partial)
	return view
}
