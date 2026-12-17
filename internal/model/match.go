package model

import "strings"

// Match says how well a name fits what somebody searches for. Lower is better.
type Match int

const (
	MatchExact Match = iota
	MatchStart
	MatchInside
	NoMatch
)

// Matches is the number of kinds of match, for a list of each.
const Matches = int(NoMatch)

// MatchName compares without regard to capitals. needle is in small letters.
func MatchName(name, needle string) Match {
	name = strings.ToLower(name)
	switch {
	case name == needle:
		return MatchExact
	case strings.HasPrefix(name, needle):
		return MatchStart
	case strings.Contains(name, needle):
		return MatchInside
	}
	return NoMatch
}

// Match finds an object by its name, or by its name with the schema.
func (o Object) Match(needle string) Match {
	return min(MatchName(o.Name, needle), MatchName(o.Schema+"."+o.Name, needle))
}
