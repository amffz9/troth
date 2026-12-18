package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	m "troth/internal/model"
)

const (
	queriesFile    = "queries.json"
	damagedQueries = "queries.damaged.json"

	maxSavedQueries = 500
	maxSavedBytes   = 32 << 20
)

// SavedQueries reads the texts of query tabs. A damaged file does not stop the
// program: it is put aside, and the error says so.
func (s *Store) SavedQueries() (m.SavedQueries, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved := m.SavedQueries{Queries: []m.SavedQuery{}}
	path := filepath.Join(s.dir, queriesFile)
	found, err := readDocument(path, &saved)
	if err != nil {
		// A temporary access failure says nothing about the contents.
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return m.SavedQueries{}, err
		}
		if _, statErr := os.Stat(filepath.Join(s.dir, damagedQueries)); !errors.Is(statErr, os.ErrNotExist) {
			return m.SavedQueries{}, fmt.Errorf("saved query texts could not be read. The previous recovery file was left intact: %w", err)
		}
		if moveErr := os.Rename(path, filepath.Join(s.dir, damagedQueries)); moveErr != nil {
			return m.SavedQueries{}, fmt.Errorf("the saved query texts could not be read, nor put aside: %w", err)
		}
		return m.SavedQueries{}, fmt.Errorf("the saved query texts could not be read and were put aside as %s: %w", damagedQueries, err)
	}
	if !found {
		// Lost preferences must not silently enable saving on the next launch.
		_, statErr := os.Stat(filepath.Join(s.dir, damagedQueries))
		saved.Off = !errors.Is(statErr, os.ErrNotExist)
	}
	return saved, nil
}

// SaveQueries replaces the texts. With Off, no text stays on disk, also not one
// that was put aside.
func (s *Store) SaveQueries(saved m.SavedQueries) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if saved.Off {
		saved.Queries = []m.SavedQuery{}
		if err := os.Remove(filepath.Join(s.dir, damagedQueries)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("config: the old query texts could not be removed (%T)", err)
		}
	}
	if len(saved.Queries) > maxSavedQueries {
		return fmt.Errorf("config: more than %d query texts", maxSavedQueries)
	}
	data, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	if len(data) > maxSavedBytes {
		return errors.New("config: the query texts are too large to be saved")
	}
	if err := writeAtomic(filepath.Join(s.dir, queriesFile), data); err != nil {
		return fmt.Errorf("config: the query texts could not be written (%T)", err)
	}
	return nil
}
