package fake

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"

	m "troth/internal/model"
)

// Adapter routes host:port to a Server. Routes can be swapped to model a
// container replaced behind the same address.
type Adapter struct {
	mu     sync.Mutex
	routes map[string]*Server
}

func NewAdapter() *Adapter { return &Adapter{routes: map[string]*Server{}} }

// Route puts s behind host:port; nil removes the route (nothing listens).
func (a *Adapter) Route(host string, port int, server *Server) {
	a.mu.Lock()
	defer a.mu.Unlock()
	point := fmt.Sprintf("%s:%d", host, port)
	if server == nil {
		delete(a.routes, point)
		return
	}
	a.routes[point] = server
}

func (a *Adapter) Open(ctx context.Context, profile m.Profile, password string) (m.Conn, error) {
	a.mu.Lock()
	server := a.routes[fmt.Sprintf("%s:%d", profile.Host, profile.Port)]
	a.mu.Unlock()
	if server == nil {
		return nil, &m.Error{Kind: m.ErrUnreachable, Message: fmt.Sprintf("connection refused %s:%d", profile.Host, profile.Port)}
	}
	if err := server.waitAt(ctx, "open:before", "", nil); err != nil {
		return nil, err
	}
	return server.open(profile, password)
}

type conn struct {
	s       *Server
	session int
	dead    chan struct{}
	once    sync.Once
}

func (c *conn) kill() {
	c.once.Do(func() { close(c.dead) })
	c.s.lock()
	delete(c.s.conns, c)
	c.s.unlock()
}

func (s *Server) open(profile m.Profile, password string) (m.Conn, error) {
	s.lock()
	defer s.unlock()
	s.calls = append(s.calls, "open")
	if s.openErr != nil {
		var modelErr *m.Error
		if errors.As(s.openErr, &modelErr) {
			copied := *modelErr
			return nil, &copied
		}
		return nil, s.openErr
	}
	// Like the real adapter: a remembered certificate belongs to one policy only,
	// and another certificate is refused before the login is looked at.
	if profile.TLSPolicy != m.TLSPinFirstUse && profile.PinnedCert != "" {
		return nil, &m.Error{Kind: m.ErrTLS, Message: "a pinned certificate is set but the policy is not pin-first-use"}
	}
	if profile.TLSPolicy == m.TLSPinFirstUse && profile.PinnedCert != "" && profile.PinnedCert != s.cert {
		return nil, &m.Error{Kind: m.ErrTLS, Message: "the server presented another certificate than the remembered one", PresentedCert: s.cert}
	}
	if password != s.password {
		return nil, &m.Error{Kind: m.ErrLoginRefused, Code: 18456, Message: "Login failed for user '" + profile.User + "'."}
	}
	s.nextSession++
	c := &conn{s: s, session: s.nextSession, dead: make(chan struct{})}
	s.conns[c] = true
	return c, nil
}

var errLost = &m.Error{Kind: m.ErrInterrupted, Message: "the connection was closed"}

func ctxErr(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &m.Error{Kind: m.ErrDeadline, Message: "deadline", Err: ctx.Err()}
	}
	return ctx.Err()
}

func (c *conn) Close() error { c.kill(); return nil }

// begin logs the call and applies a queued failure.
func (c *conn) begin(ctx context.Context, op, databaseName string) error {
	select {
	case <-c.dead:
		return errLost
	default:
	}
	if ctx.Err() != nil {
		return ctxErr(ctx)
	}
	c.s.lock()
	defer c.s.unlock()
	c.s.calls = append(c.s.calls, strings.TrimSpace(op+" "+databaseName))
	for _, point := range []string{op + "@" + databaseName, op} {
		if failures := c.s.failNext[point]; len(failures) > 0 {
			c.s.failNext[point] = failures[1:]
			failure := *failures[0]
			return &failure
		}
	}
	return nil
}

// point runs hooks, honours a pause, and checks the connection is alive.
func (c *conn) point(ctx context.Context, name, databaseName string) error {
	if err := c.s.waitAt(ctx, name, databaseName, c.dead); err != nil {
		return err
	}
	select {
	case <-c.dead:
		return errLost
	default:
	}
	if ctx.Err() != nil {
		return ctxErr(ctx)
	}
	return nil
}

