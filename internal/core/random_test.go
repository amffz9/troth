package core

import (
	"fmt"
	"math/rand"
	"sort"
	"strconv"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// TestRandomInterleavings interleaves refreshes, opens, moves (between schemas
// and, impossibly for SQL Server, between databases), drops, database swaps,
// reconnects, approval changes, cuts and injected failures, some of them while
// a read is paused at a named point. After every step it asserts that no
// object is shown under a database or schema the fake did not have it in at
// some moment covered by the read that is shown.
func TestRandomInterleavings(t *testing.T) {
	seeds := 24
	steps := 120
	if testing.Short() {
		seeds, steps = 4, 60
	}
	for seed := 1; seed <= seeds; seed++ {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) { runRandom(t, int64(seed), steps) })
	}
}

type world struct {
	*harness
	rng  *rand.Rand
	srv  *fake.Server
	dbs  []*fake.DB
	pid  m.ProfileID
	objs []int
	log  []string
}

func runRandom(t *testing.T, seed int64, steps int) {
	e := newHarness(t)
	e.introspects = seed%2 == 0
	e.core.introspects = e.introspects
	w := &world{harness: e, rng: rand.New(rand.NewSource(seed)), srv: e.server("srv")}
	for i, n := range []string{"Alpha", "Beta"} {
		database := w.srv.AddDB(n, fmt.Sprintf("guid-%d", i), "c1")
		database.AddSchema("sales")
		w.dbs = append(w.dbs, database)
		for j := 0; j < 4; j++ {
			w.objs = append(w.objs, database.AddTable("dbo", fmt.Sprintf("T%d", j), fake.Col{Name: "a", Type: "int"}))
		}
		w.objs = append(w.objs, database.AddObject(m.ClassView, "dbo", "V", fake.Col{Name: "a", Type: "int"}))
	}
	w.pid = e.profile("p", w.srv)
	e.connect(w.pid)
	e.approve(w.pid, m.EnvDev)
	defer func() {
		if t.Failed() {
			t.Logf("seed %d steps:\n%s", seed, joinLines(w.log))
		}
	}()
	for i := 0; i < steps; i++ {
		w.step(t)
		waitIdle(t, w.core)
		w.check(t)
		if t.Failed() {
			return
		}
	}
}

func joinLines(s []string) string {
	out := ""
	for _, label := range s {
		out += "  " + label + "\n"
	}
	return out
}

func (w *world) note(f string, a ...any) { w.log = append(w.log, fmt.Sprintf(f, a...)) }

