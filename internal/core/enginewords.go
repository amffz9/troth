package core

import (
	m "troth/internal/model"
)

// What a read proves differs by engine and by how the adapter made the read
// consistent (model.ReadMethod). The details panel states it as given here,
// so that no engine is described in another one's words.

// consistencyWord is the Consistency field of a read.
func consistencyWord(method m.ReadMethod) string {
	switch method {
	case m.ReadTwoPass:
		return "read twice in one batch; both passes matched"
	case m.ReadSnapshot:
		return "read once, in one transaction that sees one state of the catalog"
	}
	return "the adapter did not say how the read was made consistent"
}

// readLimits are the limits of a database's reads (section 5.2). method is
// how its latest read was made, or empty when nothing was read yet.
func readLimits(engine string, method m.ReadMethod) []string {
	var limits []string
	switch engine {
	case m.EnginePostgres:
		limits = append(limits,
			"PostgreSQL keeps its catalog under MVCC: the content was read once in one REPEATABLE READ transaction, so all of it was true together when that transaction began. The few catalog functions that read the newest state instead are checked, and a row they could no longer write fails the read.",
			"PostgreSQL records no creation date of a database. The cluster's system identifier with the database's oid identifies it: a database made again has another oid, but a copy of the whole data directory has the same identifier.")
	case m.EngineMySQL:
		if method == m.ReadTwoPass {
			limits = append(limits, "MariaDB's information_schema does not keep to a snapshot, so the content was read twice in one batch and both passes matched: there was a moment at which all of it was true together, unless a change was made and undone between the passes.")
		} else {
			limits = append(limits, "On MySQL the content was read once inside a consistent snapshot, which the data dictionary keeps to (measured on MySQL 8.4). On MariaDB it is read twice and compared instead.")
		}
		limits = append(limits,
			"A definition from SHOW CREATE is not part of a snapshot, so it is read twice and compared.",
			"MySQL and MariaDB record no creation date or identity of a database: one dropped and made again under its name cannot be told apart.")
	case m.EngineSQLite:
		limits = append(limits,
			"The content was read in one transaction that holds SQLite's shared lock, so every statement saw one state of the file; the schema version was read before and after and matched.",
			"SQLite keeps no identity inside the file; the file system's identity of the file stands in. A file changed in place is the same database, and a copy put in its place is another one.")
	default:
		limits = append(limits,
			"SQL Server does not version its catalog. The content was read twice in one batch and both passes matched, so there was a moment at which all of it was true together, unless a change was made and undone between the passes.",
			"A copy of a database's data volume cannot be told apart from the original: equal evidence does not prove it is the same database.")
	}
	return append(limits, "The modification hint is used only as a hint; it is never used to accept a read or to skip one.")
}

// unreadKinds is stated for every object, because nothing in the read itself
// would show that the object has any of these.
func unreadKinds(engine string) string {
	switch engine {
	case m.EnginePostgres:
		return "Not read in this version, so their absence here means nothing: permissions, row-level security policies, rules and extended statistics."
	case m.EngineMySQL:
		return "Not read in this version, so their absence here means nothing: permissions and column histograms."
	case m.EngineSQLite:
		return "Not read in this version, so their absence here means nothing: the statistics in sqlite_stat tables. SQLite has no permissions: whoever can open the file reads all of it."
	}
	return "Not read in this version, so their absence here means nothing: extended properties, permissions, user-created statistics and full-text indexes."
}

// fullCoverageWord says why a login sees every object.
func fullCoverageWord(engine string) string {
	switch engine {
	case m.EnginePostgres:
		return "full: PostgreSQL shows every catalog row to every login"
	case m.EngineMySQL:
		return "full: the login's grants include reading every kind of object on the server"
	case m.EngineSQLite:
		return "full: whoever can open the file reads all of it"
	}
	return "full: the login is sysadmin or enters as dbo"
}

// strength is computed from what was returned (section 3.2). A note from the
// adapter says why the evidence proves less than its fields suggest.
func strength(engine string, evidence *m.DatabaseEvidence) string {
	if evidence == nil {
		return "none"
	}
	if err := validEvidence(*evidence); err != nil {
		return "incomplete: " + err.Error()
	}
	if evidence.Note != "" {
		return "limited: " + evidence.Note
	}
	switch engine {
	case m.EnginePostgres:
		return "strong: the cluster's system identifier and the database's oid"
	case m.EngineMySQL:
		return "medium: the server's identity and the database's name"
	case m.EngineSQLite:
		return "medium: the file's identity in the file system"
	}
	if evidence.GUID != nil {
		return "strong: GUID, name and creation date"
	}
	return "medium: name and creation date; the GUID is not visible to this login"
}
