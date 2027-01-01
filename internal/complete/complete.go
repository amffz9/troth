package complete

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"troth/internal/api"
	"troth/internal/sqltext"
)

// maxItems is how many suggestions are returned. More than that nobody reads.
const maxItems = 300

// At returns the suggestions for one place of a text.
func At(wanted api.CompletionWanted, catalog Catalog) api.Completion {
	catalog = catalog.prepared()
	d := catalog.Dialect
	a := &answer{catalog: catalog, own: catalog.own(), d: d, words: wordsOf(d), fullNames: wanted.FullNames, lowerCase: writesLowerCase(d, wanted.Text)}
	a.place = find(d, wanted.Text, sqltext.ByteAt(wanted.Text, wanted.At))
	if a.own != nil {
		a.movedTo = databaseOfUse(d, wanted.Text, a.place.from, a.own.Name)
		a.scope = a.findScope()
		a.fill()
	}
	a.Expected = a.place.expects.words()
	a.From, a.To = sqltext.UnitsAt(wanted.Text, a.place.from), sqltext.UnitsAt(wanted.Text, a.place.to)
	a.finish()
	return a.Completion
}

// answer collects suggestions.
type answer struct {
	api.Completion
	catalog   Catalog
	own       *Database
	d         *sqltext.Dialect
	words     *wordSet
	place     place
	scope     scope
	fullNames bool
	lowerCase bool // keywords follow the hand that writes
	// movedTo is the database of a USE above the cursor, if it is another one
	// than the tab's. Whether that USE will have run is not known: somebody can
	// run only a part of the text.
	movedTo string
	ranks   []float64
	// routines is where each routine's name was offered (overloads.go).
	routines map[string]int
}

// Ranks of the groups: the lowest is shown first. Within a group a better match
// comes first, and then the order in which things were offered, which for
// columns is that of the table.
const (
	rankExact   = 1 // the one thing that belongs here
	rankFirst   = 2
	rankUsual   = 3
	rankOther   = 4
	rankAside   = 6 // aliases, schemas, databases
	rankKeyword = 8

	scatteredLater = 4 // added for letters found here and there
)

// offer adds a suggestion if its name fits what was typed. The label can say
// more than the name.
func (a *answer) offer(rank float64, name string, item api.Suggestion) {
	score, fits := fit(name, a.place.typed)
	if !fits {
		return
	}
	if score == fitScattered {
		rank += scatteredLater
	}
	if item.Facts == nil {
		item.Facts = []string{}
	}
	a.Items = append(a.Items, item)
	a.ranks = append(a.ranks, rank+float64(score)/10)
}

func (a *answer) note(text string) {
	if !slices.Contains(a.Notes, text) {
		a.Notes = append(a.Notes, text)
	}
}

func (a *answer) leaveOut(what, reason string) {
	a.Left = append(a.Left, api.LeftOut{What: what, Reason: reason})
}

// finish sorts the suggestions and leaves no list nil.
func (a *answer) finish() {
	order := make([]int, len(a.Items))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(x, y int) int { return cmp.Compare(a.ranks[x], a.ranks[y]) })
	items := make([]api.Suggestion, 0, len(order))
	for _, i := range order {
		items = append(items, a.Items[i])
	}
	if len(items) > maxItems {
		a.More = len(items) - maxItems
		items = items[:maxItems]
	}
	a.Items = items
	if a.Notes == nil {
		a.Notes = []string{}
	}
	if a.Left == nil {
		a.Left = []api.LeftOut{}
	}
}

// How well a name fits what was typed.
const (
	fitExact     = 0
	fitStart     = 1 // the name begins with it
	fitWord      = 2 // a word in the name does: "id" in CustomerId
	fitInside    = 3
	fitScattered = 4 // its letters appear in this order: "oi" in OrderId
)

func fit(name, typed string) (score int, fits bool) {
	if typed == "" {
		return fitStart, true
	}
	lowName, lowTyped := strings.ToLower(name), strings.ToLower(typed)
	at := strings.Index(lowName, lowTyped)
	switch {
	case lowName == lowTyped:
		return fitExact, true
	case at == 0:
		return fitStart, true
	case at > 0 && beginsWord(name, lowName, at):
		return fitWord, true
	case at > 0:
		return fitInside, true
	}
	rest := []rune(lowTyped)
	isOneLetter := len(rest) == 1
	for _, char := range lowName {
		if len(rest) > 0 && char == rest[0] {
			rest = rest[1:]
		}
	}
	return fitScattered, len(rest) == 0 && !isOneLetter
}

func beginsWord(name, lowName string, at int) bool {
	if strings.IndexByte("._ ", lowName[at-1]) >= 0 {
		return true
	}
	// Positions are the same in both only if lowering changed no length.
	return len(name) == len(lowName) && unicode.IsUpper(rune(name[at]))
}

// writesLowerCase reports a text whose first keyword is in small letters.
func writesLowerCase(d *sqltext.Dialect, text string) bool {
	for _, token := range d.Tokens(text) {
		if token.IsKeyword() && len(token.Text) > 2 {
			return token.Text == strings.ToLower(token.Text)
		}
	}
	return false
}

// fill offers what belongs at the place.
func (a *answer) fill() {
	clause := a.place.state.Clause
	switch a.place.expects {
	case statementStart:
		a.keywords(a.words.start, rankExact)
	case somethingUnknown:
		a.keywords(a.words.any, rankExact)
		a.leaveOut("Tables and columns", "Troth cannot place the text here, so it offers keywords only.")
	case afterSource:
		// An alias can be typed here too. A single letter is one, rather than
		// the beginning of a keyword.
		if len(a.place.typed) != 1 {
			a.keywords(a.words.source, rankExact)
		}
	case afterValue:
		a.keywords(a.words.afterValue[clause], rankExact)
	case databaseName:
		a.databases(rankFirst, ";")
	case procedureName:
		a.procedures()
	case tableName:
		a.tables()
	case insertColumn:
		a.insertColumns()
	case memberName:
		a.members()
	case joinCondition:
		a.joinConditions()
		a.columns()
	case columnName:
		a.columns()
		if a.place.typed != "" {
			a.keywords(a.words.inside[clause], rankKeyword)
			a.builtIns()
		}
	case columnList:
		a.starList()
	case typeName:
		for _, name := range a.words.types {
			a.offer(rankFirst, name, api.Suggestion{Kind: api.SuggestType, Label: name, Insert: name})
		}
	}
}

func (a *answer) keywords(words []string, rank float64) {
	for _, word := range words {
		word = a.cased(word)
		a.offer(rank, word, api.Suggestion{Kind: api.SuggestKeyword, Label: word, Insert: word + " "})
	}
}

// cased writes a keyword as the text around it does.
func (a *answer) cased(word string) string {
	if a.lowerCase {
		return strings.ToLower(word)
	}
	return word
}
