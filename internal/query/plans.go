package query

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"troth/internal/api"
	"troth/internal/change"
	"troth/internal/dialect/pgsql"
	"troth/internal/dialect/tsql"
	m "troth/internal/model"
)

// Plans of structure changes (internal/change). The core writes a plan from
// the table as it has just read it, and keeps it here; Run takes it out, so
// that it runs once. A plan belongs to its database: the connection's login
// and the database's generation must be the ones it was made under. It runs
// on a session of its own, which is checked like every query session, after
// every step has passed the gate. That the table is still the one the plan
// was made from is checked as each engine can: SQL Server and PostgreSQL in
// the plan's first step, under a lock held to the end; SQLite by reading the
// table again once that step holds the file's write lock; MySQL, whose
// statements each commit, by reading it again just before the first step
// (KeptPlan.Check), which leaves a short time in which it can still change.

// KeptPlan is a plan waiting to run.
type KeptPlan struct {
	ID       api.PlanID
	Profile  m.ProfileID
	Database m.DatabaseID
	// Table is the table the change is about; nil for a new table.
	Table  *m.ObjectKey
	Change change.Change
	Plan   change.Plan
	// Stamp is the table's modification stamp when the plan was made.
	Stamp string
	// Check, if set, reads the table again and says how it differs from what
	// the plan was made from, or returns "". It runs after the step that
	// begins the transaction, or before the first step where there is none.
	Check func(context.Context) string

	session, generation uint64
	made                time.Time
}

const (
	planLife  = 30 * time.Minute
	mostPlans = 50
)

var errNoPlan = errors.New("this plan has run, was put aside or is too old; make it again")

// KeepPlan keeps a plan for a database until it runs, is discarded or grows old.
func (e *Engine) KeepPlan(profile m.ProfileID, db m.DatabaseID, wanted change.Change, plan change.Plan, stamp string, check func(context.Context) string) (api.PlanID, error) {
	target, err := e.host.Target(profile, db)
	if err != nil {
		return "", err
	}
	var random [8]byte
	rand.Read(random[:]) // never fails
	kept := &KeptPlan{ID: api.PlanID("plan" + hex.EncodeToString(random[:])), Profile: profile, Database: db, Table: wanted.Table, Change: wanted, Plan: plan, Stamp: stamp, Check: check,
		session: target.Session, generation: target.Generation, made: e.host.Now()}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return "", errClosed
	}
	if e.plans == nil {
		e.plans = map[api.PlanID]*KeptPlan{}
	}
	e.forgetOldPlansLocked()
	if len(e.plans) >= mostPlans {
		var oldest *KeptPlan
		for _, other := range e.plans {
			if oldest == nil || other.made.Before(oldest.made) {
				oldest = other
			}
		}
		delete(e.plans, oldest.ID)
	}
	e.plans[kept.ID] = kept
	return kept.ID, nil
}

func (e *Engine) forgetOldPlansLocked() {
	now := e.host.Now()
	for id, plan := range e.plans {
		if now.Sub(plan.made) > planLife {
			delete(e.plans, id)
		}
	}
}

// TakePlan takes a plan out, so that it can run once.
func (e *Engine) TakePlan(id api.PlanID) (*KeptPlan, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.forgetOldPlansLocked()
	kept, ok := e.plans[id]
	if !ok {
		return nil, errNoPlan
	}
	delete(e.plans, id)
	return kept, nil
}

// DiscardPlan forgets a plan (api.Changes).
func (e *Engine) DiscardPlan(ctx context.Context, id api.PlanID) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.plans, id)
	return nil
}

// ChangeRefusal says why no change can run in a database now, or returns "".
// It is the gate's first question, as for a query: a read-only database
// takes no change, whatever the login may do.
func (e *Engine) ChangeRefusal(profile m.ProfileID, db m.DatabaseID) string {
	target, err := e.host.Target(profile, db)
	if err != nil {
		return sentence(err.Error())
	}
	return e.changeRefusal(target)
}

