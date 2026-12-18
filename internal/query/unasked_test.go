package query

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// In the mode "ask" nothing may be kept that the user did not commit. These are
// the ways in which a text could leave the transaction that Troth opens.
func TestChangesOutsideAnyTransaction(t *testing.T) {
	const opens, refused, leaves = "Troth opens a transaction", "refused", "left to the text"
	for _, test := range []struct{ text, want string }{
		{"SELECT 1", leaves},
		{"UPDATE T SET a = 1", opens},
		{"BEGIN TRAN; UPDATE T SET a = 1; COMMIT", leaves},
		{"BEGIN TRAN; UPDATE T SET a = 1; COMMIT; UPDATE T SET a = 2", opens},

		// The text ends the transaction and goes on changing.
		{"INSERT T VALUES (1); COMMIT; INSERT T VALUES (2)", refused},
		{"INSERT T VALUES (1); ROLLBACK; INSERT T VALUES (2)", refused},
		{"INSERT T VALUES (1); COMMIT; SELECT 1", opens},
		{"INSERT T VALUES (1); COMMIT; BEGIN TRAN; INSERT T VALUES (2); COMMIT", opens},
		{"BEGIN TRAN a; UPDATE T SET a = 1; ROLLBACK TRAN a; UPDATE T SET a = 2", refused},
		{"UPDATE T SET a = 1; SAVE TRAN s; DELETE T; ROLLBACK TRAN s; UPDATE T SET a = 2", opens},

		// A savepoint lasts only as long as its transaction.
		{"BEGIN TRAN; SAVE TRAN s; ROLLBACK; BEGIN TRAN s; ROLLBACK TRAN s; INSERT T VALUES (1)", refused},
		{"UPDATE T SET a = 1; IF 1 = 0 SAVE TRAN s; ROLLBACK TRAN s; UPDATE T SET a = 2", refused},
		{"SAVE TRAN @s; ROLLBACK TRAN @s; UPDATE T SET a = 2", refused},
		{"SAVE TRAN [tran]; ROLLBACK TRAN; UPDATE T SET a = 2", refused},

		// Without semicolons.
		{"GRANT SELECT ON T TO public COMMIT TRANSACTION INSERT INTO T VALUES (1)", refused},
		{"SET NOCOUNT ON COMMIT INSERT INTO T VALUES (1)", refused},

		// A BEGIN that may not run protects nothing.
		{"IF 1 = 0 BEGIN TRANSACTION; INSERT T VALUES (1)", opens},
		{"IF 1 = 0 BEGIN BEGIN TRAN END INSERT T VALUES (1)", opens},
		{"IF 1 = 0 SELECT 1 ELSE BEGIN TRAN; INSERT T VALUES (1)", opens},
		{"BEGIN TRAN; IF 1 = 1 COMMIT; INSERT T VALUES (1)", opens},
		{"BEGIN TRAN; IF 1 = 1 UPDATE T SET a = 1 ELSE INSERT T VALUES (1); COMMIT", leaves},
		{"BEGIN BEGIN TRAN; UPDATE T SET a = 1 END; DELETE T; COMMIT", leaves},

		// What stands above can run after what stands below.
		{"WHILE 1 = 1 BEGIN INSERT T VALUES (1); COMMIT; END", refused},
		{"BEGIN TRAN; WHILE 1 = 1 BEGIN INSERT T VALUES (1); COMMIT; END", refused},
		{"WHILE 1 = 1 BEGIN INSERT T VALUES (1); WHILE 2 = 2 COMMIT; END", refused},
		{"WHILE 1 = 1 BEGIN BEGIN TRAN; DELETE TOP (9) T; COMMIT; END", leaves},
		{"BEGIN TRAN; WHILE 1 = 1 BEGIN INSERT T VALUES (1) END; COMMIT", leaves},
		{"WHILE 1 = 1 BEGIN TRY INSERT T VALUES (1); END TRY BEGIN CATCH COMMIT; END CATCH", refused},
		{"Again: INSERT T VALUES (1); COMMIT; GOTO Again", refused},
		{"BEGIN TRAN; UPDATE T SET a = 1; IF @@ERROR <> 0 GOTO Fail; COMMIT; RETURN; Fail: ROLLBACK", opens},
		{"GOTO Past; BEGIN TRAN; Past: UPDATE T SET a = 1", opens},

		// The usual way to handle errors.
		{"BEGIN TRY BEGIN TRAN; UPDATE T SET a = 1; COMMIT; END TRY BEGIN CATCH IF @@TRANCOUNT > 0 ROLLBACK; THROW; END CATCH", leaves},
		{"BEGIN TRAN; BEGIN TRY COMMIT; BEGIN TRAN; END TRY BEGIN CATCH INSERT T VALUES (1) END CATCH", opens},
		{"BEGIN TRY UPDATE T SET a = 1; COMMIT; END TRY BEGIN CATCH ROLLBACK; INSERT Log VALUES (1) END CATCH", refused},
	} {
		batch := sqltext.Batches(test.text)[0]
		got := leaves
		switch uses := transactionsIn(batch); {
		case len(uses.late) > 0:
			got = refused
		case uses.uncovered:
			got = opens
		}
		if got != test.want {
			t.Errorf("%s\n got: %s\nwant: %s", test.text, got, test.want)
		}
	}
}

// Deep nesting must not take long to look at.
func TestManyLoopsAreReadQuickly(t *testing.T) {
	text := strings.Repeat("WHILE 1 = 1 BEGIN ", 300) + "COMMIT; DELETE T;" + strings.Repeat(" END", 300)
	began := time.Now()
	if len(transactionsIn(sqltext.Batches(text)[0]).late) == 0 {
		t.Error("it was not refused")
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("it took %s", took)
	}
}

