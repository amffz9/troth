package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"troth/internal/api"
	"troth/internal/complete"
	m "troth/internal/model"
	"troth/internal/sqltext"
)

// found is the name under the cursor, as completion knows it.
type found struct {
	b       binding
	ex      extraction
	item    api.Suggestion
	origin  string
	from    int // the word in the document, in bytes; -1 when it cannot be mapped
	to      int
	catalog complete.Catalog
	info    api.EditorCatalogInfo
}

// lookup finds what the word under the cursor names, by asking completion at
// the end of the word for an item of exactly that name.
func (sess *session) lookup(snap snapshot, pos Position) (found, bool) {
	if snap.doc == nil {
		return found{}, false
	}
	b := sess.bind(snap, snap.uri)
	if !b.bound() {
		return found{}, false
	}
	off := Offset(snap.doc.text, pos, snap.enc)
	ex := extract(snap.doc, off, snap.builders)
	if ex.conf == silent {
		return found{}, false
	}
	from, to := ex.at, ex.at
	for from > 0 && isWordByte(ex.sql[from-1]) {
		from--
	}
	for to < len(ex.sql) && isWordByte(ex.sql[to]) {
		to++
	}
	if from == to {
		return found{}, false
	}
	word := ex.sql[from:to]
	catalog, info := sess.catalogFor(&b)
	if !b.bound() {
		return found{}, false
	}
	got := complete.At(api.CompletionWanted{Text: ex.sql, At: sqltext.UnitsAt(ex.sql, to)}, catalog)
	f := found{b: b, ex: ex, catalog: catalog, info: info, from: -1, to: -1}
	ok := false
	for _, item := range got.Items {
		if item.Kind == api.SuggestKeyword || item.Kind == api.SuggestType || !offerable(item, ex) {
			continue
		}
		label := strings.ToLower(item.Label)
		if label == strings.ToLower(word) || strings.HasSuffix(label, "."+strings.ToLower(word)) {
			f.item, ok = item, true
			break
		}
	}
	if !ok {
		return found{}, false
	}
	f.origin = originOf(f.item, info.DatabaseName)
	if ex.frag == nil {
		f.from, f.to = from, to
	} else if a, okA := ex.frag.ToSource(from - ex.prefix); okA {
		if z, okZ := ex.frag.ToSource(to - ex.prefix); okZ && z >= a {
			f.from, f.to = a, z
		}
	}
	return f, true
}

func (sess *session) hover(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	var p TextDocumentPositionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "the hover parameters could not be read"}
	}
	f, ok := sess.lookup(snap, p.Position)
	if !ok {
		return nil, nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "**%s**", f.item.Label)
	if f.item.Type != "" {
		fmt.Fprintf(&b, " `%s`", f.item.Type)
	}
	fmt.Fprintf(&b, " · %s", f.item.Kind)
	if f.origin != "" {
		fmt.Fprintf(&b, " of %s", f.origin)
	}
	b.WriteString("\n\n")
	for _, fact := range f.item.Facts {
		b.WriteString(fact + "  \n")
	}
	switch fresh := freshnessOf(f.origin, f.item.Kind, f.catalog); fresh {
	case "stale":
		b.WriteString("\nStale: the names may have changed since Troth read them.")
	case "partial":
		b.WriteString("\nPartial: the login may not see everything.")
	case "current":
		b.WriteString("\nFrom what Troth has read; current.")
	}
	fmt.Fprintf(&b, "\n\n%s · %s", f.info.Connection, f.info.DatabaseName)
	if f.info.ReadOnly {
		b.WriteString(" · read-only")
	}
	h := Hover{Contents: MarkupContent{Kind: "markdown", Value: b.String()}}
	if f.from >= 0 {
		h.Range = &Range{Start: PositionAt(snap.doc.text, f.from, snap.enc), End: PositionAt(snap.doc.text, f.to, snap.enc)}
	}
	sess.beforeAnswer("textDocument/hover")
	if !sess.current(snap) || !sess.stillTrue(f.b.target, f.info.Generations) {
		return nil, nil
	}
	return h, nil
}

// objectRef is an object of a granted target.
type objectRef struct {
	Profile  m.ProfileID
	Database m.DatabaseID
	Schema   string
	Name     string
}

