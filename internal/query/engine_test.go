package query

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/query/madeup"
	"troth/internal/sqltext"
)

// world is a connection with made-up databases. Its server records every batch
// of the user that reaches it.
type world struct {
	t      *testing.T
	engine *Engine

	mu         sync.Mutex
	session    uint64
	generation uint64
	databases  []Neighbour
	may        []string
	unusable   string
	replaced   string // the name of a database that is not the one known
	actingAs   string // whom the sessions act as, if not the login
	before     func(ctx context.Context, text string) error
	sent       []string
	opened     int
	careful    bool     // how the last session was opened
	kind       string   // the engine of the targets; "" is SQL Server
	searchPath []string // what a session reports as its search path
	wrote      bool     // whether a session says its transaction has written
	// tableNamed, if set, makes the sessions ones that can be asked what a
	// name without its schema means (m.NameAsker), and is the answer.
	tableNamed func(name string) string
	fails      func(text string) *m.QueryMessage

	lastSession *madeup.Session
	lostNotice  int
	now         time.Time
	structure   [][]ChangedObject // what StructureChanged was told, call by call

	// For results that come from a table (source_test.go): what is held of
	// Sales, and how statements are answered.
	names *m.NamesAndEdges
	reply madeup.Answer
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, session: 1, now: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC), databases: []Neighbour{
		{ID: "sales", Name: "Sales"},
		{ID: "archive", Name: "Archive"},
		{ID: "prod", Name: "Prod", ReadOnly: true},
		{ID: "unset", Name: "Unset", ReadOnly: true},
		{ID: "broken", Name: "Broken", Unusable: "It is offline."},
	}}
	w.engine = NewEngine(w)
	t.Cleanup(w.engine.Close)
	return w
}

func (w *world) Target(_ m.ProfileID, db m.DatabaseID) (Target, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, database := range w.databases {
		if database.ID == db {
			return Target{Connection: "box", Engine: w.kind, Ref: m.DatabaseRef{Profile: "p", ID: db, Name: database.Name}, ReadOnly: database.ReadOnly,
				User: "app", Principal: "app", Session: w.session, Generation: w.generation, Unusable: w.unusable, Neighbours: slices.Clone(w.databases)}, nil
		}
	}
	return Target{}, fmt.Errorf("no such database")
}

func (w *world) OpenSession(ctx context.Context, target Target, options m.QueryOptions) (m.QuerySession, m.QueryPlace, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.opened++
	w.careful = options.Careful
	session := &madeup.Session{
		Stamp: func(name string) (m.Stamp, bool) {
			known := slices.ContainsFunc(w.databases, func(n Neighbour) bool { return n.Name == name })
			principal := "app"
			if w.actingAs != "" {
				principal = w.actingAs
			}
			return m.Stamp{Evidence: m.DatabaseEvidence{Name: name}, Principal: principal}, known
		},
		Reply: func(database string, statement sqltext.Statement, text string, receive m.QueryReceiver) *m.QueryMessage {
			w.mu.Lock()
			reply := w.reply
			w.mu.Unlock()
			if reply == nil {
				reply = answer
			}
			return reply(database, statement, text, receive)
		},
		May: w.may,
		Fails: func(text string) *m.QueryMessage {
			w.mu.Lock()
			fails := w.fails
			w.mu.Unlock()
			if fails == nil {
				return nil
			}
			return fails(text)
		},
		Before: func(ctx context.Context, text string) error {
			w.mu.Lock()
			w.sent = append(w.sent, text)
			before := w.before
			w.mu.Unlock()
			if before != nil {
				return before(ctx, text)
			}
			return nil
		},
	}
	session.Wrote = func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.wrote
	}
	session.SearchPath = func() []string {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.searchPath
	}
	stamp, _ := session.Stamp(target.Ref.Name)
	w.lastSession = session
	place := m.QueryPlace{Stamp: stamp, SearchPath: w.searchPath}
	if w.tableNamed != nil {
		return &askedSession{Session: session.Open(target.Ref.Name), means: w.tableNamed}, place, nil
	}
	return session.Open(target.Ref.Name), place, nil
}

// askedSession is a made-up session that can also say what a name means.
type askedSession struct {
	*madeup.Session
	means func(name string) string
}

func (s *askedSession) TableNamed(_ context.Context, name string) (string, error) {
	return s.means(name), nil
}

