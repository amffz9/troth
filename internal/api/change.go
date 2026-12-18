package api

import (
	"context"

	"troth/internal/change"
	m "troth/internal/model"
)

// Changes is what the window uses to change a database's structure: tables,
// columns, keys and indexes. Nothing runs until the user has seen the plan,
// with its exact SQL, and pressed Run. A plan is single-use and belongs to
// the database it was made for.
type Changes interface {
	// ChangeOptions says what can be changed in a database and how: what each
	// operation is on its engine, the types to suggest, the tables held for
	// completion, and why changes cannot run there now. It sends nothing.
	ChangeOptions(ctx context.Context, profile m.ProfileID, db m.DatabaseID) (ChangeOptions, error)
	// PlanChange reads the table again and writes the change out. Inputs that
	// cannot be used come back as Problems, with no plan.
	PlanChange(ctx context.Context, profile m.ProfileID, db m.DatabaseID, wanted change.Change) (PlanView, error)
	// RunPlan runs a plan once. It returns when the outcome is known, or is
	// known to be unknown. A plan that ran, or that was refused, is used up.
	RunPlan(ctx context.Context, id PlanID) (PlanOutcome, error)
	// DiscardPlan forgets a plan that will not run.
	DiscardPlan(ctx context.Context, id PlanID) error
}

// PlanID names a plan that can run.
type PlanID string

// ChangeOptions are the choices of the change forms for one database.
type ChangeOptions struct {
	Engine     string `json:"engine"`
	EngineName string `json:"engineName"`
	Connection string `json:"connection"`
	Database   string `json:"database"`
	// Refused says why no change can run in the database now, such as that it
	// is read-only in Troth. Plans can still be written and copied.
	Refused       string           `json:"refused,omitempty"`
	Runs          bool             `json:"runs"` // Troth runs this engine's plans
	Operations    []change.Support `json:"operations"`
	Types         []string         `json:"types"`
	Features      change.Features  `json:"features"`
	DefaultSchema string           `json:"defaultSchema"`
	Schemas       []string         `json:"schemas"`
	// Tables are those held for the database, for completing names.
	Tables []ChangeTable `json:"tables"`
}

// ChangeTable is a table that a foreign key can point at.
type ChangeTable struct {
	Schema  string   `json:"schema"`
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
	// Primary is the primary key's columns, which a foreign key points at
	// unless another key is chosen; empty when it has none or it is not known.
	Primary []string `json:"primary"`
}

// PlanView is a change written out for review. The script is exactly what
// runs. Warnings are shown before it.
type PlanView struct {
	ID         PlanID `json:"id,omitempty"` // empty when there is no plan to run
	Title      string `json:"title"`
	Connection string `json:"connection"`
	Server     string `json:"server"` // the server's own name, as it gave it
	Database   string `json:"database"`
	Engine     string `json:"engine"`
	// Mark says whether Troth runs it, writes a script only, or does not
	// know how; Why says why it is not run.
	Mark change.Mark `json:"mark"`
	Why  string      `json:"why,omitempty"`
	// CanRun is set when Run may be pressed now; NoRun says why not.
	CanRun      bool             `json:"canRun"`
	NoRun       string           `json:"noRun,omitempty"`
	Warnings    []string         `json:"warnings"`
	Steps       []change.Step    `json:"steps"`
	Script      string           `json:"script"`
	Reverse     string           `json:"reverse,omitempty"`
	ReverseNote string           `json:"reverseNote,omitempty"`
	Problems    []change.Problem `json:"problems"`
	// ReadAt is when the table the plan was made from was read.
	ReadAt string `json:"readAt,omitempty"`
}

// OutcomeState is how a run ended (design X27).
type OutcomeState string

const (
	// OutcomeRefused: nothing was sent that changes anything.
	OutcomeRefused OutcomeState = "refused"
	// OutcomeRolledBack: a step failed and everything was taken back.
	OutcomeRolledBack OutcomeState = "rolled-back"
	OutcomeCommitted  OutcomeState = "committed"
	// OutcomePartly: some steps are kept and others are not.
	OutcomePartly OutcomeState = "partly-committed"
	// OutcomeUnknown: the connection ended before the server said. Troth
	// does not try again by itself.
	OutcomeUnknown OutcomeState = "unknown"
)

// StepState is what became of one step.
type StepState string

const (
	StepDone       StepState = "done"
	StepFailed     StepState = "failed"
	StepRolledBack StepState = "rolled-back" // done, then taken back
	StepNotRun     StepState = "not-run"
	StepUnknown    StepState = "unknown"
)

// PlanOutcome is what a run did.
type PlanOutcome struct {
	State   OutcomeState `json:"state"`
	Summary string       `json:"summary"`
	// Replan is set when the table is not what the plan was made from: a new
	// plan, from the table as it is now, is the way on.
	Replan   bool          `json:"replan"`
	Steps    []StepOutcome `json:"steps"`
	Database string        `json:"database"`
	// Refreshed says what was read again after the change, or why it could
	// not be.
	Refreshed string `json:"refreshed,omitempty"`
}

// StepOutcome is one step's end, with what the server said about it.
type StepOutcome struct {
	About    string    `json:"about"`
	State    StepState `json:"state"`
	Messages []string  `json:"messages"`
}
