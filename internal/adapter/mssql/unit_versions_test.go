package mssql

import (
	"strings"
	"testing"
)

// newerNames are the catalog columns and views that an old server does not
// have, as a statement writes them: every feature of versionFeatures and
// editionColumns, and the columns that came together with one of them.
func newerNames() []string {
	names := []string{".durability_desc", ".history_table_id", ".history_retention_period_unit_desc", ".is_edge", ".data_retention_period_unit_desc"}
	features := append([]string{}, editionColumns...)
	for _, version := range versionFeatures {
		features = append(features, version...)
	}
	for _, feature := range features {
		if dot := strings.Index(feature, "."); dot >= 0 {
			names = append(names, feature[dot:]) // ".column", which no alias is
		} else {
			names = append(names, "sys."+feature)
		}
	}
	return names
}

// A server without any optional view or column is asked for none of them,
// so that a table opens on a SQL Server older than the columns are. STRING_AGG
// is a function such a server does not have either.
func TestOldServerIsAskedForNothingNewer(t *testing.T) {
	for _, section := range detailSections(nil) {
		for _, name := range append(newerNames(), "STRING_AGG") {
			if strings.Contains(section.sql, name) {
				t.Errorf("section %s asks a server without it for %s", section.name, name)
			}
		}
	}
}

// With every feature the statements read each of those names, and return the
// same columns as without, so the decoders do not depend on the server.
func TestNewServerIsAskedForEverything(t *testing.T) {
	old, current := detailSections(nil), detailSections(everyFeature)
	all := ""
	for i, section := range current {
		all += section.sql
		if got, want := strings.Join(selectColumns(section.sql), " "), strings.Join(selectColumns(old[i].sql), " "); got != want {
			t.Errorf("section %s returns %q with every feature and %q without", section.name, got, want)
		}
	}
	for _, name := range newerNames() {
		if !strings.Contains(all, name) {
			t.Errorf("no statement reads %s on a server that has it", name)
		}
	}
}

// The capability check asks for every optional column and joined view by name.
func TestCapabilityCheckAsksForEveryFeature(t *testing.T) {
	for _, feature := range append(append([]string{}, joinedViews...), optionalColumns...) {
		if !strings.Contains(capabilitySQL, "N'"+feature+"'") {
			t.Errorf("capabilitySQL does not ask for %s", feature)
		}
	}
}
