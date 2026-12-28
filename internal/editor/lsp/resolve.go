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

// Internal alias names for the folder default and file overrides. They
// cannot clash with an alias of the rule file, which has no '~'.
const (
	defaultAlias  = "~folder"
	overrideAlias = "~file:"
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

// bind resolves a document of snap. It does not look at the catalog.
func (sess *session) bind(snap snapshot, uri string) binding {
	id, why := placeOf(uri, sess.origin, sess.srv.cfg.DrivePaths)
	if why != "" {
		state := StateUnmapped
		if why == whyNotFile {
			state = StateUnsupported
		}
		return binding{state: state, reason: why}
	}
	var best *root
	var rel string
	for _, r := range snap.roots {
		if r.problem != "" {
			continue
		}
		if file, ok := within(r.id, id); ok && (best == nil || len(r.id.Path) > len(best.id.Path)) {
			best, rel = r, file
		}
	}
	if best == nil {
		return binding{state: StateNoRoot, reason: "This file is in none of the editor's workspace folders, so it gets no names."}
	}
	b := binding{root: best, file: rel}
	b.grant = sess.srv.grantFor(best.key)
	if b.grant == nil {
		b.state, b.reason = StateUnbound, "This folder is not approved in Troth. Use Bind folder to ask for it."
		if sess.srv.pendingFor(best.key) != "" {
			b.state, b.reason = StatePending, "Troth has been asked to approve this folder; the answer is given in Troth."
		}
		return b
	}
	b.rules = snap.rules[best.key]
	switch {
	case b.rules == nil:
		b.state, b.reason = StateRulesUnknown, "The editor has not sent the folder's rule file yet."
		return b
	case b.rules.problem != "":
		b.state, b.reason = StateRulesInvalid, "The rule file .troth/scope.toml cannot be read: "+b.rules.problem
		return b
	case b.rules.print != b.grant.print:
		b.state, b.reason = StateSuspended, "The rule file .troth/scope.toml has changed. Review it in Troth to use this folder again."
		return b
	}

	local := scope.Local{FolderDefault: defaultAlias, FileOverrides: map[string]string{}}
	bindings := map[string]scope.Binding{defaultAlias: toBinding(b.grant.target)}
	for alias, t := range b.grant.aliases {
		bindings[alias] = toBinding(t)
	}
	for file, t := range b.grant.overrides {
		local.FileOverrides[file] = overrideAlias + file
		bindings[overrideAlias+file] = toBinding(t)
	}
	b.result = scope.Resolve(rel, b.rules.rules, local, bindings)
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
	return b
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
		return "Bound by a file override in Troth."
	}
	return fmt.Sprintf("Bound by alias %q of the %s at line %d.", c.Alias, c.Source, c.Line)
}

// displayAlias hides the internal names of the default and of overrides.
func displayAlias(alias string) string {
	if alias == defaultAlias || strings.HasPrefix(alias, overrideAlias) {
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
	_, info := sess.srv.cfg.Catalogs.EditorCatalog(target)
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
