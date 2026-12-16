// The made-up connections and databases. Each block says which state it
// shows; together they cover every state of design §6.

package fakecore

import (
	"fmt"
	"strings"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// restartedCert is what restarted-dev presents since its container was started again.
const restartedCert = "e83a5f0c1d7b4692a0f4c8be3562d91704ba6ef85c2913d7608b4fa2d5e7c319"

func build(fake *Fake) {
	now := fake.now()
	readTime := now.Add(-11 * time.Minute).Truncate(time.Second)
	approvedOn := time.Date(2026, 11, 20, 9, 30, 0, 0, time.Local)

	// 1. billing-dev: sysadmin, every database state and approval group.
	bill := fake.addConn(m.Profile{ID: "p-billing", Label: "billing-dev", Colour: "teal", Glyph: "bB", Host: "127.0.0.1", Port: 1433,
		TLSPolicy: m.TLSPinFirstUse, PinnedCert: "9f2c41d0a7b3e5f6c8d9e0f1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5", User: "sa", Principal: "sa"},
		api.Connected, now.Add(-40*time.Minute), "", &m.ServerInfo{ServerName: "a7f3c2d1e0b9", Version: "16.00.4165", Edition: "Developer Edition (64-bit)",
			Principal: "sa", IsSysadmin: true, PeerAddress: "127.0.0.1:1433", TLSState: "Encrypted. Certificate remembered on first use (loopback); it matches.",
			CertSHA256: "9f2c41d0a7b3e5f6c8d9e0f1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5", CanListAll: true})
	billing(fake, bill, readTime, approvedOn)

	// 2. live-main: restricted login on a live server.
	live := fake.addConn(m.Profile{ID: "p-live", Label: "live-main", Colour: "red", Glyph: "rL", Host: "db.example.com", Port: 1433,
		TLSName: "db.example.com", TLSPolicy: m.TLSVerify, User: "app_reader", Principal: "app_reader"},
		api.Connected, now.Add(-25*time.Minute), "", &m.ServerInfo{ServerName: "SQLPROD01", Version: "16.00.1000", Edition: "Standard Edition (64-bit)",
			Principal: "app_reader", PeerAddress: "203.0.113.20:1433", TLSState: "Encrypted. Chain and name db.example.com verified.",
			CertSHA256: "2b7e151628aed2a6abf7158809cf4f3c762e7160f38b4da56a784d9045190cfe"})
	reporting(fake, live, readTime.Add(-4*time.Minute), approvedOn)
	scratch := live.addDB("scratch", "Scratch", m.EnvUnset, m.CoverageUnproven, approvedOn)
	scratch.strength = "medium: name and creation date (GUID not visible to this login)"
	scratch.approved.GUID, scratch.observed.GUID = nil, nil
	tmp := scratch.add("dbo", "ImportBatch", m.ClassTable)
	tmp.read(scratch, readTime)
	scratch.loadedAt(readTime)

	// 3. old-dev: unreachable, with held names.
	old := fake.addConn(m.Profile{ID: "p-old", Label: "old-dev", Colour: "green", Glyph: "gM", Host: "127.0.0.1", Port: 1434, TLSPolicy: m.TLSPinFirstUse, User: "sa", Principal: "sa"},
		api.Unreachable, time.Date(now.Year(), now.Month(), now.Day(), 13, 40, 0, 0, time.Local), "Connection refused by 127.0.0.1:1434.", nil)
	old.onConnect = func(f *Fake, conn *fakeConnection, _ string) {
		conn.transport, conn.since, conn.message = api.Unreachable, f.now(), "Connection refused by 127.0.0.1:1434."
	}
	inv := old.addDB("inventory", "Inventory", m.EnvDev, m.CoverageFull, approvedOn)
	for _, name := range []string{"Items", "Bins", "Moves"} {
		inv.add("dbo", name, m.ClassTable).read(inv, readTime.Add(-3*time.Hour))
	}
	inv.loadedAt(readTime.Add(-3 * time.Hour))

	// 4. qa-box: the port answers but no engine does.
	qaConn := fake.addConn(m.Profile{ID: "p-qa", Label: "qa-box", Colour: "amber", Glyph: "qB", Host: "127.0.0.1", Port: 1440, TLSPolicy: m.TLSPinFirstUse, User: "sa"},
		api.EngineSilent, now.Add(-2*time.Minute), "The port answers but no database engine does (127.0.0.1:1440). The container may still be starting.", nil)
	qaConn.onConnect = func(f *Fake, c *fakeConnection, _ string) {
		c.transport, c.since, c.message = api.EngineSilent, f.now(), "The port answers but no database engine does (127.0.0.1:1440). The container may still be starting."
	}

	// 5. ci-sql: login refused, cause not guessed.
	ciConn := fake.addConn(m.Profile{ID: "p-ci", Label: "ci-sql", Colour: "blue", Glyph: "cS", Host: "10.20.0.15", Port: 1433, TLSName: "ci-sql.internal", TLSPolicy: m.TLSVerify, User: "ci_runner"},
		api.LoginRefused, now.Add(-6*time.Minute), "Login refused by the server. The server did not say why.", nil)
	ciConn.onConnect = func(f *Fake, c *fakeConnection, _ string) {
		c.transport, c.since, c.message = api.LoginRefused, f.now(), "Login refused by the server. The server did not say why."
	}

	// 6. edge-mac: still connecting; a new attempt ends unreachable.
	edge := fake.addConn(m.Profile{ID: "p-edge", Label: "edge-mac", Colour: "grey", Glyph: "eM", Host: "192.168.1.40", Port: 1433, TLSName: "edge.lan", TLSPolicy: m.TLSTrustAnyway, User: "sa"},
		api.Connecting, now.Add(-5*time.Second), "", nil)
	edge.onConnect = func(f *Fake, c *fakeConnection, _ string) {
		c.transport, c.since, c.message = api.Unreachable, f.now(), "No answer from 192.168.1.40:1433 within 15 s."
	}

	// 7. staging-copy: disconnected, no saved password; connecting finds two
	// new databases to approve. This is the keyboard walk-through (U2).
	stg := fake.addConn(m.Profile{ID: "p-staging", Label: "staging-copy", Colour: "purple", Glyph: "sC", Host: "127.0.0.1", Port: 1450, TLSPolicy: m.TLSPinFirstUse, User: "sa"},
		api.Disconnected, now.Add(-1*time.Hour), "", nil)
	stg.needsPassword = true
	stg.onConnect = connectStaging

	// 8. restarted-dev: a container that was started again. Its certificate is a
	// new one, so the connection waits for the user to accept it.
	restarted := fake.addConn(m.Profile{ID: "p-restarted", Label: "restarted-dev", Colour: "cyan", Glyph: "rD", Host: "127.0.0.1", Port: 1470,
		TLSPolicy: m.TLSPinFirstUse, PinnedCert: "4b1c77e09da2f3856c10be94d7a8f2135e60c9b84d7712fa03c65be8194ad20f", User: "sa", Principal: "sa"},
		api.CertificateRefused, now.Add(-3*time.Minute), "The server's certificate is not the one remembered. No login was sent.", nil)
	restarted.refusedCert = restartedCert
	restarted.onConnect = connectRestarted
	for _, name := range []string{"Tickets", "Metrics"} {
		restarted.addDB(strings.ToLower(name), name, m.EnvDev, m.CoverageFull, approvedOn).generate = smallTenant
	}

	// 9. eu-main: a remote server whose certificate does not verify. There is
	// nothing to accept: verifying is the rule for remote servers.
	euConn := fake.addConn(m.Profile{ID: "p-eu", Label: "eu-main", Colour: "pink", Glyph: "eU", Host: "eu.example.com", Port: 1433, TLSName: "eu.example.com", TLSPolicy: m.TLSVerify, User: "app_reader"},
		api.CertificateRefused, now.Add(-4*time.Minute), "The certificate is for old.example.com, not for eu.example.com. No login was sent.", nil)
	euConn.onConnect = func(f *Fake, c *fakeConnection, _ string) {
		c.transport, c.since, c.message = api.CertificateRefused, f.now(), "The certificate is for old.example.com, not for eu.example.com. No login was sent."
	}

	// 10. fleet: 300 databases, for long lists.
	fleet := fake.addConn(m.Profile{ID: "p-fleet", Label: "fleet-dev", Colour: "olive", Glyph: "fD", Host: "127.0.0.1", Port: 1460, TLSPolicy: m.TLSPinFirstUse, User: "sa", Principal: "sa"},
		api.Connected, now.Add(-15*time.Minute), "", &m.ServerInfo{ServerName: "fleet01", Version: "15.00.4415", Edition: "Developer Edition (64-bit)", Principal: "sa", IsSysadmin: true,
			PeerAddress: "127.0.0.1:1460", TLSState: "Encrypted. Certificate remembered on first use (loopback); it matches.", CanListAll: true})
	for i := 1; i <= 300; i++ {
		tenant := fleet.addDB(fmt.Sprintf("tenant%03d", i), fmt.Sprintf("Tenant_%03d", i), m.EnvDev, m.CoverageFull, approvedOn)
		tenant.generate = smallTenant
	}
}

// billing fills billing-dev: a sysadmin login that sees every database state
// and every approval group.
func billing(fake *Fake, conn *fakeConnection, readTime, approvedOn time.Time) {
	billingDatabase(conn, readTime, approvedOn)
	unavailableDatabases(conn, readTime, approvedOn)
	approvalGroups(conn, readTime, approvedOn)
	for _, dbName := range []string{"Audit", "Users"} {
		smallDB := conn.addDB(strings.ToLower(dbName), dbName, m.EnvDev, m.CoverageFull, approvedOn)
		smallDB.generate = smallTenant
	}

	warehouseDB := conn.addDB("warehouse", "Warehouse", m.EnvDev, m.CoverageFull, approvedOn)
	warehouseDB.generate = warehouse

	hostileDB(fake, conn, readTime, approvedOn)
}

// billingDatabase is approved, matching and online (design §6.2 row 6). Its
// objects show each unit state and mark: read, stale, failed, loading,
// dropped and inconsistent (§6.3), plus foreign keys within and outside it.
func billingDatabase(conn *fakeConnection, readTime, approvedOn time.Time) {
	billingDB := conn.addDB("billing", "Billing", m.EnvDev, m.CoverageFull, approvedOn)
	billingDB.notRead = []m.UnreadKind{{Kind: "user-defined types", Count: 2}, {Kind: "XML schema collections", Count: 1}}

	customers := billingDB.add("dbo", "Customers", m.ClassTable)
	customers.setDetail(columnsOf(customers,
		columnSpec{name: "Id", typ: "int", ident: true},
		columnSpec{name: "Name", typ: "nvarchar(200)", collation: "SQL_Latin1_General_CP1_CI_AS"},
		columnSpec{name: "Email", typ: "varchar(320)", null: true, collation: "SQL_Latin1_General_CP1_CI_AS"},
		columnSpec{name: "RegionId", typ: "int", null: true},
	), []m.Index{newIndex(customers, 1, "PK_Customers", "CLUSTERED", true, true, false, columnPart("Id")),
		newIndex(customers, 2, "UQ_Customers_Email", "NONCLUSTERED", true, false, true, columnPart("Email"))}, nil, nil)
	customers.read(billingDB, readTime)

	orders := billingDB.add("dbo", "Orders", m.ClassTable)
	open := newIndex(orders, 5, "IX_Orders_Open", "NONCLUSTERED", false, false, false, columnPart("CreatedAt"))
	open.Filter = m.Definition{State: m.DefPresent, Text: "([ClosedAt] IS NULL)"}
	orders.setDetail(columnsOf(orders,
		columnSpec{name: "Id", typ: "bigint", ident: true},
		columnSpec{name: "Number", typ: "nvarchar(20)", collation: "SQL_Latin1_General_CP1_CI_AS"},
		columnSpec{name: "CustomerId", typ: "int"},
		columnSpec{name: "CreatedAt", typ: "datetime2(3)", def: present("(sysutcdatetime())"), defName: "DF_Orders_CreatedAt"},
		columnSpec{name: "ClosedAt", typ: "datetime2(3)", null: true},
		columnSpec{name: "Total", typ: "decimal(12,2)", def: present("((0))"), defName: "DF_Orders_Total"},
		columnSpec{name: "TotalWithTax", typ: "decimal(14,2)", null: true, computed: present("([Total]*(1.2))")},
	), []m.Index{
		newIndex(orders, 1, "PK_Orders", "CLUSTERED", true, true, false, columnPart("Id")),
		newIndex(orders, 2, "UQ_Orders_Number", "NONCLUSTERED", true, false, true, columnPart("Number")),
		newIndex(orders, 3, "IX_Orders_Customer", "NONCLUSTERED", false, false, false, columnPart("CustomerId"), descendingColumn("CreatedAt"), includedColumn("Total")),
		open,
	}, []m.Check{newCheck(orders, "CK_Orders_Total", m.Definition{State: m.DefPresent, Text: "([Total]>=(0))"})},
		[]m.Trigger{newTrigger(orders, "trg_Orders_Audit", "AFTER", "INSERT", "UPDATE")})
	orders.read(billingDB, readTime)

	lines := billingDB.add("dbo", "OrderLines", m.ClassTable)
	lines.setDetail(columnsOf(lines,
		columnSpec{name: "OrderId", typ: "bigint"}, columnSpec{name: "LineNo", typ: "smallint"},
		columnSpec{name: "ProductId", typ: "int"}, columnSpec{name: "Quantity", typ: "int", def: present("((1))"), defName: "DF_OrderLines_Quantity"},
	), []m.Index{newIndex(lines, 1, "PK_OrderLines", "CLUSTERED", true, true, false, columnPart("OrderId"), columnPart("LineNo"))}, nil, nil)

	invoices := billingDB.add("dbo", "Invoices", m.ClassTable).read(billingDB, readTime.Add(-50*time.Minute))
	invoices.state = api.UnitStale
	invoices.outcome = "stale"
	invoices.mark = api.Mark{Kind: api.MarkStale, At: timeAt(readTime.Add(-50 * time.Minute)), Reasons: []string{"Catalog changing, 3 attempts failed. Showing the earlier read."}}

	payments := billingDB.add("dbo", "Payments", m.ClassTable)
	payments.state = api.UnitFailed
	payments.outcome = "failed"
	payments.err = "Deadline reached after 15 s. Nothing from this read is shown."
	payments.mark = api.Mark{Kind: api.MarkPartial, Reasons: []string{"The last read failed; no detail is held."}}

	products := billingDB.add("dbo", "Products", m.ClassTable)
	products.state = api.UnitLoading
	products.attempt = 2
	products.outcome = "loading"
	products.mark = api.Mark{Kind: api.MarkPartial, Reasons: []string{"Catalog changing, retrying (attempt 2 of 3)."}}

	ship := billingDB.add("dbo", "Shipments", m.ClassTable)
	ship.state = api.UnitDropped
	ship.err = "Dropped: absent from a read with full coverage."
	ship.mark = api.Mark{Kind: api.MarkStale, At: timeAt(readTime), Reasons: []string{"Dropped: absent from the last read, which had full coverage."}}

	disc := billingDB.add("dbo", "Discounts", m.ClassTable).read(billingDB, readTime)
	disc.outcome = "inconsistent"
	disc.mark = api.Mark{Kind: api.MarkInconsistent, At: timeAt(readTime), Reasons: []string{"Verify found a difference: the catalog lists 4 columns, INFORMATION_SCHEMA lists 5."}}

	billingDB.add("", "trg_NoDropTable", m.ClassDBTrigger)
	billingDB.add("dbo", "vOpenOrders", m.ClassView).def = m.Definition{State: m.DefPresent, Text: "CREATE VIEW [dbo].[vOpenOrders]\nAS\nSELECT o.Id, o.Number, o.CustomerId, o.CreatedAt\nFROM dbo.Orders AS o\nWHERE o.ClosedAt IS NULL;\n"}
	billingDB.add("dbo", "usp_CloseOrder", m.ClassProcedure)
	billingDB.add("dbo", "fn_OrderTotal", m.ClassFunction)
	billingDB.add("dbo", "syn_Cust", m.ClassSynonym)
	orderNumbers := billingDB.add("dbo", "Seq_OrderNumber", m.ClassSequence)
	orderNumbers.detail = sequenceDetail(orderNumbers)
	prices := billingDB.add("dbo", "Prices", m.ClassTable)
	prices.detail = temporalDetail(prices)
	salesOrders := billingDB.add("sales", "Orders", m.ClassTable)
	salesOrders.setDetail(columnsOf(salesOrders, columnSpec{name: "Id", typ: "int", ident: true}, columnSpec{name: "Channel", typ: "varchar(20)"}, columnSpec{name: "PlacedAt", typ: "datetime2(0)"}),
		[]m.Index{newIndex(salesOrders, 1, "PK_sales_Orders", "CLUSTERED", true, true, false, columnPart("Id"))}, nil, nil)
	refunds := billingDB.add("sales", "Refunds", m.ClassTable)
	refunds.setDetail(columnsOf(refunds, columnSpec{name: "Id", typ: "int", ident: true}, columnSpec{name: "OrderId", typ: "bigint"}, columnSpec{name: "Amount", typ: "decimal(12,2)"}),
		[]m.Index{newIndex(refunds, 1, "PK_Refunds", "CLUSTERED", true, true, false, columnPart("Id"))}, nil, nil)
	billingDB.add("audit", "ChangeLog", m.ClassTable)

	billingDB.addForeignKey("FK_Orders_Customers", resolvedEnd(orders, "CustomerId"), resolvedEnd(customers, "Id"))
	billingDB.addForeignKey("FK_OrderLines_Orders", resolvedEnd(lines, "OrderId"), resolvedEnd(orders, "Id"))
	billingDB.addForeignKey("FK_Refunds_Orders", resolvedEnd(refunds, "OrderId"), resolvedEnd(orders, "Id"))
	refundsKey := &billingDB.edges[len(billingDB.edges)-1]
	refundsKey.OnDelete, refundsKey.Disabled, refundsKey.Trusted = "CASCADE", true, false
	refundsKey.From.Reason = "Seen in the catalog of this read only."
	billingDB.addForeignKey("FK_Customers_Regions", resolvedEnd(customers, "RegionId"), m.EdgeEnd{State: m.EndOutsideScope, ObjectID: "", Schema: "ref", Name: "Regions", Columns: []string{"Id"}, Reason: "In database Reference, which is not loaded."})
	billingDB.loadedAt(readTime)
}

// unavailableDatabases hold earlier names but cannot be read now: Archive is
// not ready (design §6.2 row 4, retry only) and Stock is blocked by a lock
// (row 5, retry allowed).
func unavailableDatabases(conn *fakeConnection, readTime, approvedOn time.Time) {
	archive := conn.addDB("archive", "Archive", m.EnvDev, m.CoverageFull, approvedOn)
	archive.availability, archive.engineState = api.AvailNotReady, "RECOVERING"
	archive.namesErr = "Not ready: the engine reports Archive as RECOVERING (error 922)."
	archive.add("dbo", "OrdersArchive", m.ClassTable).read(archive, readTime.Add(-2*time.Hour))
	archive.loadedAt(readTime.Add(-2 * time.Hour))

	stock := conn.addDB("stock", "Stock", m.EnvStaging, m.CoverageFull, approvedOn)
	stock.availability, stock.engineState = api.AvailBlocked, "ONLINE"
	stock.namesErr = "Timed out waiting for a lock. Blocking session 57, as reported by the server."
	stock.add("dbo", "Levels", m.ClassTable).read(stock, readTime.Add(-30*time.Minute))
	stock.loadedAt(readTime.Add(-30 * time.Minute))
}

// approvalGroups adds one database for each approval group of design §3.3:
// new (row 2), changed and renamed (row 1, with history), cannot verify, and
// not listed.
func approvalGroups(conn *fakeConnection, readTime, approvedOn time.Time) {
	shop := conn.addDB("shop", "Shop", m.EnvUnset, m.CoverageFull, approvedOn)
	shop.identity, shop.group, shop.approved, shop.approvedAt = api.NotApproved, api.GroupNew, nil, nil
	shop.observed = evidenceOf("Shop", "77f0c1aa-1d2e-4f00-9a1b-00000000a001", "2026-12-16T13:55:41.007", "ONLINE", conn.serverName())
	shop.differences = []string{"First seen on this connection."}
	shop.token = "tok-shop-new"
	shop.generate = smallTenant

	for _, changed := range []struct{ id, name, oldGUID, newGUID string }{
		{"ledger", "Ledger", "6f1d2c3b-0000-4f00-9a1b-00000000b001", "51aa9e10-0000-4f00-9a1b-00000000b002"},
		{"payroll", "Payroll", "02bc4d5e-0000-4f00-9a1b-00000000c001", "9e10f2a3-0000-4f00-9a1b-00000000c002"},
	} {
		db := conn.addDB(changed.id, changed.name, m.EnvDev, m.CoverageFull, approvedOn)
		db.add("dbo", "Entries", m.ClassTable).read(db, readTime.Add(-26*time.Hour))
		db.add("dbo", "Accounts", m.ClassTable).read(db, readTime.Add(-26*time.Hour))
		db.loadedAt(readTime.Add(-26 * time.Hour))
		db.identity, db.group, db.history = api.Changed, api.GroupChanged, true
		db.approved = evidenceOf(changed.name, changed.oldGUID, "2026-12-01T09:14:03.120", "ONLINE", conn.serverName())
		db.observed = evidenceOf(changed.name, changed.newGUID, "2026-12-16T13:55:40.311", "ONLINE", conn.serverName())
		db.differences = []string{"GUID " + changed.oldGUID[:8] + "… → " + changed.newGUID[:8] + "…", "created 2026-12-01T09:14:03.120 → 2026-12-16T13:55:40.311"}
		db.token = "tok-" + changed.id + "-changed"
		db.generate = smallTenant
	}

	ren := conn.addDB("billing2025", "Billing_2025", m.EnvDev, m.CoverageFull, approvedOn)
	ren.identity, ren.group = api.Changed, api.GroupRenamed
	ren.approved = evidenceOf("BillingOld", "a1b2c3d4-0000-4f00-9a1b-00000000d001", "2025-01-10T08:00:00.000", "ONLINE", conn.serverName())
	ren.observed = evidenceOf("Billing_2025", "a1b2c3d4-0000-4f00-9a1b-00000000d001", "2026-12-15T17:20:00.000", "ONLINE", conn.serverName())
	ren.differences = []string{"name BillingOld → Billing_2025 (same GUID)", "created 2025-01-10T08:00:00.000 → 2026-12-15T17:20:00.000"}
	ren.token = "tok-billing2025-renamed"
	ren.generate = smallTenant

	rep := conn.addDB("reports", "Reports", m.EnvDev, m.CoverageFull, approvedOn)
	rep.add("dbo", "Daily", m.ClassTable).read(rep, readTime.Add(-5*time.Hour))
	rep.loadedAt(readTime.Add(-5 * time.Hour))
	rep.identity, rep.group, rep.history = api.CannotVerify, api.GroupCannotVerify, true
	rep.availability, rep.engineState = api.AvailUnknown, "OFFLINE"
	rep.approved = evidenceOf("Reports", "31c9aa00-0000-4f00-9a1b-00000000e001", "2026-11-02T07:00:00.000", "ONLINE", conn.serverName())
	rep.observed = evidenceOf("Reports", "", "2026-11-02T07:00:00.000", "OFFLINE", conn.serverName())
	rep.differences = []string{"GUID was 31c9aa00…, now not returned (NULL)", "state ONLINE → OFFLINE"}
	rep.strength = "medium: GUID not returned"
	rep.token = "tok-reports-cv"

	leg := conn.addDB("legacy", "Legacy", m.EnvDev, m.CoverageFull, approvedOn)
	leg.identity, leg.group = api.NotListed, api.GroupNotListed
	leg.observed = nil
	leg.differences = []string{"Approved 2026-11-20; not in the server's list now."}
	leg.availability, leg.engineState = api.AvailUnknown, ""
}

// reporting fills live-main's Reporting database, read by a restricted login:
// coverage is unproven (counts say "visible to this login"), one definition
// is hidden, one foreign key end is not accessible and one object is no
// longer listed, so several objects are partial (design §6.3).
func reporting(fake *Fake, conn *fakeConnection, readTime, approvedOn time.Time) {
	reportingDB := conn.addDB("reporting", "Reporting", m.EnvLive, m.CoverageUnproven, approvedOn)
	reportingDB.strength = "medium: name and creation date (GUID not visible to this login)"
	reportingDB.approved.GUID, reportingDB.observed.GUID = nil, nil
	reportingDB.notRead = []m.UnreadKind{{Kind: "user-defined types", Count: -1, Note: "could not be counted with this login"}}

	orders := reportingDB.add("dbo", "Orders", m.ClassTable)
	open := newIndex(orders, 5, "IX_Orders_Open", "NONCLUSTERED", false, false, false, columnPart("CreatedAt"))
	open.Filter = m.Definition{State: m.DefPresent, Text: "([ClosedAt] IS NULL)"}
	orders.setDetail(columnsOf(orders,
		columnSpec{name: "Id", typ: "bigint", ident: true},
		columnSpec{name: "Number", typ: "nvarchar(20)"},
		columnSpec{name: "CustomerId", typ: "int"},
		columnSpec{name: "CreatedAt", typ: "datetime2(3)", def: present("(sysutcdatetime())"), defName: "DF_Orders_CreatedAt"},
		columnSpec{name: "ClosedAt", typ: "datetime2(3)", null: true},
		columnSpec{name: "Total", typ: "decimal(12,2)", def: hidden(), defName: "DF_Orders_Total"},
		columnSpec{name: "RegionId", typ: "int", null: true},
	), []m.Index{
		newIndex(orders, 1, "PK_Orders", "CLUSTERED", true, true, false, columnPart("Id")),
		newIndex(orders, 2, "UQ_Orders_Number", "NONCLUSTERED", true, false, true, columnPart("Number")),
		newIndex(orders, 3, "IX_Orders_Customer", "NONCLUSTERED", false, false, false, columnPart("CustomerId"), descendingColumn("CreatedAt"), includedColumn("Total")),
		open,
	}, []m.Check{newCheck(orders, "CK_Orders_Total", m.Definition{State: m.DefPresent, Text: "([Total]>=(0))"})},
		[]m.Trigger{newTrigger(orders, "trg_Orders_Audit", "AFTER", "INSERT", "UPDATE")})

	customers := reportingDB.add("dbo", "Customers", m.ClassTable)
	lines := reportingDB.add("dbo", "OrderLines", m.ClassTable)
	refunds := reportingDB.add("sales", "Refunds", m.ClassTable)
	reportingDB.addForeignKey("FK_Orders_Customers", resolvedEnd(orders, "CustomerId"), resolvedEnd(customers, "Id"))
	reportingDB.addForeignKey("FK_Orders_Regions", resolvedEnd(orders, "RegionId"), m.EdgeEnd{State: m.EndNotAccessible, ObjectID: "1977058079", Columns: []string{""}})
	reportingDB.addForeignKey("FK_OrderLines_Orders", resolvedEnd(lines, "OrderId"), resolvedEnd(orders, "Id"))
	reportingDB.addForeignKey("FK_Refunds_Orders", resolvedEnd(refunds, "OrderId"), resolvedEnd(orders, "Id"))
	reportingDB.addForeignKey("FK_Audit_Unknown", resolvedEnd(lines, "ProductId"), m.EdgeEnd{State: m.EndUnknown, ObjectID: "2011154210", Columns: []string{"Id"}, Reason: "The server returned the key but not its target's schema."})
	orders.read(reportingDB, readTime)

	rev := reportingDB.add("dbo", "vRevenue", m.ClassView)
	rev.def = m.Definition{State: m.DefHidden}
	rev.setDetail(columnsOf(rev, columnSpec{name: "Day", typ: "date"}, columnSpec{name: "Revenue", typ: "decimal(18,2)", null: true}), nil, nil, nil)
	rev.read(reportingDB, readTime)

	gone := reportingDB.add("dbo", "OldSales", m.ClassTable)
	gone.state = api.UnitNoLongerListed
	gone.err = "No longer listed. It may have been dropped, or this login may have lost access; coverage is not proven, so it is not called dropped."
	gone.mark = api.Mark{Kind: api.MarkStale, At: timeAt(readTime.Add(-1 * time.Hour)), Reasons: []string{"No longer listed by the server for this login."}}

	for i := 1; i <= 90; i++ {
		reportingDB.add("rpt", fmt.Sprintf("Fact_%02d", i), m.ClassTable)
	}
	reportingDB.loadedAt(readTime)
}

// smallTenant generates a few tables the first time names are loaded.
func smallTenant(fake *Fake, db *fakeDatabase) {
	db.objects, db.edges, db.schemas = nil, nil, nil
	acc := db.add("dbo", "Accounts", m.ClassTable)
	con := db.add("dbo", "Contacts", m.ClassTable)
	acc.setDetail(columnsOf(acc, columnSpec{name: "Id", typ: "int", ident: true}, columnSpec{name: "Name", typ: "nvarchar(200)"}, columnSpec{name: "OpenedAt", typ: "date", null: true}),
		[]m.Index{newIndex(acc, 1, "PK_Accounts", "CLUSTERED", true, true, false, columnPart("Id"))}, nil, nil)
	con.setDetail(columnsOf(con, columnSpec{name: "Id", typ: "int", ident: true}, columnSpec{name: "AccountId", typ: "int"}, columnSpec{name: "Email", typ: "varchar(320)", null: true}),
		[]m.Index{newIndex(con, 1, "PK_Contacts", "CLUSTERED", true, true, false, columnPart("Id")), newIndex(con, 2, "IX_Contacts_Account", "NONCLUSTERED", false, false, false, columnPart("AccountId"))}, nil, nil)
	db.add("dbo", "Notes", m.ClassTable)
	db.add("dbo", "vActiveAccounts", m.ClassView)
	db.add("dbo", "usp_MergeContacts", m.ClassProcedure)
	db.addForeignKey("FK_Contacts_Accounts", resolvedEnd(con, "AccountId"), resolvedEnd(acc, "Id"))
	sortObjects(db)
}

// warehouse generates 5,000 tables and 40 views, for the virtualised lists of
// design §7.
func warehouse(fake *Fake, db *fakeDatabase) {
	db.objects, db.edges, db.schemas = nil, nil, nil
	schemas := []string{"dbo", "etl", "stage", "mart"}
	for i := 0; i < 5000; i++ {
		db.add(schemas[i%4], fmt.Sprintf("T%04d_%s", i, []string{"Fact", "Dim", "Load", "Snapshot", "Bridge"}[i%5]), m.ClassTable)
	}
	for i := 0; i < 40; i++ {
		db.add("mart", fmt.Sprintf("v%03d_Report", i), m.ClassView)
	}
	sortObjects(db)
}

// sequenceDetail is a sequence: it has no columns, so its settings are shown
// as properties in the engine's own words.
func sequenceDetail(sequence *fakeObject) *m.ObjectDetail {
	return &m.ObjectDetail{Object: sequence.obj, Properties: []m.Property{
		{Name: "type", Value: "bigint"},
		{Name: "start", Value: "1000"},
		{Name: "increment", Value: "1"},
		{Name: "minimum", Value: "1000"},
		{Name: "maximum", Value: "9223372036854775807"},
		{Name: "cycle", Value: "NO"},
		{Name: "cache", Value: "50"},
		{Name: "current value", Value: "18342"},
	}}
}

// temporalDetail is a system-versioned table. Its period columns and history
// table are features this version cannot show in the fields, so each one is
// named in NotShown (model.ObjectDetail: nothing is left out silently).
func temporalDetail(table *fakeObject) *m.ObjectDetail {
	detail := &m.ObjectDetail{Object: table.obj}
	detail.Columns = columnsOf(table,
		columnSpec{name: "Id", typ: "int", ident: true},
		columnSpec{name: "ProductId", typ: "int"},
		columnSpec{name: "Amount", typ: "decimal(12,2)"},
		columnSpec{name: "ValidFrom", typ: "datetime2(7)"},
		columnSpec{name: "ValidTo", typ: "datetime2(7)"},
	)
	detail.Indexes = []m.Index{newIndex(table, 1, "PK_Prices", "CLUSTERED", true, true, false, columnPart("Id"))}
	detail.NotShown = []string{
		"Column ValidFrom is GENERATED ALWAYS AS ROW START.",
		"Column ValidTo is GENERATED ALWAYS AS ROW END.",
		"The table has PERIOD FOR SYSTEM_TIME (ValidFrom, ValidTo).",
		"System versioning is on, with history table dbo.PricesHistory.",
	}
	return detail
}
