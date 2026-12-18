// Package plain holds what the dialects that only write text have in common:
// collecting the steps, warnings and reverse statements of one plan, and
// putting them together as a script. SQL Server's dialect, whose plans run,
// writes its own (internal/dialect/tsql/change.go).
package plain

import (
	"strings"

	"troth/internal/change"
)

// Writer collects one plan.
type Writer struct {
	Change   change.Change
	At       change.Current
	Steps    []change.Step
	Warnings []string
	Problems []change.Problem
	// ScriptOnly says why the plan has no Run. Script, when set, is the whole
	// text, written in one piece instead of as steps.
	ScriptOnly string
	Script     string
	Reverse    []string
	ReverseFor string
}

// Warn adds a warning; an empty one is left out.
func (w *Writer) Warn(text string) {
	if text != "" {
		w.Warnings = append(w.Warnings, text)
	}
}

// Refuse adds a problem with the inputs.
func (w *Writer) Refuse(field, text string) {
	w.Problems = append(w.Problems, change.Problem{Field: field, Text: text})
}

// Add adds a step. inTransaction is false for a statement that the server
// keeps once it has run, whatever comes after.
func (w *Writer) Add(about, sql string, inTransaction bool) {
	w.Steps = append(w.Steps, change.Step{Role: change.RoleChange, About: about, SQL: sql, InTransaction: inTransaction})
}

// Undo adds a statement of the reverse script, and says what it does.
func (w *Writer) Undo(note string, statements ...string) {
	w.Reverse = append(w.Reverse, statements...)
	w.ReverseFor = note
}

// Shape says how an engine's script is put together.
type Shape struct {
	Comment string // what begins a comment line: "--"
	Begin   string // opens a transaction, or "" where the engine keeps each statement
	Commit  string
	// Guard is put at the start of the transaction: statements that stop the
	// script if the table is not what the plan was made from.
	Guard []string
}

// Plan puts the collected steps together.
func (w *Writer) Plan(shape Shape) change.Plan {
	plan := change.Plan{Title: change.Title(w.Change, w.At), Mark: change.Direct, Warnings: w.Warnings}
	if plan.Warnings == nil {
		plan.Warnings = []string{}
	}
	comment := func(text string) string { return shape.Comment + " " + oneLine(text) + "\n" }
	header := comment(plan.Title)
	if w.ScriptOnly != "" {
		plan.Mark, plan.Why = change.ScriptOnly, w.ScriptOnly
		header += comment("Troth does not run this script. Read it, then run it yourself if you want to.")
	}
	if w.Script != "" {
		plan.Steps = []change.Step{{Role: change.RoleChange, About: "The whole script", SQL: w.Script}}
		plan.Script = header + w.Script
		return plan
	}
	var inside, outside []change.Step
	for _, step := range w.Steps {
		if step.InTransaction && shape.Begin != "" {
			inside = append(inside, step)
		} else {
			step.InTransaction = false
			outside = append(outside, step)
		}
	}
	var text strings.Builder
	text.WriteString(header)
	if len(inside) > 0 {
		begin := strings.Join(append([]string{shape.Begin}, shape.Guard...), "\n")
		plan.Steps = append(plan.Steps, change.Step{Role: change.RoleBegin, About: "Begin the transaction and check the table", SQL: begin, InTransaction: true})
		plan.Steps = append(plan.Steps, inside...)
		plan.Steps = append(plan.Steps, change.Step{Role: change.RoleCommit, About: "Commit", SQL: shape.Commit, InTransaction: true})
	}
	if len(outside) > 0 && len(inside) > 0 {
		w.Warnings = append(w.Warnings, "The last steps run after the commit, each kept by the server as soon as it has run.")
		plan.Warnings = w.Warnings
	}
	plan.Steps = append(plan.Steps, outside...)
	for _, step := range plan.Steps {
		if step.About != "" && step.Role == change.RoleChange {
			text.WriteString(comment(step.About))
		}
		text.WriteString(step.SQL + "\n")
	}
	plan.Script = text.String()
	if len(w.Reverse) > 0 && w.ScriptOnly == "" {
		plan.Reverse = comment("Reverse of: "+plan.Title) + comment("This is not an undo. It is a new change; read it before you run it.") +
			strings.Join(w.Reverse, "\n") + "\n"
		plan.ReverseNote = w.ReverseFor
	}
	return plan
}

// oneLine keeps a comment on its line, whatever the text holds.
func oneLine(text string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\r', '\n', '\v', '\f', '\u0085', '\u2028', '\u2029':
			return ' '
		}
		return r
	}, text)
}

// Quoter quotes names in one engine's way.
type Quoter struct{ Open, Close string }

// Name quotes one name, doubling the closing quote inside it.
func (q Quoter) Name(name string) string {
	return q.Open + strings.ReplaceAll(name, q.Close, q.Close+q.Close) + q.Close
}

// Table quotes a table with its schema, or alone without one.
func (q Quoter) Table(schema, name string) string {
	if schema == "" {
		return q.Name(name)
	}
	return q.Name(schema) + "." + q.Name(name)
}

// List quotes names and joins them with commas.
func (q Quoter) List(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = q.Name(name)
	}
	return strings.Join(quoted, ", ")
}

// String writes a text literal in standard SQL.
func String(text string) string { return "'" + strings.ReplaceAll(text, "'", "''") + "'" }

// ExactColumns returns the columns as the table has them.
func ExactColumns(at change.Current, names []string) []string {
	exact := make([]string, len(names))
	for i, name := range names {
		if column, ok := change.FindColumn(at.Detail, name); ok {
			exact[i] = column.Name
		} else {
			exact[i] = name
		}
	}
	return exact
}

// NewName returns the given name, or one made up for the part.
func NewName(given, prefix string, at change.Current, table string, columns []string, max int) string {
	if given != "" {
		return given
	}
	return change.NameFor(prefix, at, table, columns, max)
}

// Action returns an ON DELETE or ON UPDATE clause, or "" for NO ACTION.
func Action(event, action string) string {
	if action == "" || action == "NO ACTION" {
		return ""
	}
	return " ON " + event + " " + action
}