// answer knows tables of any name with ten rows. Changing a table named Bad
// fails.
func answer(database string, statement sqltext.Statement, text string, receive m.QueryReceiver) *m.QueryMessage {
	switch {
	case statement.First == "SELECT":
		receive.Columns([]m.QueryColumn{{Name: "Id", Type: "int"}, {Name: "Note", Type: "nvarchar(max)"}})
		for i := range 10 {
			number := fmt.Sprint(i + 1)
			note := m.QueryValue(nil)
			if i == 0 {
				long := strings.Repeat("ä", maxValueLength)
				note = &long
			}
			if !receive.Row([]m.QueryValue{&number, note}) {
				break
			}
		}
	case strings.Contains(text, "Bad"):
		return &m.QueryMessage{Number: 208, Text: "Invalid object name 'dbo.Bad'."}
	default:
		receive.Affected(3)
	}
	return nil
}

// Held knows one table in every database.
func (w *world) Held(m.ProfileID) map[m.DatabaseID]Held {
	w.mu.Lock()
	defer w.mu.Unlock()
	held := map[m.DatabaseID]Held{}
	for _, database := range w.databases {
		held[database.ID] = Held{Names: &m.NamesAndEdges{DefaultSchema: "dbo", Schemas: []m.Schema{{Name: "dbo"}},
			Objects: []m.Object{{Key: m.ObjectKey{DB: database.ID, Class: m.ClassTable, ID: "1"}, Schema: "dbo", Name: database.Name + "Table"}}}}
		if w.names != nil && database.ID == "sales" {
			held[database.ID] = Held{Names: w.names}
		}
	}
	return held
}

func (w *world) CheckPlace(target Target, place m.QueryPlace) error {
	if place.Stamp.Evidence.Name == w.replaced {
		return fmt.Errorf("another database than expected")
	}
	return nil
}

func (w *world) SessionLost(Target) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lostNotice++
}
func (w *world) QueryChanged(m.ProfileID, api.QueryID) {}

// StructureChanged records what the host is told, one entry for each call.
func (w *world) StructureChanged(target Target, objects []ChangedObject) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.structure = append(w.structure, slices.Clone(objects))
}
func (w *world) Now() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = w.now.Add(time.Second)
	return w.now
}

// count returns how often something was sent.
func (w *world) count(what string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	count := 0
	for _, call := range w.sent {
		if call == what {
			count++
		}
	}
	return count
}

func (w *world) set(change func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	change()
}

// userText returns the batches of the user that reached the server.
func (w *world) userText() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(w.sent), func(text string) bool {
		return slices.Contains([]string{"place", "rights", "begin", "commit", "rollback", "use"}, text)
	})
}

func (w *world) open(db m.DatabaseID) api.QueryID {
	w.t.Helper()
	view, err := w.engine.OpenQuery(w.t.Context(), "p", db)
	if err != nil {
		w.t.Fatal(err)
	}
	return view.ID
}

// until waits for a view that satisfies a condition.
func (w *world) until(id api.QueryID, what string, ok func(api.QueryView) bool) api.QueryView {
	w.t.Helper()
	for range 500 {
		view, err := w.engine.Query(w.t.Context(), id)
		if err != nil {
			w.t.Fatal(err)
		}
		if ok(view) {
			return view
		}
		time.Sleep(2 * time.Millisecond)
	}
	view, _ := w.engine.Query(w.t.Context(), id)
	w.t.Fatalf("never happened: %s\n%+v\n%+v", what, view, view.Run)
	return view
}

func (w *world) run(id api.QueryID, text string) api.QueryView {
	w.t.Helper()
	if _, err := w.engine.RunQuery(w.t.Context(), id, api.QueryInput{Text: text}); err != nil {
		w.t.Fatal(err)
	}
	return w.ended(id)
}

func (w *world) ended(id api.QueryID) api.QueryView {
	w.t.Helper()
	return w.until(id, "the run ends", func(view api.QueryView) bool { return view.Run.State != api.RunRunning })
}

func wantState(t *testing.T, view api.QueryView, want api.RunState) {
	t.Helper()
	if view.Run.State != want {
		t.Errorf("state %s, want %s; messages %+v", view.Run.State, want, view.Run.Messages)
	}
}

func texts(view api.QueryView) string {
	var all []string
	for _, message := range view.Run.Messages {
		all = append(all, message.Text)
	}
	return strings.Join(all, "\n")
}

