package config

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	m "troth/internal/model"
)

func validateState(state stateDocument) error {
	profiles := map[m.ProfileID]bool{}
	for _, profile := range state.Profiles {
		if profile.ID == "" || profiles[profile.ID] {
			return fmt.Errorf("missing or repeated profile id %q", profile.ID)
		}
		if err := ValidTag(profile.Tag); err != nil {
			return fmt.Errorf("profile %s: %w", profile.ID, err)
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
		case !known.Access.Valid():
			return fmt.Errorf("database %s has an unknown access setting", known.DB)
		case ValidTag(known.Tag) != nil:
			return fmt.Errorf("database %s: %w", known.DB, ValidTag(known.Tag))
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

// ValidTag reports whether a tag can stand beside a name: one short line as it
// would be stored, without spaces around it.
func ValidTag(tag string) error {
	switch {
	case utf8.RuneCountInString(tag) > m.MaxTagLength:
		return fmt.Errorf("a tag has at most %d characters", m.MaxTagLength)
	case tag != strings.TrimSpace(tag):
		return errors.New("a tag has no spaces around it")
	case strings.ContainsFunc(tag, unicode.IsControl):
		return errors.New("a tag is one line of text")
	}
	return nil
}
