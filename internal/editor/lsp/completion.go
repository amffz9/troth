package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"troth/internal/api"
	"troth/internal/complete"
	"troth/internal/sqltext"
)

// maxEditedItems bounds the items of one PHP answer: each is checked by
// applying it to a copy of the file and reading the string again.
const maxEditedItems = 120

// holeName is what hostsql puts where a dynamic name stands. It is never a
// name to offer.
const holeName = "__hole__"

func emptyList(incomplete bool) CompletionList {
	return CompletionList{IsIncomplete: incomplete, Items: []CompletionItem{}}
}

func (sess *session) completion(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	var p CompletionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "the completion parameters could not be read"}
	}
	if snap.doc == nil {
		return emptyList(false), nil
	}
	b := sess.bind(snap, snap.uri)
	if !b.bound() {
		// Asked for only where SQL is written, not for every key in a program.
		wantsNames := extract(snap.doc, Offset(snap.doc.text, p.Position, snap.enc), snap.builders).conf != silent
		if wantsNames && b.state == StateUnbound && b.root != nil {
			sess.srv.ask(b.root.id, snap.client, nil)
		}
		// No database gives this file names: the text alone still does.
		return CompletionWithoutNames(snap.doc.lang, snap.uri, snap.doc.text, p.Position, snap.enc, snap.opts.DialectFor(snap.uri)), nil
	}
	off := Offset(snap.doc.text, p.Position, snap.enc)
	ex := extract(snap.doc, off, snap.builders)
	if ex.conf == silent {
		return emptyList(false), nil
	}
	catalog, info := sess.catalogFor(&b)
	if !b.bound() {
		return emptyList(false), nil
	}
	got := complete.At(api.CompletionWanted{Text: ex.sql, At: sqltext.UnitsAt(ex.sql, ex.at), FullNames: snap.opts.FullNames}, catalog)
	list := itemsOf(snap.doc.text, snap.enc, ex, got, catalog, info)

	sess.beforeAnswer("textDocument/completion")
	if ctx.Err() != nil || !sess.current(snap) || !sess.stillTrue(b.target, info.Generations) {
		// Something changed while this was worked out: never send names that
		// may be stale. The editor asks again.
		return emptyList(true), nil
	}
	return list, nil
}

// CompletionWithoutNames is what Troth suggests from the text alone, with no
// database: the keywords, data types and functions of the chosen dialect, or
// for nil of the engine the text looks written for, by where the cursor stands. It is the
// answer for a folder no database is approved for, and the proxy's while
// Troth is not running. In a string it answers in marked SQL only, as keywords
// do everywhere (offerable).
func CompletionWithoutNames(languageID, uri, text string, at Position, enc Encoding, chosen *sqltext.Dialect) CompletionList {
	doc := &document{uri: uri, lang: languageID, text: text}
	ex := extract(doc, Offset(text, at, enc), nil)
	if ex.conf == silent {
		return emptyList(false)
	}
	catalog := complete.WithoutNames(dialectOr(chosen, ex.sql))
	got := complete.At(api.CompletionWanted{Text: ex.sql, At: sqltext.UnitsAt(ex.sql, ex.at)}, catalog)
	got.Notes = nil // they speak of tables that are not known, and none is
	return itemsOf(text, enc, ex, got, catalog, api.EditorCatalogInfo{})
}

// itemsOf turns suggestions into LSP items whose edits are checked. text is
// the document's.
func itemsOf(text string, enc Encoding, ex extraction, got api.Completion, catalog complete.Catalog, info api.EditorCatalogInfo) CompletionList {
	list := emptyList(got.More > 0)
	from, to, ok := replacedPart(ex, got)
	if !ok {
		return list
	}
	for _, item := range got.Items {
		if !offerable(item, ex) {
			continue
		}
		if ex.frag != nil && len(list.Items) >= maxEditedItems {
			list.IsIncomplete = true
			break
		}
		edit, ok := editFor(text, enc, ex, from, to, item.Insert)
		if !ok {
			continue // the edit would not stay inside one string literal (X20)
		}
		list.Items = append(list.Items, itemOf(item, edit, len(list.Items), catalog, info, got.Notes))
	}
	return list
}

