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

// Store keeps the state document and the approval log. Safe for concurrent use.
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

// Approvals returns copies of the approvals under one profile.
func (s *Store) Approvals(profile m.ProfileID) []Approval {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Approval
	for _, approval := range s.state.Approvals {
		if approval.Profile == profile {
			out = append(out, CloneApproval(approval))
		}
	}
	return out
}

// PutProfile inserts or replaces a profile in one write.
func (s *Store) PutProfile(profile m.Profile) error {
	return s.Commit(Change{Profile: &profile})
}

// DeleteProfile removes a profile and its approvals in one write, and returns
// the approvals that were removed so the caller can log them after the commit.
func (s *Store) DeleteProfile(profileID m.ProfileID) ([]Approval, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := stateDocument{Version: formatVersion}
	var removed []Approval
	for _, profile := range s.state.Profiles {
		if profile.ID != profileID {
			next.Profiles = append(next.Profiles, profile)
		}
	}
	for _, approval := range s.state.Approvals {
		if approval.Profile == profileID {
			removed = append(removed, CloneApproval(approval))
		} else {
			next.Approvals = append(next.Approvals, approval)
		}
	}
	if err := s.writeStateLocked(next); err != nil {
		return nil, err
	}
	return removed, nil
}

// Change is one committed step: an optional profile and any approvals.
type Change struct {
	Profile   *m.Profile
	Approvals []Approval
}

// Commit applies a change as one atomic replacement of the state document.
// Each approval's Revision must be one more than the stored one (1 when new).
// Nothing changes, in memory or on disk, if validation or the write fails.
func (s *Store) Commit(change Change) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := stateDocument{Version: formatVersion}
	next.Profiles = append(next.Profiles, s.state.Profiles...)
	next.Approvals = append(next.Approvals, s.state.Approvals...)
	if change.Profile != nil {
		next.Profiles = replaceProfile(next.Profiles, CloneProfile(*change.Profile))
	}
	seen := map[m.DatabaseID]bool{}
	for _, approval := range change.Approvals {
		if seen[approval.DB] {
			return fmt.Errorf("config: database %s appears twice in one change", approval.DB)
		}
		seen[approval.DB] = true
		previous := 0
		for _, current := range s.state.Approvals {
			if current.DB == approval.DB {
				previous = current.Revision
			}
		}
		if approval.Revision != previous+1 {
			return fmt.Errorf("config: approval revision for %s must be %d, not %d", approval.DB, previous+1, approval.Revision)
		}
		next.Approvals = replaceApproval(next.Approvals, CloneApproval(approval))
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

func replaceApproval(list []Approval, approval Approval) []Approval {
	for i := range list {
		if list[i].DB == approval.DB {
			list[i] = approval
			return list
		}
	}
	return append(list, approval)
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
	Version   int         `json:"version"`
	Profiles  []m.Profile `json:"profiles"`
	Approvals []Approval  `json:"approvals"`
}

// Approval is the stored approval of one database under one profile.
type Approval struct {
	Profile     m.ProfileID        `json:"profile"`
	DB          m.DatabaseID       `json:"db"`
	Revision    int                `json:"revision"`
	Evidence    m.DatabaseEvidence `json:"evidence"`
	Environment m.Environment      `json:"environment"`
	Principal   string             `json:"principal"`
	ApprovedAt  time.Time          `json:"approvedAt"`
}

const (
	formatVersion = 1
	stateFile     = "state.json"    // profiles and approvals, replaced as one document
	logFile       = "approvals.log" // append-only, one JSON object per line
	tornPrefix    = "approvals.log.torn-"
)