func wantText(t *testing.T, text, part string) {
	t.Helper()
	if !strings.Contains(text, part) {
		t.Errorf("%q does not say %q", text, part)
	}
}

func TestRunKeepsRowsAndTellsOfMore(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	if _, err := w.engine.RunQuery(t.Context(), id, api.QueryInput{Text: "SELECT 1;\nGO\nSELECT 2 FROM Archive.dbo.T", Limit: 4}); err != nil {
		t.Fatal(err)
	}
	view := w.ended(id)
	wantState(t, view, api.RunDone)
	if len(view.Run.Results) != 2 || view.Run.Results[0].Rows != 4 || !view.Run.Results[0].More || view.Run.Results[0].Database != "Sales" {
		t.Fatalf("results: %+v", view.Run.Results)
	}
	rows, err := w.engine.QueryRows(t.Context(), id, api.RowsWanted{Run: 1, Result: 1, From: 0, Count: 2})
	if err != nil || len(rows.Rows) != 2 || *rows.Rows[1][0] != "2" || rows.Rows[1][1] != nil {
		t.Errorf("rows: %+v, %v", rows, err)
	}
	if len(rows.Cut) != 1 || rows.Cut[0].Length != maxValueLength || len(*rows.Rows[0][1]) > maxValueLength {
		t.Errorf("a long value is not cut and marked: %+v", rows.Cut)
	}
	if _, err := w.engine.QueryRows(t.Context(), id, api.RowsWanted{Run: 7}); err == nil {
		t.Error("rows of another run were given")
	}
	view = w.run(id, "SELECT 1") // fits the default limit
	if view.Run.Results[0].More || view.Run.Results[0].Rows != 10 || view.Run.Number != 2 {
		t.Errorf("all rows: %+v", view.Run.Results)
	}
	if w.opened != 1 {
		t.Errorf("%d sessions for one tab", w.opened)
	}
}

func TestOnlyTheSelectionRuns(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	text := "SELECT '😀';\nDELETE dbo.Bad;\nSELECT 3;"
	from := strings.Index(text, "DELETE") - 2 // the emoji has 4 bytes and 2 units
	if _, err := w.engine.RunQuery(t.Context(), id, api.QueryInput{Text: text, From: from, To: from + len("DELETE dbo.Bad;")}); err != nil {
		t.Fatal(err)
	}
	view := w.ended(id)
	if got := w.userText(); !slices.Equal(got, []string{"DELETE dbo.Bad;"}) {
		t.Errorf("sent %q", got)
	}
	last := view.Run.Messages[len(view.Run.Messages)-1]
	if !last.Error || last.Line != 2 || last.From != from+len("DELETE dbo.") || last.To != last.From+3 {
		t.Errorf("the error is placed at line %d, %d to %d", last.Line, last.From, last.To)
	}
}

func TestLaterBatchesAreNotSentAfterAnError(t *testing.T) {
	w := newWorld(t)
	view := w.run(w.open("sales"), "SELECT 1\nGO\nUPDATE dbo.Bad SET a = 1\nGO\nSELECT 2\nGO\nSELECT 3")
	wantState(t, view, api.RunFailed)
	if got := w.userText(); len(got) != 2 {
		t.Errorf("sent %q", got)
	}
	wantText(t, texts(view), "2 batches were after this one not sent")
}