// read runs header, content, content again, trailer, with the points between.
// Like the real adapter, it returns the evidence also when the content fails.
func (c *conn) read(ctx context.Context, op string, ref m.DatabaseRef, content func(database *DB) (any, error)) (any, m.ReadEvidence, error) {
	if err := c.begin(ctx, op, ref.Name); err != nil {
		return nil, m.ReadEvidence{}, err
	}
	database, err := c.dbFor(ref)
	if err != nil {
		return nil, m.ReadEvidence{}, err
	}
	evidence := m.ReadEvidence{StatementID: "fake." + op, StatementSQL: "-- fake " + op + " batch", StartedAt: c.s.clock.Now()}
	evidence.Header = c.stamp(database)
	if err := c.point(ctx, op+":after-header", ref.Name); err != nil {
		return nil, m.ReadEvidence{}, err
	}
	firstPass, err := content(database)
	if err != nil {
		evidence.Trailer = c.stamp(database)
		return nil, evidence, err
	}
	if err := c.point(ctx, op+":between-passes", ref.Name); err != nil {
		return nil, m.ReadEvidence{}, err
	}
	secondPass, err2 := content(database)
	if err := c.point(ctx, op+":before-trailer", ref.Name); err != nil {
		return nil, m.ReadEvidence{}, err
	}
	evidence.Trailer = c.stamp(database)
	evidence.PassesMatched = err2 == nil && reflect.DeepEqual(firstPass, secondPass)
	if !evidence.PassesMatched {
		evidence.Mismatch = op
	}
	evidence.FinishedAt = c.s.clock.Now()
	return firstPass, evidence, nil
}

func (c *conn) Server(ctx context.Context) (m.ServerInfo, []m.DatabaseEvidence, error) {
	if err := c.begin(ctx, "server", ""); err != nil {
		return m.ServerInfo{}, nil, err
	}
	if err := c.point(ctx, "server:before", ""); err != nil {
		return m.ServerInfo{}, nil, err
	}
	c.s.lock()
	defer c.s.unlock()
	info := m.ServerInfo{ServerName: c.s.name, Version: "16.00.1000", Edition: "Developer Edition", Principal: c.s.principal, IsSysadmin: c.s.sysadmin,
		PeerAddress: "127.0.0.1:1433", TLSState: "encrypted", CertSHA256: c.s.cert, CanListAll: true}
	var listed []m.DatabaseEvidence
	for _, database := range c.s.dbs {
		if database.listed {
			listed = append(listed, c.s.evidenceOf(database))
		}
	}
	return info, listed, nil
}

func (c *conn) dbFor(ref m.DatabaseRef) (*DB, error) {
	c.s.lock()
	defer c.s.unlock()
	database := c.s.dbByName(ref.Name)
	if database == nil {
		return nil, &m.Error{Kind: m.ErrNotFound, Code: 4060, Message: fmt.Sprintf("Cannot open database \"%s\" requested by the login.", ref.Name)}
	}
	if database.state != "ONLINE" {
		return nil, &m.Error{Kind: m.ErrNotReady, Code: 927, Message: fmt.Sprintf("Database '%s' cannot be opened. It is %s.", database.name, database.state)}
	}
	return database, nil
}

func (c *conn) Probe(ctx context.Context, ref m.DatabaseRef) (m.Stamp, error) {
	if err := c.begin(ctx, "probe", ref.Name); err != nil {
		return m.Stamp{}, err
	}
	if err := c.point(ctx, "probe:before", ref.Name); err != nil {
		return m.Stamp{}, err
	}
	database, err := c.dbFor(ref)
	if err != nil {
		return m.Stamp{}, err
	}
	return c.stamp(database), nil
}

func (c *conn) stamp(database *DB) m.Stamp {
	c.s.lock()
	defer c.s.unlock()
	return m.Stamp{Evidence: c.s.evidenceOf(database), Principal: c.s.principal, SessionID: c.session, Coverage: c.s.coverageOf(database)}
}

func (s *Server) evidenceOf(database *DB) m.DatabaseEvidence {
	evidence := m.DatabaseEvidence{Name: database.name, CreateDate: database.created, State: database.state, ServerName: s.name}
	if database.guid != "" && database.guidVisible && database.state == "ONLINE" {
		g := database.guid
		evidence.GUID = &g
	}
	return evidence
}

func (s *Server) coverageOf(database *DB) m.Coverage {
	if s.sysadmin {
		return m.CoverageFull
	}
	return database.coverage
}

func (c *conn) Names(ctx context.Context, ref m.DatabaseRef) (m.NamesAndEdges, m.ReadEvidence, error) {
	content, evidence, err := c.read(ctx, "names", ref, func(database *DB) (any, error) {
		c.s.lock()
		defer c.s.unlock()
		return c.s.namesOf(database, ref), nil
	})
	if err != nil {
		return m.NamesAndEdges{}, m.ReadEvidence{}, err
	}
	return content.(m.NamesAndEdges), evidence, nil
}

