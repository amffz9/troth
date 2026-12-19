package shell

import (
	"context"
	"errors"
	"unicode/utf16"

	"troth/internal/sqltext"
)

type statementArgs struct {
	Engine string `json:"engine"`
	Text   string `json:"text"`
	Cursor int    `json:"cursor"`
}

// The editor counts UTF-16 code units. The dialect's offsets count UTF-8 bytes.
func statementRange(_ context.Context, _ *Bridge, a statementArgs) (any, error) {
	d := map[string]*sqltext.Dialect{
		"": sqltext.TSQL, "sqlserver": sqltext.TSQL, "postgres": sqltext.PostgreSQL,
		"mysql": sqltext.MySQL, "sqlite": sqltext.SQLite,
	}[a.Engine]
	if d == nil {
		return nil, errors.New("unknown SQL dialect")
	}
	pos := 0
	at := len(a.Text)
	for i, r := range a.Text {
		if pos >= a.Cursor {
			at = i
			break
		}
		pos += utf16.RuneLen(r)
	}
	if pos == a.Cursor {
		for _, batch := range d.Batches(a.Text) {
			for _, s := range batch.Statements {
				if s.Start <= at && at <= s.End && len(s.Tokens) > 0 {
					return map[string]int{
						"from": pos - len(utf16.Encode([]rune(a.Text[s.Start:at]))),
						"to":   pos + len(utf16.Encode([]rune(a.Text[at:s.End]))),
					}, nil
				}
			}
		}
	}
	return nil, errors.New("place the cursor in a SQL statement")
}
