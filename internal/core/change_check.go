package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"

	"troth/internal/change"
	m "troth/internal/model"
)

// What "the table is still the one the plan was made from" means where the
// plan itself cannot check it (query.KeptPlan.Check). SQL Server and
// PostgreSQL plans check in their first step, under a lock. SQLite and MySQL
// have no way to say it in their SQL, so the table is read again, as for the
// window, and its definition compared with the one the plan was made from:
// SQLite's after the plan holds the file's write lock, MySQL's just before
// the first statement.

func (c *Core) tableCheck(engine string, profileID m.ProfileID, key m.ObjectKey, read *m.ObjectDetail) func(context.Context) string {
	if read == nil || (engine != m.EngineMySQL && engine != m.EngineSQLite) {
		return nil
	}
	want := definitionOf(read)
	shown := change.Shown(read.Object.Schema, read.Object.Name)
	return func(ctx context.Context) string {
		view, err := c.readDetail(ctx, profileID, key, false, byUser)
		switch {
		case err != nil:
			return "Troth could not read " + shown + " again to see that it is unchanged: " + sentenceOf(err)
		case freshlyRead(view) != "":
			return freshlyRead(view)
		case definitionOf(view.Detail) != want:
			return shown + " has changed since the plan was made."
		}
		return ""
	}
}

// definitionOf sums up what a plan is written from: the table's name, its
// columns, keys, indexes, checks, triggers and foreign keys. Properties are
// left out, as they hold counts that change with the rows.
func definitionOf(detail *m.ObjectDetail) string {
	text, _ := json.Marshal(struct {
		Schema, Name, ID string
		Columns          []m.Column
		Indexes          []m.Index
		Checks           []m.Check
		Triggers         []m.Trigger
		ForeignKeys      []m.ForeignKeyID
		NotShown         []string
	}{detail.Object.Schema, detail.Object.Name, detail.Object.Key.ID, detail.Columns, detail.Indexes, detail.Checks, detail.Triggers, detail.ForeignKeys, detail.NotShown})
	sum := sha256.Sum256(text)
	return string(sum[:])
}