// URI form: troth://object/<profile>/<database>/<schema>/<name>, every
// segment percent-encoded. Profile and database are Troth's own ids.
func (o objectRef) uri() string {
	seg := func(s string) string { return url.PathEscape(s) }
	return "troth://object/" + seg(string(o.Profile)) + "/" + seg(string(o.Database)) + "/" + seg(o.Schema) + "/" + seg(o.Name)
}

func parseObjectURI(s string) (objectRef, bool) {
	rest, ok := strings.CutPrefix(s, "troth://object/")
	if !ok {
		return objectRef{}, false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 4 {
		return objectRef{}, false
	}
	var dec [4]string
	for i, p := range parts {
		v, err := url.PathUnescape(p)
		if err != nil || (v == "" && i != 2) {
			return objectRef{}, false
		}
		dec[i] = v
	}
	return objectRef{Profile: m.ProfileID(dec[0]), Database: m.DatabaseID(dec[1]), Schema: dec[2], Name: dec[3]}, true
}

// objectOf finds the object an origin such as Billing.dbo.Orders names.
func objectOf(origin string, catalog complete.Catalog, info api.EditorCatalogInfo, profile m.ProfileID) (objectRef, bool) {
	for _, db := range catalog.Databases {
		if db.Names == nil {
			continue
		}
		var id m.DatabaseID
		for k, name := range info.Names {
			if name == db.Name {
				id = k
			}
		}
		if id == "" {
			continue
		}
		for _, o := range db.Names.Objects {
			if strings.EqualFold(db.Name+"."+o.Schema+"."+o.Name, origin) {
				return objectRef{Profile: profile, Database: id, Schema: o.Schema, Name: o.Name}, true
			}
		}
	}
	return objectRef{}, false
}

func (sess *session) objectAt(snap snapshot, pos Position) (objectRef, found, bool) {
	f, ok := sess.lookup(snap, pos)
	if !ok {
		return objectRef{}, found{}, false
	}
	origin := f.origin
	if f.item.Kind == api.SuggestJoin || origin == "" {
		return objectRef{}, found{}, false
	}
	ref, ok := objectOf(origin, f.catalog, f.info, f.b.target.Profile)
	return ref, f, ok
}

func (sess *session) definition(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	var p TextDocumentPositionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "the definition parameters could not be read"}
	}
	ref, f, ok := sess.objectAt(snap, p.Position)
	if !ok {
		return nil, nil
	}
	sess.beforeAnswer("textDocument/definition")
	if !sess.current(snap) || !sess.stillTrue(f.b.target, f.info.Generations) {
		return nil, nil
	}
	return []Location{{URI: ref.uri()}}, nil
}

// allowed reports whether an object's database belongs to a grant that this
// editor may use now: a granted root of its folders, with reviewed rules.
func (sess *session) allowed(snap snapshot, profile m.ProfileID, db m.DatabaseID) (string, bool) {
	for _, r := range snap.roots {
		if r.problem != "" {
			continue
		}
		g := sess.srv.grantFor(r.key)
		rules := snap.rules[r.key]
		if g == nil || rules == nil || rules.problem != "" || rules.print != g.print {
			continue
		}
		targets := []api.EditorTarget{g.target}
		for _, t := range g.aliases {
			targets = append(targets, t)
		}
		for _, t := range g.overrides {
			targets = append(targets, t)
		}
		for _, t := range targets {
			if t.Profile == profile && (t.Database == db || slices.Contains(t.Also, db)) {
				return r.key, true
			}
		}
	}
	return "", false
}

// stillAllowed reports, just before an answer about ref is sent, that
// nothing it was made from has changed: the editor's folders and rules, every
// grant, the approval of ref's database, and the generation of each database
// the answer used.
func (sess *session) stillAllowed(snap snapshot, ref objectRef, gens map[m.DatabaseID]api.EditorGeneration) bool {
	if !sess.current(snap) {
		return false
	}
	if _, ok := sess.allowed(snap, ref.Profile, ref.Database); !ok {
		return false
	}
	return sess.stillTrue(api.EditorTarget{Profile: ref.Profile, Database: ref.Database}, gens)
}

