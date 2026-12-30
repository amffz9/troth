package lsp

import (
	"net/url"
	"path"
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
	choice, _ := o.dialectChoice(uri)
	return dialectsByName[choice.Dialect]
}

// dialectChoice returns the choice that applies to a file, if there is one.
func (o Options) dialectChoice(uri string) (nearest DialectOption, found bool) {
	file := uriPath(uri)
	longest := -1
	for _, choice := range o.Dialects {
		chosen := uriPath(choice.URI)
		covers := file == chosen || strings.HasPrefix(file, strings.TrimSuffix(chosen, "/")+"/")
		if dialectsByName[choice.Dialect] != nil && covers && len(chosen) > longest {
			nearest, longest = choice, len(chosen)
		}
	}
	return nearest, longest >= 0
}

// DialectView says in a status which dialect the user chose for a file
// without a database, and where.
type DialectView struct {
	Name string `json:"name"` // "PostgreSQL"
	From string `json:"from"` // "this file" or "the folder reports"
}

var dialectNames = map[string]string{
	sqltext.TSQL.Engine: "SQL Server", sqltext.PostgreSQL.Engine: "PostgreSQL",
	sqltext.MySQL.Engine: "MySQL and MariaDB", sqltext.SQLite.Engine: "SQLite",
}

// DialectViewFor describes the choice that applies to a file, or returns nil.
func (o Options) DialectViewFor(uri string) *DialectView {
	choice, found := o.dialectChoice(uri)
	if !found {
		return nil
	}
	view := &DialectView{Name: dialectNames[choice.Dialect], From: "this file"}
	if uriPath(choice.URI) != uriPath(uri) {
		folder := strings.TrimSuffix(choice.URI, "/")
		if plain, err := url.PathUnescape(folder); err == nil {
			folder = plain
		}
		view.From = "the folder " + path.Base(folder)
	}
	return view
}

// uriPath makes the addresses of files comparable: editors differ in how they
// write the colon and the letter of a drive.
func uriPath(uri string) string {
	plain, err := url.PathUnescape(uri)
	if err != nil {
		plain = uri
	}
	plain = strings.TrimSuffix(plain, "/")
	if rest, ok := strings.CutPrefix(plain, "file:///"); ok && len(rest) > 1 && rest[1] == ':' {
		return strings.ToLower(plain)
	}
	return plain
}

// dialectOr returns the chosen dialect, or for none the one text looks written for.
func dialectOr(chosen *sqltext.Dialect, text string) *sqltext.Dialect {
	if chosen != nil {
		return chosen
	}
	return guessDialect(text)
}