func (e *Engine) changeRefusal(target Target) string {
	switch {
	case target.Unusable != "":
		return target.Unusable
	case target.ReadOnly:
		return fmt.Sprintf("%s is read-only in Troth, so no change of its structure runs there. Allow changes for it first; the script can still be copied.", target.Ref.Name)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if right := e.right(target); !right.Allow {
		return right.Reason
	}
	return ""
}

// KeptRefusal asks the gate whether a plan that was taken out may run now,
// without sending anything. Replan is set when a new plan is the way on.
func (e *Engine) KeptRefusal(kept *KeptPlan) (why string, replan bool) {
	run := &planRun{engine: e, kept: kept}
	_, why = run.check()
	return why, run.outcome.Replan
}

// RunKeptPlan runs a plan that was taken out. Its outcome is one of those of
// design X27; it never tries again by itself. It stops when ctx ends, since
// nobody is there then to read the outcome: the server takes back what was not
// committed.
func (e *Engine) RunKeptPlan(ctx context.Context, kept *KeptPlan) api.PlanOutcome {
	run := &planRun{engine: e, kept: kept}
	run.outcome.Steps = make([]api.StepOutcome, len(kept.Plan.Steps))
	for i, step := range kept.Plan.Steps {
		run.outcome.Steps[i] = api.StepOutcome{About: step.About, State: api.StepNotRun, Messages: []string{}}
	}
	target, why := run.check()
	if why != "" {
		return run.refuse(why)
	}
	run.outcome.Database = target.Ref.Name
	session, place, err := e.host.OpenSession(ctx, target, m.QueryOptions{})
	if err != nil {
		return run.refuse(wordsOf(err) + " Nothing was sent.")
	}
	defer session.Close()
	if place.Transactions > 0 {
		return run.refuse("The new session holds a transaction already, so Troth sent nothing.")
	}
	run.session = session
	work, stop := context.WithCancel(ctx)
	defer stop()
	defer context.AfterFunc(e.root, stop)()
	run.ctx = work
	return run.steps()
}

// planRun is one run of a plan.
type planRun struct {
	engine    *Engine
	kept      *KeptPlan
	session   m.QuerySession
	ctx       context.Context
	outcome   api.PlanOutcome
	keptAlone int // steps outside the transaction that the server has kept
}

// check asks whether the plan may run, at the gate, before a session opens.
func (r *planRun) check() (Target, string) {
	plan := r.kept.Plan
	if plan.Mark != change.Direct {
		return Target{}, "Troth does not run this plan: " + strings.TrimSuffix(plan.Why, ".") + ". Copy the script instead."
	}
	target, err := r.engine.host.Target(r.kept.Profile, r.kept.Database)
	if err != nil {
		return Target{}, sentence(err.Error()) + " Nothing was sent."
	}
	r.outcome.Database = target.Ref.Name
	if target.Session != r.kept.session || target.Generation != r.kept.generation {
		r.outcome.Replan = true
		return target, "The connection or the database has changed since this plan was made, so it does not run. Make the plan again."
	}
	if why := r.engine.changeRefusal(target); why != "" {
		return target, why
	}
	for _, step := range plan.Steps {
		for _, finding := range refusals(target, api.KeepAtOnce, false, step.SQL) {
			return target, finding.Message + " Nothing was sent."
		}
	}
	return target, ""
}

// checkTable reads the table again (KeptPlan.Check), and says why the plan
// must not go on.
func (r *planRun) checkTable() string {
	if r.kept.Check == nil || r.kept.Table == nil {
		return ""
	}
	if differs := r.kept.Check(r.ctx); differs != "" {
		r.outcome.Replan = true
		return strings.TrimSuffix(differs, ".") + ". Nothing was changed; make the plan again from the table as it is now."
	}
	return ""
}

func (r *planRun) refuse(why string) api.PlanOutcome {
	r.outcome.State, r.outcome.Summary = api.OutcomeRefused, why
	return r.outcome
}

// steps sends the steps in order, and stops at the first that fails.
func (r *planRun) steps() api.PlanOutcome {
	steps := r.kept.Plan.Steps
	checkAfter := -1 // the step after which the table is read again
	for i, step := range steps {
		if step.Role == change.RoleBegin {
			checkAfter = i
		}
	}
	if checkAfter < 0 {
		if why := r.checkTable(); why != "" {
			return r.refuse(why)
		}
	}
	for i, step := range steps {
		heard := &planHeard{}
		err := r.session.Run(r.ctx, step.SQL, heard)
		r.outcome.Steps[i].Messages = heard.messages
		switch {
		case err != nil && isLost(err) || r.ctx.Err() != nil:
			return r.lost(i, err)
		case err != nil || heard.failed:
			if len(heard.messages) == 0 && err != nil {
				r.outcome.Steps[i].Messages = []string{wordsOf(err)}
			}
			return r.failed(i, heard)
		}
		r.outcome.Steps[i].State = api.StepDone
		if !step.InTransaction {
			r.keptAlone++
		}
		if i == checkAfter {
			if why := r.checkTable(); why != "" {
				r.rollback()
				r.undoTransactionSteps(i + 1)
				r.outcome.Replan = true
				return r.refuse(why)
			}
		}
	}
	r.outcome.State = api.OutcomeCommitted
	r.outcome.Summary = fmt.Sprintf("Done and committed in %s: %s.", r.outcome.Database, r.kept.Plan.Title)
	return r.outcome
}

// lost: the session ended during step i. Before the commit, the server
// rolls back what was open; during it, nobody knows.
func (r *planRun) lost(i int, err error) api.PlanOutcome {
	step := r.kept.Plan.Steps[i]
	r.outcome.Steps[i].State = api.StepUnknown
	why := "The connection ended"
	if err != nil {
		why += ": " + strings.TrimSuffix(wordsOf(err), ".")
	}
	if step.Role == change.RoleCommit || !step.InTransaction {
		r.outcome.State = api.OutcomeUnknown
		r.outcome.Summary = why + ". Whether the server kept the change is not known, and Troth does not try again. Read the table again to see how it is."
		return r.outcome
	}
	r.undoTransactionSteps(i)
	r.outcome.State = api.OutcomeRolledBack
	if r.keptAlone > 0 {
		r.outcome.State = api.OutcomePartly
	}
	r.outcome.Summary = why + " before the commit. The server rolls back what was open when it sees that the connection is gone; nothing of the transaction is kept. Troth does not try again."
	return r.outcome
}

// failed: step i was refused by the server.
func (r *planRun) failed(i int, heard *planHeard) api.PlanOutcome {
	step := r.kept.Plan.Steps[i]
	r.outcome.Steps[i].State = api.StepFailed
	if step.InTransaction {
		r.rollback()
	}
	r.undoTransactionSteps(i)
	said := strings.TrimSuffix(heard.firstError(), ".")
	switch {
	case step.Role == change.RoleBegin && (heard.number == tsql.GuardError || heard.state == pgsql.GuardState):
		r.outcome.Replan = true
		r.outcome.State = api.OutcomeRefused
		r.outcome.Summary = said + ". Make the plan again from the table as it is now."
	case step.Role == change.RoleBegin:
		r.outcome.State = api.OutcomeRefused
		r.outcome.Summary = fmt.Sprintf("The check before the change failed: %s. Nothing was changed.", said)
	case r.keptAlone > 0:
		r.outcome.State = api.OutcomePartly
		r.outcome.Summary = fmt.Sprintf("Step %d failed: %s. The steps before it that the server keeps by themselves stay done.", i+1, said)
	case !step.InTransaction:
		// A statement of its own, such as MySQL's, which commits itself: the
		// server keeps nothing of one that fails.
		r.outcome.State = api.OutcomeRolledBack
		r.outcome.Summary = fmt.Sprintf("Step %d (%s) failed: %s. Nothing was changed.", i+1, step.About, said)
	case step.Role == change.RoleCommit:
		r.outcome.State = api.OutcomeRolledBack
		r.outcome.Summary = fmt.Sprintf("The commit failed: %s. Everything was rolled back; nothing changed.", said)
	default:
		r.outcome.State = api.OutcomeRolledBack
		r.outcome.Summary = fmt.Sprintf("Step %d (%s) failed: %s. Everything was rolled back; nothing changed.", i+1, step.About, said)
	}
	return r.outcome
}

// rollback makes sure that nothing of the transaction stays open: an error
// that the step's CATCH did not take, such as one at compile time, leaves it
// open. Where the server does not answer, closing the session rolls it back.
func (r *planRun) rollback() {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), settleWithin)
	defer cancel()
	place, err := r.session.Place(ctx)
	if err == nil && place.Transactions == 0 {
		return
	}
	if err == nil {
		err = r.session.Rollback(ctx)
	}
	if err != nil {
		r.session.Close()
	}
}