// replacedPart is what a suggestion replaces, in bytes of the SQL that the
// document itself holds. ok is false for a place in the text that Troth added
// around a builder fragment.
func replacedPart(ex extraction, got api.Completion) (from, to int, ok bool) {
	from, to = sqltext.ByteAt(ex.sql, got.From), sqltext.ByteAt(ex.sql, got.To)
	if ex.frag == nil {
		return from, to, true
	}
	from, to = from-ex.prefix, to-ex.prefix
	return from, to, from >= 0 && from <= to && to <= len(ex.frag.SQL)
}

// offerable applies the table of design/editor-plugins.md: an unmarked
// statement or a builder fragment gets names only, never keywords; where a
// dynamic value may be a name, bare columns are withheld; a placeholder is
// never offered.
func offerable(item api.Suggestion, ex extraction) bool {
	if strings.Contains(item.Label, holeName) || strings.Contains(item.Insert, holeName) {
		return false
	}
	if ex.conf != marked && (item.Kind == api.SuggestKeyword || item.Kind == api.SuggestType || item.BuiltIn) {
		return false
	}
	if ex.dynamic && (item.Kind == api.SuggestColumn || item.Kind == api.SuggestColumns) && !afterQualifier(ex) {
		return false
	}
	return true
}

// afterQualifier reports a cursor after "name." with a known name: such a
// column belongs to that table, whatever else is dynamic.
func afterQualifier(ex extraction) bool {
	i := ex.at
	for i > 0 && isWordByte(ex.sql[i-1]) {
		i--
	}
	if i == 0 || ex.sql[i-1] != '.' {
		return false
	}
	j := i - 1
	k := j
	for k > 0 && (isWordByte(ex.sql[k-1]) || ex.sql[k-1] == ']' || ex.sql[k-1] == '[') {
		k--
	}
	return k < j && !strings.Contains(ex.sql[k:j], holeName)
}

func isWordByte(c byte) bool {
	return c == '_' || c == '@' || c == '#' || c == '$' || (c >= '0' && c <= '9') || (c|0x20 >= 'a' && c|0x20 <= 'z') || c >= 0x80
}

// editFor makes the text edit of one item. In a string it goes through
// Fragment.Edit, which escapes the insertion for the literal's quoting form,
// applies it to a copy and reads the string again; it is then checked once
// more that the edit stays inside one literal.
func editFor(text string, enc Encoding, ex extraction, from, to int, insert string) (TextEdit, bool) {
	if ex.frag == nil {
		return TextEdit{Range: Range{Start: PositionAt(text, from, enc), End: PositionAt(text, to, enc)}, NewText: insert}, true
	}
	e, err := ex.frag.Edit(from, to, insert)
	if err != nil {
		return TextEdit{}, false
	}
	inside := false
	for _, p := range ex.frag.Pieces {
		inside = inside || (p.SrcFrom <= e.From && e.To <= p.SrcTo)
	}
	if !inside {
		return TextEdit{}, false
	}
	return TextEdit{Range: Range{Start: PositionAt(text, e.From, enc), End: PositionAt(text, e.To, enc)}, NewText: e.Text}, true
}

var lspKinds = map[api.SuggestionKind]int{
	api.SuggestColumn: kindField, api.SuggestColumns: kindSnippet, api.SuggestTable: kindClass, api.SuggestView: kindInterface,
	api.SuggestSynonym: kindReference, api.SuggestFunction: kindFunction, api.SuggestProcedure: kindMethod,
	api.SuggestWith: kindStruct, api.SuggestAlias: kindVariable, api.SuggestSchema: kindFolder, api.SuggestDatabase: kindModule,
	api.SuggestJoin: kindSnippet, api.SuggestKeyword: kindKeyword, api.SuggestType: kindTypeParameter,
}

