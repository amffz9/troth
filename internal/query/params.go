package query

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// Placeholders that SQL copied from application code still holds: @Id that
// the batch does not declare, :id and ?, and in PostgreSQL $1 (sqltext's
// Placeholders, by dialect). Each gets a value from the window, typed as an
// SQL literal, and is sent as a parameter of the driver, never written into
// the text. The text that is sent names each the one way its engine's
// adapter takes: @name for SQL Server, MySQL and SQLite, $1 for PostgreSQL.
// The gate checks that text, as it is sent.

// placeholder is one parameter of a text, with every place it stands.
type placeholder struct {
	name   string // as the window shows it: @Id, :id, ?1
	sent   string // its name in the text that is sent, without @ or $
	places []sqltext.Placeholder
}

// placeholdersOf groups the placeholders of a text by name. Names of
// variables do not depend on capitals in T-SQL, so neither do these.
func placeholdersOf(d *sqltext.Dialect, text string) []*placeholder {
	var found []*placeholder
	byName := map[string]*placeholder{}
	questions := 0
	for _, place := range d.Placeholders(text) {
		name := place.Name
		if place.Style == sqltext.Question {
			questions++
			name = fmt.Sprintf("?%d", questions)
		}
		key := strings.ToLower(name)
		if byName[key] == nil {
			byName[key] = &placeholder{name: name}
			found = append(found, byName[key])
		}
		byName[key].places = append(byName[key].places, place)
	}
	if d == sqltext.PostgreSQL {
		numberSentNames(found)
	} else {
		nameSentNames(d, text, found)
	}
	return found
}

// numberSentNames numbers the placeholders for PostgreSQL: $1 keeps its
// number, and the others take the numbers after the highest.
func numberSentNames(found []*placeholder) {
	highest := 0
	for _, p := range found {
		if p.places[0].Style == sqltext.Numbered {
			p.sent = p.name[1:]
			number, _ := strconv.Atoi(p.sent)
			highest = max(highest, number)
		}
	}
	for _, p := range found {
		if p.sent == "" {
			highest++
			p.sent = strconv.Itoa(highest)
		}
	}
}

// nameSentNames chooses the @ name that stands for each placeholder in the
// text that is sent: its own where it has one, else one that no variable of
// the text has.
func nameSentNames(d *sqltext.Dialect, text string, found []*placeholder) {
	taken := map[string]bool{}
	for _, token := range d.Tokens(text) {
		if token.Kind == sqltext.Variable {
			taken[strings.ToLower(token.Text[1:])] = true
		}
	}
	for _, p := range found {
		if p.places[0].Style == sqltext.AtName {
			p.sent = p.name[1:]
		}
	}
	for i, p := range found {
		if p.sent != "" {
			continue
		}
		wanted := strings.TrimLeft(p.name, ":$")
		if strings.HasPrefix(p.name, "?") {
			wanted = fmt.Sprintf("P%d", i+1)
		}
		name := wanted
		for n := 2; taken[strings.ToLower(name)]; n++ {
			name = fmt.Sprintf("%s_%d", wanted, n)
		}
		taken[strings.ToLower(name)] = true
		p.sent = name
	}
}

// valued is a text with the values of its placeholders, ready to be sent.
type valued struct {
	text    string // with @ names in place of :id and ?
	edits   []edit
	batches [][]m.QueryParameter // the parameters of each batch of text
}

// edit is one placeholder written anew: from..to in the user's text became
// sentFrom..sentTo in the text that is sent.
type edit struct{ from, to, sentFrom, sentTo int }

// withValues checks the values given for a text's placeholders. It returns
// the text to send, or a sentence that says which values are missing.
func withValues(d *sqltext.Dialect, text string, given map[string]string) (valued, api.ParameterView) {
	found := placeholdersOf(d, text)
	view := api.ParameterView{Parameters: []api.Parameter{}}
	values := map[*placeholder]m.QueryParameter{}
	var missing, wrong []string
	for _, p := range found {
		literal, ok := valueOf(given, p.name)
		shown := api.Parameter{Name: p.name, Given: ok}
		switch {
		case !ok:
			missing = append(missing, p.name)
		default:
			value, problem := parseLiteral(d, literal)
			value.Name = p.sent
			shown.Problem = problem
			if problem != "" {
				wrong = append(wrong, p.name)
			}
			values[p] = value
		}
		view.Parameters = append(view.Parameters, shown)
	}
	switch {
	case len(missing) > 0:
		view.Missing = fmt.Sprintf("Give %s a value first.", listed(missing))
	case len(wrong) > 0:
		view.Missing = fmt.Sprintf("The value of %s is not one that Troth can send.", listed(wrong))
	}
	if view.Missing != "" {
		return valued{}, view
	}
	return rewrite(d, text, found, values), view
}

// valueOf finds the value given for a name, whatever its capitals.
func valueOf(given map[string]string, name string) (string, bool) {
	for key, value := range given {
		if strings.EqualFold(key, name) && strings.TrimSpace(value) != "" {
			return value, true
		}
	}
	return "", false
}