type objectTextParams struct {
	URI string `json:"uri"`
}

type objectTextResult struct {
	URI        string `json:"uri"`
	LanguageID string `json:"languageId"`
	Text       string `json:"text"`
}

func (sess *session) objectText(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	var p objectTextParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "the parameters could not be read"}
	}
	ref, ok := parseObjectURI(p.URI)
	if !ok {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "not a troth://object URI"}
	}
	if _, ok := sess.allowed(snap, ref.Profile, ref.Database); !ok {
		return nil, &ResponseError{Code: CodeRefused, Message: "This database is not approved for any folder of this editor."}
	}
	catalog, info := sess.srv.cfg.Catalogs.EditorCatalog(api.EditorTarget{Profile: ref.Profile, Database: ref.Database})
	if info.Problem != "" {
		return nil, &ResponseError{Code: CodeRefused, Message: info.Problem}
	}
	text, ok := renderObject(ref, catalog, info)
	if !ok {
		return nil, &ResponseError{Code: CodeRefused, Message: "Troth holds no such object."}
	}
	sess.beforeAnswer("troth/objectText")
	if !sess.stillAllowed(snap, ref, info.Generations) {
		return nil, &ResponseError{Code: CodeContentModified, Message: "changed while the text was made; ask again"}
	}
	return objectTextResult{URI: p.URI, LanguageID: "plaintext", Text: text}, nil
}

// renderObject writes the read-only definition: full path, columns, keys and
// foreign keys, from what is held.
func renderObject(ref objectRef, catalog complete.Catalog, info api.EditorCatalogInfo) (string, bool) {
	var db *complete.Database
	for i := range catalog.Databases {
		if catalog.Databases[i].Own {
			db = &catalog.Databases[i]
		}
	}
	if db == nil || db.Names == nil {
		return "", false
	}
	var obj *m.Object
	for i, o := range db.Names.Objects {
		if o.Schema == ref.Schema && o.Name == ref.Name {
			obj = &db.Names.Objects[i]
		}
	}
	if obj == nil {
		return "", false
	}
	outline := db.Names.Outlines[obj.Key]
	var b strings.Builder
	fmt.Fprintf(&b, "%s.%s.%s (%s)\n", db.Name, obj.Schema, obj.Name, obj.Key.Class)
	fmt.Fprintf(&b, "%s · %s", info.Connection, db.Name)
	if info.ReadOnly {
		b.WriteString(" · read-only")
	}
	switch {
	case db.Old != "":
		b.WriteString(" · stale: " + db.Old)
	case db.OnlyVisible:
		b.WriteString(" · partial: the login may not see everything")
	default:
		b.WriteString(" · current")
	}
	b.WriteString("\nShown by Troth from what it has read. Nothing was asked of the server.\n")
	if len(outline.Columns) > 0 {
		b.WriteString("\nColumns\n")
		width := 0
		for _, c := range outline.Columns {
			width = max(width, len(c.Name))
		}
		for _, c := range outline.Columns {
			var notes []string
			if !c.Nullable {
				notes = append(notes, "not null")
			}
			if c.Identity {
				notes = append(notes, "identity")
			}
			if c.Computed {
				notes = append(notes, "computed")
			}
			if c.HasDefault {
				notes = append(notes, "default")
			}
			fmt.Fprintf(&b, "  %-*s  %s", width, c.Name, c.Type)
			if len(notes) > 0 {
				b.WriteString("  " + strings.Join(notes, ", "))
			}
			b.WriteString("\n")
		}
	}
	if len(outline.Parameters) > 0 {
		b.WriteString("\nParameters\n")
		for _, p := range outline.Parameters {
			fmt.Fprintf(&b, "  %+v\n", p)
		}
	}
	if len(outline.Keys) > 0 {
		b.WriteString("\nKeys\n")
		for _, k := range outline.Keys {
			kind := "index"
			switch {
			case k.Primary:
				kind = "primary key"
			case k.Unique:
				kind = "unique"
			}
			fmt.Fprintf(&b, "  %s  %s (%s)\n", k.Name, kind, strings.Join(k.Columns, ", "))
		}
	}
	var out, in []string
	for _, e := range db.Names.Edges {
		if e.From.Key == obj.Key {
			out = append(out, fmt.Sprintf("  %s  (%s) -> %s", e.Name, strings.Join(e.From.Columns, ", "), endWords(e.To, obj.Key.DB)))
		}
		if e.To.Key == obj.Key && e.To.State == m.EndResolved && e.From.Key.DB == obj.Key.DB {
			in = append(in, fmt.Sprintf("  %s  %s.%s (%s)", e.Name, e.From.Schema, e.From.Name, strings.Join(e.From.Columns, ", ")))
		}
	}
	if len(out) > 0 {
		b.WriteString("\nForeign keys\n" + strings.Join(out, "\n") + "\n")
	}
	if len(in) > 0 {
		b.WriteString("\nReferenced by\n" + strings.Join(in, "\n") + "\n")
	}
	return b.String(), true
}

