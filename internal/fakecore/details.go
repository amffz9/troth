// The details panel and Verify (design §7).

package fakecore

import (
	"context"
	"errors"
	"fmt"

	"troth/internal/api"
	m "troth/internal/model"
)

func (f *Fake) Details(ctx context.Context, id m.ProfileID, dbID m.DatabaseID, key *m.ObjectKey) (api.DetailsView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.conn(id)
	if err != nil {
		return api.DetailsView{}, err
	}
	return detailsFor(f, c, dbID, key)
}

func (f *Fake) Verify(ctx context.Context, id m.ProfileID, dbID m.DatabaseID) (api.VerifyView, error) {
	f.mu.Lock()
	conn, err := f.conn(id)
	if err != nil {
		f.mu.Unlock()
		return api.VerifyView{}, err
	}
	db, err := conn.db(dbID)
	if err != nil {
		f.mu.Unlock()
		return api.VerifyView{}, err
	}
	if _, read, _ := decide(conn, db); !read.Allow || db.availability != api.AvailOnline {
		f.mu.Unlock()
		reason := read.Reason
		if read.Allow {
			reason = "Verify needs the database online; it is " + db.engineState + "."
		}
		return api.VerifyView{}, errors.New("Verify refused. " + reason)
	}
	f.mu.Unlock()
	f.sleep(ctx, 3)
	f.mu.Lock()
	defer f.mu.Unlock()
	return verifyFor(f, db), nil
}

// detailsFor builds the details panel: evidence for a connection, a
// database or an object, with what a read does not prove.
func detailsFor(fake *Fake, conn *fakeConnection, dbID m.DatabaseID, key *m.ObjectKey) (api.DetailsView, error) {
	profile := conn.profile
	view := api.DetailsView{Title: profile.Label}
	add := func(label, val string) { view.Fields = append(view.Fields, api.Field{Label: label, Value: val}) }
	add("Address", fmt.Sprintf("%s:%d", profile.Host, profile.Port))
	add("TLS policy", string(profile.TLSPolicy))
	if profile.TLSPolicy == m.TLSTrustAnyway {
		add("TLS", "Certificate NOT verified: trusted by explicit choice.")
	}
	add("Login", profile.User)
	add("Transport", string(conn.transport)+" since "+conn.since.Format("2006-01-02 15:04:05"))
	if conn.server != nil {
		add("Peer", conn.server.PeerAddress)
		add("Principal", conn.server.Principal)
		add("Server", conn.server.ServerName+", version "+conn.server.Version+", "+conn.server.Edition)
		add("TLS state", conn.server.TLSState)
		if conn.server.CertSHA256 != "" {
			add("Certificate SHA-256", conn.server.CertSHA256)
		}
	}
	view.Statement = "SELECT @@SERVERNAME, SERVERPROPERTY('ProductVersion'), SUSER_SNAME(), IS_SRVROLEMEMBER('sysadmin');\nSELECT name, database_guid, create_date, state_desc FROM sys.databases;"
	view.Limits = []string{"The address and the login are a route; they are not evidence of which server or database answered."}
	if dbID == "" {
		return view, nil
	}
	db, err := conn.db(dbID)
	if err != nil {
		return view, err
	}
	view.Title = profile.Label + " › " + db.name
	add("Database", db.name)
	add("Environment", envWord(db.env))
	if db.observed != nil {
		guid := "not returned"
		if db.observed.GUID != nil {
			guid = *db.observed.GUID
		}
		add("Database GUID", guid)
		add("Created", db.observed.CreateDate)
		add("State", db.observed.State)
	}
	add("Evidence strength", db.strength)
	if db.approvedAt != nil {
		add("Approved", db.approvedAt.Format("2006-01-02 15:04")+", revision "+fmt.Sprint(db.revision))
	} else {
		add("Approved", "never")
	}
	add("Identity", string(db.identity))
	if db.coverage == m.CoverageFull {
		add("Coverage", "full: the login is sysadmin or enters as dbo, so counts are totals")
	} else {
		add("Coverage", "not proven: counts are what this login can see; the number hidden is unknown")
	}
	if db.names.Mark.At != nil {
		add("Names read at", db.names.Mark.At.Format("2006-01-02 15:04:05"))
	}
	add("Consistency method", "Each section read twice in one batch and compared field by field; header and trailer evidence must match the approval.")
	view.Limits = append(view.Limits,
		"A change made and undone between the two passes would not be seen.",
		"SQL Server does not version metadata, so a read is never shown as a snapshot (no ✓).",
		"A copy of a data volume can be indistinguishable from the original.")
	view.Statement = "-- names and edges, two passes\nSELECT s.schema_id, s.name FROM sys.schemas AS s;\nSELECT o.object_id, o.create_date, o.schema_id, o.name, o.type FROM sys.objects AS o WHERE o.is_ms_shipped = 0;\nSELECT fk.object_id, fk.parent_object_id, fk.referenced_object_id FROM sys.foreign_keys AS fk;"
	if key == nil {
		return view, nil
	}
	object := db.object(*key)
	if object == nil {
		return view, fmt.Errorf("object not in the current name list")
	}
	view.Title += " › " + object.obj.Schema + "." + object.obj.Name
	add("Object", object.obj.Schema+"."+object.obj.Name+" ("+string(object.obj.Key.Class)+")")
	add("Key", "object_id "+object.obj.Key.ID+", created "+object.obj.Key.Created)
	add("Modified (hint only)", object.obj.ModifiedHint)
	add("Unit", string(object.state))
	if !object.readAt.IsZero() {
		add("Read at", object.readAt.Format("2006-01-02 15:04:05"))
	}
	view.Statement = "-- detail, two passes\nSELECT c.column_id, c.name, TYPE_NAME(c.user_type_id), c.max_length, c.precision, c.scale, c.is_nullable\nFROM sys.columns AS c WHERE c.object_id = @object_id;\nSELECT i.index_id, i.name, i.type_desc, i.is_unique FROM sys.indexes AS i WHERE i.object_id = @object_id;"
	return view, nil
}

