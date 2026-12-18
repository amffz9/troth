package query

import (
	"strings"
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// A value is read the way SQL writes it, and anything else is refused at once
// with the reason.
func TestParameterValues(t *testing.T) {
	cases := []struct {
		literal string
		kind    m.ParameterKind
		text    string
	}{
		{"42", m.ParamInteger, "42"},
		{"-7", m.ParamInteger, "-7"},
		{"99999999999999999999", m.ParamDecimal, "99999999999999999999"},
		{"1.50", m.ParamDecimal, "1.50"},
		{"2.5e3", m.ParamFloat, "2.5e3"},
		{"'it''s'", m.ParamText, "it's"},
		{"N'Öl'", m.ParamNText, "Öl"},
		{"'Öl'", m.ParamNText, "Öl"},
		{"'2026-01-31'", m.ParamText, "2026-01-31"},
		{" null ", m.ParamNull, ""},
		{"0x0a", m.ParamBytes, "0A"},
		{"0x", m.ParamBytes, ""},
	}
	for _, c := range cases {
		value, problem := parseLiteral(sqltext.TSQL, c.literal)
		if problem != "" || value.Kind != c.kind || value.Text != c.text {
			t.Errorf("%s: %+v, %q", c.literal, value, problem)
		}
	}
	for literal, want := range map[string]string{
		"text":      "Write the value as SQL",
		"'open":     "a quote at its end",
		"0x0A1":     "odd number of hex digits",
		"1e999":     "too large",
		"'a' + 'b'": "Only one value",
	} {
		if _, problem := parseLiteral(sqltext.TSQL, literal); !strings.Contains(problem, want) {
			t.Errorf("%s: %q", literal, problem)
		}
	}
}

// The text that is sent has @ names for :id and ?, and each batch has only
// the values that it uses; the text keeps its lines.
func TestPlaceholdersAreSentAsParameters(t *testing.T) {
	text := "SELECT * FROM t WHERE a = :id AND b = ? AND c = @Code AND d = :ID\nGO\nDECLARE @P2 int = 1; SELECT ?, @P2"
	view := api.ParameterView{}
	_, view = withValues(sqltext.TSQL, text, nil)
	var names []string
	for _, parameter := range view.Parameters {
		names = append(names, parameter.Name)
	}
	if strings.Join(names, " ") != ":id ?1 @Code ?2" || view.Missing != "Give :id, ?1, @Code and ?2 a value first." {
		t.Fatalf("%q, %q", names, view.Missing)
	}
	sent, view := withValues(sqltext.TSQL, text, map[string]string{":ID": "5", "?1": "'x'", "@code": "N'é'", "?2": "NULL"})
	if view.Missing != "" {
		t.Fatal(view.Missing)
	}
	if want := "SELECT * FROM t WHERE a = @id AND b = @P2_2 AND c = @Code AND d = @id\nGO\nDECLARE @P2 int = 1; SELECT @P4, @P2"; sent.text != want {
		t.Errorf("sent\n%s\nwant\n%s", sent.text, want)
	}
	if len(sent.batches) != 2 || len(sent.batches[0]) != 3 || len(sent.batches[1]) != 1 || sent.batches[1][0].Name != "P4" || sent.batches[1][0].Kind != m.ParamNull {
		t.Errorf("batches %+v", sent.batches)
	}
	for _, place := range sqltext.Placeholders(text) {
		if place.Style == sqltext.ColonName && place.Start == strings.Index(text, ":ID") {
			at := strings.LastIndex(sent.text[:strings.Index(sent.text, "\n")], "@id")
			if back := sent.original(at); back != place.Start {
				t.Errorf("@id at %d is %d in the user's text, want %d", at, back, place.Start)
			}
		}
	}
	if _, view = withValues(sqltext.TSQL, text, map[string]string{":id": "5", "?1": "x", "@Code": "1", "?2": "2"}); view.Missing != "The value of ?1 is not one that Troth can send." || view.Parameters[1].Problem == "" {
		t.Errorf("%+v", view)
	}
}

// A run with placeholders is refused while one has no value; with values the
// text goes to the server with @ names, and the gate's findings point into the
// user's text.
func TestRunWithParameters(t *testing.T) {
	w := newWorld(t)
	id := w.open("sales")
	input := api.QueryInput{Text: "SELECT * FROM t WHERE Id = :id"}
	if _, err := w.engine.RunQuery(t.Context(), id, input); err == nil || err.Error() != "Give :id a value first" {
		t.Fatalf("without a value: %v", err)
	}
	if view, err := w.engine.QueryParameters(t.Context(), id, api.QueryInput{Text: input.Text, From: 0, To: 6}); err != nil || len(view.Parameters) != 0 {
		t.Errorf("only SELECT is chosen: %+v, %v", view, err)
	}
	var heard string
	w.set(func() {
		w.reply = func(database string, statement sqltext.Statement, text string, receive m.QueryReceiver) *m.QueryMessage {
			heard = text
			return answer(database, statement, text, receive)
		}
	})
	input.Values = map[string]string{":id": "1001"}
	if _, err := w.engine.RunQuery(t.Context(), id, input); err != nil {
		t.Fatal(err)
	}
	wantState(t, w.ended(id), api.RunDone)
	if sent := w.userText(); len(sent) != 1 || sent[0] != "SELECT * FROM t WHERE Id = @id" || heard != "SELECT * FROM t WHERE Id = 1001" {
		t.Errorf("sent %q, the server read %q", sent, heard)
	}

	live := w.open("prod")
	w.until(live, "the login is known to read only", func(view api.QueryView) bool { return view.Right.Allow })
	text := "SELECT 1;\nDELETE FROM t WHERE Id = :id"
	if _, err := w.engine.RunQuery(t.Context(), live, api.QueryInput{Text: text, Values: map[string]string{":id": "1"}}); err != nil {
		t.Fatal(err)
	}
	view := w.ended(live)
	wantState(t, view, api.RunFailed)
	found := false
	for _, message := range view.Run.Messages {
		if message.Refused && message.Line == 2 && message.From == strings.Index(text, "DELETE") {
			found = true
		}
	}
	if !found {
		t.Errorf("the refusal does not point at DELETE: %+v", view.Run.Messages)
	}
}
