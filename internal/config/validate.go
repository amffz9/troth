package config

import (
	"errors"
	"fmt"

	m "troth/internal/model"
)

func validateState(state stateDocument) error {
	profiles := map[m.ProfileID]bool{}
	for _, profile := range state.Profiles {
		if profile.ID == "" || profiles[profile.ID] {
			return fmt.Errorf("missing or repeated profile id %q", profile.ID)
		}
		profiles[profile.ID] = true
	}
	databases := map[m.DatabaseID]bool{}
	for _, approval := range state.Approvals {
		switch {
		case approval.DB == "" || databases[approval.DB]:
			return fmt.Errorf("missing or repeated database id %q", approval.DB)
		case !profiles[approval.Profile]:
			return fmt.Errorf("approval %s belongs to no profile", approval.DB)
		case approval.Revision < 1:
			return fmt.Errorf("approval %s has revision %d", approval.DB, approval.Revision)
		case !validEnvironment(approval.Environment):
			return fmt.Errorf("approval %s has an unknown environment", approval.DB)
		case approval.Principal == "":
			return fmt.Errorf("approval %s has no principal", approval.DB)
		case approval.ApprovedAt.IsZero():
			return fmt.Errorf("approval %s has no time", approval.DB)
		}
		if err := ValidEvidence(approval.Evidence); err != nil {
			return fmt.Errorf("approval %s: %w", approval.DB, err)
		}
		databases[approval.DB] = true
	}
	return nil
}

// ValidEvidence reports whether evidence is complete enough to approve or to
// accept: a name and a creation date, and a GUID that is absent or non-empty.
func ValidEvidence(evidence m.DatabaseEvidence) error {
	switch {
	case evidence.Name == "":
		return errors.New("the evidence has no database name")
	case evidence.CreateDate == "":
		return errors.New("the evidence has no creation date")
	case evidence.GUID != nil && *evidence.GUID == "":
		return errors.New("the evidence has an empty GUID")
	}
	return nil
}

func validEnvironment(environment m.Environment) bool {
	switch environment {
	case m.EnvUnset, m.EnvDev, m.EnvStaging, m.EnvLive:
		return true
	}
	return false
}
