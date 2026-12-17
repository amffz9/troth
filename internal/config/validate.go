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
		if !profile.Environment.Valid() {
			return fmt.Errorf("profile %s has an unknown environment", profile.ID)
		}
		profiles[profile.ID] = true
	}
	databases := map[m.DatabaseID]bool{}
	for _, known := range state.Databases {
		switch {
		case known.DB == "" || databases[known.DB]:
			return fmt.Errorf("missing or repeated database id %q", known.DB)
		case !profiles[known.Profile]:
			return fmt.Errorf("database %s belongs to no profile", known.DB)
		case known.Revision < 1:
			return fmt.Errorf("database %s has revision %d", known.DB, known.Revision)
		case !known.Environment.Valid():
			return fmt.Errorf("database %s has an unknown environment", known.DB)
		case known.Principal == "":
			return fmt.Errorf("database %s has no principal", known.DB)
		case known.Since.IsZero():
			return fmt.Errorf("database %s has no time", known.DB)
		}
		if err := ValidEvidence(known.Evidence); err != nil {
			return fmt.Errorf("database %s: %w", known.DB, err)
		}
		databases[known.DB] = true
	}
	return nil
}

// ValidEvidence reports whether evidence is complete enough to remember or to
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