func itemOf(s api.Suggestion, edit TextEdit, n int, catalog complete.Catalog, info api.EditorCatalogInfo, notes []string) CompletionItem {
	origin := originOf(s, info.DatabaseName)
	fresh := freshnessOf(origin, s.Kind, catalog)
	detail := s.Type
	if origin != "" {
		detail = strings.TrimPrefix(detail+" · "+origin, " · ")
	}
	if fresh != "" && fresh != "current" {
		detail += " · " + fresh
	}
	item := CompletionItem{
		Label: s.Label, Kind: lspKinds[s.Kind], Detail: detail,
		SortText: fmt.Sprintf("%04d", n), FilterText: s.Label, TextEdit: &edit,
		Data: &ItemData{Origin: origin, Freshness: fresh, Type: s.Type, Facts: s.Facts, Notes: notes},
	}
	if s.Type != "" || origin != "" {
		item.LabelDetails = &CompletionItemLabelDetails{Description: strings.TrimSpace(origin + " " + staleWord(fresh))}
		if s.Type != "" {
			item.LabelDetails.Detail = " " + s.Type
		}
	}
	return item
}

func staleWord(fresh string) string {
	if fresh == "" || fresh == "current" {
		return ""
	}
	return "(" + fresh + ")"
}

// originOf names where a suggestion comes from in full, such as
// Billing.dbo.Orders. complete leaves out the own database and may put an
// alias first ("o, dbo.Orders").
func originOf(s api.Suggestion, own string) string {
	src := s.Source
	switch s.Kind {
	case api.SuggestTable, api.SuggestView, api.SuggestSynonym, api.SuggestFunction, api.SuggestProcedure:
		if src == "" {
			src = s.Label
		}
	case api.SuggestColumn, api.SuggestColumns:
		if alias, rest, ok := strings.Cut(src, ", "); ok && !strings.Contains(alias, ".") {
			src = rest
		}
	case api.SuggestAlias:
	default:
		return src
	}
	switch strings.Count(src, ".") {
	case 1:
		if own != "" {
			return own + "." + src
		}
	}
	return src
}

// freshnessOf says how current the names of the origin's database are:
// current, stale, partial (the login may not see everything) or not-read.
func freshnessOf(origin string, kind api.SuggestionKind, catalog complete.Catalog) string {
	switch kind {
	case api.SuggestKeyword, api.SuggestType:
		return ""
	}
	var db *complete.Database
	for i := range catalog.Databases {
		d := &catalog.Databases[i]
		if strings.HasPrefix(strings.ToLower(origin), strings.ToLower(d.Name)+".") {
			db = d
		}
		if db == nil && d.Own {
			db = d
		}
	}
	if db == nil {
		return ""
	}
	return freshnessOfNames(db)
}

// freshnessOfNames says how current the names of one database are.
func freshnessOfNames(db *complete.Database) string {
	switch {
	case db.Names == nil:
		return "not-read"
	case db.Old != "":
		return "stale"
	case db.OnlyVisible:
		return "partial"
	}
	return "current"
}

// resolveItem adds the facts and the freshness to an item, from what the item
// carries. Nothing is looked up again.
func (sess *session) resolveItem(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	var item CompletionItem
	if err := json.Unmarshal(params, &item); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "the item could not be read"}
	}
	if item.Data == nil {
		return item, nil
	}
	var lines []string
	if item.Data.Origin != "" {
		lines = append(lines, "From "+item.Data.Origin+".")
	}
	lines = append(lines, item.Data.Facts...)
	switch item.Data.Freshness {
	case "stale":
		lines = append(lines, "The names may have changed since Troth read them.")
	case "partial":
		lines = append(lines, "The login may not see everything, so more may exist.")
	case "not-read":
		lines = append(lines, "The names of this database are not read yet.")
	}
	lines = append(lines, item.Data.Notes...)
	if len(lines) > 0 {
		item.Documentation = &MarkupContent{Kind: "plaintext", Value: strings.Join(lines, "\n")}
	}
	return item, nil
}
