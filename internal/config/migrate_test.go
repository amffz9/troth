package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	m "troth/internal/model"
)

const stateV1Text = `{
  "version": 1,
  "profiles": [
    {"id": "dev", "label": "dev box", "colour": "blue", "glyph": "d", "engine": "sqlserver", "host": "127.0.0.1", "port": 1433, "tlsPolicy": "pin-first-use", "user": "sa", "environment": "dev"},
    {"id": "stage", "label": "stage", "colour": "teal", "glyph": "s", "engine": "sqlserver", "host": "127.0.0.1", "port": 1434, "tlsPolicy": "pin-first-use", "user": "sa", "environment": "staging", "refreshMode": "manual"},
    {"id": "live", "label": "main", "colour": "red", "glyph": "l", "engine": "sqlserver", "host": "db.example.com", "port": 1433, "tlsPolicy": "verify", "user": "reader", "environment": "live", "refreshMode": "focus", "onlyLoadNamed": true, "namedDatabases": ["Reporting"]},
    {"id": "unset", "label": "other", "colour": "grey", "glyph": "o", "engine": "sqlserver", "host": "10.0.0.5", "port": 1433, "tlsPolicy": "pin-first-use", "user": "sa"}
  ],
  "approvals": [
    {"profile": "live", "db": "d1", "revision": 3, "evidence": {"name": "Scratch", "guid": "g1", "createDate": "2026-12-01T00:00:00.000", "state": "ONLINE", "serverName": "s"}, "environment": "dev", "principal": "reader", "approvedAt": "2026-12-01T09:00:00Z"},
    {"profile": "dev", "db": "d2", "revision": 1, "evidence": {"name": "Copy", "guid": "g2", "createDate": "2026-12-01T00:00:00.000", "state": "ONLINE", "serverName": "s"}, "environment": "live", "principal": "sa", "approvedAt": "2026-12-01T09:00:00Z"},
    {"profile": "dev", "db": "d3", "revision": 1, "evidence": {"name": "Billing", "guid": "g3", "createDate": "2026-12-01T00:00:00.000", "state": "ONLINE", "serverName": "s"}, "environment": "", "principal": "sa", "approvedAt": "2026-12-01T09:00:00Z"}
  ]
}`

// Settings of format version 1 keep what they allowed: dev and staging could
// change data, live and unset could not, and a catalog that refreshed by
// itself still does. The words stay as tags.
func TestVersion1IsMigrated(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, stateFile), []byte(stateV1Text), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		allowChanges bool
		tag          string
		refresh      m.RefreshMode
	}
	for id, want := range map[m.ProfileID]want{
		"dev":   {true, "dev", m.RefreshOnFocus},
		"stage": {true, "staging", m.RefreshManual},
		"live":  {false, "live", m.RefreshOnFocus},
		"unset": {false, "", m.RefreshManual},
	} {
		profile, _ := store.Profile(id)
		if profile.AllowChanges != want.allowChanges || profile.Tag != want.tag || profile.RefreshMode != want.refresh {
			t.Errorf("%s: allow changes %v, tag %q, refresh %q", id, profile.AllowChanges, profile.Tag, profile.RefreshMode)
		}
	}
	if live, _ := store.Profile("live"); !live.OnlyLoadNamed || len(live.NamedDatabases) != 1 {
		t.Errorf("the selection of databases was lost: %+v", live)
	}
	own := map[m.DatabaseID]KnownDatabase{}
	for _, id := range []m.ProfileID{"dev", "live"} {
		for _, known := range store.Databases(id) {
			own[known.DB] = known
		}
	}
	if d := own["d1"]; d.Access != m.AccessWritable || d.Tag != "dev" || d.Revision != 3 {
		t.Errorf("a dev database on a live connection: %+v", d)
	}
	if d := own["d2"]; d.Access != m.AccessReadOnly || d.Tag != "live" {
		t.Errorf("a live database on a dev connection: %+v", d)
	}
	if d := own["d3"]; d.Access != m.AccessInherit || d.Tag != "" {
		t.Errorf("a database without an exception: %+v", d)
	}

	// The file is in the new format now, the old one is kept, and a second
	// start changes nothing.
	if kept, err := os.ReadFile(filepath.Join(dir, stateFileV1)); err != nil || string(kept) != stateV1Text {
		t.Errorf("the earlier file was not kept as it was: %v", err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if profile, _ := again.Profile("dev"); !profile.AllowChanges || profile.Tag != "dev" {
		t.Errorf("after a second start: %+v", profile)
	}
}

// A format that this program does not know is refused and left alone, also a
// later one: an older Troth must not guess at settings that decide what
// queries may do.
func TestUnknownVersionsAreRefused(t *testing.T) {
	for _, text := range []string{`{"version": 3, "profiles": [], "approvals": []}`, `{"version": 1, "profiles": [{"id": "p", "environment": "prod"}], "approvals": []}`} {
		dir := t.TempDir()
		path := filepath.Join(dir, stateFile)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		var corrupt *CorruptError
		if _, err := Open(dir); !errors.As(err, &corrupt) {
			t.Errorf("%s: opened, or failed otherwise: %v", text, err)
		}
		if left, _ := os.ReadFile(path); string(left) != text {
			t.Errorf("%s: the file was changed", text)
		}
	}
}
