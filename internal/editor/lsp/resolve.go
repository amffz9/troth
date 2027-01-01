package lsp

import (
	"fmt"
	"slices"
	"strings"

	"troth/internal/api"
	"troth/internal/complete"
	"troth/internal/editor/scope"
	m "troth/internal/model"
)

// State says whether a document can get names, and if not, what is missing.
// Every state but StateBound gives no names.
type State string

const (
	StateBound        State = "bound"         // names are given
	StateNotRunning   State = "not-running"   // only from the proxy: Troth is not running
	StateUnsupported  State = "unsupported"   // not a file on disk, or nothing Troth reads
	StateUnmapped     State = "unmapped"      // the folder cannot be placed (WSL distribution unknown, network path)
	StateNoRoot       State = "no-root"       // the file is in none of the editor's workspace folders
	StateUnbound      State = "unbound"       // the folder is not approved in Troth
	StatePending      State = "pending"       // approval was asked for and waits in Troth
	StateRulesUnknown State = "rules-unknown" // the editor has not sent .troth/scope.toml (or its absence)
	StateRulesInvalid State = "rules-invalid" // .troth/scope.toml cannot be read
	StateSuspended    State = "suspended"     // the rule file changed and waits for review in Troth
	StateUnboundAlias State = "unbound-alias" // the winning rule names an alias with no target
	StateNoTarget     State = "no-target"     // nothing matches the file
	StateUnavailable  State = "unavailable"   // the target cannot be used now: not connected, another database, missing
)

// Internal alias names for the folder default and the user's own choices. They
// cannot clash with an alias of the rule file, which has no '~'.
const (
	defaultAlias  = "~default"
	overrideAlias = "~file:"
	folderAlias   = "~folder:"
)

// binding is where a document's names come from, or why there are none.
type binding struct {
	state  State
	reason string
	root   *root
	file   string // root-relative
	grant  *grant
	result scope.Result
	rule   *scope.Rule // the winning shared rule, if a rule won
	target api.EditorTarget
	rules  *seenRules
}

func (b binding) bound() bool { return b.state == StateBound }

// placed is where a file or folder of the editor lies.
type placed struct {
	root *root
	path string // root-relative; scope.WholeRoot for the root itself
	// state and reason say why there is no root.
	state  State
	reason string
}

// place finds the workspace folder that holds uri, the innermost of several.
func (sess *session) place(snap snapshot, uri string) placed {
	id, why := placeOf(uri, sess.origin, sess.srv.cfg.DrivePaths)
	if why != "" {
		state := StateUnmapped
		if why == whyNotFile {
			state = StateUnsupported
		}
		return placed{state: state, reason: why}
	}
	at := placed{state: StateNoRoot, reason: "This file is in none of the editor's workspace folders, so it gets no names."}
	for _, r := range snap.roots {
		if r.problem != "" || (at.root != nil && len(r.id.Path) <= len(at.root.id.Path)) {
			continue
		}
		if id == r.id {
			at = placed{root: r, path: scope.WholeRoot}
		} else if path, ok := within(r.id, id); ok {
			at = placed{root: r, path: path}
		}
	}
	return at
}

// approved finds the grant and the reviewed rules of a root. Without them the
// binding's state says what is missing.
func (sess *session) approved(snap snapshot, r *root) binding {
	b := binding{root: r}
	b.grant = sess.srv.grantFor(r.key)
	if b.grant == nil {
		b.state, b.reason = StateUnbound, "This folder is not approved in Troth. Use Connect Folder to ask for it."
		if sess.srv.pendingFor(r.key) != "" {
			b.state, b.reason = StatePending, "Troth has been asked to approve this folder; the answer is given in Troth."
		}
		return b
	}
	b.rules = snap.rules[r.key]
	switch {
	case b.rules == nil:
		b.state, b.reason = StateRulesUnknown, "The editor has not sent the folder's rule file yet."
	case b.rules.problem != "":
		b.state, b.reason = StateRulesInvalid, "The rule file .troth/scope.toml cannot be read: "+b.rules.problem
	case b.rules.print != b.grant.print:
		b.state, b.reason = StateSuspended, "The rule file .troth/scope.toml has changed. Review it in Troth to use this folder again."
	default:
		b.state = StateNoTarget
	}
	return b
}

// bind resolves a document of snap. It does not look at the catalog.
func (sess *session) bind(snap snapshot, uri string) binding {
	at := sess.place(snap, uri)
	if at.root == nil {
		return binding{state: at.state, reason: at.reason}
	}
	b := sess.approved(snap, at.root)
	b.file = at.path
	if b.state == StateNoTarget {
		b.resolve()
	}
	return b
}

