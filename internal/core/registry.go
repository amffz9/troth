package core

import (
	"strings"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
)

// updateRegistryLocked pairs the databases the server listed with registry
// entries and recomputes each entry's identity (section 3.2). It returns the
// entries named by hand that the list did not include.
func (c *Core) updateRegistryLocked(profile *profileState, observations []m.DatabaseEvidence, serverName string) []m.DatabaseID {
	c.attachApprovalsLocked(profile)
	paired := pairObservations(profile, observations, serverName)
	unlisted := c.settleEntriesLocked(profile, paired)
	return append(unlisted, addNamedEntries(profile)...)
}

// attachApprovalsLocked gives every stored approval a registry entry.
func (c *Core) attachApprovalsLocked(profile *profileState) {
	approvals := c.store.Approvals(profile.settings.ID)
	for i := range approvals {
		approval := approvals[i]
		database, ok := profile.databases[approval.DB]
		if !ok {
			database = newDBState(approval.DB, approval.Evidence.Name)
			profile.databases[approval.DB] = database
		}
		database.approval = &approval
	}
}

// pairObservations matches each observed database to one registry entry, in
// this order: an approval with the same name, an unapproved entry with the
// same name, then an approval with the same GUID (a rename, section 3.2). An
// observation that matches nothing gets a new entry.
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
			return unpaired(entry) && entry.approval != nil && entry.approval.Evidence.Name == evidence.Name
		})
		if entry == nil {
			entry = findEntry(profile, func(entry *databaseState) bool {
				return unpaired(entry) && entry.approval == nil && entry.name == evidence.Name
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
		if evidence.GUID != nil {
			entry = findEntry(profile, func(entry *databaseState) bool {
				approvedGUID := entry.approval != nil && entry.approval.Evidence.GUID != nil
				return unpaired(entry) && approvedGUID && *entry.approval.Evidence.GUID == *evidence.GUID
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

// findEntry returns a registry entry that satisfies matches, or nil.
func findEntry(profile *profileState, matches func(*databaseState) bool) *databaseState {
	for _, entry := range profile.databases {
		if matches(entry) {
			return entry
		}
	}
	return nil
}

// settleEntriesLocked records each entry's observation, or its absence, and
// recomputes its identity. An entry that is neither approved nor named by hand
// and was not listed is removed. It returns the named entries not listed.
func (c *Core) settleEntriesLocked(profile *profileState, paired map[m.DatabaseID]*m.DatabaseEvidence) []m.DatabaseID {
	named := map[string]bool{}
	for _, name := range profile.settings.NamedDatabases {
		named[name] = true
	}
	var unlisted []m.DatabaseID
	for databaseID, database := range profile.databases {
		observed, listed := paired[databaseID]
		if listed {
			database.observed = observed
			database.name = observed.Name
		} else {
			keep := database.approval != nil || named[database.name]
			if !keep {
				c.dropUnitsLocked(database)
				delete(profile.databases, databaseID)
				continue
			}
			if named[database.name] {
				unlisted = append(unlisted, databaseID)
			}
			database.observed = nil
		}
		c.recomputeIdentityLocked(profile, database)
	}
	return unlisted
}

// addNamedEntries creates an entry for each database named by hand that has
// none yet; its evidence is read by a probe.
func addNamedEntries(profile *profileState) []m.DatabaseID {
	var added []m.DatabaseID
	for _, name := range profile.settings.NamedDatabases {
		hasEntry := findEntry(profile, func(entry *databaseState) bool { return entry.name == name }) != nil
		if hasEntry {
			continue
		}
		database := newDBState(m.DatabaseID(newID("d")), name)
		database.comparison = evidenceComparison{identity: api.NotApproved, group: api.GroupNew, reason: "named by hand; evidence not read yet"}
		profile.databases[database.id] = database
		added = append(added, database.id)
	}
	return added
}

// recomputeIdentityLocked sets identity from observed evidence, the approval
// and the certificate. A database that leaves "matching" has its units marked stale.
func (c *Core) recomputeIdentityLocked(profile *profileState, database *databaseState) {
	var approved *m.DatabaseEvidence
	if database.approval != nil {
		evidence := database.approval.Evidence
		approved = &evidence
	}
	previous := database.comparison
	comparison := compareEvidence(approved, database.observed)
	if profile.certProblem != "" && database.approval != nil && comparison.identity == api.Changed {
		// The evidence already shows a different database; the certificate is one more difference.
		comparison.diffs = append(comparison.diffs, profile.certProblem)
	} else if profile.certProblem != "" && database.approval != nil {
		comparison = evidenceComparison{identity: api.CannotVerify, group: api.GroupCannotVerify, diffs: append([]string{profile.certProblem}, comparison.diffs...),
			canApprove: database.observed != nil && (comparison.identity == api.Matching || comparison.canApprove), reason: profile.certProblem}
	}
	database.comparison = comparison
	stillMatching := previous.identity == api.Matching && comparison.identity == api.Matching
	if !stillMatching && !sameComparison(previous, comparison) {
		database.invalidateLocked()
	}
	// The engine's state word is shown whatever the identity; identity still
	// wins in the decision (a NULL GUID while not online is "cannot verify").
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
