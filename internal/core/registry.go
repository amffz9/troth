package core

import (
	"strings"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
)

// updateRegistryLocked pairs the databases the server listed with registry
// entries, recomputes each entry's identity (section 3.2) and remembers what
// is new.
func (c *Core) updateRegistryLocked(profile *profileState, observations []m.DatabaseEvidence, serverName string) {
	c.attachKnownLocked(profile)
	paired := pairObservations(profile, observations, serverName)
	c.settleEntriesLocked(profile, paired)
	addNamedEntries(profile)
	c.rememberLocked(profile)
}

// attachKnownLocked gives everything remembered a registry entry.
func (c *Core) attachKnownLocked(profile *profileState) {
	stored := c.store.Databases(profile.settings.ID)
	for i := range stored {
		known := stored[i]
		database, ok := profile.databases[known.DB]
		if !ok {
			database = newDBState(known.DB, known.Evidence.Name)
			profile.databases[known.DB] = database
		}
		database.known = &known
	}
}

// pairObservations matches each observed database to one registry entry, in
// this order: a remembered one with the same name, an entry of the same name
// that nothing is remembered of, then a remembered one with the same GUID (a
// rename, section 3.2). An observation that matches nothing gets a new entry.
// No two entries end up with one name: names on the server are unique, and an
// entry that is not listed keeps the name under which nothing else was found.
func pairObservations(profile *profileState, observations []m.DatabaseEvidence, serverName string) map[m.DatabaseID]*m.DatabaseEvidence {
	paired := map[m.DatabaseID]*m.DatabaseEvidence{}
	unpaired := func(entry *databaseState) bool {
		_, taken := paired[entry.id]
		return !taken
	}
	var unmatchedByName []m.DatabaseEvidence
	for _, observation := range observations {
		evidence := config.CloneEvidence(observation)
		if evidence.ServerName == "" {
			evidence.ServerName = serverName
		}
		entry := findEntry(profile, func(entry *databaseState) bool {
			return unpaired(entry) && entry.known != nil && entry.known.Evidence.Name == evidence.Name
		})
		if entry == nil {
			entry = findEntry(profile, func(entry *databaseState) bool {
				return unpaired(entry) && entry.known == nil && entry.name == evidence.Name
			})
		}
		if entry == nil {
			unmatchedByName = append(unmatchedByName, evidence)
			continue
		}
		paired[entry.id] = &evidence
	}
	var unmatched []m.DatabaseEvidence
	for _, evidence := range unmatchedByName {
		evidence := evidence
		var entry *databaseState
		if evidence.GUID != nil && timesSeen(*evidence.GUID, observations) == 1 {
			entry = findEntry(profile, func(entry *databaseState) bool {
				hasGUID := entry.known != nil && entry.known.Evidence.GUID != nil
				return unpaired(entry) && hasGUID && *entry.known.Evidence.GUID == *evidence.GUID
			})
		}
		if entry == nil {
			unmatched = append(unmatched, evidence)
			continue
		}
		paired[entry.id] = &evidence
	}
	for _, evidence := range unmatched {
		evidence := evidence
		entry := newDBState(m.DatabaseID(newID("d")), evidence.Name)
		profile.databases[entry.id] = entry
		paired[entry.id] = &evidence
	}
	return paired
}

// timesSeen counts the databases with a GUID. Only one that is alone with it
// can be followed to another name.
func timesSeen(guid string, observations []m.DatabaseEvidence) int {
	times := 0
	for _, evidence := range observations {
		if evidence.GUID != nil && *evidence.GUID == guid {
			times++
		}
	}
	return times
}

// findEntry returns the registry entry that satisfies matches, or nil. Files of
// version 0.1 can hold two entries with one name: the one remembered last counts.
func findEntry(profile *profileState, matches func(*databaseState) bool) *databaseState {
	var found *databaseState
	for _, entry := range profile.databases {
		if matches(entry) && (found == nil || rememberedAfter(entry, found)) {
			found = entry
		}
	}
	return found
}

func rememberedAfter(a, b *databaseState) bool {
	return a.known != nil && (b.known == nil || a.known.Since.After(b.known.Since))
}

// settleEntriesLocked records each entry's observation, or its absence, and
// recomputes its identity. An entry that was not listed, and that is neither
// remembered nor named by hand, is removed.
func (c *Core) settleEntriesLocked(profile *profileState, paired map[m.DatabaseID]*m.DatabaseEvidence) {
	for databaseID, database := range profile.databases {
		observed, listed := paired[databaseID]
		if listed {
			database.observed = observed
			database.name = observed.Name
		} else {
			keep := database.known != nil || profile.names(database.name)
			if !keep {
				c.dropUnitsLocked(database)
				delete(profile.databases, databaseID)
				continue
			}
			database.observed = nil
		}
		c.recomputeIdentityLocked(profile, database)
	}
}

// addNamedEntries creates an entry for each database named by hand that has
// none yet; its evidence is read by a probe.
func addNamedEntries(profile *profileState) {
	for _, name := range profile.settings.NamedDatabases {
		// An entry may bear the server's spelling of the name (probeEvidence).
		hasEntry := findEntry(profile, func(entry *databaseState) bool { return strings.EqualFold(entry.name, name) }) != nil
		if hasEntry {
			continue
		}
		database := newDBState(m.DatabaseID(newID("d")), name)
		database.comparison = evidenceComparison{identity: api.Unknown, reason: "named by hand; nothing was read from it yet"}
		profile.databases[database.id] = database
	}
}

// recomputeIdentityLocked sets identity from the observed evidence and what is
// remembered. A database that leaves "matching" has its units marked stale.
func (c *Core) recomputeIdentityLocked(profile *profileState, database *databaseState) {
	previous := database.comparison
	comparison := compareEvidence(knownEvidenceLocked(database), database.observed)
	database.comparison = comparison
	stillMatching := previous.identity == api.Matching && comparison.identity == api.Matching
	if !stillMatching && !sameComparison(previous, comparison) {
		database.invalidateLocked()
	}
	// The engine's state word is shown whatever the identity; identity still
	// wins in the decision.
	if database.observed != nil && database.observed.State != "" && database.observed.State != "ONLINE" {
		database.availability = api.AvailNotReady
		database.engineState = database.observed.State
		database.availabilityMessage = ""
		c.staleDBLocked(profile, database, "Not ready: "+database.observed.State+".")
	}
	if comparison.identity != api.Matching {
		if previous.identity == api.Matching || len(database.allUnits()) > 0 {
			c.staleDBLocked(profile, database, identityWords(database))
		}
	}
}

// sameComparison reports whether a recomputation changed nothing the user
// sees; an unchanged result does not invalidate reads in flight.
func sameComparison(a, b evidenceComparison) bool {
	return a.identity == b.identity && a.reason == b.reason && strings.Join(a.diffs, "\x00") == strings.Join(b.diffs, "\x00")
}
