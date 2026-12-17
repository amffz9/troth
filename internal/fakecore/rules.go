// The fake's copy of the core's rules: the decision table of design §6.2,
// the marks of §6.3 and the counts wording. The real core owns these rules;
// the window only shows the answers.

package fakecore

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// decide is the fake's copy of the decision table of section 6.2. The real
// core owns this; the window only shows the answers.
func decide(conn *fakeConnection, db *fakeDatabase) (show, read, search api.Decision) {
	switch {
	case db.identity == api.Changed:
		return api.Decision{Reason: "Identity changed since approval: earlier data is shown only as history."},
			api.Decision{Reason: "Refused until the database is verified or approved again."},
			api.Decision{Reason: "Excluded from search: identity changed."}
	case db.identity == api.CannotVerify:
		return api.Decision{Reason: "Cannot verify this database's identity: earlier data is shown only as history."},
			api.Decision{Reason: "Refused until the identity can be verified."},
			api.Decision{Reason: "Excluded from search: identity cannot be verified."}
	case db.identity == api.NotListed:
		return api.Decision{Reason: "Not in the server's list now. It is not called deleted: the server may hide it from this login."},
			api.Decision{Reason: "Refused: the server does not list this database now."},
			api.Decision{Reason: "Excluded from search: not listed."}
	case db.identity == api.NotApproved:
		return api.Decision{Reason: "Not approved: only its evidence is shown, in the approval panel."},
			api.Decision{Reason: "Refused until approved."},
			api.Decision{Reason: "Excluded from search: not approved."}
	case conn.transport != api.Connected:
		return api.Decision{Allow: true, Reason: "Not connected: held data, marked stale."},
			api.Decision{Reason: "Refused: not connected. Connect first."},
			api.Decision{Allow: true, Reason: "Held names, marked stale."}
	case db.availability == api.AvailNotReady:
		return api.Decision{Allow: true, Reason: "Not ready: held data, marked stale."},
			api.Decision{Allow: true, Reason: "Retry only. The engine reports the database as " + db.engineState + "."},
			api.Decision{Allow: true, Reason: "Held names, marked stale."}
	case db.availability == api.AvailBlocked:
		return api.Decision{Allow: true, Reason: "Catalog blocked: held data, marked stale."},
			api.Decision{Allow: true, Reason: "Retry allowed. The last read timed out waiting for a lock."},
			api.Decision{Allow: true, Reason: "Held names, marked stale."}
	}
	return api.Decision{Allow: true}, api.Decision{Allow: true}, api.Decision{Allow: true}
}

// approvable says whether a row can be approved now and, when it cannot,
// why. Only changed, renamed and new databases are approved, and only against
// evidence read on a live connection (design §3.3).
func approvable(conn *fakeConnection, db *fakeDatabase) (bool, string) {
	switch db.group {
	case api.GroupChanged, api.GroupRenamed, api.GroupNew:
		if conn.transport != api.Connected {
			return false, "Not connected: approval needs evidence read from the server now."
		}
		return true, ""
	case api.GroupCannotVerify:
		return false, "The server did not return the evidence needed to check this database. Retry when it does."
	case api.GroupNotListed:
		return false, "The server does not list this database now, so there is nothing to approve."
	}
	return false, ""
}

// connView is a connection as the window sees it. It needs review while any
// database is not approved, changed or cannot be verified.
func (f *Fake) connView(conn *fakeConnection) api.ConnectionView {
	view := api.ConnectionView{
		Profile: conn.profile, Transport: conn.transport, Since: conn.since, Message: conn.message,
		Server: conn.server, NeedsPassword: conn.needsPassword && !conn.savedPassword,
	}
	if conn.refusedCert != "" {
		view.CertificateChange = &api.CertificateChange{Remembered: conn.profile.PinnedCert, Presented: conn.refusedCert}
	}
	for _, db := range conn.dbs {
		switch db.identity {
		case api.NotApproved, api.Changed, api.CannotVerify:
			view.NeedsReview = true
		}
		view.Databases = append(view.Databases, f.dbView(conn, db))
	}
	return view
}

