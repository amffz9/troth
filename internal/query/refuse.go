package query

import (
	"fmt"
	"strings"

	"troth/internal/api"
	"troth/internal/sqltext"
)

// refusals returns what in a text stops it from being sent. Every way of
// running goes through this, with the text exactly as it would be sent.
// Positions are bytes in that text. open is set when the tab holds a
// transaction open.
func refusals(target Target, mode api.TransactionMode, open bool, text string) []sqltext.Finding {
	var findings []sqltext.Finding
	d := target.dialect().Text()
	live := target.ReadOnly
	if live {
		findings = d.OnlyReads(text)
	}
	for _, name := range d.DatabaseNames(text) {
		reason, readOnly := "", false
		if name.Server {
			reason = "Troth does not follow names on another server."
		} else {
			reason, readOnly = neighbourRefusal(target, name.Name)
		}
		// Reading another database of the server is the server's to allow. A
		// text that also changes something could change it there, and Troth
		// cannot tell which statement would: so with a read-only database in
		// it, the whole text may only read.
		if reason == "" && readOnly && !live {
			if changing := d.OnlyReads(text); len(changing) > 0 {
				reason = fmt.Sprintf("%s is read-only, so a text that names it may only read. Run the statements that change data on their own.", name.Name)
				findings = append(findings, changing...)
				live = true // said once
			}
		}
		if reason != "" {
			findings = append(findings, sqltext.Finding{Start: name.Token.Start, End: name.Token.End, Message: reason})
		}
	}
	if d == sqltext.SQLite {
		findings = append(findings, fileRefusals(target, text)...)
	}
	if !target.ReadOnly && mode != api.KeepAtOnce {
		findings = append(findings, keptUnasked(d, text, open)...)
	}
	return findings
}

// neighbourRefusal says why a query of this tab may not name a database of the
// server, or returns an empty text. It also reports whether a database that
// the name can mean is read-only.
func neighbourRefusal(target Target, name string) (reason string, readOnly bool) {
	meant := databasesNamed(target.Neighbours, name)
	if len(meant) == 0 {
		return fmt.Sprintf("%s lists no database %s, so Troth cannot tell whether this is allowed.", target.Connection, name), false
	}
	for _, neighbour := range meant {
		switch {
		case neighbour.ID == target.Ref.ID:
		case neighbour.Unusable != "":
			return fmt.Sprintf("%s cannot be used now. %s", neighbour.Name, neighbour.Unusable), false
		case neighbour.ReadOnly:
			readOnly = true
		}
	}
	return "", readOnly
}

// databasesNamed returns the databases that a name can mean. Whether capitals
// count depends on the server: one with both App and app takes each name as it
// is written. Where none is written like that, all that come close are meant.
func databasesNamed(neighbours []Neighbour, name string) []Neighbour {
	var similar []Neighbour
	for _, neighbour := range neighbours {
		if neighbour.Name == name {
			return []Neighbour{neighbour}
		}
		if strings.EqualFold(neighbour.Name, name) {
			similar = append(similar, neighbour)
		}
	}
	return similar
}

// keptUnasked finds changes that would be kept at once although the user chose
// to be asked: the text itself ends the transaction, and goes on changing.
func keptUnasked(d *sqltext.Dialect, text string, open bool) []sqltext.Finding {
	var findings []sqltext.Finding
	apart := "Put GO between them"
	if !d.IsTSQL() {
		apart = "Run them one after the other"
	}
	for _, batch := range d.Batches(text) {
		use := transactionsIn(batch)
		for _, late := range use.late {
			first := late.change.Tokens[0]
			findings = append(findings, sqltext.Finding{Start: first.Start, End: first.End,
				Message: fmt.Sprintf("The %s in this batch can end the transaction before this change, which would then be kept at once. %s, or choose “Keep each change at once”.", late.end.First, apart)})
		}
		// MySQL would commit the transaction under way, unasked.
		committing := use.inOpen
		if committing == nil && open {
			committing = use.atOnce
			if committing == nil {
				committing = use.restart
			}
		}
		if committing != nil {
			first := committing.Tokens[0]
			if beginsTransaction(*committing) {
				findings = append(findings, sqltext.Finding{Start: first.Start, End: first.End, Message: "MySQL commits the open transaction before starting another. Commit or roll back first."})
				continue
			}
			findings = append(findings, sqltext.Finding{Start: first.Start, End: first.End,
				Message: fmt.Sprintf("MySQL commits the open transaction before %s, and keeps %s at once. Commit or roll back first, or choose “Keep each change at once”.", committing.First, committing.First)})
		}
	}
	return findings
}
