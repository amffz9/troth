package core

import (
	"fmt"
	"slices"

	m "troth/internal/model"
)

// A catalog read is text that Troth wrote. When the server answers that it
// does not know a column, a view or a function in it, or cannot parse it, the
// likeliest cause is a server of another version than Troth is written for.
// The server's message alone ("Incorrect syntax near '('") does not say so.

// notUnderstoodNumbers are the engines' error numbers for that answer.
var notUnderstoodNumbers = map[string][]int{
	m.EngineSQLServer: {102, 156, 195, 207, 208}, // syntax, syntax at a keyword, no such function, column, object
	m.EngineMySQL:     {1054, 1064, 1146, 1305},  // no such column, syntax, no such table, no such function
}

// notUnderstoodStates are PostgreSQL's codes for it.
var notUnderstoodStates = []string{"42601", "42703", "42883", "42P01"} // syntax, no such column, function, table

// notUnderstoodHint returns a sentence to add to the reason of a failed read
// when the server did not understand the read itself, or "".
func notUnderstoodHint(profile *profileState, err *m.Error) string {
	engine := profile.settings.Engine
	understood := !slices.Contains(notUnderstoodNumbers[engine], err.Code)
	if engine == m.EnginePostgres {
		understood = !slices.Contains(notUnderstoodStates, err.State)
	}
	if understood {
		return ""
	}
	version := ""
	if profile.server != nil && profile.server.Version != "" {
		version = fmt.Sprintf(" (version %s)", profile.server.Version)
	}
	return fmt.Sprintf(" This server%s did not understand a read that Troth wrote, which mostly means its version is "+
		"one Troth is not written for. Please report it with the version and this message.", version)
}
