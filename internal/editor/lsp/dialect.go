package lsp

import (
	"net/url"
	"strings"

	"troth/internal/sqltext"
)

// DialectOption says how to read the SQL of a file, or of all files in a
// folder, that has no database: what the user chose with "SQL dialect only".
type DialectOption struct {
	URI     string `json:"uri"`
	Dialect string `json:"dialect"` // sqlserver | postgres | mysql | sqlite
}

var dialectsByName = map[string]*sqltext.Dialect{
	sqltext.TSQL.Engine: sqltext.TSQL, sqltext.PostgreSQL.Engine: sqltext.PostgreSQL,
	sqltext.MySQL.Engine: sqltext.MySQL, sqltext.SQLite.Engine: sqltext.SQLite,
}

// DialectFor returns the dialect chosen for a file: its own, else that of the
// nearest folder above it. nil means none was chosen, and the text decides
// (guessDialect).
func (o Options) DialectFor(uri string) *sqltext.Dialect {
	file := uriPath(uri)
	var nearest *sqltext.Dialect
	longest := -1
	for _, choice := range o.Dialects {
		d, chosen := dialectsByName[choice.Dialect], uriPath(choice.URI)
		covers := file == chosen || strings.HasPrefix(file, strings.TrimSuffix(chosen, "/")+"/")
		if d != nil && covers && len(chosen) > longest {
			nearest, longest = d, len(chosen)
		}
	}
	return nearest
}

// uriPath makes the addresses of files comparable: editors differ in how they
// write the colon and the letter of a drive.
func uriPath(uri string) string {
	path, err := url.PathUnescape(uri)
	if err != nil {
		path = uri
	}
	path = strings.TrimSuffix(path, "/")
	if rest, ok := strings.CutPrefix(path, "file:///"); ok && len(rest) > 1 && rest[1] == ':' {
		return strings.ToLower(path)
	}
	return path
}

// dialectOr returns the chosen dialect, or for none the one text looks written for.
func dialectOr(chosen *sqltext.Dialect, text string) *sqltext.Dialect {
	if chosen != nil {
		return chosen
	}
	return guessDialect(text)
}
