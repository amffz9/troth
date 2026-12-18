package core

import (
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// setIdle saves a connection's idle time.
func (e *harness) setIdle(profileID m.ProfileID, minutes int) {
	e.t.Helper()
	settings := e.connectionView(profileID).Profile
	settings.IdleMinutes = minutes
	if _, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: settings}); err != nil {
		e.t.Fatal(err)
	}
}

// A connection set to end when idle ends after its minutes without use, but
// never while a transaction is open, and connecting again asks for nothing.
func TestIdleDisconnect(t *testing.T) {
	e := newHarness(t)
	server := e.server("one")
	server.AddDB("Sales", "guid-1", "2026-01-01T00:00:00.000")
	id := e.profile("box", server)
	e.connect(id)
	e.setAccess(id, writable)

	// Off by default: hours without use end nothing.
	e.clock.Advance(5 * time.Hour)
	e.core.disconnectIdle()
	if view := e.connectionView(id); view.Transport != api.Connected || view.Profile.IdleMinutes != 0 {
		t.Fatalf("a connection without an idle time ended: %+v", view)
	}

	e.setIdle(id, 15)
	tab := e.openQuery(id, "Sales").ID
	if view := e.runQuery(tab, "DELETE dbo.Orders"); !view.Transaction.Open {
		t.Fatalf("the change did not wait in a transaction: %+v", view.Transaction)
	}
	e.clock.Advance(time.Hour)
	e.core.disconnectIdle()
	if view := e.connectionView(id); view.Transport != api.Connected {
		t.Fatalf("an open transaction was ended for idleness: %+v", view)
	}

	if _, err := e.core.EndTransaction(e.ctx, tab, false); err != nil {
		t.Fatal(err)
	}
	e.waitQuery(tab, "the transaction ends", func(view api.QueryView) bool { return !view.Transaction.Open })
	// A use since then counts from that use.
	e.clock.Advance(14 * time.Minute)
	if _, err := e.core.LoadNames(e.ctx, id, e.databaseID(id, "Sales")); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(14 * time.Minute)
	e.core.disconnectIdle()
	if view := e.connectionView(id); view.Transport != api.Connected {
		t.Fatalf("ended 14 minutes after a use: %+v", view)
	}
	e.clock.Advance(2 * time.Minute)
	e.core.disconnectIdle()
	view := e.connectionView(id)
	if view.Transport != api.Disconnected || !strings.Contains(view.Message, "not used for 15 minutes") || view.NeedsPassword {
		t.Fatalf("not ended for idleness: %+v", view)
	}
	if view, err := e.core.Connect(e.ctx, id, ""); err != nil || view.Transport != api.Connected {
		t.Fatalf("connecting again: %v %+v", err, view)
	}
}

// The idle time is whole minutes, at most a day.
func TestIdleMinutesChecked(t *testing.T) {
	e := newHarness(t)
	for _, minutes := range []int{-1, m.MaxIdleMinutes + 1} {
		_, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: m.Profile{Label: "x", Colour: "c", Glyph: "g", Host: "127.0.0.1", Port: 1433, User: "sa", IdleMinutes: minutes}})
		if err == nil || !strings.Contains(err.Error(), "idle time") {
			t.Errorf("%d minutes: %v", minutes, err)
		}
	}
}

// A connection set to keep no query texts has none on disk, also when the
// window sends some; other connections' texts stay.
func TestNoQueryTextsKeptForConnection(t *testing.T) {
	e := newHarness(t)
	keeps := e.profile("keeps", e.server("one"))
	forgets := e.profile("forgets", e.server("two"))
	settings := e.connectionView(forgets).Profile
	settings.DontKeepQueries = true
	if _, err := e.core.SaveConnection(e.ctx, api.ProfileInput{Profile: settings}); err != nil {
		t.Fatal(err)
	}
	saved := m.SavedQueries{Queries: []m.SavedQuery{
		{Title: "a", Profile: keeps, Text: "SELECT 1"},
		{Title: "b", Profile: forgets, Text: "SELECT 'secret'"},
		{Title: "c", Profile: "gone", Text: "SELECT 3"},
	}}
	if err := e.core.SaveQueries(e.ctx, saved); err != nil {
		t.Fatal(err)
	}
	got, err := e.core.SavedQueries(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, query := range got.Queries {
		titles = append(titles, query.Title)
	}
	if strings.Join(titles, ",") != "a,c" {
		t.Errorf("kept %v", titles)
	}
}

// The engines offered are the model's, with what the window needs of each.
func TestEnginesOffered(t *testing.T) {
	e := newHarness(t)
	engines := e.core.Engines(e.ctx)
	if len(engines) != len(m.Engines()) || engines[0].ID != m.EngineSQLServer {
		t.Fatalf("engines: %+v", engines)
	}
	id := e.profile("box", e.server("one"))
	if view := e.connectionView(id); view.Engine.ID != m.EngineSQLServer || !view.Engine.Schemas {
		t.Errorf("a connection's view names its engine: %+v", view.Engine)
	}
}
