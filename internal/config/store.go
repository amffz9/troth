package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	m "troth/internal/model"
)

// Store keeps the state document and the log. Safe for concurrent use.
type Store struct {
	mu       sync.Mutex
	dir      string
	state    stateDocument
	warnings []string

	// failNextWrite is a test hook: when set, the next state write fails with it.
	failNextWrite error
}

// Open reads the folder, creating it if needed. A missing state file means a
// first run. An unreadable or invalid state file, or a damaged log line other
// than the last, is a CorruptError. An incomplete last log line (an append cut
// short) is moved aside to its own file and reported by Warnings.
func Open(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("config: no folder given")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("config: the folder could not be created (%T)", err)
	}
	store := &Store{dir: dir, state: stateDocument{Version: formatVersion}}
	found, err := readDocument(filepath.Join(dir, stateFile), &store.state)
	if err != nil {
		return nil, err
	}
	if found {
		if store.state.Version != formatVersion {
			return nil, &CorruptError{File: stateFile, Detail: fmt.Sprintf("unknown format version %d", store.state.Version)}
		}
		if err := validateState(store.state); err != nil {
			return nil, &CorruptError{File: stateFile, Detail: err.Error(), Err: err}
		}
	}
	if err := store.recoverLog(); err != nil {
		return nil, err
	}
	return store, nil
}

// Dir returns the folder in use.
func (s *Store) Dir() string { return s.dir }

// Warnings lists problems found on Open that did not stop it, in plain words.
func (s *Store) Warnings() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.warnings...)
}

// Profiles returns copies, sorted by label then id.
func (s *Store) Profiles() []m.Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]m.Profile, len(s.state.Profiles))
	for i, profile := range s.state.Profiles {
		out[i] = CloneProfile(profile)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Label != out[j].Label {
			return out[i].Label < out[j].Label
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Profile returns a copy of one profile.
func (s *Store) Profile(profileID m.ProfileID) (m.Profile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, profile := range s.state.Profiles {
		if profile.ID == profileID {
			return CloneProfile(profile), true
		}
	}
	return m.Profile{}, false
}

// Databases returns copies of what is remembered under one profile.
func (s *Store) Databases(profile m.ProfileID) []KnownDatabase {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []KnownDatabase
	for _, known := range s.state.Databases {
		if known.Profile == profile {
			out = append(out, CloneDatabase(known))
		}
	}
	return out
}

// PutProfile inserts or replaces a profile in one write.
func (s *Store) PutProfile(profile m.Profile) error {
	return s.Commit(Change{Profile: &profile})
}

// DeleteProfile removes a profile and its databases in one write, and returns
// the databases that were removed so the caller can log them after the commit.
func (s *Store) DeleteProfile(profileID m.ProfileID) ([]KnownDatabase, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := stateDocument{Version: formatVersion}
	var removed []KnownDatabase
	for _, profile := range s.state.Profiles {
		if profile.ID != profileID {
			next.Profiles = append(next.Profiles, profile)
		}
	}
	for _, known := range s.state.Databases {
		if known.Profile == profileID {
			removed = append(removed, CloneDatabase(known))
		} else {
			next.Databases = append(next.Databases, known)
		}
	}
	if err := s.writeStateLocked(next); err != nil {
		return nil, err
	}
	return removed, nil
}

// Change is one committed step: an optional profile and any databases.
type Change struct {
	Profile   *m.Profile
	Databases []KnownDatabase
}

// Commit applies a change as one atomic replacement of the state document.
// Each database's Revision must be one more than the stored one (1 when new).
// Nothing changes, in memory or on disk, if validation or the write fails.
func (s *Store) Commit(change Change) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := stateDocument{Version: formatVersion}
	next.Profiles = append(next.Profiles, s.state.Profiles...)
	next.Databases = append(next.Databases, s.state.Databases...)
	if change.Profile != nil {
		next.Profiles = replaceProfile(next.Profiles, CloneProfile(*change.Profile))
	}
	seen := map[m.DatabaseID]bool{}
	for _, known := range change.Databases {
		if seen[known.DB] {
			return fmt.Errorf("config: database %s appears twice in one change", known.DB)
		}
		seen[known.DB] = true
		previous := 0
		for _, current := range s.state.Databases {
			if current.DB == known.DB {
				previous = current.Revision
			}
		}
		if known.Revision != previous+1 {
			return fmt.Errorf("config: the revision of database %s must be %d, not %d", known.DB, previous+1, known.Revision)
		}
		next.Databases = replaceDatabase(next.Databases, CloneDatabase(known))
	}
	if err := validateState(next); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return s.writeStateLocked(next)
}

func replaceProfile(list []m.Profile, profile m.Profile) []m.Profile {
	for i := range list {
		if list[i].ID == profile.ID {
			list[i] = profile
			return list
		}
	}
	return append(list, profile)
}

func replaceDatabase(list []KnownDatabase, known KnownDatabase) []KnownDatabase {
	for i := range list {
		if list[i].DB == known.DB {
			list[i] = known
			return list
		}
	}
	return append(list, known)
}

func (s *Store) writeStateLocked(next stateDocument) error {
	if err := s.failNextWrite; err != nil {
		s.failNextWrite = nil
		return err
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(s.dir, stateFile), data); err != nil {
		return fmt.Errorf("config: the settings could not be written (%T)", err)
	}
	s.state = next
	return nil
}

type stateDocument struct {
	Version   int             `json:"version"`
	Profiles  []m.Profile     `json:"profiles"`
	Databases []KnownDatabase `json:"approvals"` // the name in the file is version 0.1's
}

// KnownDatabase is what is remembered of one database under one profile. The
// names in the file are those of version 0.1, which called this an approval.
type KnownDatabase struct {
	Profile  m.ProfileID        `json:"profile"`
	DB       m.DatabaseID       `json:"db"`
	Revision int                `json:"revision"`
	Evidence m.DatabaseEvidence `json:"evidence"`
	// Environment is this database's exception. Empty means that the
	// connection's environment applies.
	Environment m.Environment `json:"environment"`
	Principal   string        `json:"principal"`
	Since       time.Time     `json:"approvedAt"`
}

const (
	formatVersion = 1
	stateFile     = "state.json"    // profiles and databases, replaced as one document
	logFile       = "approvals.log" // append-only, one JSON object per line
	tornPrefix    = "approvals.log.torn-"
)
