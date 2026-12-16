package config

import (
	m "troth/internal/model"
)

// CloneProfile copies a profile, including its slices.
func CloneProfile(profile m.Profile) m.Profile {
	profile.NamedDatabases = append([]string(nil), profile.NamedDatabases...)
	return profile
}

// CloneApproval copies an approval, including its evidence pointer.
func CloneApproval(approval Approval) Approval {
	approval.Evidence = CloneEvidence(approval.Evidence)
	return approval
}

// CloneEvidence copies evidence, including the GUID pointer.
func CloneEvidence(evidence m.DatabaseEvidence) m.DatabaseEvidence {
	if evidence.GUID != nil {
		guid := *evidence.GUID
		evidence.GUID = &guid
	}
	return evidence
}