// No text that could change something, or that names a database it may not
// reach, gets as far as the server.
func TestRefusedTextIsNeverSent(t *testing.T) {
	w := newWorld(t)
	live := w.open("prod")
	w.until(live, "the rights are known", func(view api.QueryView) bool { return view.Right.Allow })
	unset := w.open("unset")
	w.until(unset, "the rights are known", func(view api.QueryView) bool { return view.Right.Allow })
	dev := w.open("sales")
	cases := []struct {
		tab  api.QueryID
		text string
	}{
		{live, "DELETE dbo.T"}, {live, "SELECT 1\nGO\nEXEC dbo.P"}, {live, "SELECT * INTO #t FROM dbo.T"}, {unset, "UPDATE dbo.T SET a = 1"},
		{dev, "UPDATE s SET a = 1 FROM dbo.T s JOIN Prod.dbo.T p ON p.a = s.a"}, {dev, "USE Prod; DELETE dbo.T"}, {dev, "SELECT * FROM Nowhere.dbo.T"},
		{dev, "INSERT Prod.dbo.T SELECT 1"}, {dev, "SELECT * FROM srv.Archive.dbo.T"}, {dev, "SELECT * FROM Broken.dbo.T"},
		{dev, "SELECT * FROM unset.dbo.T\nGO\nDELETE dbo.T"},
		{dev, "BEGIN TRAN; ROLLBACK; UPDATE dbo.T SET a = 1"},
	}
	for _, c := range cases {
		view := w.run(c.tab, c.text)
		wantState(t, view, api.RunFailed)
		if last := view.Run.Messages[0]; !last.Refused || last.Line == 0 {
			t.Errorf("%s: %+v", c.text, last)
		}
	}
	if got := w.userText(); len(got) != 0 {
		t.Errorf("the server was sent %q", got)
	}
	// Reading another database is the server's to allow, whatever may be
	// changed there.
	wantState(t, w.run(live, "SELECT * FROM Archive.dbo.T"), api.RunDone)
	wantState(t, w.run(live, "SELECT * FROM Unset.dbo.T"), api.RunDone)
	wantState(t, w.run(dev, "SELECT * FROM dbo.T s JOIN Prod.dbo.T p ON p.a = s.a"), api.RunDone)
	wantState(t, w.run(dev, "SELECT * FROM archive.dbo.T"), api.RunDone)
}

// The setting counts at the moment of sending, not when the tab opened.
func TestAccessChangedToReadOnly(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	wantState(t, w.run(id, "SELECT 1"), api.RunDone)
	w.set(func() { w.databases[0].ReadOnly = true })
	if _, err := w.engine.RunQuery(t.Context(), id, api.QueryInput{Text: "DELETE dbo.T"}); err == nil {
		wantState(t, w.ended(id), api.RunFailed)
	}
	if got := w.userText(); len(got) != 1 {
		t.Errorf("sent %q", got)
	}
}

// What counts is what the database is now, and not what it was when the session
// was opened: a change in a database that allows changes now still waits for
// the user's commit.
func TestAccessChangedToWritable(t *testing.T) {
	w := newWorld(t)
	id := w.open("prod")
	w.until(id, "it may run", func(view api.QueryView) bool { return view.Right.Allow })
	wantState(t, w.run(id, "SELECT 1"), api.RunDone)
	w.set(func() { w.databases[2].ReadOnly = false })

	view := w.run(id, "DELETE dbo.T")

	if !view.Transaction.Open {
		t.Errorf("the change was kept without a question: %+v", view)
	}
	if w.careful {
		t.Error("the session still gives way to others, as a read-only one")
	}
}

// The other way round the session has to give way from then on. One with an
// open transaction stays: the user has to end that.
func TestSessionFollowsTheAccess(t *testing.T) {
	w := newWorld(t)
	calm, changing := w.open("sales"), w.open("sales")
	w.run(calm, "SELECT 1")
	w.run(changing, "DELETE dbo.T")
	w.set(func() { w.databases[0].ReadOnly = true })

	w.until(changing, "it may run", func(view api.QueryView) bool { return view.Right.Allow })
	if view := w.run(changing, "SELECT 1"); !view.Transaction.Open || w.opened != 2 {
		t.Errorf("the open transaction was lost: %+v", view.Transaction)
	}
	w.until(calm, "it may run", func(view api.QueryView) bool { return view.Right.Allow })
	w.run(calm, "SELECT 1")
	if w.opened != 3 || !w.careful {
		t.Errorf("%d sessions opened, the last one careful: %v", w.opened, w.careful)
	}

	// Once the user has ended it, that session is replaced as well.
	w.engine.EndTransaction(t.Context(), changing, false)
	w.until(changing, "it is rolled back", func(view api.QueryView) bool { return !view.Transaction.Open })
	w.run(changing, "SELECT 1")
	if w.opened != 4 {
		t.Errorf("%d sessions opened", w.opened)
	}
}

