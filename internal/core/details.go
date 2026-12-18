package core

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
)

// Limits stated for every SQL Server read (section 5.2). Shown, never hidden.
var sqlServerLimits = []string{
	"SQL Server does not version its catalog. The content was read twice in one batch and both passes matched, so there was a moment at which all of it was true together, unless a change was made and undone between the passes.",
	"The modification date is used only as a hint; it is never used to accept a read or to skip one.",
	"A copy of a database's data volume cannot be told apart from the original: equal evidence does not prove it is the same database.",
}

// unreadKinds is stated for every object, because nothing in the read itself
// would show that the object has any of these.
const unreadKinds = "Not read in this version, so their absence here means nothing: extended properties, permissions, user-created statistics and full-text indexes."

// Details describes a connection, a database or an object (section 7). No I/O.
func (c *Core) Details(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID, key *m.ObjectKey) (api.DetailsView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	profile, err := c.profLocked(profileID)
	if err != nil {
		return api.DetailsView{}, err
	}
	view := &api.DetailsView{Title: profile.settings.Label}
	addConnectionFields(view, profile)
	if databaseID == "" {
		return *view, nil
	}
	database, ok := profile.databases[databaseID]
	if !ok {
		return *view, fmt.Errorf("no such database under this connection")
	}
	view.Title = profile.settings.Label + " > " + database.name
	addDatabaseFields(view, profile, database)
	view.Limits = append(view.Limits, sqlServerLimits...)
	unit := database.names
	if key != nil {
		view.Limits = append(view.Limits, unreadKinds)
		unit = database.details[*key]
		if unit != nil && unit.detail != nil {
			view.Title += " > " + unit.detail.Object.Schema + "." + unit.detail.Object.Name
		}
	}
	addReadFields(view, unit)
	return *view, nil
}

func addField(view *api.DetailsView, label, value string) {
	view.Fields = append(view.Fields, api.Field{Label: label, Value: value})
}

// addConnectionFields describes the route, the server and how it is trusted.
func addConnectionFields(view *api.DetailsView, profile *profileState) {
	settings := profile.settings
	engine, _ := m.EngineOf(settings.Engine)
	addField(view, "Engine", engine.Name)
	if engine.FileBased {
		addField(view, "File", settings.File)
		if server := profile.server; server != nil {
			addField(view, "Version", strings.TrimSpace(server.Version+" "+server.Edition))
		}
	} else {
		addRouteFields(view, profile)
	}
	if profile.listProblem != "" {
		addField(view, "Server list", profile.listProblem)
	}
	addField(view, "Transport", string(profile.transport)+" since "+profile.since.Format("2006-01-02 15:04:05"))
}

// addRouteFields describes the way to a server and how it is trusted.
func addRouteFields(view *api.DetailsView, profile *profileState) {
	settings := profile.settings
	addField(view, "Address", net.JoinHostPort(settings.Host, strconv.Itoa(settings.Port)))
	if server := profile.server; server != nil {
		addField(view, "Peer", orNone(server.PeerAddress))
		addField(view, "Server name", server.ServerName)
		addField(view, "Version", strings.TrimSpace(server.Version+" "+server.Edition))
		addField(view, "Login", settings.User)
		addField(view, "Principal", server.Principal)
		addField(view, "TLS", orNone(server.TLSState))
		addField(view, "Certificate seen", orNone(server.CertSHA256))
	} else {
		addField(view, "Login", settings.User)
	}
	addField(view, "TLS policy", string(settings.TLSPolicy))
	if settings.TLSPolicy == m.TLSTrustAnyway {
		addField(view, "Certificate", "trusted without verification, by choice")
	}
	if settings.PinnedCert != "" {
		addField(view, "Certificate remembered", settings.PinnedCert)
	}
}

// addDatabaseFields describes identity, availability and coverage.
// The server name is shown as a note, not as identity evidence (section 3.2).
func addDatabaseFields(view *api.DetailsView, profile *profileState, database *databaseState) {
	addField(view, "Database", database.name)
	addField(view, "Identity", string(database.comparison.identity))
	if database.comparison.reason != "" {
		addField(view, "Identity detail", database.comparison.reason)
	}
	for _, note := range database.comparison.notes {
		addField(view, "Evidence note", note)
	}
	if database.observed != nil {
		addField(view, "Observed evidence", evidenceText(*database.observed))
		addField(view, "Evidence strength", strength(database.observed))
	}
	if known := database.known; known != nil {
		addField(view, "Remembered evidence", evidenceText(known.Evidence))
		addField(view, "Remembered", fmt.Sprintf("since %s, revision %d, as %s", known.Since.Format("2006-01-02 15:04"), known.Revision, known.Principal))
		addField(view, "Queries", fmt.Sprintf("%s; its own setting: %s", accessWord(profile.readOnly(database)), exceptionWord(known.Access)))
		if tag := profile.tagOf(database); tag != "" {
			addField(view, "Tag", tag)
		}
	}
	addField(view, "Availability", string(database.availability)+" "+database.engineState)
	if database.coverage == m.CoverageFull {
		addField(view, "Coverage", "full: the login is sysadmin or enters as dbo")
	} else {
		addField(view, "Coverage", "not proven: only what this login can see is listed; the number of hidden objects is unknown")
	}
}

// addReadFields describes the read that produced a unit's content.
func addReadFields(view *api.DetailsView, unit *unitState) {
	if unit == nil || !unit.hasData {
		addField(view, "Read at", "not read")
		return
	}
	addField(view, "Read at", unit.readStart.Format("2006-01-02 15:04:05"))
	addField(view, "Consistency", "read twice in one batch; both passes matched")
	addField(view, "Session", fmt.Sprintf("%d", unit.evidence.Stamp.SessionID))
	view.Statement = unit.evidence.StatementSQL
	if unit.evidence.StatementID != "" {
		addField(view, "Statement", unit.evidence.StatementID)
	}
}

// evidenceText is one line of database evidence for the details panel.
func evidenceText(evidence m.DatabaseEvidence) string {
	return fmt.Sprintf("name %s, GUID %s, created %s, state %s, server %s", evidence.Name, guidText(evidence.GUID), evidence.CreateDate, orNone(evidence.State), orNone(evidence.ServerName))
}

func orNone(text string) string {
	if text == "" {
		return "none"
	}
	return text
}
