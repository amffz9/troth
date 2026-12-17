package config

import (
	m "troth/internal/model"
)

// CloneProfile copies a profile, including its slices.
func CloneProfile(profile m.Profile) m.Profile {
	profile.NamedDatabases = append([]string(nil), profile.NamedDatabases...)
	return profile
}

// CloneDatabase copies what is remembered of a database, including its
// evidence pointer.
func CloneDatabase(known KnownDatabase) KnownDatabase {
	known.Evidence = CloneEvidence(known.Evidence)
	return known
}

// CloneEvidence copies evidence, including the GUID pointer.
func CloneEvidence(evidence m.DatabaseEvidence) m.DatabaseEvidence {
	if evidence.GUID != nil {
		guid := *evidence.GUID
		evidence.GUID = &guid
	}
	return evidence
}