func TestRepeatedReadsReuseLoginAndRights(t *testing.T) {
	w := newWorld(t)
	id := w.open("prod")
	w.until(id, "rights checked", func(view api.QueryView) bool { return view.Right.Allow })
	for range 5 {
		wantState(t, w.run(id, "SELECT 1"), api.RunDone)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	checks := 0
	for _, call := range w.sent {
		if call == "rights" {
			checks++
		}
	}
	if w.opened != 1 || checks != 1 {
		t.Fatalf("five reads used %d sessions and %d permission checks", w.opened, checks)
	}
}

func TestLoginThatCanWriteWhereOnlyReadingIsAllowed(t *testing.T) {
	w := newWorld(t)
	w.may = []string{"on the database: UPDATE"}
	id := w.open("prod")
	view := w.until(id, "warning", func(v api.QueryView) bool { return v.Right.Allow })
	if !view.Right.Warn || view.Right.Words != wordsAllowed || len(view.Right.Rights) != 1 {
		t.Fatalf("right: %+v", view.Right)
	}
	wantState(t, w.run(id, "SELECT 1"), api.RunDone)
	wantState(t, w.run(id, "DELETE dbo.T"), api.RunFailed) // the gate stays

	// A second tab of the database is not asked again, nor is the server.
	second := w.open("prod")
	if view, _ := w.engine.Query(t.Context(), second); !view.Right.Allow || view.Right.Words != wordsAllowed {
		t.Errorf("a second tab was asked again: %+v", view.Right)
	}
	if checks := w.count("rights"); checks != 1 {
		t.Errorf("%d permission checks for two tabs", checks)
	}

	// Recheck the login when the database or connection changes.
	w.set(func() { w.generation++ })
	w.until(id, "new database", func(v api.QueryView) bool { return v.Right.Allow && v.Right.Warn })
	w.engine.ConnectionEnded("p")
	w.set(func() { w.session = 2 })
	w.until(id, "new connection", func(v api.QueryView) bool { return v.Right.Allow && v.Right.Warn })
	if w.count("rights") != 3 {
		t.Fatal("login permissions were not refreshed")
	}
}

func TestUnknownRightsAreNotReadOnly(t *testing.T) {
	w := newWorld(t)
	w.before = func(_ context.Context, text string) error {
		if text == "rights" {
			return &m.Error{Kind: m.ErrOther, Message: "no permission to ask"}
		}
		return nil
	}
	id := w.open("prod")
	view := w.until(id, "warning", func(v api.QueryView) bool { return v.Right.Allow })
	if !view.Right.Warn {
		t.Fatal(view.Right)
	}
	wantText(t, view.Right.Words, "unknown")
	wantState(t, w.run(id, "SELECT 1"), api.RunDone)
	wantState(t, w.run(id, "DELETE dbo.T"), api.RunFailed)
}

func TestAskBeforeKeeping(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	if view := w.run(id, "SELECT 1; EXEC sp_help 'x'"); view.Transaction.Open {
		t.Error("reading opened a transaction")
	}
	view := w.run(id, "UPDATE dbo.T SET a = 1 WHERE Id = 5;")
	if !view.Transaction.Open || view.Transaction.Rows != 3 {
		t.Fatalf("transaction: %+v", view.Transaction)
	}
	if err := w.engine.CloseQuery(t.Context(), id, false); err == nil {
		t.Error("a tab with an open transaction was closed")
	}
	if _, err := w.engine.MoveQuery(t.Context(), id, "p", "archive"); err == nil {
		t.Error("a tab with an open transaction was moved")
	}
	if _, err := w.engine.SetTransactionMode(t.Context(), id, api.KeepAtOnce); err == nil {
		t.Error("the mode was changed under an open transaction")
	}
	if view = w.run(id, "DELETE dbo.T"); view.Transaction.Rows != 6 {
		t.Errorf("the second change is in another transaction: %+v", view.Transaction)
	}
	if _, err := w.engine.EndTransaction(t.Context(), id, true); err != nil {
		t.Fatal(err)
	}
	view = w.until(id, "the commit is confirmed", func(view api.QueryView) bool { return !view.Transaction.Open })
	wantText(t, texts(view), "6 changed rows kept")

	if view = w.run(id, "BEGIN TRAN; DELETE dbo.T; COMMIT"); view.Transaction.Open {
		t.Error("the text's own transaction was nested in one that nobody asked for")
	}
	if view = w.run(id, "DELETE dbo.T; COMMIT"); view.Transaction.Open {
		t.Error("the COMMIT in the text was not seen")
	}
	wantText(t, texts(view), "Committed, after")
	if view = w.run(id, "BEGIN TRAN; DELETE dbo.T"); !view.Transaction.Open {
		t.Error("a transaction that the text left open was not seen")
	}
}

func TestOtherTransactionModes(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	w.engine.SetTransactionMode(t.Context(), id, api.KeepAtOnce)
	if view := w.run(id, "DELETE dbo.T"); view.Transaction.Open {
		t.Error("each: a transaction is open")
	}
	w.engine.SetTransactionMode(t.Context(), id, api.ManualTransaction)
	if view := w.run(id, "SELECT 1"); !view.Transaction.Open {
		t.Error("manual: no transaction is open")
	}
	if _, err := w.engine.SetTransactionMode(t.Context(), id, "other"); err == nil {
		t.Error("an unknown mode was taken")
	}
}

func TestCancel(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	w.run(id, "DELETE dbo.T")
	w.engine.RunQuery(t.Context(), id, api.QueryInput{Text: "SELECT 1; WAITFOR DELAY '00:01:00'"})
	w.until(id, "rows arrive", func(view api.QueryView) bool { return len(view.Run.Results) == 1 })
	if _, err := w.engine.RunQuery(t.Context(), id, api.QueryInput{Text: "SELECT 1"}); err == nil {
		t.Error("a second run began beside the first")
	}
	w.engine.StopQuery(t.Context(), id)
	view := w.ended(id)
	wantState(t, view, api.RunCancelled)
	if !view.Transaction.Open || view.Run.Results[0].Rows != 10 {
		t.Errorf("after the cancel: %+v %+v", view.Transaction, view.Run.Results)
	}
	wantState(t, w.run(id, "SELECT 1"), api.RunDone)
}

// When the server does not answer after a cancel, nobody knows what became of
// the statement.
func TestCancelWithoutAnswer(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	w.run(id, "SELECT 1")
	w.before = func(ctx context.Context, text string) error {
		if text == "place" {
			return &m.Error{Kind: m.ErrInterrupted, Message: "gone"}
		}
		return nil
	}
	w.engine.RunQuery(t.Context(), id, api.QueryInput{Text: "WAITFOR DELAY '00:01:00'"})
	w.engine.StopQuery(t.Context(), id)
	wantState(t, w.ended(id), api.RunUnknown)
	if w.lostNotice != 1 {
		t.Errorf("the host was told %d times", w.lostNotice)
	}
}

// A commit without an answer is neither done nor undone.
func TestCommitWithoutAnswer(t *testing.T) {
	for _, commit := range []bool{true, false} {
		w := newWorld(t)
		id := w.open("sales")
		w.run(id, "UPDATE dbo.T SET a = 1 WHERE Id = 5;")
		w.set(func() {
			w.before = func(_ context.Context, text string) error {
				return &m.Error{Kind: m.ErrInterrupted, Message: "the connection was lost"}
			}
		})
		w.engine.EndTransaction(t.Context(), id, commit)
		view := w.until(id, "a notice", func(view api.QueryView) bool { return view.Notice != nil })
		if view.Transaction.Open || view.Notice.Bad != commit {
			t.Errorf("commit %v: %+v %+v", commit, view.Transaction, view.Notice)
		}
		if commit {
			wantText(t, view.Notice.Look, "SELECT *\nFROM dbo.T\nWHERE Id = 5;")
		}
		if view, _ = w.engine.DismissNotice(t.Context(), id); view.Notice != nil {
			t.Error("the notice stays")
		}
	}
}

// Nobody waits forever for a commit: to stop waiting means not to know.
func TestStopWaitingForCommit(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	w.run(id, "DELETE dbo.T")
	w.set(func() {
		w.before = func(ctx context.Context, text string) error {
			if text == "commit" {
				<-ctx.Done()
				return &m.Error{Kind: m.ErrInterrupted, Message: "the server did not answer"}
			}
			return nil
		}
	})
	w.engine.EndTransaction(t.Context(), id, true)
	w.until(id, "it waits", func(view api.QueryView) bool { return view.Transaction.Ending == "commit" })
	w.engine.StopQuery(t.Context(), id)
	view := w.until(id, "a notice", func(view api.QueryView) bool { return view.Notice != nil })
	if !view.Notice.Bad {
		t.Errorf("notice: %+v", view.Notice)
	}
}

func TestConnectionEndsUnderATransaction(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	w.run(id, "DELETE dbo.T")
	if concerned := w.engine.ConnectionEnded("p"); !slices.Equal(concerned, []api.QueryID{id}) {
		t.Errorf("concerned: %v", concerned)
	}
	view, _ := w.engine.Query(t.Context(), id)
	if view.Transaction.Open || view.Notice == nil || !view.Run.Messages[0].Outdated {
		t.Errorf("view: %+v", view)
	}
	w.set(func() { w.session = 2 })
	wantState(t, w.run(id, "SELECT 1"), api.RunDone)
	if w.opened != 2 {
		t.Errorf("%d sessions, want a new one after the connection ended", w.opened)
	}
}

func TestResultsNameTheirDatabase(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	view := w.run(id, "SELECT 1; USE Archive; SELECT 2; EXEC sp_help")
	results := view.Run.Results
	if len(results) != 2 || results[0].Database != "Sales" || results[1].Database != "Archive" || !results[1].MayBeElsewhere {
		t.Errorf("results: %+v", results)
	}
}

// After USE, the tab belongs to the database that its session is in.
func TestUseMovesTheTab(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	view := w.run(id, "DELETE T; USE Archive")
	if view.Database != "archive" || view.DatabaseName != "Archive" || !view.Transaction.Open {
		t.Fatalf("after USE: %+v", view)
	}
	wantText(t, texts(view), "This tab is now in Archive")
	if view = w.run(id, "SELECT 3"); view.Run.Results[0].Database != "Archive" || w.opened != 1 || slices.Contains(w.sent, "use") {
		t.Errorf("the next run: %+v, %d sessions", view.Run.Results, w.opened)
	}
}

// A tab never moves to a database that is not the one Troth knows by the name.
func TestUseOfAReplacedDatabase(t *testing.T) {
	w := newWorld(t)
	w.replaced = "Archive"
	id := w.open("sales")
	view := w.run(id, "USE Archive; SELECT 1")
	if view.Database != "sales" {
		t.Fatalf("after USE: %+v", view)
	}
	wantText(t, texts(view), "Another database than expected")
	if view = w.run(id, "SELECT 3"); view.Run.Results[0].Database != "Sales" || !slices.Contains(w.sent, "use") {
		t.Errorf("the next run: %+v", view.Run.Results)
	}
}

func TestMoveAndClose(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	w.run(id, "SELECT 1")
	view, err := w.engine.MoveQuery(t.Context(), id, "p", "archive")
	if err != nil || view.DatabaseName != "Archive" {
		t.Fatalf("moved: %+v, %v", view, err)
	}
	if view = w.run(id, "SELECT 1"); view.Run.Results[0].Database != "Archive" {
		t.Errorf("after the move: %+v", view.Run.Results)
	}
	w.engine.RunQuery(t.Context(), id, api.QueryInput{Text: "WAITFOR DELAY '00:01:00'"})
	if err := w.engine.CloseQuery(t.Context(), id, false); err == nil {
		t.Fatal("a preview close cancelled an active statement")
	}
	if err := w.engine.CloseQuery(t.Context(), id, true); err != nil {
		t.Fatal(err)
	}
	if views := w.engine.Queries(t.Context()); len(views) != 0 {
		t.Errorf("open: %+v", views)
	}
}

// Completion never offers a database that the gate would refuse.
func TestCompletionFollowsTheGate(t *testing.T) {
	w := newWorld(t)
	offered := func(db m.DatabaseID, text string) string {
		completion, err := w.engine.CompleteQuery(t.Context(), w.open(db), api.CompletionWanted{Text: text, At: len(text)})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, item := range completion.Items {
			if item.Kind == api.SuggestDatabase || item.Kind == api.SuggestTable {
				names = append(names, item.Label)
			}
		}
		return strings.Join(names, " ")
	}
	if got := offered("sales", "SELECT * FROM "); got != "dbo.SalesTable Sales Archive Prod Unset" { // not Broken, which cannot be used
		t.Errorf("from Sales: %s", got)
	}
	if got := offered("sales", "SELECT * FROM Prod.dbo."); got != "Prod.dbo.ProdTable" {
		t.Errorf("a read-only database can be read from another one: %s", got)
	}
	if got := offered("sales", "SELECT * FROM Broken.dbo."); got != "" {
		t.Errorf("tables of a database that cannot be used are offered: %s", got)
	}
	if got := offered("sales", "SELECT * FROM Archive.dbo."); got != "Archive.dbo.ArchiveTable" {
		t.Errorf("from Archive: %s", got)
	}
}