func (s *Server) objKey(ref m.DatabaseRef, object *fakeObject) m.ObjectKey {
	return m.ObjectKey{DB: ref.ID, Class: object.class, ID: strconv.Itoa(object.id), Created: object.created}
}

func (s *Server) namesOf(database *DB, ref m.DatabaseRef) m.NamesAndEdges {
	names := m.NamesAndEdges{Outlines: map[m.ObjectKey]m.Outline{}}
	sids := make([]int, 0, len(database.schemas))
	for id := range database.schemas {
		sids = append(sids, id)
	}
	sort.Ints(sids)
	for _, id := range sids {
		names.Schemas = append(names.Schemas, m.Schema{Key: m.ObjectKey{DB: ref.ID, Class: m.ClassSchema, ID: strconv.Itoa(id)}, Name: database.schemas[id]})
	}
	ids := make([]int, 0, len(database.objs))
	for id, object := range database.objs {
		if !object.hidden {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	for _, id := range ids {
		object := database.objs[id]
		key := s.objKey(ref, object)
		names.Objects = append(names.Objects, m.Object{Key: key, Schema: database.schemas[object.schemaID], Name: object.name, ModifiedHint: object.modified})
		if outline := outlineOf(object); len(outline.Columns) > 0 {
			names.Outlines[key] = outline
		}
	}
	fids := make([]int, 0, len(database.fks))
	for id := range database.fks {
		fids = append(fids, id)
	}
	sort.Ints(fids)
	for _, id := range fids {
		constraint := database.fks[id]
		from := database.objs[constraint.from]
		if from == nil || from.hidden {
			continue
		}
		edge := m.Edge{Key: m.ObjectKey{DB: ref.ID, Class: m.ClassConstraint, ID: strconv.Itoa(constraint.id), Parent: strconv.Itoa(constraint.from)}, Name: constraint.name,
			From:     m.EdgeEnd{State: m.EndResolved, ObjectID: strconv.Itoa(constraint.from), Key: s.objKey(ref, from), Schema: database.schemas[from.schemaID], Name: from.name, Columns: append([]string{}, constraint.fromCols...)},
			OnDelete: "NO_ACTION", OnUpdate: "NO_ACTION", Trusted: true}
		target := database.objs[constraint.to]
		if target != nil && !target.hidden {
			edge.To = m.EdgeEnd{State: m.EndResolved, ObjectID: strconv.Itoa(constraint.to), Key: s.objKey(ref, target), Schema: database.schemas[target.schemaID], Name: target.name, Columns: append([]string{}, constraint.toCols...)}
		} else {
			blank := make([]string, len(constraint.toCols))
			edge.To = m.EdgeEnd{State: m.EndNotAccessible, ObjectID: strconv.Itoa(constraint.to), Columns: blank}
		}
		names.Edges = append(names.Edges, edge)
	}
	names.NotRead = append([]m.UnreadKind(nil), database.notRead...)
	names.DefaultSchema = "dbo"
	return names
}

func outlineOf(object *fakeObject) m.Outline {
	var outline m.Outline
	if object.zeroCols {
		return outline
	}
	for _, column := range object.cols {
		outline.Columns = append(outline.Columns, m.OutlineColumn{Name: column.Name, Type: column.Type, Nullable: column.Nullable})
	}
	return outline
}

func (c *conn) Detail(ctx context.Context, ref m.DatabaseRef, key m.ObjectKey) (m.ObjectDetail, m.ReadEvidence, error) {
	content, evidence, err := c.read(ctx, "detail", ref, func(database *DB) (any, error) {
		return c.s.detailOf(database, ref, key)
	})
	if err != nil {
		return m.ObjectDetail{}, evidence, err
	}
	return content.(m.ObjectDetail), evidence, nil
}

// Details is the operation "details"; its pause points are separate from
// those of a single detail.
func (c *conn) Details(ctx context.Context, ref m.DatabaseRef, keys []m.ObjectKey) ([]m.DetailResult, m.ReadEvidence, error) {
	objects, evidence, err := readMany(ctx, c, "details", ref, keys, c.s.detailOf)
	if err != nil {
		return nil, evidence, err
	}
	results := make([]m.DetailResult, len(objects))
	for i, object := range objects {
		results[i] = m.DetailResult{Detail: object.content, Evidence: object.evidence, Err: object.err}
	}
	return results, evidence, nil
}

func (s *Server) detailOf(database *DB, ref m.DatabaseRef, key m.ObjectKey) (m.ObjectDetail, error) {
	s.lock()
	defer s.unlock()
	object, err := s.objFor(database, key)
	if err != nil {
		return m.ObjectDetail{}, err
	}
	detail := m.ObjectDetail{Object: m.Object{Key: s.objKey(ref, object), Schema: database.schemas[object.schemaID], Name: object.name, ModifiedHint: object.modified}}
	if !object.zeroCols {
		for i, column := range object.cols {
			definition := column.Default
			if definition.State == "" {
				definition = m.Definition{State: m.DefAbsent}
			}
			detail.Columns = append(detail.Columns, m.Column{Key: m.ObjectKey{DB: ref.ID, Class: m.ClassColumn, ID: strconv.Itoa(i + 1), Parent: strconv.Itoa(object.id)},
				Ordinal: i + 1, Name: column.Name, Type: column.Type, Nullable: column.Nullable, Default: definition, Computed: m.Definition{State: m.DefAbsent}})
		}
	}
	for _, check := range object.checks {
		check.Key.DB = ref.ID
		detail.Checks = append(detail.Checks, check)
	}
	for _, index := range object.indexes {
		detail.Indexes = append(detail.Indexes, indexDetail(ref, object, index))
	}
	for _, trigger := range object.triggers {
		trigger.Key.DB = ref.ID
		trigger.Events = append([]string{}, trigger.Events...)
		detail.Triggers = append(detail.Triggers, trigger)
	}
	detail.Properties = append([]m.Property(nil), object.properties...)
	detail.NotShown = append([]string(nil), object.notShown...)
	for _, key := range database.fks {
		if key.from == object.id {
			detail.ForeignKeys = append(detail.ForeignKeys, m.ForeignKeyID{ID: strconv.Itoa(key.id), Name: key.name})
		}
	}
	// A map has no order, and the two passes of a read are compared.
	sort.Slice(detail.ForeignKeys, func(i, j int) bool { return detail.ForeignKeys[i].ID < detail.ForeignKeys[j].ID })
	return detail, nil
}

func (s *Server) objFor(database *DB, key m.ObjectKey) (*fakeObject, error) {
	id, _ := strconv.Atoi(key.ID)
	object := database.objs[id]
	if object == nil || object.hidden || object.created != key.Created {
		return nil, &m.Error{Kind: m.ErrNotFound, Message: "the object does not exist or is not visible to this login"}
	}
	return object, nil
}

func indexDetail(ref m.DatabaseRef, object *fakeObject, index tableIndex) m.Index {
	out := m.Index{Key: m.ObjectKey{DB: ref.ID, Class: m.ClassIndex, ID: strconv.Itoa(index.id), Parent: strconv.Itoa(object.id)},
		Name: index.name, Type: index.typ, Unique: index.unique || index.primaryKey, PrimaryKey: index.primaryKey, UniqueConstraint: false,
		Parts: []m.IndexPart{}, Filter: m.Definition{State: m.DefAbsent}}
	for _, point := range index.keys {
		out.Parts = append(out.Parts, m.IndexPart{Kind: m.PartColumn, Text: point})
	}
	for _, point := range index.included {
		out.Parts = append(out.Parts, m.IndexPart{Kind: m.PartColumn, Text: point, Included: true})
	}
	return out
}

func (c *conn) Source(ctx context.Context, ref m.DatabaseRef, key m.ObjectKey) (m.SourceText, m.ReadEvidence, error) {
	content, evidence, err := c.read(ctx, "source", ref, func(database *DB) (any, error) {
		return c.s.sourceOf(database, ref, key)
	})
	if err != nil {
		return m.SourceText{}, evidence, err
	}
	return content.(m.SourceText), evidence, nil
}

// Sources is the operation "sources".
func (c *conn) Sources(ctx context.Context, ref m.DatabaseRef, keys []m.ObjectKey) ([]m.SourceResult, m.ReadEvidence, error) {
	objects, evidence, err := readMany(ctx, c, "sources", ref, keys, c.s.sourceOf)
	if err != nil {
		return nil, evidence, err
	}
	results := make([]m.SourceResult, len(objects))
	for i, object := range objects {
		results[i] = m.SourceResult{Source: object.content, Evidence: object.evidence, Err: object.err}
	}
	return results, evidence, nil
}

func (s *Server) sourceOf(database *DB, ref m.DatabaseRef, key m.ObjectKey) (m.SourceText, error) {
	s.lock()
	defer s.unlock()
	object, err := s.objFor(database, key)
	if err != nil {
		return m.SourceText{}, err
	}
	return m.SourceText{Object: m.Object{Key: s.objKey(ref, object), Schema: database.schemas[object.schemaID], Name: object.name, ModifiedHint: object.modified}, Definition: object.def}, nil
}

func (s *Server) anyLocked(keys []m.ObjectKey) bool {
	s.lock()
	defer s.unlock()
	for _, key := range keys {
		id, _ := strconv.Atoi(key.ID)
		if object, _ := s.findObj(id); object != nil && object.locked {
			return true
		}
	}
	return false
}

// objectRead is what one read of several objects returned for one of them.
type objectRead[T any] struct {
	content  T
	evidence m.ReadEvidence
	err      error
}

// readMany reads several objects in one call. Like the real adapter it compares
// the two passes object by object, and an object that is not found is an error
// of that object alone.
func readMany[T any](ctx context.Context, c *conn, op string, ref m.DatabaseRef, keys []m.ObjectKey, one func(*DB, m.DatabaseRef, m.ObjectKey) (T, error)) ([]objectRead[T], m.ReadEvidence, error) {
	if len(keys) == 0 || len(keys) > m.MaxObjectsPerRead {
		return nil, m.ReadEvidence{}, &m.Error{Kind: m.ErrOther, Message: fmt.Sprintf("%d objects in one read", len(keys))}
	}
	if c.s.anyLocked(keys) {
		if err := c.begin(ctx, op, ref.Name); err != nil {
			return nil, m.ReadEvidence{}, err
		}
		return nil, m.ReadEvidence{}, &m.Error{Kind: m.ErrLockTimeout, Code: 1222, Message: "Lock request time out period exceeded."}
	}
	var passes [][]objectRead[T]
	_, evidence, err := c.read(ctx, op, ref, func(database *DB) (any, error) {
		pass := make([]objectRead[T], len(keys))
		for i, key := range keys {
			pass[i].content, pass[i].err = one(database, ref, key)
		}
		passes = append(passes, pass)
		return pass, nil
	})
	if err != nil {
		return nil, evidence, err
	}
	objects := passes[0]
	for i := range objects {
		matched := reflect.DeepEqual(passes[0][i], passes[1][i])
		objects[i].evidence = evidence
		objects[i].evidence.PassesMatched = matched
		objects[i].evidence.Mismatch = ""
		if !matched {
			objects[i].evidence.Mismatch = op
		}
	}
	return objects, evidence, nil
}

func (c *conn) Resolve(ctx context.Context, ref m.DatabaseRef, name m.QualifiedName) (m.ObjectKey, m.Resolution, error) {
	if err := c.begin(ctx, "resolve", ref.Name); err != nil {
		return m.ObjectKey{}, "", err
	}
	database, err := c.dbFor(ref)
	if err != nil {
		return m.ObjectKey{}, "", err
	}
	c.s.lock()
	defer c.s.unlock()
	same := strings.EqualFold
	if database.caseSensitive {
		same = func(a, b string) bool { return a == b }
	}
	ids := make([]int, 0, len(database.objs))
	for id := range database.objs {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		object := database.objs[id]
		if !object.hidden && same(database.schemas[object.schemaID], name.Schema) && same(object.name, name.Name) {
			return c.s.objKey(ref, object), m.ResolvedFound, nil
		}
	}
	return m.ObjectKey{}, m.ResolvedNotVisible, nil
}

func (c *conn) SecondSource(ctx context.Context, ref m.DatabaseRef) ([]m.NamedColumn, m.ReadEvidence, error) {
	content, evidence, err := c.read(ctx, "second", ref, func(database *DB) (any, error) {
		c.s.lock()
		defer c.s.unlock()
		var out []m.NamedColumn
		ids := make([]int, 0, len(database.objs))
		for id := range database.objs {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		for _, id := range ids {
			object := database.objs[id]
			if object.hidden || (object.class != m.ClassTable && object.class != m.ClassView) {
				continue
			}
			kind := "BASE TABLE"
			if object.class == m.ClassView {
				kind = "VIEW"
			}
			for i, column := range object.cols {
				out = append(out, m.NamedColumn{Schema: database.schemas[object.schemaID], Object: object.name, Column: column.Name, Type: column.Type, Ordinal: i + 1, ObjectType: kind})
			}
		}
		if c.s.plant != nil {
			out = c.s.plant(out)
		}
		return out, nil
	})
	if err != nil {
		return nil, m.ReadEvidence{}, err
	}
	return content.([]m.NamedColumn), evidence, nil
}
