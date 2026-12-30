package query

import (
	"context"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/change"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// Plans of structure changes: kept once, run once, through the gate, with an
// outcome that says what the server kept.

func structurePlan(change1 string) change.Plan {
	return change.Plan{Title: "Add column X to dbo.T", Mark: change.Direct, Steps: []change.Step{
		{Role: change.RoleBegin, About: "Begin", SQL: "SET XACT_ABORT ON;\nBEGIN TRANSACTION;\nSELECT 1 AS Guard;", InTransaction: true},
		{Role: change.RoleChange, About: "Add X", SQL: change1, InTransaction: true},
		{Role: change.RoleCommit, About: "Commit", SQL: "COMMIT TRANSACTION;", InTransaction: true},
	}}
}

func keep(t *testing.T, w *world, db m.DatabaseID, plan change.Plan) *KeptPlan {
	t.Helper()
	id, err := w.engine.KeepPlan("p", db, change.Change{Kind: change.AddColumn}, plan, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := w.engine.TakePlan(id)
	if err != nil {
		t.Fatal(err)
	}
	return kept
}

func states(outcome api.PlanOutcome) string {
	var each []string
	for _, step := range outcome.Steps {
		each = append(each, string(step.State))
	}
	return strings.Join(each, " ")
}

func TestPlanRunsAndCommits(t *testing.T) {
	w := newWorld(t)
	outcome := w.engine.RunKeptPlan(context.Background(), keep(t, w, "sales", structurePlan("ALTER TABLE dbo.T ADD X int;")))
	if outcome.State != api.OutcomeCommitted || states(outcome) != "done done done" {
		t.Fatalf("outcome %+v", outcome)
	}
	if text := strings.Join(w.userText(), "\n"); !strings.Contains(text, "ALTER TABLE dbo.T ADD X int;") || !strings.Contains(text, "COMMIT TRANSACTION;") {
		t.Errorf("sent %q", text)
	}
	if _, err := w.lastSession.Place(context.Background()); err == nil {
		t.Errorf("the plan's session stays open")
	}
}

// A step that fails takes everything back, and the rest is not sent.
func TestFailedStepRollsBack(t *testing.T) {
	w := newWorld(t)
	outcome := w.engine.RunKeptPlan(context.Background(), keep(t, w, "sales", structurePlan("ALTER TABLE dbo.Bad ADD X int;")))
	if outcome.State != api.OutcomeRolledBack || states(outcome) != "rolled-back failed not-run" {
		t.Fatalf("outcome %+v", outcome)
	}
	if w.count("rollback") != 1 || w.count("COMMIT TRANSACTION;") != 0 {
		t.Errorf("sent %q", w.sent)
	}
	if !strings.Contains(outcome.Summary, "Invalid object name") || !strings.Contains(outcome.Steps[1].Messages[0], "error 208") {
		t.Errorf("summary %q, messages %q", outcome.Summary, outcome.Steps[1].Messages)
	}
}

// The plan's own check says the table changed: refused, and a new plan is
// the way on.
func TestChangedTableIsRefused(t *testing.T) {
	w := newWorld(t)
	w.set(func() {
		w.reply = func(database string, statement sqltext.Statement, text string, receive m.QueryReceiver) *m.QueryMessage {
			if strings.Contains(text, "Guard") {
				return &m.QueryMessage{Number: 50001, Text: "dbo.T has changed since this plan was made. Nothing was changed."}
			}
			return answer(database, statement, text, receive)
		}
	})
	outcome := w.engine.RunKeptPlan(context.Background(), keep(t, w, "sales", structurePlan("ALTER TABLE dbo.T ADD X int;")))
	if outcome.State != api.OutcomeRefused || !outcome.Replan || !strings.Contains(outcome.Summary, "has changed") {
		t.Fatalf("outcome %+v", outcome)
	}
	if w.count("ALTER TABLE dbo.T ADD X int;") != 0 {
		t.Errorf("the change was sent after the check failed")
	}
}

// A read-only database takes no change: nothing is opened or sent.
func TestReadOnlyRefuses(t *testing.T) {
	w := newWorld(t)
	if why := w.engine.ChangeRefusal("p", "prod"); !strings.Contains(why, "read-only") {
		t.Errorf("ChangeRefusal = %q", why)
	}
	outcome := w.engine.RunKeptPlan(context.Background(), keep(t, w, "prod", structurePlan("ALTER TABLE dbo.T ADD X int;")))
	if outcome.State != api.OutcomeRefused || w.opened != 0 {
		t.Fatalf("outcome %+v, sessions opened %d", outcome, w.opened)
	}
}

// A plan runs once, and only under the connection and the database it was
// made for.
func TestPlanIsSingleUseAndTiedToItsDatabase(t *testing.T) {
	w := newWorld(t)
	id, _ := w.engine.KeepPlan("p", "sales", change.Change{Kind: change.AddColumn}, structurePlan("ALTER TABLE dbo.T ADD X int;"), "", nil)
	if _, err := w.engine.TakePlan(id); err != nil {
		t.Fatal(err)
	}
	if _, err := w.engine.TakePlan(id); err == nil {
		t.Errorf("a plan was taken twice")
	}
	kept := keep(t, w, "sales", structurePlan("ALTER TABLE dbo.T ADD X int;"))
	w.set(func() { w.generation++ })
	outcome := w.engine.RunKeptPlan(context.Background(), kept)
	if outcome.State != api.OutcomeRefused || !outcome.Replan || w.opened != 0 {
		t.Fatalf("outcome %+v, opened %d", outcome, w.opened)
	}
	id, _ = w.engine.KeepPlan("p", "sales", change.Change{Kind: change.AddColumn}, structurePlan("x"), "", nil)
	if err := w.engine.DiscardPlan(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := w.engine.TakePlan(id); err == nil {
		t.Errorf("a discarded plan was taken")
	}
}

// When the connection ends during the commit, nobody knows what the server
// kept; Troth says so and does not try again.
func TestLostDuringCommitIsUnknown(t *testing.T) {
	w := newWorld(t)
	w.set(func() {
		w.before = func(ctx context.Context, text string) error {
			if strings.HasPrefix(text, "COMMIT") {
				return &m.Error{Kind: m.ErrInterrupted, Message: "the connection was reset"}
			}
			return nil
		}
	})
	outcome := w.engine.RunKeptPlan(context.Background(), keep(t, w, "sales", structurePlan("ALTER TABLE dbo.T ADD X int;")))
	if outcome.State != api.OutcomeUnknown || outcome.Steps[2].State != api.StepUnknown {
		t.Fatalf("outcome %+v", outcome)
	}
	if w.count("COMMIT TRANSACTION;") != 1 {
		t.Errorf("the commit was sent %d times", w.count("COMMIT TRANSACTION;"))
	}
}

// Steps outside the transaction that ran stay done when a later one fails.
func TestPartlyCommitted(t *testing.T) {
	w := newWorld(t)
	plan := change.Plan{Title: "Two", Mark: change.Direct, Steps: []change.Step{
		{Role: change.RoleChange, About: "First", SQL: "ALTER TABLE dbo.T ADD X int;"},
		{Role: change.RoleChange, About: "Second", SQL: "ALTER TABLE dbo.Bad ADD Y int;"},
	}}
	outcome := w.engine.RunKeptPlan(context.Background(), keep(t, w, "sales", plan))
	if outcome.State != api.OutcomePartly || states(outcome) != "done failed" {
		t.Fatalf("outcome %+v", outcome)
	}
}

// A script-only plan is never run, and text the gate refuses is never sent.
func TestOnlyDirectPlansRunThroughTheGate(t *testing.T) {
	w := newWorld(t)
	script := structurePlan("ALTER TABLE dbo.T ADD X int;")
	script.Mark, script.Why = change.ScriptOnly, "It rebuilds the table."
	if outcome := w.engine.RunKeptPlan(context.Background(), keep(t, w, "sales", script)); outcome.State != api.OutcomeRefused {
		t.Errorf("a script-only plan ran: %+v", outcome)
	}
	elsewhere := structurePlan("ALTER TABLE Prod.dbo.T ADD X int;")
	if outcome := w.engine.RunKeptPlan(context.Background(), keep(t, w, "sales", elsewhere)); outcome.State != api.OutcomeRefused {
		t.Errorf("a plan that names a read-only database ran: %+v", outcome)
	}
	if w.opened != 0 {
		t.Errorf("sessions opened: %d", w.opened)
	}
}

// Nobody reads the outcome once the one who asked is gone, such as a window
// that crashed: the change stops, and nothing is committed.
func TestPlanStopsWithTheOneWhoAsked(t *testing.T) {
	w := newWorld(t)
	ctx, leave := context.WithCancel(context.Background())
	w.set(func() {
		w.before = func(running context.Context, text string) error {
			if !strings.HasPrefix(text, "ALTER") {
				return nil
			}
			leave()
			select {
			case <-running.Done():
				return running.Err()
			case <-time.After(3 * time.Second):
				return nil // it runs on
			}
		}
	})
	outcome := w.engine.RunKeptPlan(ctx, keep(t, w, "sales", structurePlan("ALTER TABLE dbo.T ADD X int;")))
	if outcome.State != api.OutcomeRolledBack || w.count("COMMIT TRANSACTION;") != 0 {
		t.Fatalf("outcome %+v, sent %q", outcome, w.sent)
	}
	if _, err := w.lastSession.Place(context.Background()); err == nil {
		t.Error("the plan's session stays open")
	}
}
