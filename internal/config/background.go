package config

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
)

const backgroundFile = "background.json"

// Background keeps whether Troth goes on when its window closes. The program
// decides by it, also when no window has been open since it started, so it is
// not among the window's own settings.
type Background struct {
	mu   sync.Mutex
	path string // "" keeps it in memory only
	held backgroundDocument
}

type backgroundDocument struct {
	// StaysRunning is nil until the user has chosen.
	StaysRunning *bool `json:"staysRunning,omitempty"`
}

// OpenBackground reads the choice kept in dir; "" is for the demo, which keeps
// nothing. With a file that cannot be read it returns the choice Troth comes
// with, and the error.
func OpenBackground(dir string) (*Background, error) {
	b := &Background{}
	if dir == "" {
		return b, nil
	}
	b.path = filepath.Join(dir, backgroundFile)
	var read backgroundDocument
	if _, err := readDocument(b.path, &read); err != nil {
		return b, err
	}
	b.held = read
	return b, nil
}

// StaysRunning reports whether Troth goes on when its window closes, and
// whether the user chose that. Troth comes with it on.
func (b *Background) StaysRunning() (stays, chosen bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.held.StaysRunning == nil {
		return true, false
	}
	return *b.held.StaysRunning, true
}

// SetStaysRunning keeps the user's choice.
func (b *Background) SetStaysRunning(stays bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := backgroundDocument{StaysRunning: &stays}
	if b.path != "" {
		data, err := json.MarshalIndent(next, "", "  ")
		if err != nil {
			return err
		}
		if err := writeAtomic(b.path, data); err != nil {
			return fmt.Errorf("the choice could not be written down (%T)", err)
		}
	}
	b.held = next
	return nil
}
