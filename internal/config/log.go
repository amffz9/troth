package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	m "troth/internal/model"
)

// Log actions.
const (
	ActionApprove     = "approve"     // written by version 0.1
	ActionRemember    = "remember"    // seen for the first time, or a small change followed by itself
	ActionAccept      = "accept"      // the user accepted a different database
	ActionEnvironment = "environment" // written before format version 2
	ActionSettings    = "settings"    // a database's own access or tag
	ActionPinCert     = "pin-certificate"
	ActionRemove      = "remove"
)

// LogEntry is one line of the log, written after the change it
// records has been committed. It holds the complete old and new values, so
// every decision can be reconstructed from the log alone. It never holds a password
// and never server message text.
type LogEntry struct {
	At             time.Time           `json:"at"`
	Profile        m.ProfileID         `json:"profile"`
	DB             m.DatabaseID        `json:"db,omitempty"`
	Action         string              `json:"action"`
	Revision       int                 `json:"revision,omitempty"`
	Principal      string              `json:"principal,omitempty"`
	OldEvidence    *m.DatabaseEvidence `json:"oldEvidence,omitempty"`
	NewEvidence    *m.DatabaseEvidence `json:"newEvidence,omitempty"`
	OldEnvironment string              `json:"oldEnvironment,omitempty"` // written before format version 2
	NewEnvironment string              `json:"newEnvironment,omitempty"`
	OldAccess      m.Access            `json:"oldAccess,omitempty"`
	NewAccess      m.Access            `json:"newAccess,omitempty"`
	OldCertificate string              `json:"oldCertificate,omitempty"`
	NewCertificate string              `json:"newCertificate,omitempty"`
	Differences    []string            `json:"differences,omitempty"`
}

// AppendLog adds entries to the log, one line each, flushed.
func (s *Store) AppendLog(entries ...LogEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var lines bytes.Buffer
	for _, entry := range entries {
		if entry.Action == "" {
			return errors.New("config: a log entry needs an action")
		}
		line, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		lines.Write(line)
		lines.WriteByte('\n')
	}
	// An append that failed half way left a piece of a line. Anything written
	// after it would be joined to it, and the log could not be read again.
	if err := s.recoverLog(); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(s.dir, logFile), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("config: the log could not be opened (%T)", err)
	}
	if _, err := file.Write(lines.Bytes()); err != nil {
		file.Close()
		return fmt.Errorf("config: the log could not be written (%T)", err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return fmt.Errorf("config: the log could not be flushed (%T)", err)
	}
	return file.Close()
}

// Log reads the whole log.
func (s *Store) Log() ([]LogEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, _, err := s.parseLog()
	return entries, err
}

// parseLog returns the complete entries and, when the file does not end with
// a newline, the length of its complete part (torn >= 0); otherwise torn is -1.
func (s *Store) parseLog() (entries []LogEntry, torn int, err error) {
	data, err := os.ReadFile(filepath.Join(s.dir, logFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, -1, nil
	}
	if err != nil {
		return nil, -1, &CorruptError{File: logFile, Detail: "the file could not be read", Err: err}
	}
	torn = -1
	complete := data
	if len(data) > 0 && data[len(data)-1] != '\n' {
		torn = bytes.LastIndexByte(data, '\n') + 1
		complete = data[:torn]
	}
	for i, line := range bytes.Split(complete, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var entry LogEntry
		if err := decodeExactlyOne(line, &entry); err != nil {
			return nil, -1, &CorruptError{File: logFile, Detail: fmt.Sprintf("line %d: %s", i+1, describeJSONError(err)), Err: err}
		}
		if entry.Action == "" {
			return nil, -1, &CorruptError{File: logFile, Detail: fmt.Sprintf("line %d has no action", i+1)}
		}
		entries = append(entries, entry)
	}
	return entries, torn, nil
}

// recoverLog moves an incomplete final line, left by an append that was cut
// short, into a file of its own and keeps the rest of the log.
func (s *Store) recoverLog() error {
	_, torn, err := s.parseLog()
	if err != nil || torn < 0 {
		return err
	}
	path := filepath.Join(s.dir, logFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return &CorruptError{File: logFile, Detail: "the file could not be read", Err: err}
	}
	aside := tornPrefix + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := writeAtomic(filepath.Join(s.dir, aside), data[torn:]); err != nil {
		return &CorruptError{File: logFile, Detail: "an incomplete last line could not be moved aside", Err: err}
	}
	if err := writeAtomic(path, data[:torn]); err != nil {
		return &CorruptError{File: logFile, Detail: "an incomplete last line could not be removed", Err: err}
	}
	s.warnings = append(s.warnings, fmt.Sprintf("The log ended with an incomplete line, probably from an interrupted write. It was moved to %s; the settings themselves are unaffected.", aside))
	return nil
}
