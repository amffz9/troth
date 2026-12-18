package complete

import (
	"troth/internal/api"
	m "troth/internal/model"
)

// PostgreSQL keeps one name for several routines that differ in their
// arguments; each comes with its argument list in Key.Signature. What is
// written in SQL is the name alone, so it is offered once, and the argument
// lists of all of them go in its Facts.

// routineKey names a routine's name in one database, apart from its arguments.
func routineKey(database *Database, object m.Object) string {
	return database.Name + "\x00" + object.Schema + "\x00" + object.Name + "\x00" + string(object.Key.Class)
}

// isOverload reports a routine whose name was offered already. Its argument
// list is added to that offer instead.
func (a *answer) isOverload(database *Database, object m.Object) bool {
	if object.Key.Signature == "" || (object.Key.Class != m.ClassFunction && object.Key.Class != m.ClassProcedure) {
		return false
	}
	at, seen := a.routines[routineKey(database, object)]
	if !seen {
		return false
	}
	if at >= 0 { // -1: the name did not fit what is typed, so nothing was offered
		a.Items[at].Facts = append(a.Items[at].Facts, argumentsOf(object))
	}
	return true
}

// offerRoutine offers a routine, and remembers where, for its overloads.
func (a *answer) offerRoutine(rank float64, database *Database, object m.Object, item api.Suggestion) {
	isRoutine := object.Key.Signature != "" && (object.Key.Class == m.ClassFunction || object.Key.Class == m.ClassProcedure)
	before := len(a.Items)
	if isRoutine {
		item.Facts = append([]string{argumentsOf(object)}, item.Facts...)
	}
	a.offerObject(rank, object, item)
	if !isRoutine {
		return
	}
	if a.routines == nil {
		a.routines = map[string]int{}
	}
	at := -1
	if len(a.Items) > before {
		at = before
	}
	a.routines[routineKey(database, object)] = at
}

func argumentsOf(object m.Object) string { return object.Name + "(" + object.Key.Signature + ")" }
