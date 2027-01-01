package lsp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"troth/internal/api"
	"troth/internal/complete"
	"troth/internal/sqltext"
)

// One action is offered: to write a * of a SELECT list out as the names of
// the columns it stands for. What a * stands for, and where that is not
// certain, is decided by complete; this file finds the * that is meant and
// makes the edit.

// CodeActionMethod is the request by which an editor asks what can be done at
// a place in a document.
const CodeActionMethod = "textDocument/codeAction"

const (
	// kindRewrite is LSP's kind for a change that leaves the meaning as it is.
	kindRewrite    = "refactor.rewrite"
	writeStarTitle = "Write * out as column names"
	// mostStars is how many * of a large selection are looked at, so that
	// selecting a whole file costs little.
	mostStars = 8
)

// codeAction answers with the action for the first * in the range that stands
// for columns, and with an empty list everywhere else. It asks Troth for no
// approval either: an editor sends this request whenever the cursor moves.
func (sess *session) codeAction(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	var p CodeActionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "the parameters of the action could not be read"}
	}
	nothing := []CodeAction{}
	if snap.doc == nil || !wantsKind(p.Context.Only, kindRewrite) {
		return nothing, nil
	}
	stars := starsTouching(snap.doc.text, Offset(snap.doc.text, p.Range.Start, snap.enc), Offset(snap.doc.text, p.Range.End, snap.enc))
	if len(stars) == 0 {
		return nothing, nil
	}
	b := sess.bind(snap, snap.uri)
	if !b.bound() {
		return nothing, nil
	}
	catalog, info := sess.catalogFor(&b)
	if !b.bound() {
		return nothing, nil
	}
	edit, found := firstStarEdit(ctx, snap, currentNamesOnly(catalog), stars)

	sess.beforeAnswer(CodeActionMethod)
	if !found || ctx.Err() != nil || !sess.current(snap) || !sess.stillTrue(b.target, info.Generations) {
		return nothing, nil
	}
	return []CodeAction{{Title: writeStarTitle, Kind: kindRewrite, Edit: editOf(snap.doc, edit)}}, nil
}

// wantsKind reports whether an editor that asks for some kinds only wants
// this one: "refactor" includes "refactor.rewrite".
func wantsKind(only []string, kind string) bool {
	return len(only) == 0 || slices.ContainsFunc(only, func(wanted string) bool {
		return wanted == "" || kind == wanted || strings.HasPrefix(kind, wanted+".")
	})
}

// starsTouching returns the places right after the first few * that the range
// holds or touches, in bytes.
func starsTouching(text string, from, to int) []int {
	var places []int
	for i := max(0, from-1); i < len(text) && i <= to && len(places) < mostStars; i++ {
		if text[i] == '*' {
			places = append(places, i+1)
		}
	}
	return places
}

// currentNamesOnly is the catalog without the names that may have changed
// since they were read. complete then does not know the columns of those
// tables, and writes no * out for them.
//
// Names that the login sees only a part of stay. Most logins are such, and a
// * means for a login the columns that it may see: a query that names a column
// hidden from it would be refused anyway.
func currentNamesOnly(catalog complete.Catalog) complete.Catalog {
	catalog.Databases = slices.Clone(catalog.Databases)
	for i := range catalog.Databases {
		db := &catalog.Databases[i]
		if fresh := freshnessOfNames(db); fresh != "current" && fresh != "partial" {
			db.Names = nil
		}
	}
	return catalog
}

// firstStarEdit makes the edit for the first of these places that stands
// after a * for columns.
func firstStarEdit(ctx context.Context, snap snapshot, catalog complete.Catalog, stars []int) (TextEdit, bool) {
	for _, after := range stars {
		if ctx.Err() != nil {
			break
		}
		if edit, ok := starEdit(snap, catalog, after); ok {
			return edit, true
		}
	}
	return TextEdit{}, false
}

// starEdit replaces the * that ends at after, with the table before its dot,
// by the names of its columns.
func starEdit(snap snapshot, catalog complete.Catalog, after int) (TextEdit, bool) {
	ex := extract(snap.doc, after, snap.builders)
	if ex.conf == silent {
		return TextEdit{}, false
	}
	got := complete.At(api.CompletionWanted{Text: ex.sql, At: sqltext.UnitsAt(ex.sql, ex.at), FullNames: snap.opts.FullNames}, catalog)
	if got.From == got.To {
		return TextEdit{}, false // it multiplies, counts, or is no SQL: only a * for columns is itself replaced
	}
	from, to, ok := replacedPart(ex, got)
	if !ok {
		return TextEdit{}, false
	}
	for _, item := range got.Items {
		if item.Kind == api.SuggestColumns && offerable(item, ex) {
			return editFor(snap.doc.text, snap.enc, ex, from, to, item.Insert)
		}
	}
	return TextEdit{}, false
}

// editOf ties an edit to the version of the document it was made for.
func editOf(doc *document, edit TextEdit) WorkspaceEdit {
	return WorkspaceEdit{DocumentChanges: []TextDocumentEdit{{
		TextDocument: VersionedTextDocumentIdentifier{URI: doc.uri, Version: doc.version}, Edits: []TextEdit{edit}}}}
}
