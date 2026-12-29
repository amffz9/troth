package lsp

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"troth/internal/complete"
	"troth/internal/editor/hostsql"
	"troth/internal/sqltext"
)

// With a database approved for a file, Troth knows which of its names are
// tables and columns, and which the database does not have. The first are
// coloured (tokens.go), the second are told to the editor as warnings.

// named is a name in a document, in bytes, and what the database says of it.
type named struct {
	from, to int
	kind     complete.UseKind
	problem  string // why it is wrong; only with complete.UseUnknown
}

// namesIn finds the names in the SQL of a document: all of a SQL file, and
// in a program the strings that are coloured as SQL (colorStrings). A name that
// an expression stands in for is nobody's, and a string in which such an
// expression may be a table or a clause gets no warnings at all.
func namesIn(doc *document, catalog complete.Catalog) []named {
	var names []named
	switch languageOf(doc) {
	case langSQL:
		for _, use := range complete.Uses(doc.text, catalog) {
			names = append(names, named{from: use.From, to: use.To, kind: use.Kind, problem: use.Problem})
		}
	case langHost:
		for _, fragment := range hostOf(doc).Fragments(doc.text) {
			if !isMarked(doc.text, fragment) && hostsql.Classify(fragment.SQL) != hostsql.Statement {
				continue
			}
			for _, use := range complete.Uses(fragment.SQL, catalog) {
				spans := fragment.SourceSpans(use.From, use.To)
				isHole := strings.Contains(fragment.SQL[use.From:use.To], holeName)
				unsure := use.Kind == complete.UseUnknown && (hasDynamicName(fragment) || fragment.Partial)
				if isHole || unsure || len(spans) != 1 {
					continue
				}
				names = append(names, named{from: spans[0].From, to: spans[0].To, kind: use.Kind, problem: use.Problem})
			}
		}
		sort.Slice(names, func(i, j int) bool { return names[i].from < names[j].from })
	}
	return names
}

// names returns the names of the snapshot's document, and the dialect it is
// in. Where no database gives it names there are none, and the dialect is the
// one the user chose, or nil.
func (sess *session) names(snap snapshot) ([]named, *sqltext.Dialect) {
	if snap.doc == nil {
		return nil, nil
	}
	chosen := snap.opts.DialectFor(snap.uri)
	b := sess.bind(snap, snap.uri)
	if !b.bound() {
		return nil, chosen
	}
	catalog, _ := sess.catalogFor(&b)
	if !b.bound() {
		return nil, chosen // the connection is not open
	}
	return namesIn(snap.doc, catalog), catalog.Dialect
}

// withNames adds the colours of known names to those of the text. A name
// takes the place of whatever was coloured inside it, as the dot of
// dbo.Orders.
func withNames(colors []colored, names []named) []colored {
	var known []colored
	for _, name := range names {
		switch name.kind {
		case complete.UseTable:
			known = append(known, colored{from: name.from, to: name.to, class: classTable})
		case complete.UseColumn:
			known = append(known, colored{from: name.from, to: name.to, class: classColumn})
		}
	}
	if len(known) == 0 {
		return colors
	}
	out := known
	for _, c := range colors {
		at := sort.Search(len(known), func(i int) bool { return known[i].to > c.from })
		if overlaps := at < len(known) && known[at].from < c.to; !overlaps {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].from < out[j].from })
	return out
}

// DiagnosticMethod is the request by which an editor asks for the warnings
// of a document (LSP 3.17, pull diagnostics).
const DiagnosticMethod = "textDocument/diagnostic"

// DiagnosticOptions say that Troth answers DiagnosticMethod. A document's
// warnings depend on no other document.
type DiagnosticOptions struct {
	Identifier            string `json:"identifier"`
	InterFileDependencies bool   `json:"interFileDependencies"`
	WorkspaceDiagnostics  bool   `json:"workspaceDiagnostics"`
}

type DocumentDiagnosticParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// DocumentDiagnosticReport is always the full list.
type DocumentDiagnosticReport struct {
	Kind  string       `json:"kind"`
	Items []Diagnostic `json:"items"`
}

type Diagnostic struct {
	Range    Range  `json:"range"`
	Severity int    `json:"severity"`
	Source   string `json:"source"`
	Message  string `json:"message"`
}

const severityWarning = 2

// NoDiagnostics is the report of a document with nothing wrong, and the
// proxy's answer while Troth is not running.
func NoDiagnostics() DocumentDiagnosticReport {
	return DocumentDiagnosticReport{Kind: "full", Items: []Diagnostic{}}
}

// diagnostic answers with the names of the document that its database does
// not have. Without a database there is nothing to say.
func (sess *session) diagnostic(_ context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	var p DocumentDiagnosticParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "the parameters of the check could not be read"}
	}
	report := NoDiagnostics()
	names, _ := sess.names(snap)
	for _, name := range names {
		if name.kind != complete.UseUnknown {
			continue
		}
		text := snap.doc.text
		report.Items = append(report.Items, Diagnostic{
			Range:    Range{Start: PositionAt(text, name.from, snap.enc), End: PositionAt(text, name.to, snap.enc)},
			Severity: severityWarning, Source: "Troth", Message: name.problem,
		})
	}
	return report, nil
}