// undoTransactionSteps marks the steps before i that ran in the transaction
// as taken back.
func (r *planRun) undoTransactionSteps(i int) {
	for j := range i {
		if r.kept.Plan.Steps[j].InTransaction && r.outcome.Steps[j].State == api.StepDone {
			r.outcome.Steps[j].State = api.StepRolledBack
		}
	}
}

// planHeard takes in the answer to one step. A step returns no rows that
// matter; what the server says is kept for the outcome.
type planHeard struct {
	messages []string
	failed   bool
	number   int    // of the first error
	state    string // its SQLSTATE, where the engine has one
	said     string // the first error
}

func (h *planHeard) Columns([]m.QueryColumn) {}
func (h *planHeard) Row([]m.QueryValue) bool { return true }
func (h *planHeard) Affected(int64)          {}
func (h *planHeard) Database(string)         {}
func (h *planHeard) Message(message m.QueryMessage) {
	if message.Error && !h.failed {
		h.failed, h.number, h.state, h.said = true, message.Number, message.State, message.Text
	}
	text := message.Text
	switch {
	case !message.Error || message.Number == tsql.GuardError || message.State == pgsql.GuardState:
	case message.Number != 0:
		text = fmt.Sprintf("%s (error %d)", text, message.Number)
	case message.State != "" && !strings.Contains(text, message.State):
		text = fmt.Sprintf("%s (SQLSTATE %s)", text, message.State)
	}
	if !slices.Contains(h.messages, text) {
		h.messages = append(h.messages, text)
	}
}

func (h *planHeard) firstError() string {
	switch {
	case h.said != "":
		return h.said
	case len(h.messages) > 0:
		return h.messages[len(h.messages)-1]
	}
	return "the server did not say why"
}
