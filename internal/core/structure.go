package core

import (
	"slices"
	"strings"

	m "troth/internal/model"
	"troth/internal/query"
)

// Changes of structure made by the user's own statements in a query tab
// (query.Host.StructureChanged). Troth reads again only what they touched:
// the names of each database they changed, once, and the detail and source of
// each object they name that is held or open in a page. A database whose names
// are not held is left alone, as is one that is not known. Changes that come
// in while a database is being read again wait and are read together after
// it, so that a script of many statements causes one read of the names and
// one of each object. The reads are those of a refresh, with its gates.

// structureKey is one database of one connection.
type structureKey struct {
	profile  m.ProfileID
	database m.DatabaseID
}

// structureWork is what waits to be read again in one database. c.mu guards
// it.
type structureWork struct {
	session uint64 // the connection's login under which the change was made
	objects []query.ChangedObject
}

// StructureChanged queues the reads and returns at once.
func (h queryHost) StructureChanged(target query.Target, objects []query.ChangedObject) {
	c := h.core
	c.mu.Lock()
	defer c.mu.Unlock()
	profile, ok := c.profiles[target.Ref.Profile]
	// Not after the connection ended or while it ends: the next login reads
	// anyway.
	if c.closed || !ok || profile.session != target.Session || profile.conn == nil {
		return
	}
	for _, object := range objects {
		database := databaseNamedLocked(profile, object.Database)
		if database == nil || database.names == nil || !database.names.hasData {
			continue // not known to Troth, or its names were not loaded
		}
		key := structureKey{profile: profile.settings.ID, database: database.id}
		work, running := c.structure[key]
		if !running {
			work = &structureWork{}
			c.structure[key] = work
			c.wg.Go(func() { c.rereadStructure(key) })
		}
		work.session = target.Session
		work.objects = append(work.objects, object)
	}
}

// databaseNamedLocked finds a database of a connection by its name: as
// written first, else without regard to case.
func databaseNamedLocked(profile *profileState, name string) *databaseState {
	var folded *databaseState
	for _, database := range profile.databases {
		switch {
		case database.name == name:
			return database
		case folded == nil && strings.EqualFold(database.name, name):
			folded = database
		}
	}
	return folded
}

// rereadStructure reads a database's names again, then what is held of the
// objects that changed, for as long as changes keep coming.
func (c *Core) rereadStructure(key structureKey) {
	for {
		c.mu.Lock()
		work := c.structure[key]
		objects := work.objects
		work.objects = nil
		profile, database, err := c.dbLocked(key.profile, key.database)
		current := err == nil && profile.session == work.session && profile.conn != nil && database.names != nil && database.names.hasData
		if len(objects) == 0 || !current {
			delete(c.structure, key)
			c.mu.Unlock()
			return
		}
		// Matched before the names are read too: a renamed object is found
		// by the name it had.
		keys := heldNamedLocked(database, objects)
		c.mu.Unlock()

		if _, err := c.loadNames(c.root, key.profile, key.database, afterStatement, true, false); err != nil {
			continue
		}
		c.mu.Lock()
		if _, again, err := c.dbLocked(key.profile, key.database); err == nil && again == database {
			for _, found := range heldNamedLocked(database, objects) {
				if !slices.Contains(keys, found) {
					keys = append(keys, found)
				}
			}
		}
		var sources []m.ObjectKey
		for _, objectKey := range keys {
			if unit := database.sources[objectKey]; unit != nil && unit.hasData && !sourceIsGenerated(profile.settings.Engine, objectKey.Class) {
				sources = append(sources, objectKey)
			}
		}
		c.mu.Unlock()
		for _, objectKey := range keys {
			c.readDetail(c.root, key.profile, objectKey, false, afterStatement)
		}
		for _, objectKey := range sources {
			c.readSource(c.root, key.profile, objectKey, afterStatement)
		}
	}
}

// heldNamedLocked returns the objects of a database whose detail or source is
// held, or that are open in a page, and that one of the changes names.
func heldNamedLocked(database *databaseState, objects []query.ChangedObject) []m.ObjectKey {
	candidates := map[m.ObjectKey]bool{}
	for objectKey := range database.displayed {
		candidates[objectKey] = true
	}
	for _, units := range []map[m.ObjectKey]*unitState{database.details, database.sources} {
		for objectKey, unit := range units {
			if unit.hasData {
				candidates[objectKey] = true
			}
		}
	}
	var keys []m.ObjectKey
	for objectKey := range candidates {
		if slices.ContainsFunc(objects, func(object query.ChangedObject) bool { return namesHeld(database, objectKey, object) }) {
			keys = append(keys, objectKey)
		}
	}
	slices.SortFunc(keys, func(a, b m.ObjectKey) int { return strings.Compare(a.ID, b.ID) })
	return keys
}

// namesHeld reports whether a change names a held object: by its name as the
// held detail or source has it, or as the names list has it now. A change of
// an index or a trigger names the tables whose detail has one of that name.
func namesHeld(database *databaseState, objectKey m.ObjectKey, object query.ChangedObject) bool {
	if object.Name == "" {
		return false
	}
	var seen []m.Object
	var detail *m.ObjectDetail
	for _, units := range []map[m.ObjectKey]*unitState{database.details, database.sources} {
		if unit := units[objectKey]; unit != nil {
			if held, ok := heldObjectOf(unit); ok {
				seen = append(seen, held)
			}
			if unit.detail != nil && unit.hasData {
				detail = unit.detail
			}
		}
	}
	if listed, ok := database.lookup(objectKey); ok {
		seen = append(seen, listed)
	}
	same := strings.EqualFold
	if object.Exact {
		same = func(a, b string) bool { return a == b }
	}
	for _, held := range seen {
		if same(held.Name, object.Name) && (object.Schema == "" || held.Schema == "" || same(held.Schema, object.Schema)) {
			return true
		}
	}
	if object.Part && detail != nil {
		for _, index := range detail.Indexes {
			if same(index.Name, object.Name) {
				return true
			}
		}
		for _, trigger := range detail.Triggers {
			if same(trigger.Name, object.Name) {
				return true
			}
		}
	}
	return false
}