// resolve finds what applies to the binding's file, under its grant and rules.
func (b *binding) resolve() {
	local := scope.Local{FolderDefault: defaultAlias, FileOverrides: map[string]string{}, FolderChoices: map[string]string{}}
	bindings := map[string]scope.Binding{defaultAlias: toBinding(b.grant.target)}
	for alias, t := range b.grant.aliases {
		bindings[alias] = toBinding(t)
	}
	for file, t := range b.grant.overrides {
		local.FileOverrides[file] = overrideAlias + file
		bindings[overrideAlias+file] = toBinding(t)
	}
	for folder, t := range b.grant.folders {
		local.FolderChoices[folder] = folderAlias + folder
		bindings[folderAlias+folder] = toBinding(t)
	}
	b.result = scope.Resolve(b.file, b.rules.rules, local, bindings)
	switch b.result.Status {
	case scope.StatusBound:
		b.state = StateBound
		b.target = fromBinding(b.result.Binding)
		b.rule = winningRule(b.result, b.rules.rules)
		if b.rule != nil {
			b.target.Also = withAlso(b.target, b.rule.Also, b.grant)
		}
		b.reason = describeWinner(b.result)
	case scope.StatusUnboundAlias:
		b.state = StateUnboundAlias
		b.reason = fmt.Sprintf("The rule for this file names %q, which has no target in Troth. Bind the alias in Troth; no other rule is used instead.", b.result.NeedsAlias)
	case scope.StatusOutsideRoot:
		b.state, b.reason = StateNoRoot, b.result.Reason
	default:
		b.state, b.reason = StateNoTarget, "Nothing binds this file to a database."
	}
}

// resolveFolder finds what applies to the files of a folder that no rule and
// no choice of their own names: it asks for any such file in it.
func (b *binding) resolveFolder(folder string) {
	anyFile := *b
	anyFile.file, anyFile.rules = strings.TrimPrefix(folder+"/any", scope.WholeRoot+"/"), &seenRules{}
	anyFile.grant = b.grant.clone()
	anyFile.grant.overrides = nil
	anyFile.resolve()
	b.state, b.reason, b.target, b.result = anyFile.state, anyFile.reason, anyFile.target, anyFile.result
}

func toBinding(t api.EditorTarget) scope.Binding {
	b := scope.Binding{Profile: string(t.Profile), Database: string(t.Database)}
	for _, id := range t.Also {
		b.Also = append(b.Also, string(id))
	}
	return b
}

func fromBinding(b scope.Binding) api.EditorTarget {
	t := api.EditorTarget{Profile: m.ProfileID(b.Profile), Database: m.DatabaseID(b.Database), Also: []m.DatabaseID{}}
	for _, id := range b.Also {
		t.Also = append(t.Also, m.DatabaseID(id))
	}
	return t
}

func winningRule(res scope.Result, rules []scope.Rule) *scope.Rule {
	if len(res.Candidates) == 0 {
		return nil
	}
	c := res.Candidates[0]
	if c.Source != scope.SourceSharedExact && c.Source != scope.SourceSharedGlob {
		return nil
	}
	for i := range rules {
		if rules[i].Line == c.Line && rules[i].Path == c.Pattern {
			return &rules[i]
		}
	}
	return nil
}

// withAlso adds the databases of a rule's further aliases, when they are on
// the same connection: one query cannot name a database of another.
func withAlso(t api.EditorTarget, aliases []string, g *grant) []m.DatabaseID {
	also := slices.Clone(t.Also)
	for _, alias := range aliases {
		other, ok := g.aliases[alias]
		if !ok || other.Profile != t.Profile {
			continue
		}
		for _, id := range append([]m.DatabaseID{other.Database}, other.Also...) {
			if id != t.Database && !slices.Contains(also, id) {
				also = append(also, id)
			}
		}
	}
	return also
}

// describeWinner says in words what bound the file.
func describeWinner(res scope.Result) string {
	if len(res.Candidates) == 0 {
		return ""
	}
	c := res.Candidates[0]
	switch c.Source {
	case scope.SourceFolderDefault:
		return "Bound by the folder default."
	case scope.SourceLocalOverride:
		return "Bound by the choice for this file."
	case scope.SourceLocalFolder:
		return "Bound by the choice for the folder " + c.Pattern + "."
	case scope.SourceLocalRoot:
		return "Bound by the choice for the whole folder."
	}
	return fmt.Sprintf("Bound by alias %q of the %s at line %d.", c.Alias, c.Source, c.Line)
}

// displayAlias hides the internal names, which no alias of a rule file can have.
func displayAlias(alias string) string {
	if strings.HasPrefix(alias, "~") {
		return ""
	}
	return alias
}

// catalogFor fetches the target's catalog and says why it cannot be used.
func (sess *session) catalogFor(b *binding) (complete.Catalog, api.EditorCatalogInfo) {
	catalog, info := sess.srv.cfg.Catalogs.EditorCatalog(b.target)
	if info.Problem != "" {
		b.state, b.reason = StateUnavailable, info.Problem
	}
	return catalog, info
}

// stillTrue reports whether the catalog's generations are unchanged and the
// target is still usable.
func (sess *session) stillTrue(target api.EditorTarget, gens map[m.DatabaseID]api.EditorGeneration) bool {
	info := sess.srv.cfg.Catalogs.EditorInfo(target)
	if info.Problem != "" || len(info.Generations) != len(gens) {
		return false
	}
	for id, g := range gens {
		if info.Generations[id] != g {
			return false
		}
	}
	return true
}