// A batch can end the transaction. The next one then needs another, and so does
// the same one when GO repeats it.
func TestTransactionEndedByAnEarlierBatch(t *testing.T) {
	for _, text := range []string{"DELETE dbo.T; COMMIT\nGO\nDELETE dbo.U", "DELETE dbo.T\nGO\nCOMMIT\nGO\nDELETE dbo.U"} {
		w := newWorld(t)
		view := w.run(w.open("sales"), text)
		if !view.Transaction.Open || view.Transaction.Rows != 3 {
			t.Errorf("%s: the last change was kept without a question: %+v", text, view.Transaction)
		}
		wantText(t, texts(view), "Committed, after")
	}
	w := newWorld(t)
	w.run(w.open("sales"), "DELETE dbo.T; COMMIT\nGO 3")
	begins := 0
	for _, text := range w.sent {
		if text == "begin" {
			begins++
		}
	}
	if begins != 3 {
		t.Errorf("%d transactions for 3 changes", begins)
	}
}

func TestOwnTransactionOverSeveralBatches(t *testing.T) {
	w := newWorld(t)
	view := w.run(w.open("sales"), "BEGIN TRAN\nGO\nDELETE dbo.T\nGO\nCOMMIT")
	wantState(t, view, api.RunDone)
	if view.Transaction.Open || strings.Contains(texts(view), "left a transaction open") {
		t.Errorf("%+v %s", view.Transaction, texts(view))
	}
	begun := slices.Index(w.sent, "begin")
	if begun >= 0 {
		t.Error("Troth opened a transaction inside the text's own")
	}
	view = w.run(w.open("sales"), "BEGIN TRAN\nGO\nDELETE dbo.T")
	if !view.Transaction.Open {
		t.Error("it is not shown as open")
	}
	wantText(t, texts(view), "left a transaction open")
}

// The server says only that no transaction is open any more, and not what ended
// it. With both words in the text, Troth does not know.
func TestHowATransactionEndedIsNotGuessed(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	w.run(id, "DELETE dbo.T")
	view := w.run(id, "ROLLBACK; BEGIN TRAN; COMMIT")
	if said := texts(view); strings.Contains(said, "Committed") || strings.Contains(said, "Rolled back,") {
		t.Errorf("it claims to know: %s", said)
	}
	wantText(t, texts(view), "does not say whether")

	// A CATCH can hide that the server undid it.
	w.run(id, "DELETE dbo.T")
	view = w.run(id, "BEGIN TRY; COMMIT; END TRY; BEGIN CATCH; PRINT 'x'; END CATCH")
	wantText(t, texts(view), "does not say whether")
}

// To stop waiting for a commit can undo it, and can also come too late.
func TestStoppedCommitThatIsOver(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	w.run(id, "DELETE dbo.T")
	w.set(func() {
		w.before = func(ctx context.Context, text string) error {
			if text == "commit" {
				<-ctx.Done()
				w.lastSession.Rollback(context.Background())
				return &m.Error{Kind: m.ErrDeadline, Message: "cancelled"}
			}
			return nil
		}
	})
	w.engine.EndTransaction(t.Context(), id, true)
	w.until(id, "it waits", func(view api.QueryView) bool { return view.Transaction.Ending == "commit" })
	w.engine.StopQuery(t.Context(), id)
	view := w.until(id, "a notice", func(view api.QueryView) bool { return view.Notice != nil })
	if !view.Notice.Bad || view.Transaction.Open || strings.Contains(texts(view), "Committed") {
		t.Errorf("%+v %s", view.Notice, texts(view))
	}
}

func TestSequenceIsNotTakenBack(t *testing.T) {
	w := newWorld(t)
	view := w.run(w.open("sales"), "SELECT NEXT VALUE FOR dbo.S")
	wantText(t, texts(view), "A rollback does not take that back")
}

// Two databases of one server can have names that differ only in capitals.
func TestDatabasesThatDifferOnlyInCapitals(t *testing.T) {
	w := newWorld(t)
	w.databases = append(w.databases, Neighbour{ID: "other", Name: "SALES", ReadOnly: true})
	id := w.open("sales")
	w.engine.SetTransactionMode(t.Context(), id, api.KeepAtOnce)
	wantState(t, w.run(id, "DELETE Sales.dbo.T"), api.RunDone)
	wantState(t, w.run(id, "DELETE SALES.dbo.T"), api.RunFailed)
	wantState(t, w.run(id, "DELETE sales.dbo.T"), api.RunFailed) // it can be either
	if sent := w.userText(); len(sent) != 1 {
		t.Errorf("sent %q", sent)
	}
}

// EXECUTE AS outlives the run. The window shows the login of the connection, so
// the next run must not go out under another.
func TestActingAsAnotherLogin(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	w.run(id, "SELECT 1")

	w.set(func() { w.actingAs = "other" })
	view := w.run(id, "DELETE dbo.T")
	wantText(t, texts(view), "acts as other")
	if view = w.run(id, "SELECT 1"); w.opened != 1 || !view.Transaction.Open {
		t.Errorf("%d sessions; the open transaction belongs to the user: %+v", w.opened, view.Transaction)
	}

	w.engine.EndTransaction(t.Context(), id, true)
	w.until(id, "it is committed", func(view api.QueryView) bool { return !view.Transaction.Open })
	w.set(func() { w.actingAs = "" })
	w.run(id, "SELECT 1")
	if w.opened != 2 {
		t.Errorf("%d sessions: the one of the other login is still used", w.opened)
	}
}
