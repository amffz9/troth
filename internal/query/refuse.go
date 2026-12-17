package query

import (
	"fmt"
	"strings"

	"troth/internal/api"
	"troth/internal/sqltext"
)

// refusals returns what in a text stops it from being sent. Every way of
// running goes through this, with the text exactly as it would be sent.
// Positions are bytes in that text.
func refusals(target Target, mode api.TransactionMode, text string) []sqltext.Finding {
	var findings []sqltext.Finding
	live := isLive(target.Environment)
	if live {
		findings = sqltext.OnlyReads(text)
	}
	for _, name := range sqltext.DatabaseNames(text) {
		reason := ""
		if name.Server {
			reason = "Troth does not follow names on another server."
		} else {
			reason = neighbourRefusal(target, name.Name)
		}
		if reason != "" {
			findings = append(findings, sqltext.Finding{Start: name.Token.Start, End: name.Token.End, Message: reason})
		}
	}
	if !live && mode != api.KeepAtOnce {
		findings = append(findings, keptUnasked(text)...)
	}
	return findings
}

// neighbourRefusal says why a query of this tab may not name a database of the
// server, or returns an empty text.
func neighbourRefusal(target Target, name string) string {
	meant := databasesNamed(target.Neighbours, name)
	if len(meant) == 0 {
		return fmt.Sprintf("%s lists no database %s, so Troth cannot tell whether this is allowed.", target.Connection, name)
	}
	for _, neighbour := range meant {
		switch {
		case neighbour.ID == target.Ref.ID:
		case neighbour.Unusable != "":
			return fmt.Sprintf("%s cannot be used now. %s", neighbour.Name, neighbour.Unusable)
		case isLive(neighbour.Environment):
			state := "live"
			if neighbour.Environment == "" {
				state = "not set, and treated as live"
			}
			return fmt.Sprintf("%s is %s. A query for %s may not reach it.", neighbour.Name, state, target.Ref.Name)
		}
	}
	return ""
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
func keptUnasked(text string) []sqltext.Finding {
	var findings []sqltext.Finding
	for _, batch := range sqltext.Batches(text) {
		for _, late := range transactionsIn(batch).late {
			first := late.change.Tokens[0]
			findings = append(findings, sqltext.Finding{Start: first.Start, End: first.End,
				Message: fmt.Sprintf("The %s in this batch can end the transaction before this change, which would then be kept at once. Put GO between them, or choose “Keep each change at once”.", late.end.First)})
		}
	}
	return findings
}
