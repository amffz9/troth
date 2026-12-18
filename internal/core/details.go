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
	engine := profile.settings.Engine
	unit := database.names
	if key != nil {
		unit = database.details[*key]
		if unit != nil && unit.detail != nil {
			view.Title += " > " + strings.TrimPrefix(unit.detail.Object.Schema+".", ".") + unit.detail.Object.Label()
		}
	}
	// The limits are those of the read shown, or of the names when the
	// object was not read: MySQL and MariaDB read in different ways.
	method := m.ReadMethod("")
	for _, shown := range []*unitState{unit, database.names} {
		if shown != nil && shown.hasData && method == "" {
			method = shown.evidence.Method
		}
	}
	view.Limits = append(view.Limits, readLimits(engine, method)...)
	if key != nil {
		view.Limits = append(view.Limits, unreadKinds(engine))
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
	login := settings.User
	if settings.WindowsAuth {
		login = "Windows authentication"
	}
	if server := profile.server; server != nil {
		addField(view, "Peer", orNone(server.PeerAddress))
		addField(view, "Server name", server.ServerName)
		addField(view, "Version", strings.TrimSpace(server.Version+" "+server.Edition))
		addField(view, "Login", login)
		addField(view, "Principal", server.Principal)
		addField(view, "TLS", orNone(server.TLSState))
		addField(view, "Certificate seen", orNone(server.CertSHA256))
	} else {
		addField(view, "Login", login)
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
		addField(view, "Evidence strength", strength(profile.settings.Engine, database.observed))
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
		addField(view, "Coverage", fullCoverageWord(profile.settings.Engine))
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
	addField(view, "Consistency", consistencyWord(unit.evidence.Method))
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
