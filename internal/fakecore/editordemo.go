// Made-up data for the editor link: one connection whose Billing and Archive
// databases both have a dbo.Orders, with different columns. It is the
// regression case of design/editor-plugins.md. NewDemo, which `troth --demo`
// and the window's demo server use, adds it to New; New alone, which the
// unit tests use, does not have it.

package fakecore

import (
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// NewDemo is New with the editor demo added: the data of `troth --demo`.
func NewDemo() *Fake {
	f := New()
	AddEditorDemo(f)
	AddFileDemo(f)
	return f
}

// EditorDemoOf finds what AddEditorDemo added to f, if it was.
func EditorDemoOf(f *Fake) (EditorDemo, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(editorDemoProfile)
	if err != nil {
		return EditorDemo{}, false
	}
	byName := map[string]m.DatabaseID{}
	for _, db := range conn.dbs {
		byName[db.name] = db.id
	}
	return EditorDemo{Profile: editorDemoProfile, Billing: byName["Billing"], Archive: byName["Archive"], Reports: byName["Reports"]}, true
}

const editorDemoProfile m.ProfileID = "p-shop"

// EditorDemo names what AddEditorDemo added.
type EditorDemo struct {
	Profile                   m.ProfileID
	Billing, Archive, Reports m.DatabaseID
}

// AddEditorDemo adds the connection "shop-dev": Billing.dbo.Orders (Id,
// PlacedAt, CustomerId, Total), Archive.dbo.Orders (ArchiveId, OrderId,
// ArchivedAt) and Reports.dbo.Daily, all read and current.
func AddEditorDemo(f *Fake) EditorDemo {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	readTime := now.Add(-3 * time.Minute).Truncate(time.Second)
	knownSince := time.Date(2026, 11, 20, 9, 30, 0, 0, time.Local)
	conn := f.addConn(m.Profile{ID: editorDemoProfile, AllowChanges: true, Tag: "dev", Label: "shop-dev", Colour: "teal", Glyph: "sD",
		Host: "127.0.0.1", Port: 1480, TLSPolicy: m.TLSPinFirstUse, User: "dev"},
		api.Connected, now.Add(-20*time.Minute), "", &m.ServerInfo{ServerName: "shop01", Version: "16.00.4165",
			Edition: "Developer Edition (64-bit)", Principal: "dev", PeerAddress: "127.0.0.1:1480",
			TLSState: "Encrypted. Certificate remembered on first use; it matches.", CanListAll: true})

	billing := conn.addDB("billing", "Billing", m.CoverageFull, knownSince)
	orders := billing.add("dbo", "Orders", m.ClassTable)
	orders.setDetail(columnsOf(orders,
		columnSpec{name: "Id", typ: "bigint", ident: true},
		columnSpec{name: "PlacedAt", typ: "datetime2(3)"},
		columnSpec{name: "CustomerId", typ: "int"},
		columnSpec{name: "Total", typ: "decimal(12,2)"},
	), []m.Index{newIndex(orders, 1, "PK_Orders", "CLUSTERED", true, true, false, columnPart("Id"))}, nil, nil)
	orders.read(billing, readTime)
	customers := billing.add("dbo", "Customers", m.ClassTable)
	customers.setDetail(columnsOf(customers, columnSpec{name: "Id", typ: "int", ident: true}, columnSpec{name: "Name", typ: "nvarchar(200)"}),
		[]m.Index{newIndex(customers, 1, "PK_Customers", "CLUSTERED", true, true, false, columnPart("Id"))}, nil, nil)
	customers.read(billing, readTime)
	billing.addForeignKey("FK_Orders_Customers", resolvedEnd(orders, "CustomerId"), resolvedEnd(customers, "Id"))
	billing.loadedAt(readTime)

	archive := conn.addDB("archive", "Archive", m.CoverageFull, knownSince)
	archived := archive.add("dbo", "Orders", m.ClassTable)
	archived.setDetail(columnsOf(archived,
		columnSpec{name: "ArchiveId", typ: "int", ident: true},
		columnSpec{name: "OrderId", typ: "bigint"},
		columnSpec{name: "ArchivedAt", typ: "datetime2(0)"},
	), []m.Index{newIndex(archived, 1, "PK_Archive_Orders", "CLUSTERED", true, true, false, columnPart("ArchiveId"))}, nil, nil)
	archived.read(archive, readTime)
	archive.loadedAt(readTime)

	reports := conn.addDB("reports", "Reports", m.CoverageFull, knownSince)
	daily := reports.add("dbo", "Daily", m.ClassTable)
	daily.setDetail(columnsOf(daily, columnSpec{name: "Day", typ: "date"}, columnSpec{name: "Total", typ: "money"}), nil, nil, nil)
	daily.read(reports, readTime)
	reports.loadedAt(readTime)

	f.emit(api.Event{Profile: conn.profile.ID})
	return EditorDemo{Profile: conn.profile.ID, Billing: billing.id, Archive: archive.id, Reports: reports.id}
}

// SetEditorDemoIdentity makes a database of the editor demo another one (true)
// or the remembered one again (false), as a recreated container would.
func SetEditorDemoIdentity(f *Fake, profile m.ProfileID, id m.DatabaseID, changed bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(profile)
	if err != nil {
		return
	}
	db, err := conn.db(id)
	if err != nil {
		return
	}
	db.identity = api.Matching
	if changed {
		db.identity = api.Changed
		db.generation++
	}
	f.emit(api.Event{Profile: profile, Database: id})
}
