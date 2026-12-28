// Query tabs in the demo: the real query engine, on sessions without a server.

package fakecore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"troth/internal/api"
	"troth/internal/complete"
	m "troth/internal/model"
	"troth/internal/query"
	"troth/internal/query/madeup"
	"troth/internal/sqltext"
)

// queryHost tells the query engine what the demo knows of connections.
type queryHost struct{ fake *Fake }

var _ query.Host = queryHost{}

func (h queryHost) Now() time.Time { return h.fake.now() }

func (h queryHost) QueryChanged(id m.ProfileID, changed api.QueryID) {
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	h.fake.emit(api.Event{Profile: id, Query: changed})
}

func (h queryHost) SessionLost(query.Target) {} // the demo's server never goes away by itself

func (h queryHost) CheckPlace(query.Target, m.QueryPlace) error { return nil }

func (h queryHost) Target(id m.ProfileID, dbID m.DatabaseID) (query.Target, error) {
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	conn, err := h.fake.conn(id)
	if err != nil {
		return query.Target{}, err
	}
	db, err := conn.db(dbID)
	if err != nil {
		return query.Target{}, err
	}
	target := query.Target{
		Connection: conn.profile.Label, Ref: m.DatabaseRef{Profile: id, ID: dbID, Name: db.name}, ReadOnly: readOnly(conn, db),
		User: conn.profile.User, Principal: conn.profile.User,
		Session: uint64(conn.session), Generation: uint64(db.revision), Engine: conn.profile.Engine,
	}
	if _, read, _ := decide(conn, db); !read.Allow || db.availability == api.AvailNotReady {
		target.Unusable = read.Reason
	}
	for _, other := range conn.dbs {
		neighbour := query.Neighbour{ID: other.id, Name: other.name, ReadOnly: readOnly(conn, other)}
		if other.identity == api.Changed || other.identity == api.Unknown {
			_, read, _ := decide(conn, other)
			neighbour.Unusable = read.Reason
		}
		target.Neighbours = append(target.Neighbours, neighbour)
	}
	return target, nil
}

func (h queryHost) Held(id m.ProfileID) map[m.DatabaseID]query.Held {
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	held := map[m.DatabaseID]query.Held{}
	conn, err := h.fake.conn(id)
	if err != nil {
		return held
	}
	for _, db := range conn.dbs {
		show, _, _ := decide(conn, db)
		if !show.Allow || !db.loaded {
			continue
		}
		known := query.Held{Names: namesOf(db), OnlyVisible: db.coverage != m.CoverageFull}
		if db.names.State == api.UnitStale || show.Reason != "" {
			known.Old = fmt.Sprintf("The names in %s may have changed since they were read.", db.name)
		}
		held[db.id] = known
	}
	return held
}

// namesOf puts a database's names into the form that the core holds.
func namesOf(db *fakeDatabase) *m.NamesAndEdges {
	names := &m.NamesAndEdges{Schemas: db.schemas, Edges: db.edges, DefaultSchema: "dbo", Outlines: map[m.ObjectKey]m.Outline{}}
	for _, object := range db.objects {
		if object.state == api.UnitDropped {
			continue
		}
		names.Objects = append(names.Objects, object.obj)
		detail := object.detail
		if detail == nil {
			detail = genericDetail(db, object)
		}
		names.Outlines[object.obj.Key] = outlineOf(detail)
	}
	return names
}

func outlineOf(detail *m.ObjectDetail) m.Outline {
	outline := m.Outline{Parameters: detail.Parameters}
	for _, column := range detail.Columns {
		outline.Columns = append(outline.Columns, m.OutlineColumn{Name: column.Name, Type: column.Type, Nullable: column.Nullable,
			Identity: column.Identity != nil, Computed: column.Computed.State == m.DefPresent, HasDefault: column.Default.State == m.DefPresent})
	}
	for _, index := range detail.Indexes {
		key := m.OutlineKey{Name: index.Name, Primary: index.PrimaryKey, Unique: index.Unique}
		for _, part := range index.Parts {
			if part.Kind == m.PartColumn && !part.Included {
				key.Columns = append(key.Columns, part.Text)
			}
		}
		outline.Keys = append(outline.Keys, key)
	}
	return outline
}

// OpenSession opens a made-up session. What it answers is in answers.go.
func (h queryHost) OpenSession(ctx context.Context, target query.Target, _ m.QueryOptions) (m.QuerySession, m.QueryPlace, error) {
	h.fake.sleep(ctx, 1)
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	conn, err := h.fake.conn(target.Ref.Profile)
	if err != nil {
		return nil, m.QueryPlace{}, err
	}
	if uint64(conn.session) != target.Session {
		return nil, m.QueryPlace{}, errors.New("the connection has changed")
	}
	changes := newSessionChanges(conn)
	session := &madeup.Session{
		Stamp:      func(name string) (m.Stamp, bool) { return h.stamp(conn, name) },
		SearchPath: demoSearchPath,
		Reply: func(database string, statement sqltext.Statement, text string, receive m.QueryReceiver) *m.QueryMessage {
			if schema, table, column, ok := addedColumn(statement); ok {
				return h.addColumn(conn, database, schema, table, column, changes)
			}
			return reply(h.catalog(conn, database), statement, receive, changes)
		},
		Before: func(ctx context.Context, text string) error {
			h.fake.sleep(ctx, 1)
			changes.heard(text)
			return nil
		},
	}
	if conn.profile.User == "sa" {
		session.May = []string{"change everything: the login is sysadmin"}
	}
	database := target.Ref.Name
	place := m.QueryPlace{SearchPath: demoSearchPath()}
	if db, err := conn.db(target.Ref.ID); err == nil {
		place.Stamp = m.Stamp{Evidence: *db.known, Principal: conn.profile.User}
	}
	return session.Open(database), place, nil
}

// demoSearchPath is where a demo session looks up a table written without
// its schema: in dbo, the schema of the demo's tables on every engine. Only
// the PostgreSQL dialect asks for it.
func demoSearchPath() []string { return []string{"pg_catalog", "dbo", "public"} }

func (h queryHost) stamp(conn *fakeConnection, name string) (m.Stamp, bool) {
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	for _, db := range conn.dbs {
		if db.name == name && db.known != nil {
			return m.Stamp{Evidence: *db.known, Principal: conn.profile.User}, true
		}
	}
	return m.Stamp{}, false
}

// catalog is what the made-up server itself has, whether the window has read it
// or not.
func (h queryHost) catalog(conn *fakeConnection, own string) complete.Catalog {
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	var catalog complete.Catalog
	for _, db := range conn.dbs {
		catalog.Databases = append(catalog.Databases, complete.Database{Name: db.name, Own: db.name == own, Names: namesOf(db)})
	}
	return catalog
}

func (f *Fake) SavedQueries(ctx context.Context) (m.SavedQueries, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.saved, nil
}

func (f *Fake) SaveQueries(ctx context.Context, saved m.SavedQueries) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saved = saved
	return nil
}