func listed(names []string) string {
	switch len(names) {
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// rewrite puts @ names in place of :id and ?, and gives each batch the
// parameters that it uses. The text keeps its lines, so the server's line
// numbers still fit the user's text.
func rewrite(d *sqltext.Dialect, text string, found []*placeholder, values map[*placeholder]m.QueryParameter) valued {
	type at struct {
		place sqltext.Placeholder
		owner *placeholder
	}
	var places []at
	for _, p := range found {
		for _, place := range p.places {
			places = append(places, at{place, p})
		}
	}
	slices.SortFunc(places, func(a, b at) int { return a.place.Start - b.place.Start })
	out := valued{batches: make([][]m.QueryParameter, len(d.Batches(text)))}
	sign := "@"
	if d == sqltext.PostgreSQL {
		sign = "$"
	}
	var sent strings.Builder
	last := 0
	inBatch := map[int]map[*placeholder]bool{}
	for _, one := range places {
		sent.WriteString(text[last:one.place.Start])
		from := sent.Len()
		sent.WriteString(sign + one.owner.sent)
		out.edits = append(out.edits, edit{from: one.place.Start, to: one.place.End, sentFrom: from, sentTo: sent.Len()})
		last = one.place.End
		if inBatch[one.place.Batch] == nil {
			inBatch[one.place.Batch] = map[*placeholder]bool{}
		}
		if !inBatch[one.place.Batch][one.owner] {
			inBatch[one.place.Batch][one.owner] = true
			out.batches[one.place.Batch] = append(out.batches[one.place.Batch], values[one.owner])
		}
	}
	sent.WriteString(text[last:])
	out.text = sent.String()
	return out
}

// original turns a place in the text that is sent into one of the user's.
func (v valued) original(sentAt int) int {
	shift := 0
	for _, e := range v.edits {
		switch {
		case sentAt < e.sentFrom:
			return sentAt - shift
		case sentAt < e.sentTo:
			return e.from
		}
		shift = e.sentTo - e.to
	}
	return sentAt - shift
}

var (
	wholeNumber = regexp.MustCompile(`^[+-]?\d+$`)
	fraction    = regexp.MustCompile(`^[+-]?(\d+\.\d*|\.\d+)$`)
	exponent    = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)[eE][+-]?\d+$`)
	hexBytes    = regexp.MustCompile(`^0[xX][0-9A-Fa-f]*$`)
)

// parseLiteral reads a value as the user typed it, the way SQL writes it.
func parseLiteral(d *sqltext.Dialect, literal string) (m.QueryParameter, string) {
	text := strings.TrimSpace(literal)
	switch {
	case strings.EqualFold(text, "NULL"):
		return m.QueryParameter{Kind: m.ParamNull}, ""
	case wholeNumber.MatchString(text):
		if _, err := strconv.ParseInt(text, 10, 64); err == nil {
			return m.QueryParameter{Kind: m.ParamInteger, Text: strings.TrimPrefix(text, "+")}, ""
		}
		return m.QueryParameter{Kind: m.ParamDecimal, Text: strings.TrimPrefix(text, "+")}, ""
	case fraction.MatchString(text):
		return m.QueryParameter{Kind: m.ParamDecimal, Text: strings.TrimPrefix(text, "+")}, ""
	case exponent.MatchString(text):
		if number, err := strconv.ParseFloat(text, 64); err != nil || math.IsInf(number, 0) {
			return m.QueryParameter{}, text + " is too large for a float."
		}
		return m.QueryParameter{Kind: m.ParamFloat, Text: text}, ""
	case hexBytes.MatchString(text):
		if len(text)%2 != 0 {
			return m.QueryParameter{}, text + " has an odd number of hex digits; each byte takes two."
		}
		return m.QueryParameter{Kind: m.ParamBytes, Text: strings.ToUpper(text[2:])}, ""
	}
	tokens := d.Tokens(text)
	if len(tokens) == 1 && tokens[0].Kind == sqltext.String && !tokens[0].Open {
		value := tokens[0].Name
		switch {
		case !d.IsTSQL():
			return m.QueryParameter{Kind: m.ParamNText, Text: value}, ""
		case text[0] == 'N' || text[0] == 'n':
			return m.QueryParameter{Kind: m.ParamNText, Text: value}, ""
		case isASCII(value):
			return m.QueryParameter{Kind: m.ParamText, Text: value}, ""
		}
		// Characters beyond ASCII may not be in the database's code page; as
		// nvarchar they arrive as they are.
		return m.QueryParameter{Kind: m.ParamNText, Text: value}, ""
	}
	if len(tokens) > 1 && tokens[0].Kind == sqltext.String && !tokens[0].Open {
		return m.QueryParameter{}, "Only one value can stand here, written as a literal such as 'text'."
	}
	if strings.HasPrefix(text, "'") || strings.HasPrefix(strings.ToUpper(text), "N'") {
		return m.QueryParameter{}, "Text needs a quote at its end, and a quote inside it is written twice: 'it''s'."
	}
	return m.QueryParameter{}, "Write the value as SQL: a number such as 42 or 1.5, text in quotes such as 'text' or N'text', a date as '2026-01-31', NULL, or bytes as 0x0A."
}

func isASCII(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] >= 0x80 {
			return false
		}
	}
	return true
}

// QueryParameters lists the placeholders of the text that would run, with
// what is wrong with the values given. It sends nothing.
func (e *Engine) QueryParameters(ctx context.Context, id api.QueryID, input api.QueryInput) (api.ParameterView, error) {
	target, _, err := e.find(id)
	if err != nil {
		return api.ParameterView{}, err
	}
	e.mu.Unlock()
	_, view := withValues(target.dialect().Text(), chosenFrom(input).text, input.Values)
	return view, nil
}
