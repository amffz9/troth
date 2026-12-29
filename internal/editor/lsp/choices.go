package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"troth/internal/api"
	"troth/internal/editor/scope"
	m "troth/internal/model"
)

// The menu of databases an editor offers for files and folders.
//
// troth/choices lists the targets the user has approved for a root, and
// troth/choose gives one of them to files and folders, or takes their own
// choice away. An editor may do that without asking in Troth because it gives
// no name that was not approved for this root already: a target is offered
// whole, with exactly the further databases it was approved with.

// maxChosenPaths is how many files and folders one request may name.
const maxChosenPaths = 500

// --- targets and paths of a grant -------------------------------------------

// targetID names a target within its grant: the same connection, database and
// further databases give the same text.
func targetID(t api.EditorTarget) string {
	also := make([]string, 0, len(t.Also))
	for _, id := range t.Also {
		also = append(also, string(id))
	}
	sort.Strings(also)
	id, _ := json.Marshal([]any{t.Profile, t.Database, also})
	return string(id)
}

// targets are all targets approved for the grant's root, each once: the
// default, those of aliases, folders and files, and the further choices.
func (g *grant) targets() []api.EditorTarget {
	all := []api.EditorTarget{g.target}
	for _, some := range []map[string]api.EditorTarget{g.aliases, g.folders, g.overrides} {
		keys := make([]string, 0, len(some))
		for key := range some {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			all = append(all, some[key])
		}
	}
	all = append(all, g.choices...)
	seen := map[string]bool{}
	return slices.DeleteFunc(all, func(t api.EditorTarget) bool {
		id := targetID(t)
		again := seen[id]
		seen[id] = true
		return again
	})
}

// addChoices keeps targets that the grant does not have already.
func (g *grant) addChoices(targets []api.EditorTarget) error {
	have := map[string]bool{}
	for _, t := range g.targets() {
		have[targetID(t)] = true
	}
	for _, t := range targets {
		if id := targetID(t); !have[id] {
			have[id] = true
			g.choices = append(g.choices, cloneTarget(t))
		}
	}
	if len(g.choices) > maxGrantChoice {
		return errors.New("too many databases are kept for this folder; remove some in Troth")
	}
	return nil
}

// setPaths gives checked paths a target of their own, or none.
func (g *grant) setPaths(paths []api.EditorPath, target *api.EditorTarget) error {
	for _, p := range paths {
		own := g.overrides
		if p.Folder {
			own = g.folders
		}
		if target == nil {
			delete(own, p.Path)
		} else {
			own[p.Path] = cloneTarget(*target)
		}
	}
	if len(g.overrides)+len(g.folders) > maxGrantPaths {
		return errors.New("too many files and folders have a database of their own; choose one for the folder above them")
	}
	return nil
}

