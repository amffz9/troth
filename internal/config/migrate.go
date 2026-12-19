package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	m "troth/internal/model"
)

// Format version 1 gave every connection and database one of three
// environments: dev, staging or live. That word decided three things at once:
// whether queries could change data, whether the catalog was read again by
// itself, and how many databases were read together. Version 2 has a setting
// for each, and the word is kept as a tag that decides nothing.

const stateFileV1 = "state.v1.json" // the file as it was, kept once

// readState reads the state file, bringing an older format up to date. A
// format this program does not know, also a newer one, is refused: guessing
// at it could make a read-only connection writable.
func (s *Store) readState() error {
	path := filepath.Join(s.dir, stateFile)
	var head struct {
		Version int `json:"version"`
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return &CorruptError{File: stateFile, Detail: "the file could not be read", Err: err}
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return &CorruptError{File: stateFile, Detail: describeJSONError(err), Err: err}
	}
	switch head.Version {
	case formatVersion:
		if err := decodeExactlyOne(data, &s.state); err != nil {
			return &CorruptError{File: stateFile, Detail: describeJSONError(err), Err: err}
		}
		// Older named-only profiles still displayed the other databases.
		var stored struct {
			Profiles []struct {
				ShowUnselected *bool `json:"showUnselected"`
			} `json:"profiles"`
		}
		if err := json.Unmarshal(data, &stored); err != nil {
			return &CorruptError{File: stateFile, Detail: describeJSONError(err), Err: err}
		}
		for i, p := range stored.Profiles {
			if p.ShowUnselected == nil && s.state.Profiles[i].OnlyLoadNamed {
				s.state.Profiles[i].ShowUnselected = true
			}
		}
	case 1:
		var old stateV1
		if err := decodeExactlyOne(data, &old); err != nil {
			return &CorruptError{File: stateFile, Detail: describeJSONError(err), Err: err}
		}
		migrated, err := fromV1(old)
		if err != nil {
			return &CorruptError{File: stateFile, Detail: err.Error(), Err: err}
		}
		if err := validateState(migrated); err != nil {
			return &CorruptError{File: stateFile, Detail: err.Error(), Err: err}
		}
		if err := writeAtomic(filepath.Join(s.dir, stateFileV1), data); err != nil {
			return fmt.Errorf("config: the settings of the earlier version could not be kept (%T)", err)
		}
		return s.writeStateLocked(migrated)
	default:
		return &CorruptError{File: stateFile, Detail: fmt.Sprintf("unknown format version %d", head.Version)}
	}
	if err := validateState(s.state); err != nil {
		return &CorruptError{File: stateFile, Detail: err.Error(), Err: err}
	}
	return nil
}

type stateV1 struct {
	Version   int          `json:"version"`
	Profiles  []profileV1  `json:"profiles"`
	Databases []databaseV1 `json:"approvals"`
}

type profileV1 struct {
	m.Profile
	Environment string `json:"environment"`
}

type databaseV1 struct {
	Profile     m.ProfileID        `json:"profile"`
	DB          m.DatabaseID       `json:"db"`
	Revision    int                `json:"revision"`
	Evidence    m.DatabaseEvidence `json:"evidence"`
	Environment string             `json:"environment"`
	Principal   string             `json:"principal"`
	Since       time.Time          `json:"approvedAt"`
}

// fromV1 keeps what each connection and database could do. Dev and staging
// allowed changes; live, and no environment at all, did not.
func fromV1(old stateV1) (stateDocument, error) {
	next := stateDocument{Version: formatVersion}
	for _, before := range old.Profiles {
		writable, err := writableV1(before.Environment)
		if err != nil {
			return next, fmt.Errorf("profile %s: %w", before.ID, err)
		}
		profile := before.Profile
		profile.AllowChanges, profile.Tag = writable, before.Environment
		if profile.RefreshMode == "" {
			// The default was: dev and staging refresh, the others do not.
			profile.RefreshMode = m.RefreshManual
			if writable {
				profile.RefreshMode = m.RefreshOnFocus
			}
		}
		next.Profiles = append(next.Profiles, profile)
	}
	for _, before := range old.Databases {
		known := KnownDatabase{Profile: before.Profile, DB: before.DB, Revision: before.Revision, Evidence: before.Evidence,
			Principal: before.Principal, Since: before.Since, Tag: before.Environment}
		if before.Environment != "" {
			writable, err := writableV1(before.Environment)
			if err != nil {
				return next, fmt.Errorf("database %s: %w", before.DB, err)
			}
			known.Access = m.AccessReadOnly
			if writable {
				known.Access = m.AccessWritable
			}
		}
		next.Databases = append(next.Databases, known)
	}
	return next, nil
}

func writableV1(environment string) (bool, error) {
	switch environment {
	case "dev", "staging":
		return true, nil
	case "live", "":
		return false, nil
	}
	return false, fmt.Errorf("unknown environment %q", environment)
}