func (w *world) approvedDBs() []m.DatabaseID {
	var out []m.DatabaseID
	for _, databaseView := range w.connectionView(w.pid).Databases {
		out = append(out, databaseView.ID)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (w *world) pickDB() m.DatabaseID {
	ids := w.approvedDBs()
	if len(ids) == 0 {
		return ""
	}
	return ids[w.rng.Intn(len(ids))]
}

func (w *world) pickKey(databaseID m.DatabaseID) (m.ObjectKey, bool) {
	view, err := w.core.Names(w.ctx, w.pid, databaseID)
	if err != nil {
		return m.ObjectKey{}, false
	}
	var keys []m.ObjectKey
	for _, row := range view.Objects {
		if row.State != api.UnitDropped && row.State != api.UnitNoLongerListed {
			keys = append(keys, row.Object.Key)
		}
	}
	if len(keys) == 0 {
		return m.ObjectKey{}, false
	}
	return keys[w.rng.Intn(len(keys))], true
}

// mutate changes the fake server.
func (w *world) mutate() {
	id := w.objs[w.rng.Intn(len(w.objs))]
	switch w.rng.Intn(8) {
	case 0, 1:
		text := []string{"dbo", "sales"}[w.rng.Intn(2)]
		w.note("move %d to %s", id, text)
		w.srv.Move(id, text)
	case 2:
		n := fmt.Sprintf("R%d", w.rng.Intn(6))
		w.note("rename %d to %s", id, n)
		w.srv.Rename(id, n)
	case 3:
		database := w.dbs[w.rng.Intn(len(w.dbs))]
		w.note("move %d to database %s", id, database.Name())
		w.srv.MoveToDB(id, database, "dbo")
	case 4:
		w.note("drop %d and create a new table", id)
		w.srv.Drop(id)
		database := w.dbs[w.rng.Intn(len(w.dbs))]
		w.objs = append(w.objs, database.AddTable("dbo", fmt.Sprintf("N%d", len(w.objs)), fake.Col{Name: "a", Type: "int"}))
	case 5:
		w.note("swap database names")
		w.srv.SwapNames(w.dbs[0], w.dbs[1])
	case 6:
		w.note("hide %d toggle", id)
		w.srv.Hide(id, w.rng.Intn(2) == 0)
	default:
		w.note("set columns of %d", id)
		w.srv.SetColumns(id, fake.Col{Name: fmt.Sprintf("c%d", w.rng.Intn(3)), Type: "int"})
	}
}

// interfere does something to the core or the server while a read may be paused.
func (w *world) interfere() {
	switch w.rng.Intn(7) {
	case 0, 1, 2:
		w.mutate()
	case 3:
		w.note("reconnect")
		w.core.Connect(w.ctx, w.pid, "")
	case 4:
		databaseID := w.pickDB()
		if databaseID == "" {
			return
		}
		env := []m.Environment{m.EnvDev, m.EnvStaging}[w.rng.Intn(2)]
		w.note("set environment %s", env)
		w.core.SetEnvironment(w.ctx, w.pid, databaseID, env)
	case 5:
		w.note("cut")
		w.srv.Cut()
	default:
		w.note("refresh server")
		w.core.RefreshServer(w.ctx, w.pid)
	}
}

var randPoints = []string{"after-header", "between-passes", "before-trailer"}

func (w *world) step(t *testing.T) {
	switch w.rng.Intn(13) {
	case 0, 1:
		databaseID := w.pickDB()
		if databaseID == "" {
			return
		}
		w.note("load names")
		w.core.LoadNames(w.ctx, w.pid, databaseID)
	case 2, 3:
		databaseID := w.pickDB()
		if databaseID == "" {
			return
		}
		point := "names:" + randPoints[w.rng.Intn(3)]
		paused := w.srv.Pause(point)
		w.note("load names paused at %s", point)
		loading := inBackground(func() api.NamesView { view, _ := w.core.LoadNames(w.ctx, w.pid, databaseID); return view })
		w.whilePaused(t, paused, loading)
	case 4, 5:
		databaseID := w.pickDB()
		key, ok := w.pickKey(databaseID)
		if !ok {
			return
		}
		point := "detail:" + randPoints[w.rng.Intn(3)]
		paused := w.srv.Pause(point)
		w.note("open %s paused at %s", key.ID, point)
		opening := inBackground(func() api.ObjectView { view, _ := w.core.OpenObject(w.ctx, w.pid, key); return view })
		w.whilePaused(t, paused, opening)
	case 6:
		databaseID := w.pickDB()
		if key, ok := w.pickKey(databaseID); ok {
			w.note("close %s", key.ID)
			w.core.CloseObject(w.ctx, w.pid, key)
		}
	case 7:
		w.mutate()
	case 8:
		w.interfere()
	case 9:
		approvals, _ := w.core.Approval(w.ctx, w.pid)
		var items []api.ApproveItem
		for _, row := range approvals.Rows {
			if row.CanApprove {
				items = append(items, api.ApproveItem{ID: row.ID, EvidenceToken: row.EvidenceToken, Environment: m.EnvDev})
			}
		}
		if len(items) > 0 {
			w.note("approve %d", len(items))
			w.core.Approve(w.ctx, w.pid, items)
		} else {
			w.note("connect")
			w.core.Connect(w.ctx, w.pid, "")
		}
	case 10:
		w.introspectPaused(t)
	case 11:
		kinds := []m.ErrorKind{m.ErrLockTimeout, m.ErrInterrupted, m.ErrOther, m.ErrDeadline, m.ErrNotReady}
		kind := kinds[w.rng.Intn(len(kinds))]
		op := []string{"names", "detail", "probe", "details", "sources"}[w.rng.Intn(5)]
		w.note("fail next %s with %s", op, kind)
		w.srv.FailNext(op, &m.Error{Kind: kind, Message: "injected"})
	default:
		w.note("focus")
		w.clock.Advance(time.Hour)
		w.core.FocusGained(w.ctx)
		w.core.wg.Wait()
	}
}

// introspectPaused interferes while a batch of objects is being read.
func (w *world) introspectPaused(t *testing.T) {
	databaseID := w.pickDB()
	if databaseID == "" {
		return
	}
	point := []string{"details:", "sources:"}[w.rng.Intn(2)] + randPoints[w.rng.Intn(3)]
	paused := w.srv.Pause(point)
	w.note("introspect paused at %s", point)
	w.core.LoadNames(w.ctx, w.pid, databaseID)
	idle := inBackground(func() bool { waitIdle(t, w.core); return true })
	select {
	case <-paused.Reached():
		w.interfere()
		if key, ok := w.pickKey(databaseID); ok && w.rng.Intn(2) == 0 {
			w.note("close %s", key.ID)
			w.core.CloseObject(w.ctx, w.pid, key)
		}
	case <-idle: // refused, failed or nothing to read; a later read passes through
	}
	paused.Release()
	waitIdle(t, w.core)
}

func (w *world) whilePaused(t *testing.T, paused *fake.Pause, done any) {
	wait := func() {
		switch ch := done.(type) {
		case <-chan api.NamesView:
			receive(t, ch)
		case <-chan api.ObjectView:
			receive(t, ch)
		}
	}
	finished := make(chan struct{})
	go func() { wait(); close(finished) }()
	select {
	case <-paused.Reached():
		w.interfere()
		paused.Release()
	case <-finished:
		paused.Release() // never reached (refused or failed first); a later read passes through
	case <-time.After(10 * time.Second):
		t.Fatal("neither paused nor finished")
	}
	<-finished
}

// check is the oracle.
func (w *world) check(t *testing.T) {
	w.core.mu.Lock()
	profile := w.core.profiles[w.pid]
	type shown struct {
		db         m.DatabaseID
		guid       string
		key        m.ObjectKey
		schema     string
		name       string
		start, end time.Time
		what       string
	}
	var all []shown
	for _, database := range profile.databases {
		if database.approval == nil || database.approval.Evidence.GUID == nil {
			continue
		}
		guid := *database.approval.Evidence.GUID
		if unit := database.names; unit != nil && unit.hasData {
			seen := map[m.ObjectKey]bool{}
			for _, object := range unit.names.Objects {
				if seen[object.Key] {
					t.Errorf("duplicate key %v in one name list", object.Key)
				}
				seen[object.Key] = true
				all = append(all, shown{database.id, guid, object.Key, object.Schema, object.Name, unit.readStart, unit.readEnd, "names"})
			}
		}
		for _, units := range []map[m.ObjectKey]*unitState{database.details, database.sources} {
			for _, unit := range units {
				if object, ok := heldObjectOf(unit); ok {
					all = append(all, shown{database.id, guid, object.Key, object.Schema, object.Name, unit.readStart, unit.readEnd, unit.ref.kind.String()})
				}
			}
		}
	}
	w.core.mu.Unlock()
	for _, s := range all {
		if s.key.DB != s.db {
			t.Errorf("%s: object keyed under %s shown under %s", s.what, s.key.DB, s.db)
			continue
		}
		id, err := strconv.Atoi(s.key.ID)
		if err != nil {
			t.Errorf("bad id %q", s.key.ID)
			continue
		}
		if !w.srv.WasAt(id, s.guid, s.schema, s.name, s.start, s.end) {
			t.Errorf("%s: object %d shown as %s.%s in database %s, but the server never had it there during the read [%s, %s]",
				s.what, id, s.schema, s.name, s.guid, s.start.Format("15:04:05.000"), s.end.Format("15:04:05.000"))
		}
	}
	// Every view the window could ask for must also be consistent with this.
	for _, databaseView := range w.connectionView(w.pid).Databases {
		view, _ := w.core.Names(w.ctx, w.pid, databaseView.ID)
		if databaseView.Identity == api.NotApproved && len(view.Objects) > 0 {
			t.Errorf("structure shown for an unapproved database")
		}
		if (databaseView.Identity == api.Changed || databaseView.Identity == api.CannotVerify || databaseView.Identity == api.NotListed) && len(view.Objects) > 0 && !view.History {
			t.Errorf("structure of a database with identity %s not labelled as history", databaseView.Identity)
		}
	}
	search := w.core.Search(w.ctx, "", 0)
	if search.Coverage == "" {
		t.Error("search without a coverage line")
	}
	for _, h := range search.Hits {
		if h.Object.Key.DB == "" {
			t.Error("search hit without a database")
		}
	}
}
