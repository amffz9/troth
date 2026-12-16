package core

import (
	"troth/internal/api"
	m "troth/internal/model"
)

// decisionRow is a row of the table in section 6.2. The first matching row wins.
type decisionRow int

const (
	rowIdentity     decisionRow = 1 // identity changed, cannot verify or not listed
	rowNotApproved  decisionRow = 2
	rowNotConnected decisionRow = 3
	rowNotReady     decisionRow = 4
	rowBlocked      decisionRow = 5
	rowOK           decisionRow = 6
)

// classify finds the row for a database. Identity always wins.
func classify(profile *profileState, database *databaseState) (decisionRow, string) {
	switch database.comparison.identity {
	case api.Changed, api.CannotVerify, api.NotListed:
		return rowIdentity, identityWords(database)
	case api.NotApproved:
		return rowNotApproved, "Not approved."
	}
	if database.approval == nil {
		return rowNotApproved, "Not approved."
	}
	if profile.transport != api.Connected || profile.conn == nil {
		reason := "Not connected"
		if profile.message != "" {
			reason += ": " + profile.message
		}
		return rowNotConnected, reason + "."
	}
	switch database.availability {
	case api.AvailOnline:
		return rowOK, ""
	case api.AvailBlocked:
		reason := "Catalog blocked: timed out waiting for a lock"
		if database.availabilityMessage != "" {
			reason = "Catalog blocked: " + database.availabilityMessage
		}
		return rowBlocked, reason + "."
	case api.AvailNotReady:
		reason := "Not ready"
		if database.engineState != "" {
			reason += ": " + database.engineState
		}
		if database.availabilityMessage != "" {
			reason += " (" + database.availabilityMessage + ")"
		}
		return rowNotReady, reason + "."
	}
	reason := "Readiness not established"
	if database.availabilityMessage != "" {
		reason += ": " + database.availabilityMessage
	}
	return rowNotReady, reason + "."
}

// identityWords is the sentence shown for an identity problem.
func identityWords(database *databaseState) string {
	reason := map[api.IdentityState]string{
		api.Changed:      "Identity changed",
		api.CannotVerify: "Identity cannot be verified",
		api.NotListed:    "Not listed by the server",
	}[database.comparison.identity]
	if database.comparison.reason != "" {
		reason += ": " + database.comparison.reason
	}
	return reason + "."
}

// may is the one decision function of section 6.2. The window asks it and
// holds no rules of its own.
func may(action api.Action, profile *profileState, database *databaseState) api.Decision {
	row, why := classify(profile, database)
	switch row {
	case rowIdentity:
		switch action {
		case api.ActShow:
			return api.Decision{Allow: false, Reason: why + " Earlier data is shown only in the history view."}
		case api.ActRead:
			return api.Decision{Allow: false, Reason: why + " Reading is refused until the database is verified or approved."}
		default:
			return api.Decision{Allow: false, Reason: "Excluded from search. " + why}
		}
	case rowNotApproved:
		switch action {
		case api.ActShow:
			return api.Decision{Allow: false, Reason: "Not approved: only its evidence is shown."}
		case api.ActRead:
			return api.Decision{Allow: false, Reason: "Not approved: reading is refused until it is approved."}
		default:
			return api.Decision{Allow: false, Reason: "Excluded from search: not approved."}
		}
	case rowNotConnected:
		switch action {
		case api.ActShow:
			return api.Decision{Allow: true, Reason: why + " Held data is stale."}
		case api.ActRead:
			return api.Decision{Allow: false, Reason: why + " Connect first."}
		default:
			return api.Decision{Allow: true, Reason: "Held names, stale. " + why}
		}
	case rowNotReady:
		switch action {
		case api.ActShow:
			return api.Decision{Allow: true, Reason: why + " Held data is stale."}
		case api.ActRead:
			return api.Decision{Allow: true, Reason: "Retry only. " + why}
		default:
			return api.Decision{Allow: true, Reason: "Held names, stale. " + why}
		}
	case rowBlocked:
		switch action {
		case api.ActShow:
			return api.Decision{Allow: true, Reason: why + " Held data is stale."}
		case api.ActRead:
			return api.Decision{Allow: true, Reason: "Retry allowed. " + why}
		default:
			return api.Decision{Allow: true, Reason: "Held names, stale. " + why}
		}
	}
	if action == api.ActSearch {
		return api.Decision{Allow: true, Reason: coverageWords(database)}
	}
	return api.Decision{Allow: true}
}

// coverageWords says what search over held names covers (section 4.2).
func coverageWords(database *databaseState) string {
	if database.coverage == m.CoverageFull {
		return "All objects are visible to this login."
	}
	return "Names visible to this login."
}

// staleForRow gives the stale reason that the decision row adds to held units.
func staleForRow(profile *profileState, database *databaseState) []string {
	row, why := classify(profile, database)
	switch row {
	case rowNotConnected:
		// The connection says why; every unit would only repeat it.
		return []string{"Not connected."}
	case rowIdentity, rowNotReady, rowBlocked:
		return []string{why}
	}
	return nil
}