func (f *Fake) dbView(conn *fakeConnection, db *fakeDatabase) api.DatabaseView {
	show, read, search := decide(conn, db)
	names := db.names
	names.Mark.Reasons = append([]string(nil), names.Mark.Reasons...)
	// Held units of a database that cannot be read now are stale.
	if show.Allow && !read.Allow || db.availability == api.AvailNotReady || db.availability == api.AvailBlocked {
		if db.loaded && names.State == api.UnitRead {
			names.State = api.UnitStale
			names.Mark = api.Mark{Kind: api.MarkStale, At: names.Mark.At, Reasons: []string{show.Reason}}
		}
	}
	return api.DatabaseView{
		ID: db.id, Name: db.name, Environment: db.env, Identity: db.identity,
		Availability: db.availability, EngineState: db.engineState, Coverage: db.coverage,
		Names: names, Counts: counts(db), Introspection: introspectionView(db), Show: show, Read: read, Search: search,
	}
}

// counts is the database's object counts in words. Under unproven coverage
// they are only what this login can see, and say so (design §6.3).
func counts(db *fakeDatabase) string {
	if !db.loaded {
		return ""
	}
	perClass := map[m.Class]int{}
	for _, object := range db.objects {
		if object.state == api.UnitDropped || object.state == api.UnitNoLongerListed {
			continue
		}
		perClass[object.obj.Key.Class]++
	}
	routines := perClass[m.ClassProcedure] + perClass[m.ClassFunction]
	parts := []string{plural(perClass[m.ClassTable], "table"), plural(perClass[m.ClassView], "view"), plural(routines, "routine")}
	text := strings.Join(parts, ", ")
	if db.coverage != m.CoverageFull {
		text += " visible to this login"
	}
	return text
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return fmt.Sprintf("%d %ss", n, w)
}

// namesMark is read, or partial when something is known to be missing.
func namesMark(db *fakeDatabase, at time.Time) api.Mark {
	var reasons []string
	hiddenEnds, gone := 0, 0
	for _, edge := range db.edges {
		if edge.To.State == m.EndNotAccessible {
			hiddenEnds++
		}
	}
	for _, obj := range db.objects {
		if obj.state == api.UnitNoLongerListed {
			gone++
		}
	}
	if hiddenEnds > 0 {
		reasons = append(reasons, plural(hiddenEnds, "foreign key end")+" point to a table this login cannot see.")
	}
	if gone > 0 {
		reasons = append(reasons, plural(gone, "object")+" no longer listed.")
	}
	if len(reasons) > 0 {
		return api.Mark{Kind: api.MarkPartial, At: &at, Reasons: reasons}
	}
	return api.Mark{Kind: api.MarkRead, At: &at}
}

// objMark is read, or partial when something in the detail is known to be missing.
func objMark(db *fakeDatabase, object *fakeObject, at time.Time) api.Mark {
	var reasons []string
	if object.detail != nil {
		hidden := 0
		for _, col := range object.detail.Columns {
			if col.Default.State == m.DefHidden || col.Computed.State == m.DefHidden {
				hidden++
			}
		}
		for _, check := range object.detail.Checks {
			if check.Definition.State == m.DefHidden {
				hidden++
			}
		}
		if hidden > 0 {
			reasons = append(reasons, plural(hidden, "definition")+" hidden (no permission).")
		}
		for _, index := range object.detail.Indexes {
			for _, part := range index.Parts {
				if part.Kind == m.PartNotAccessible {
					reasons = append(reasons, "Index "+index.Name+" has a part this login cannot see.")
				}
			}
		}
	}
	for _, edge := range db.edges {
		// Section 6.3: an inaccessible end is partial. A target in another
		// database is a known fact, not something missing.
		if edge.From.Key == object.obj.Key && edge.To.State == m.EndNotAccessible {
			reasons = append(reasons, "Foreign key "+edge.Name+": the target is not accessible to this login.")
		}
		if edge.From.Key == object.obj.Key && edge.To.State == m.EndUnknown {
			reasons = append(reasons, "Foreign key "+edge.Name+": the target could not be read.")
		}
	}
	if object.def.State == m.DefHidden {
		reasons = append(reasons, "The definition is hidden (no permission).")
	}
	if len(reasons) > 0 {
		return api.Mark{Kind: api.MarkPartial, At: &at, Reasons: reasons}
	}
	return api.Mark{Kind: api.MarkRead, At: &at}
}

func (f *Fake) objRow(o *fakeObject) api.ObjectRow {
	return api.ObjectRow{Object: o.obj, State: o.state, Mark: o.mark}
}

// sortObjects orders objects by schema, then name without case, as the
// explorer lists them.
func sortObjects(d *fakeDatabase) {
	sort.SliceStable(d.objects, func(i, j int) bool {
		a, b := d.objects[i].obj, d.objects[j].obj
		if a.Schema != b.Schema {
			return a.Schema < b.Schema
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
}