// endWords names the other end of a foreign key, as MCP does (mcp endOf):
// only an end in this same database is named. One in another database, which
// the folder may not be approved for, is said to be there and nothing more.
func endWords(end m.EdgeEnd, db m.DatabaseID) string {
	if end.Database != "" {
		return "a table in another database"
	}
	name := fmt.Sprintf("%s.%s (%s)", end.Schema, end.Name, strings.Join(end.Columns, ", "))
	switch end.State {
	case m.EndResolved:
		if end.Key.DB != db {
			return "a table in another database"
		}
		return name
	case m.EndOutsideScope:
		return "a table in another database"
	case m.EndNotAccessible:
		return name + ", which the login cannot see"
	case m.EndMissing:
		return name + ", which does not exist"
	}
	return "a table Troth could not identify"
}

// openParams name an object to show, by its address or where it is written;
// or, with RootURI alone, a workspace folder: Troth then shows its settings
// for editors, where the folder and its databases are.
type openParams struct {
	RootURI      string                  `json:"rootUri,omitempty"`
	URI          string                  `json:"uri,omitempty"`
	TextDocument *TextDocumentIdentifier `json:"textDocument,omitempty"`
	Position     *Position               `json:"position,omitempty"`
}

func (sess *session) openInTroth(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	var p openParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "the parameters could not be read"}
	}
	if p.RootURI != "" {
		return sess.openFolderInTroth(snap, p.RootURI)
	}
	var ref objectRef
	var ok bool
	switch {
	case p.URI != "":
		ref, ok = parseObjectURI(p.URI)
	case p.TextDocument != nil && p.Position != nil:
		ref, _, ok = sess.objectAt(snap, *p.Position)
	}
	if !ok {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "There is no object here to open."}
	}
	rootKey, ok := sess.allowed(snap, ref.Profile, ref.Database)
	if !ok {
		return nil, &ResponseError{Code: CodeRefused, Message: "This database is not approved for any folder of this editor."}
	}
	info := sess.srv.cfg.Catalogs.EditorInfo(api.EditorTarget{Profile: ref.Profile, Database: ref.Database})
	sess.beforeAnswer("troth/openInTroth")
	if info.Problem != "" || !sess.stillAllowed(snap, ref, info.Generations) {
		return nil, &ResponseError{Code: CodeContentModified, Message: "changed while the object was looked up; ask again"}
	}
	delivered := sess.srv.open(api.EditorOpen{Kind: api.EditorOpenObject, Root: rootKey, Client: snap.client,
		Profile: ref.Profile, Database: ref.Database, Schema: ref.Schema, Name: ref.Name})
	return map[string]bool{"delivered": delivered}, nil
}

// openFolderInTroth brings Troth forward at its settings for editors. It asks
// for nothing to be approved, unlike troth/requestBinding.
func (sess *session) openFolderInTroth(snap snapshot, rootURI string) (any, *ResponseError) {
	r, _ := sess.rootOf(snap, bindingParams{RootURI: rootURI})
	if r == nil {
		return nil, &ResponseError{Code: CodeRefused, Message: "This is none of the editor's workspace folders."}
	}
	delivered := sess.srv.open(api.EditorOpen{Kind: api.EditorOpenRequest, Root: r.key, Client: snap.client})
	return map[string]bool{"delivered": delivered}, nil
}
