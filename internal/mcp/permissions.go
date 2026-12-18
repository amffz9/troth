package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	m "troth/internal/model"
)

// The switch and the approvals live in a file of their own beside state.json
// and editor-grants.json: mcp-permissions.json, replaced atomically, with a
// format version, mode 0600 (on Windows the private folder's access list
// protects it). A file this Troth cannot read leaves MCP off for the session
// and is left as it is; an unknown version, also a newer one, is refused.

const (
	permissionsFile    = "mcp-permissions.json"
	permissionsVersion = 1
	maxApprovals       = 1000
)

type ref struct {
	Profile  m.ProfileID
	Database m.DatabaseID
}

// approval is one approved database, by the identity it had when approved.
type approval struct {
	Profile  m.ProfileID  `json:"profile"`
	Database m.DatabaseID `json:"database"`
	Identity string       `json:"identity"` // api.MCPIdentity at approval
	// Connection and Name are shown in the window when Troth no longer has
	// the database. They decide nothing.
	Connection string    `json:"connection"`
	Name       string    `json:"name"`
	Approved   time.Time `json:"approved"`
}

type permissions struct {
	Version   int        `json:"version"`
	Enabled   bool       `json:"enabled"`
	Databases []approval `json:"databases"`
}

func loadPermissions(dir string) (permissions, error) {
	empty := permissions{Version: permissionsVersion, Databases: []approval{}}
	if dir == "" {
		return empty, nil // in memory only, as in tests
	}
	path := filepath.Join(dir, permissionsFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	fail := func(detail string) (permissions, error) {
		return permissions{}, fmt.Errorf("the MCP permissions file %s could not be used: %s", path, detail)
	}
	if err != nil {
		return fail("the file could not be read")
	}
	var doc permissions
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil {
		return fail("it is not a valid document")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return fail("unexpected data after the document")
	}
	if doc.Version != permissionsVersion {
		return fail(fmt.Sprintf("format version %d is not one this Troth knows", doc.Version))
	}
	if len(doc.Databases) > maxApprovals {
		return fail("too many approvals")
	}
	seen := map[ref]bool{}
	for _, a := range doc.Databases {
		r := ref{a.Profile, a.Database}
		if a.Profile == "" || a.Database == "" || a.Identity == "" || seen[r] {
			return fail("an approval is incomplete or repeated")
		}
		seen[r] = true
	}
	if doc.Databases == nil {
		doc.Databases = []approval{}
	}
	return doc, nil
}

func savePermissions(dir string, doc permissions) error {
	if dir == "" {
		return nil
	}
	doc.Version = permissionsVersion
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, permissionsFile), data)
}

// writeAtomic writes a temporary file in the same folder, flushes it and
// renames it over the old one.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	temporary, committed := file.Name(), false
	defer func() {
		if !committed {
			file.Close()
			os.Remove(temporary)
		}
	}()
	_ = file.Chmod(0o600)
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		return err
	}
	committed = true
	if folder, err := os.Open(dir); err == nil {
		_ = folder.Sync()
		folder.Close()
	}
	return nil
}
