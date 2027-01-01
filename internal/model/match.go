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
// A needle of several words, parted by spaces, % or *, fits a name that holds
// them all: "tbl%pos", "tbl pos" and "pos tbl" each find tblPositions.
func MatchName(name, needle string) Match {
	name = strings.ToLower(name)
	switch {
	case name == needle:
		return MatchExact
	case strings.HasPrefix(name, needle):
		return MatchStart
	case strings.Contains(name, needle):
		return MatchInside
	case !strings.ContainsAny(needle, wordBreaks):
		return NoMatch
	}
	words := SearchWords(needle)
	switch len(words) {
	case 0:
		return NoMatch
	case 1:
		return MatchName(name, words[0]) // "tbl%" is tbl
	}
	for _, word := range words {
		if !strings.Contains(name, word) {
			return NoMatch
		}
	}
	return MatchInside
}

// wordBreaks part the words of a search.
const wordBreaks = " %*"

// SearchWords are the words of a search, without what parts them.
func SearchWords(needle string) []string {
	return strings.FieldsFunc(needle, func(r rune) bool { return strings.ContainsRune(wordBreaks, r) })
}

// Match finds an object by its name, or by its name with the schema.
func (o Object) Match(needle string) Match {
	return min(MatchName(o.Name, needle), MatchName(o.Schema+"."+o.Name, needle))
}

// Label is how an object is named to a person. Overloaded routines share
// their name, so a routine's identity arguments, kept in its key's
// Signature, follow it in parentheses. Text that is inserted into SQL uses
// Name alone.
func (o Object) Label() string {
	if (o.Key.Class == ClassFunction || o.Key.Class == ClassProcedure) && o.Key.Signature != "" {
		return o.Name + "(" + o.Key.Signature + ")"
	}
	return o.Name
}
