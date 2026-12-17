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
	if !live && mode == api.AskBeforeKeeping {
		findings = append(findings, keptUnasked(text)...)
	}
	return findings
}

// neighbourRefusal says why a query of this tab may not name a database of the
// server, or returns an empty text.
func neighbourRefusal(target Target, name string) string {
	for _, neighbour := range target.Neighbours {
		if !strings.EqualFold(neighbour.Name, name) {
			continue
		}
		switch {
		case neighbour.ID == target.Ref.ID:
			return ""
		case neighbour.Unusable != "":
			return fmt.Sprintf("%s cannot be used now. %s", neighbour.Name, neighbour.Unusable)
		case isLive(neighbour.Environment):
			state := "live"
			if neighbour.Environment == "" {
				state = "not set, and treated as live"
			}
			return fmt.Sprintf("%s is %s. A query for %s may not reach it.", neighbour.Name, state, target.Ref.Name)
		}
		return ""
	}
	return fmt.Sprintf("%s lists no database %s, so Troth cannot tell whether this is allowed.", target.Connection, name)
}

// keptUnasked finds changes that would be kept at once although the user chose
// to be asked: the text itself ends the transaction, and goes on changing.
func keptUnasked(text string) []sqltext.Finding {
	var findings []sqltext.Finding
	for _, batch := range sqltext.Batches(text) {
		ended := false
		for _, statement := range batch.Statements {
			switch {
			case statement.First == "ROLLBACK" && !namesSavepoint(statement):
				ended = true
			case beginsTransaction(statement):
				ended = false
			case ended && statement.MayChange():
				first := statement.Tokens[0]
				findings = append(findings, sqltext.Finding{Start: first.Start, End: first.End,
					Message: "The ROLLBACK above ends the transaction, so this change would be kept at once. Put GO before it, or choose “Keep each change at once”."})
				ended = false
			}
		}
	}
	return findings
}

// beginsTransaction reports BEGIN TRANSACTION, as opposed to BEGIN ... END.
func beginsTransaction(statement sqltext.Statement) bool {
	return statement.First == "BEGIN" && len(statement.Tokens) > 1 && statement.Tokens[1].Is("TRAN", "TRANSACTION", "DISTRIBUTED")
}

// namesSavepoint reports ROLLBACK TRANSACTION name, which can go back to a
// savepoint and leave the transaction open.
func namesSavepoint(statement sqltext.Statement) bool { return len(statement.Tokens) > 2 }

// needsTransaction reports a batch in which something changes outside of any
// transaction that the batch itself begins.
func needsTransaction(batch sqltext.Batch) bool {
	depth := 0
	for _, statement := range batch.Statements {
		switch {
		case beginsTransaction(statement):
			depth++
		case statement.First == "COMMIT" || statement.First == "ROLLBACK":
			depth = max(0, depth-1)
		case depth == 0 && statement.MayChange() && !onlyReports(statement):
			return true
		}
	}
	return false
}

// reportingProcedures are procedures of SQL Server that only show something. No
// transaction is opened for them.
var reportingProcedures = map[string]bool{"sp_help": true, "sp_helptext": true, "sp_helpindex": true, "sp_helpconstraint": true,
	"sp_helpdb": true, "sp_helpfile": true, "sp_who": true, "sp_who2": true, "sp_lock": true, "sp_columns": true, "sp_tables": true,
	"sp_depends": true, "sp_spaceused": true, "sp_describe_first_result_set": true}

func onlyReports(statement sqltext.Statement) bool {
	for _, token := range statement.Tokens {
		if token.Is("EXEC", "EXECUTE") {
			continue
		}
		return reportingProcedures[strings.ToLower(token.Name)]
	}
	return false
}
