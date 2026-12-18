package core

import (
	"strings"
	"testing"

	m "troth/internal/model"
)

// Each engine's reads are described in its own words: no engine is told it
// was "read twice" when it was read in a snapshot, and no other engine is
// described with SQL Server's sysadmin or extended properties.
func TestReadWordsFollowTheEngineAndTheMethod(t *testing.T) {
	if got := consistencyWord(m.ReadSnapshot); strings.Contains(got, "twice") {
		t.Errorf("snapshot: %q", got)
	}
	if got := consistencyWord(m.ReadTwoPass); !strings.Contains(got, "twice") {
		t.Errorf("two-pass: %q", got)
	}
	for _, engine := range []string{m.EnginePostgres, m.EngineMySQL, m.EngineSQLite} {
		all := strings.Join(append(readLimits(engine, m.ReadSnapshot), unreadKinds(engine), fullCoverageWord(engine)), " ")
		for _, foreign := range []string{"SQL Server", "sysadmin", "extended properties", "data volume"} {
			if strings.Contains(all, foreign) {
				t.Errorf("%s is described with %q: %s", engine, foreign, all)
			}
		}
	}
	mariaDB := strings.Join(readLimits(m.EngineMySQL, m.ReadTwoPass), " ")
	mySQL := strings.Join(readLimits(m.EngineMySQL, m.ReadSnapshot), " ")
	if !strings.Contains(mariaDB, "read twice in one batch") || strings.Contains(mySQL, "both passes matched") {
		t.Errorf("MariaDB %q\nMySQL %q", mariaDB, mySQL)
	}
	if sqlServer := strings.Join(readLimits(m.EngineSQLServer, m.ReadTwoPass), " "); !strings.Contains(sqlServer, "does not version its catalog") {
		t.Errorf("SQL Server: %q", sqlServer)
	}
}

// A note from the adapter makes the strength "limited" and says why.
func TestEvidenceNoteLimitsTheStrength(t *testing.T) {
	guid := "127.0.0.1:5432/16500"
	evidence := m.DatabaseEvidence{Name: "shop", GUID: &guid, CreateDate: "not recorded by PostgreSQL",
		Note: "This login may not read the cluster's system identifier."}
	if got := strength(m.EnginePostgres, &evidence); !strings.HasPrefix(got, "limited: This login may not read") {
		t.Errorf("with a note: %q", got)
	}
	evidence.Note = ""
	if got := strength(m.EnginePostgres, &evidence); !strings.HasPrefix(got, "strong") {
		t.Errorf("without a note: %q", got)
	}
	if got := strength(m.EngineSQLite, &m.DatabaseEvidence{Name: "a.db", CreateDate: "volume 1 file 2"}); strings.Contains(got, "GUID") {
		t.Errorf("SQLite has no GUID to miss: %q", got)
	}
}

// A file that is not a database has no port to talk of.
func TestEngineSilentForAFile(t *testing.T) {
	silent := &m.Error{Kind: m.ErrEngineSilent, Message: "the file is not a SQLite database, or it is encrypted (file is not a database)"}
	transport, message := transportFor(m.EngineSQLite, silent)
	if transport != "engine-silent" || strings.Contains(message, "port") || !strings.Contains(message, "not a SQLite database, or it is encrypted") {
		t.Errorf("SQLite: %s %q", transport, message)
	}
	if _, message := transportFor(m.EngineSQLite, &m.Error{Kind: m.ErrEngineSilent}); message != "the file is not a SQLite database, or it is encrypted" {
		t.Errorf("SQLite without a message: %q", message)
	}
	if _, message := transportFor(m.EnginePostgres, &m.Error{Kind: m.ErrEngineSilent}); !strings.Contains(message, "the port answers") {
		t.Errorf("PostgreSQL: %q", message)
	}
}

// MySQL and SQLite keep a table's text, which is shown as the engine has it;
// SQL Server and PostgreSQL keep none, so it is written from the detail.
func TestWhichSourcesAreWritten(t *testing.T) {
	cases := []struct {
		engine    string
		class     m.Class
		generated bool
	}{
		{m.EngineSQLServer, m.ClassTable, true}, {m.EngineSQLServer, m.ClassSynonym, true},
		{m.EnginePostgres, m.ClassTable, true}, {m.EnginePostgres, m.ClassView, false},
		{m.EngineMySQL, m.ClassTable, false}, {m.EngineSQLite, m.ClassTable, false},
	}
	for _, c := range cases {
		if got := sourceIsGenerated(c.engine, c.class); got != c.generated {
			t.Errorf("%s %s: generated %v", c.engine, c.class, got)
		}
	}
}
