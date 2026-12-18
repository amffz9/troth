package tsql

import (
	"fmt"
	"slices"
	"strings"

	"troth/internal/change"
	m "troth/internal/model"
)

// rebuildWithIdentity writes the script that makes an existing column an
// identity column. SQL Server cannot do that in place: the rows are copied
// aside, the table is created anew from what Troth read, the rows are put
// back with their values, and the foreign keys of other tables are added
// again. It is a script without Run (design X23): it is long, it depends on
// everything having been read, and it is for the user to read and run.
func (w *planWriter) rebuildWithIdentity(column m.Column, wanted change.ColumnChange) {
	detail := cloneTable(*w.at.Detail)
	for i := range detail.Columns {
		if detail.Columns[i].Name != column.Name {
			continue
		}
		target := &detail.Columns[i]
		target.Type = strings.TrimSpace(wanted.Type)
		target.Nullable = false
		target.Identity = &m.Identity{Seed: orOne(wanted.AddIdentity.Seed), Increment: orOne(wanted.AddIdentity.Increment)}
		if target.Default.State != m.DefAbsent {
			w.warn(fmt.Sprintf("An identity column has no default, so the default of %s is not created again.", column.Name))
			target.Default, target.DefaultName = m.Definition{State: m.DefAbsent}, ""
		}
	}
	created := CreateTable(Input{Detail: detail, ForeignKeys: w.at.ForeignKeys, Coverage: w.at.Coverage})
	copyName := w.at.Detail.Object.Name + "__troth_copy"
	copied := Qualified(w.at.Detail.Object.Schema, copyName)

	var kept []string // the columns whose values are put back
	for _, each := range detail.Columns {
		switch {
		case each.Computed.State != m.DefAbsent:
		case slices.Contains([]string{"timestamp", "rowversion"}, BaseType(each.Type)):
			w.warn(fmt.Sprintf("%s is a %s column; its values are made anew by the server.", each.Name, BaseType(each.Type)))
		default:
			kept = append(kept, QuoteIdent(each.Name))
		}
	}
	list := strings.Join(kept, ", ")

	var script strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&script, format+"\n", args...) }
	line("%s", commentLine(fmt.Sprintf("SQL Server cannot make an existing column an identity column, so %s is created anew with its rows.", w.shown)))
	line("SET XACT_ABORT ON;")
	line("BEGIN TRANSACTION;")
	line("SELECT * INTO %s FROM %s WITH (TABLOCKX, HOLDLOCK);", copied, w.table)
	var others []m.Edge
	for _, edge := range w.at.ReferencedBy {
		if edge.From.Key != w.at.Detail.Object.Key {
			others = append(others, edge)
			line("ALTER TABLE %s DROP CONSTRAINT %s;", Qualified(edge.From.Schema, edge.From.Name), QuoteIdent(edge.Name))
		}
	}
	line("DROP TABLE %s;", w.table)
	line("GO")
	script.WriteString(created.SQL)
	line("GO")
	line("SET IDENTITY_INSERT %s ON;", w.table)
	line("INSERT INTO %s (%s)\nSELECT %s FROM %s;", w.table, list, list, copied)
	line("SET IDENTITY_INSERT %s OFF;", w.table)
	line("DROP TABLE %s;", copied)
	for _, edge := range others {
		g := &generator{table: Qualified(edge.From.Schema, edge.From.Name)}
		g.addForeignKey(edge)
		for _, body := range g.body {
			if body.isComment {
				w.warn(fmt.Sprintf("Foreign key %s of %s cannot be written again from what Troth read; add it yourself.", edge.Name, edge.From.Name))
				continue
			}
			line("ALTER TABLE %s ADD %s;", g.table, strings.TrimSpace(body.text))
		}
		for _, after := range g.after {
			line("%s", after)
		}
	}
	line("COMMIT TRANSACTION;")
	line("GO")

	w.scriptOnly = fmt.Sprintf("SQL Server cannot make %s an identity column in place. The script creates %s anew and puts its rows back; read it, then run it yourself.",
		column.Name, w.shown)
	w.script = script.String()
	if column.Nullable {
		w.warn(change.NotNull(column.Name, w.shown))
	}
	w.warn(fmt.Sprintf("The rows keep their values in %s; new rows are numbered from after the highest one.", column.Name))
	if len(others) > 0 {
		var names []string
		for _, edge := range others {
			names = append(names, fmt.Sprintf("%s of %s", edge.Name, change.Shown(edge.From.Schema, edge.From.Name)))
		}
		w.warn(fmt.Sprintf("Foreign keys %s are deleted for the time of the script and added again after.", change.Join(names)))
	}
	if len(w.at.Detail.Triggers) > 0 {
		var names []string
		for _, trigger := range w.at.Detail.Triggers {
			names = append(names, trigger.Name)
		}
		w.warn(fmt.Sprintf("Trigger %s goes with the table and is not created again: Troth does not hold its text. Copy it before you run the script.", change.Join(names)))
	}
	w.warn(fmt.Sprintf("Permissions, statistics, extended properties and storage settings of %s are not created again. "+
		"A view or function created WITH SCHEMABINDING on it makes the DROP TABLE fail.", w.shown))
	for _, reason := range created.Incomplete {
		if reason != Subset {
			w.warn("The new table differs from the old one: " + reason + ".")
		}
	}
}

// cloneTable copies a detail so that the copy can be changed.
func cloneTable(detail m.ObjectDetail) m.ObjectDetail {
	detail.Columns = slices.Clone(detail.Columns)
	detail.Indexes = slices.Clone(detail.Indexes)
	detail.Checks = slices.Clone(detail.Checks)
	return detail
}
