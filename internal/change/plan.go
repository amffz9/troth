package change

import m "troth/internal/model"

// Mark says how an operation is done on an engine (design X22).
type Mark string

const (
	// Direct: Troth can run it, after the user has read the plan.
	Direct Mark = "direct"
	// ScriptOnly: Troth writes the script, and the user runs it if they want
	// to. There is no Run for it.
	ScriptOnly Mark = "script"
	// Unsupported: Troth writes nothing for it.
	Unsupported Mark = "unsupported"
)

// Support is what an engine does with one operation, and a note on it.
type Support struct {
	Kind Kind `json:"kind"`
	// Title is the operation in words, such as "Add a column"; Words has them.
	Title string `json:"title,omitempty"`
	Mark  Mark   `json:"mark"`
	Note  string `json:"note,omitempty"`
}

// Role says what a step is for, so that its outcome can be told in words.
type Role string

const (
	// RoleBegin opens the transaction and checks that the object is still the
	// one the plan was made from. A failure here means that nothing changed.
	RoleBegin Role = "begin"
	// RoleChange changes something.
	RoleChange Role = "change"
	// RoleCommit keeps what the steps in the transaction did.
	RoleCommit Role = "commit"
)

// Step is one batch, exactly as it would be sent.
type Step struct {
	Role  Role   `json:"role"`
	About string `json:"about"` // what it does, in words
	SQL   string `json:"sql"`
	// InTransaction is set for a step that runs in the one transaction of the
	// plan. A step without it is kept by the server once it has run.
	InTransaction bool `json:"inTransaction"`
}

// Plan is a change written out for one engine, before anything is sent.
type Plan struct {
	Title string `json:"title"`
	Mark  Mark   `json:"mark"`
	// Why says why the plan is a script only, or unsupported.
	Why string `json:"why,omitempty"`
	// Warnings say what can be lost or what will fail, in plain words. They
	// come before the script wherever it is shown.
	Warnings []string `json:"warnings"`
	Steps    []Step   `json:"steps"`
	// Script is every step together, as it can be pasted into a query.
	Script string `json:"script"`
	// Reverse is a script that puts back what the plan changes, where the
	// plan itself loses nothing. It is not an undo: it is a new change.
	Reverse     string `json:"reverse,omitempty"`
	ReverseNote string `json:"reverseNote,omitempty"`
}

// Problem is something wrong with the inputs, at the field it is about.
// Field is the input's JSON name, with the index of a list item where there
// is one: "name", "columns.2.type", "refColumns".
type Problem struct {
	Field string `json:"field"`
	Text  string `json:"text"`
}

// Current is the structure a plan is made from: the table as it was read,
// and the foreign keys that touch it from the names read with it.
type Current struct {
	Database     string          // its name, for the words of the plan
	Detail       *m.ObjectDetail // the table; nil for CreateTable
	ForeignKeys  []m.Edge        // that begin at the table
	ReferencedBy []m.Edge        // that point at the table
	Coverage     m.Coverage      // whether the login sees every object
	// ServerVersion is the server's version as it gives it, such as
	// "8.4.3" or "11.4.2-MariaDB"; empty when it is not known. A dialect
	// reads it where versions of an engine want different statements.
	ServerVersion string
}

// Features are the choices an engine offers in the forms.
type Features struct {
	Schemas bool `json:"schemas"`
	// Actions are the words for ON DELETE and ON UPDATE, the first being
	// what happens when none is chosen.
	Actions     []string `json:"actions"`
	Include     bool     `json:"include"`     // indexes can carry columns
	Filter      bool     `json:"filter"`      // indexes can have a WHERE
	Descending  bool     `json:"descending"`  // index columns can be descending
	Identity    bool     `json:"identity"`    // a column can number new rows
	MaxName     int      `json:"maxName"`     // longest name, in characters
	IdentityFor string   `json:"identityFor"` // what identity is called there, such as IDENTITY or AUTO_INCREMENT
}

// Dialect writes plans for one engine.
type Dialect interface {
	// Engine is one of the model's Engine constants.
	Engine() string
	// Operations says what each Kind is on this engine.
	Operations() []Support
	// Types are suggestions for a column's type. Any other type can be written.
	Types() []string
	Features() Features
	// Plan writes the change out. When the inputs cannot be used it returns
	// the problems and no plan.
	Plan(c Change, at Current) (Plan, []Problem)
}

// SupportOf finds what a dialect does with an operation.
func SupportOf(d Dialect, kind Kind) Support {
	for _, support := range d.Operations() {
		if support.Kind == kind {
			return support
		}
	}
	return Support{Kind: kind, Mark: Unsupported, Note: "Troth does not know this change."}
}

// Scoped is what a change may be planned from: a new table has nothing of
// another table's.
func Scoped(c Change, at Current) Current {
	if c.Kind == CreateTable {
		at.Detail, at.ForeignKeys, at.ReferencedBy = nil, nil, nil
	}
	return at
}