func envWord(e m.Environment) string {
	if e == m.EnvUnset {
		return "unset (treated as live)"
	}
	return string(e)
}

// verifyFor runs the checks V1 to V6 of design §7 against made-up second
// sources. V4 differs when the database holds an inconsistent object.
func verifyFor(fake *Fake, db *fakeDatabase) api.VerifyView {
	view := api.VerifyView{Database: db.name, At: fake.now()}
	loaded, notLoaded := 0, 0
	for _, object := range db.objects {
		if object.shown {
			loaded++
		} else if object.obj.Key.Class == m.ClassTable || object.obj.Key.Class == m.ClassView {
			notLoaded++
		}
	}
	diff := false
	for _, object := range db.objects {
		if object.outcome == "inconsistent" {
			diff = true
		}
	}
	columnCheck := api.VerifyCheck{ID: "V4", Title: "Columns of loaded objects against INFORMATION_SCHEMA", Outcome: "agrees",
		Findings: []string{fmt.Sprintf("%d loaded objects compared.", loaded), fmt.Sprintf("Not checked: %d objects not loaded.", notLoaded)}}
	if diff {
		columnCheck.Outcome = "differs"
		columnCheck.Findings = append([]string{"dbo.Discounts: the catalog lists 4 columns, INFORMATION_SCHEMA lists 5 (column Note)."}, columnCheck.Findings...)
	}
	view.Checks = []api.VerifyCheck{
		{ID: "V1", Title: "Name list against INFORMATION_SCHEMA, for the kinds both cover", Outcome: "agrees", Findings: []string{fmt.Sprintf("%d names compared.", len(db.objects))}},
		{ID: "V2", Title: "Repeated names within a schema and class", Outcome: "agrees", Findings: []string{"No repeats."}},
		{ID: "V3", Title: "Each name resolved by the server returns the listed key", Outcome: "agrees", Findings: []string{fmt.Sprintf("%d names resolved.", len(db.objects))}},
		columnCheck,
		{ID: "V5", Title: "Each loaded unit against a fresh read", Outcome: "not-checked", Findings: []string{"Not checked: no loaded units are displayed."}},
		{ID: "V6", Title: "Database evidence against its approval", Outcome: "agrees", Findings: []string{"GUID, name and creation date equal the approval."}},
	}
	if loaded > 0 {
		view.Checks[4].Outcome, view.Checks[4].Findings = "agrees", []string{fmt.Sprintf("%d loaded units read again; equal.", loaded)}
	}
	return view
}

// Warnings returns examples, so the window's wording can be seen. The second
// carries a direction override and a bell in a file name, as a damaged or
// hostile name on disk could, so the window's escaping is exercised (row X2).
func (f *Fake) Warnings(ctx context.Context) []string {
	return []string{
		"The last line of the approval log was damaged and was moved to a separate file. Approvals are not affected.",
		"The damaged line was kept in approvals.log.torn-\u202Etxt.exe\a; nothing else was changed.",
	}
}