// checkPaths returns the paths in their normal form, sorted and each once.
func checkPaths(paths []api.EditorPath) ([]api.EditorPath, error) {
	if len(paths) > maxChosenPaths {
		return nil, fmt.Errorf("choose at most %d files and folders at once, or the folder above them", maxChosenPaths)
	}
	var out []api.EditorPath
	for _, p := range paths {
		normal, ok := scope.Normalize(p.Path)
		if p.Folder {
			normal, ok = folderPath(p.Path)
		}
		if !ok {
			return nil, errors.New("a path must be one inside the folder")
		}
		out = append(out, api.EditorPath{Path: normal, Folder: p.Folder})
	}
	slices.SortFunc(out, func(a, b api.EditorPath) int {
		if a.Folder != b.Folder {
			if a.Folder {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	return slices.Compact(out), nil
}

// pathWords says which files and folders are meant.
func pathWords(paths []api.EditorPath) string {
	if len(paths) != 1 {
		return fmt.Sprintf("%d files and folders", len(paths))
	}
	switch p := paths[0]; {
	case p.Path == scope.WholeRoot:
		return "the whole folder"
	case p.Folder:
		return "the folder " + p.Path
	}
	return "this file"
}

// choose gives paths of a root the approved target with this id, or takes
// their own away when id is "". No approved target gets lost by it: one that
// is no longer in use is kept as a further choice.
func (s *Server) choose(root string, paths []api.EditorPath, id string) error {
	_, err := s.edit(root, func(g *grant) error {
		before := g.targets()
		var target *api.EditorTarget
		if id != "" {
			i := slices.IndexFunc(before, func(t api.EditorTarget) bool { return targetID(t) == id })
			if i < 0 {
				return errors.New("this database is not approved for the folder any more")
			}
			target = &before[i]
		}
		if err := g.setPaths(paths, target); err != nil {
			return err
		}
		return g.addChoices(before)
	})
	return err
}

// --- requests ---------------------------------------------------------------

// PathParam is a file or folder as an editor names it.
type PathParam struct {
	URI    string `json:"uri"`
	Folder bool   `json:"folder,omitempty"`
}

type chooseParams struct {
	Paths  []PathParam `json:"paths"`
	Choice string      `json:"choice,omitempty"` // a ChoiceView's ID; "" clears
}

// ChoicesResult is the answer to troth/choices and troth/choose. State is
// StateBound when there is something to choose from; else Reason says why not.
type ChoicesResult struct {
	State     State        `json:"state"`
	Reason    string       `json:"reason"`
	Action    string       `json:"action"`
	Root      string       `json:"root,omitempty"`
	RootLabel string       `json:"rootLabel,omitempty"`
	Choices   []ChoiceView `json:"choices"`
	Paths     []PathView   `json:"paths"`
}

// ChoiceView is one approved target.
type ChoiceView struct {
	ID         string   `json:"id"`
	Connection string   `json:"connection"`
	Database   string   `json:"database"`
	Also       []string `json:"also"` // names of the further databases
	ReadOnly   bool     `json:"readOnly"`
	Default    bool     `json:"default"`           // the root's default
	Aliases    []string `json:"aliases"`           // of the rule file
	Problem    string   `json:"problem,omitempty"` // why it gives no names now
}

// PathView says what a file or folder has now.
type PathView struct {
	Path   string `json:"path"`
	Folder bool   `json:"folder"`
	Own    string `json:"own,omitempty"` // the ID of its own choice
	// Applies is what applies now, as "connection / database", and From where
	// that comes from. Without is what would apply without its own choice.
	Applies     string `json:"applies"`
	From        string `json:"from"`
	Without     string `json:"without,omitempty"`
	WithoutFrom string `json:"withoutFrom,omitempty"`
}

// placeAll finds the one workspace folder that holds every path. Without one,
// its state and reason say why.
func (sess *session) placeAll(snap snapshot, params []PathParam) (placed, []api.EditorPath) {
	refuse := func(state State, reason string) (placed, []api.EditorPath) {
		return placed{state: state, reason: reason}, nil
	}
	if len(params) == 0 {
		return refuse(StateNoRoot, "Name a file or folder.")
	}
	var first placed
	var paths []api.EditorPath
	for i, p := range params {
		at := sess.place(snap, p.URI)
		switch {
		case at.root == nil:
			return at, nil
		case at.path == scope.WholeRoot && !p.Folder:
			return refuse(StateNoRoot, "Name a file inside the folder.")
		case i > 0 && at.root != first.root:
			return refuse(StateNoRoot, "These are in different workspace folders. Choose for one of them at a time.")
		}
		first = at
		paths = append(paths, api.EditorPath{Path: at.path, Folder: p.Folder})
	}
	checked, err := checkPaths(paths)
	if err != nil {
		return refuse(StateNoRoot, err.Error())
	}
	return first, checked
}

func readPaths(params json.RawMessage) (chooseParams, *ResponseError) {
	var p chooseParams
	if err := json.Unmarshal(params, &p); err != nil {
		return p, &ResponseError{Code: CodeInvalidParams, Message: "the parameters could not be read"}
	}
	return p, nil
}

func (sess *session) choices(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	p, problem := readPaths(params)
	if problem != nil {
		return nil, problem
	}
	res := sess.choicesOf(snap, p.Paths)
	sess.beforeAnswer("troth/choices")
	if !sess.current(snap) {
		return nil, &ResponseError{Code: CodeContentModified, Message: "changed while the databases were listed; ask again"}
	}
	return res, nil
}

func (sess *session) choose(ctx context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	p, problem := readPaths(params)
	if problem != nil {
		return nil, problem
	}
	at, paths := sess.placeAll(snap, p.Paths)
	if at.root == nil {
		return nil, &ResponseError{Code: CodeRefused, Message: at.reason}
	}
	if b := sess.approved(snap, at.root); b.state != StateNoTarget {
		return nil, &ResponseError{Code: CodeRefused, Message: b.reason}
	}
	if err := sess.srv.choose(at.root.key, paths, p.Choice); err != nil {
		return nil, &ResponseError{Code: CodeRefused, Message: err.Error()}
	}
	return sess.choicesOf(sess.snapshot(""), p.Paths), nil
}

type shareRuleParams struct {
	Path  PathParam `json:"path"`
	Alias string    `json:"alias"`
	Text  *string   `json:"text"` // the rule file as it is; null when there is none
}

// ShareRuleResult is the rule file as it would be. The editor shows it and
// writes it when the user agrees; the change is then reviewed in Troth like
// any other.
type ShareRuleResult struct {
	Text string `json:"text"`
}

// shareRule writes a personal choice as a rule for the team.
func (sess *session) shareRule(_ context.Context, snap snapshot, params json.RawMessage) (any, *ResponseError) {
	var p shareRuleParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "the parameters could not be read"}
	}
	at, paths := sess.placeAll(snap, []PathParam{p.Path})
	if at.root == nil {
		return nil, &ResponseError{Code: CodeRefused, Message: at.reason}
	}
	file := ""
	if p.Text != nil {
		file = *p.Text
	}
	text, err := scope.AddRule(file, paths[0].Path, paths[0].Folder, p.Alias)
	if err != nil {
		return nil, &ResponseError{Code: CodeRefused, Message: err.Error()}
	}
	if len(text) > maxRulesFile {
		return nil, &ResponseError{Code: CodeRefused, Message: "the rule file is too large for another rule"}
	}
	return ShareRuleResult{Text: text}, nil
}

func (sess *session) choicesOf(snap snapshot, params []PathParam) ChoicesResult {
	res := ChoicesResult{Choices: []ChoiceView{}, Paths: []PathView{}}
	at, paths := sess.placeAll(snap, params)
	if at.root == nil {
		res.State, res.Reason, res.Action = at.state, at.reason, "none"
		return res
	}
	b := sess.approved(snap, at.root)
	res.Root, res.RootLabel = at.root.key, rootLabel(at.root.id)
	if b.state != StateNoTarget {
		res.State, res.Reason, res.Action = b.state, b.reason, actions[b.state]
		return res
	}
	res.State, res.Action = StateBound, "none"
	for _, t := range b.grant.targets() {
		if view, ok := sess.choiceView(b.grant, t); ok {
			res.Choices = append(res.Choices, view)
		}
	}
	for _, p := range paths {
		res.Paths = append(res.Paths, sess.pathView(b, p))
	}
	return res
}

// choiceView describes a target. One whose connection or database is gone, or
// cannot be named, is left out.
func (sess *session) choiceView(g *grant, t api.EditorTarget) (ChoiceView, bool) {
	_, info := sess.srv.cfg.Catalogs.EditorCatalog(t)
	if info.Missing || info.Connection == "" {
		return ChoiceView{}, false
	}
	v := ChoiceView{ID: targetID(t), Connection: info.Connection, Database: info.DatabaseName, ReadOnly: info.ReadOnly,
		Default: targetID(t) == targetID(g.target), Also: []string{}, Aliases: []string{}, Problem: info.Problem}
	for _, id := range t.Also {
		if _, other := sess.srv.cfg.Catalogs.EditorCatalog(api.EditorTarget{Profile: t.Profile, Database: id, Also: []m.DatabaseID{}}); !other.Missing && other.DatabaseName != "" {
			v.Also = append(v.Also, other.DatabaseName)
		}
	}
	for alias, other := range g.aliases {
		if targetID(other) == v.ID {
			v.Aliases = append(v.Aliases, alias)
		}
	}
	sort.Strings(v.Aliases)
	return v, true
}

func (sess *session) pathView(b binding, p api.EditorPath) PathView {
	v := PathView{Path: p.Path, Folder: p.Folder}
	v.Applies, v.From = sess.appliesTo(b, p)
	own := b.grant.overrides
	if p.Folder {
		own = b.grant.folders
	}
	if t, ok := own[p.Path]; ok {
		v.Own = targetID(t)
		b.grant = b.grant.clone()
		_ = b.grant.setPaths([]api.EditorPath{p}, nil)
		v.Without, v.WithoutFrom = sess.appliesTo(b, p)
	}
	return v
}

// appliesTo says what a path gets, and from where. For a folder that is what
// its files get unless a rule or a choice of their own says otherwise.
func (sess *session) appliesTo(b binding, p api.EditorPath) (applies, from string) {
	if p.Folder {
		// A folder is asked about as a file in it that no rule and no choice names.
		b.file, b.rules = strings.TrimPrefix(p.Path+"/any", scope.WholeRoot+"/"), &seenRules{}
		b.grant = b.grant.clone()
		b.grant.overrides = nil
	} else {
		b.file = p.Path
	}
	b.resolve()
	if b.state != StateBound {
		return "", b.reason
	}
	_, info := sess.srv.cfg.Catalogs.EditorCatalog(b.target)
	if info.Connection == "" {
		return "", info.Problem
	}
	return info.Connection + " / " + info.DatabaseName, sourceWords(b.result.Candidates[0], p)
}

// sourceWords says where a winner comes from, seen from the path asked about.
func sourceWords(c scope.Candidate, p api.EditorPath) string {
	switch c.Source {
	case scope.SourceLocalOverride:
		return "its own choice"
	case scope.SourceLocalFolder:
		if p.Folder && p.Path == c.Pattern {
			return "its own choice"
		}
		return "the folder " + c.Pattern
	case scope.SourceLocalRoot:
		if p.Path == scope.WholeRoot {
			return "its own choice"
		}
		return "the choice for the whole folder"
	case scope.SourceFolderDefault:
		return "the default approved in Troth"
	}
	return fmt.Sprintf("line %d of .troth/scope.toml", c.Line)
}
