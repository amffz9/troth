package core

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
)

// Approval returns the panel of section 3.3 for one server. No I/O.
func (c *Core) Approval(ctx context.Context, profileID m.ProfileID) (api.ApprovalView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	profile, err := c.profLocked(profileID)
	if err != nil {
		return api.ApprovalView{}, err
	}
	return c.approvalViewLocked(profile), nil
}

// approvalViewLocked lists every registry entry, the groups that need a
// decision first (groupOrder), then by name.
func (c *Core) approvalViewLocked(profile *profileState) api.ApprovalView {
	view := api.ApprovalView{Profile: profile.settings.ID, Principal: profile.principal()}
	for _, database := range profile.databases {
		view.Rows = append(view.Rows, c.approvalRowLocked(profile, database))
	}
	names := map[m.DatabaseID]string{}
	for databaseID, database := range profile.databases {
		names[databaseID] = database.name
	}
	sort.Slice(view.Rows, func(i, j int) bool {
		a, b := view.Rows[i], view.Rows[j]
		if groupOrder[a.Group] != groupOrder[b.Group] {
			return groupOrder[a.Group] < groupOrder[b.Group]
		}
		return names[a.ID] < names[b.ID]
	})
	return view
}

var groupOrder = map[api.ApprovalGroup]int{api.GroupChanged: 0, api.GroupRenamed: 1, api.GroupNew: 2, api.GroupCannotVerify: 3, api.GroupNotListed: 4, api.GroupUnchanged: 5}

// approvalRowLocked describes one entry. Only evidence observed on a current
// connection can be approved, and the token binds the approval to it.
func (c *Core) approvalRowLocked(profile *profileState, database *databaseState) api.ApprovalRow {
	row := api.ApprovalRow{ID: database.id, Group: database.comparison.group, CanApprove: database.comparison.canApprove}
	row.Differences = append(append([]string(nil), database.comparison.diffs...), database.comparison.notes...)
	if database.approval != nil {
		row.Approved = cloneEvidencePtr(&database.approval.Evidence)
		row.Environment = database.approval.Environment
		approvedAt := database.approval.ApprovedAt
		row.ApprovedAt = &approvedAt
	}
	row.Observed = cloneEvidencePtr(database.observed)
	row.Strength = strength(database.observed)
	connected := profile.transport == api.Connected && profile.server != nil
	if database.observed == nil || !connected {
		row.CanApprove = false
	}
	if row.Group == "" {
		row.Group = api.GroupNew
	}
	if row.CanApprove {
		row.EvidenceToken = evidenceToken(database.observed, profile.server.CertSHA256, profile.server.Principal)
	}
	if len(row.Differences) == 0 {
		row.Differences = nil
	}
	row.Reason = approvalReason(database, row.CanApprove, connected)
	return row
}

// approvalReason says why a row cannot be approved, or what approving it means.
func approvalReason(database *databaseState, canApprove, connected bool) string {
	if !canApprove {
		switch {
		case database.comparison.identity == api.Matching:
			return "Unchanged: the evidence matches the approval; nothing to approve."
		case !connected:
			return "Approval needs a current connection, so that the evidence is current."
		case database.comparison.reason != "":
			return "Cannot be approved: " + database.comparison.reason + "."
		}
		return "Cannot be approved: no evidence was read."
	}
	switch database.comparison.group {
	case api.GroupNew:
		return "Approving lets the tool read this database's structure with this login, as the environment you choose."
	case api.GroupRenamed:
		return "Approving records the new name; everything held under the old approval is dropped and read again."
	case api.GroupChanged:
		return "Approving accepts that a different database now answers here; everything held for the old one is dropped."
	case api.GroupCannotVerify:
		return "Approving records the evidence now visible: " + database.comparison.reason + "."
	}
	return "Approving records the evidence shown."
}

// Approve stores one approval per item. All items are checked first; if any
// is refused, nothing is approved. Each item's token must still match what is
// observed now (section 3.3).
func (c *Core) Approve(ctx context.Context, profileID m.ProfileID, items []api.ApproveItem) (api.ApprovalView, error) {
	if err := c.enter(); err != nil {
		return api.ApprovalView{}, err
	}
	defer c.leave()
	ctx, cancel := c.opCtx(ctx)
	defer cancel()

	c.mu.Lock()
	profile, err := c.profLocked(profileID)
	if err != nil {
		c.mu.Unlock()
		return api.ApprovalView{}, err
	}
	c.mu.Unlock()
	profile.operationMu.Lock()
	defer profile.operationMu.Unlock()

	c.mu.Lock()
	if err := c.stillCurrentLocked(profile); err != nil {
		c.mu.Unlock()
		return api.ApprovalView{}, err
	}
	if refusal := c.approvalRefusalLocked(profile, items); refusal != nil {
		view := c.approvalViewLocked(profile)
		c.mu.Unlock()
		return view, refusal
	}

	now := c.clock.Now()
	info := *profile.server
	approvals, entries := approvalsFor(profile, items, info.Principal, now)
	settings, settingsChanged, pinEntry := settingsAfterApproval(profile, info, now)
	if pinEntry != nil {
		entries = append(entries, *pinEntry)
	}
	// One write commits the approvals and the profile together (review 10).
	change := config.Change{Approvals: approvals}
	if settingsChanged {
		change.Profile = &settings
	}
	if err := c.store.Commit(change); err != nil {
		view := c.approvalViewLocked(profile)
		c.mu.Unlock()
		return view, fmt.Errorf("nothing was approved: the approval could not be stored: %w", err)
	}
	c.applyApprovalsLocked(profile, approvals, settings, info.CertSHA256)
	session := profile.session
	c.emitLocked(profileID, "", nil)
	c.mu.Unlock()

	// The log is written after the commit, so it never records an approval
	// that did not happen. If it cannot be written the approval stands and
	// the failure is reported through Warnings (review 11).
	c.appendLog("An approval was made", entries...)

	c.probeAll(ctx, profile, session)

	c.mu.Lock()
	view := c.approvalViewLocked(profile)
	c.mu.Unlock()
	return view, nil
}

// approvalRefusalLocked checks every item and returns why nothing can be
// approved, or nil when every item may be.
func (c *Core) approvalRefusalLocked(profile *profileState, items []api.ApproveItem) error {
	if len(items) == 0 {
		return errors.New("nothing selected")
	}
	if profile.transport != api.Connected || profile.server == nil {
		return errors.New("approval needs a current connection, so that the evidence is current")
	}
	var refusals []string
	seen := map[m.DatabaseID]bool{}
	for _, item := range items {
		database, ok := profile.databases[item.ID]
		if !ok {
			refusals = append(refusals, fmt.Sprintf("%s: no such database", item.ID))
			continue
		}
		if seen[item.ID] {
			refusals = append(refusals, fmt.Sprintf("%s: listed twice", database.name))
			continue
		}
		seen[item.ID] = true
		if refusal := c.itemRefusalLocked(profile, database, item); refusal != "" {
			refusals = append(refusals, database.name+": "+refusal)
		}
	}
	if len(refusals) > 0 {
		return errors.New("nothing was approved: " + strings.Join(refusals, "; "))
	}
	return nil
}

// itemRefusalLocked says why one database cannot be approved as asked, or "".
func (c *Core) itemRefusalLocked(profile *profileState, database *databaseState, item api.ApproveItem) string {
	if !validEnv(item.Environment) {
		return fmt.Sprintf("unknown environment %q", item.Environment)
	}
	row := c.approvalRowLocked(profile, database)
	if !row.CanApprove {
		why := database.comparison.reason
		if why == "" {
			why = "nothing to approve"
		}
		return fmt.Sprintf("cannot be approved (%s)", why)
	}
	tokenStillMatches := item.EvidenceToken != "" && item.EvidenceToken == row.EvidenceToken
	if !tokenStillMatches {
		return "the evidence changed since it was shown; review it again"
	}
	if err := config.ValidEvidence(*database.observed); err != nil {
		return fmt.Sprintf("the evidence is incomplete (%s)", err)
	}
	return ""
}

// approvalsFor builds the next approval revision of each item's database
// from the evidence observed now, and the log entry for each.
func approvalsFor(profile *profileState, items []api.ApproveItem, principal string, now time.Time) ([]config.Approval, []config.LogEntry) {
	var approvals []config.Approval
	var entries []config.LogEntry
	for _, item := range items {
		database := profile.databases[item.ID]
		approval := config.Approval{Profile: profile.settings.ID, DB: database.id, Revision: database.approvalRev() + 1,
			Evidence: config.CloneEvidence(*database.observed), Environment: item.Environment, Principal: principal, ApprovedAt: now}
		approvals = append(approvals, approval)
		entries = append(entries, approveLogEntry(now, database, approval))
	}
	return approvals, entries
}

// settingsAfterApproval returns the profile with the principal recorded on
// first approval and, under pin-first-use, the certificate remembered when
// none is yet or the remembered one changed (section 3.1). The log entry for a
// newly remembered certificate is returned too.
func settingsAfterApproval(profile *profileState, info m.ServerInfo, now time.Time) (m.Profile, bool, *config.LogEntry) {
	settings := config.CloneProfile(profile.settings)
	changed := false
	if settings.Principal == "" {
		settings.Principal = info.Principal
		changed = true
	}
	certificateToReview := settings.PinnedCert == "" || profile.certProblem != ""
	pinCertificate := settings.TLSPolicy == m.TLSPinFirstUse && info.CertSHA256 != "" &&
		certificateToReview && settings.PinnedCert != info.CertSHA256
	if !pinCertificate {
		return settings, changed, nil
	}
	entry := &config.LogEntry{At: now, Profile: settings.ID, Action: config.ActionPinCert, Principal: info.Principal,
		OldCertificate: settings.PinnedCert, NewCertificate: info.CertSHA256}
	settings.PinnedCert = info.CertSHA256
	return settings, true, entry
}

// applyApprovalsLocked installs committed approvals. A database approved with
// different evidence is a different database, or the same one renamed:
// nothing held for it carries over.
func (c *Core) applyApprovalsLocked(profile *profileState, approvals []config.Approval, settings m.Profile, certificate string) {
	profile.settings = settings
	if profile.certProblem != "" && settings.PinnedCert == certificate {
		profile.certProblem = ""
	}
	for i := range approvals {
		approval := approvals[i]
		database := profile.databases[approval.DB]
		if database.approval != nil && !sameEvidence(database.approval.Evidence, approval.Evidence) {
			c.dropUnitsLocked(database)
		}
		database.approval = &approval
		database.availability = api.AvailUnknown
	}
	for _, database := range profile.databases {
		c.recomputeIdentityLocked(profile, database)
	}
}

// approveLogEntry records the complete old and new evidence, so the log alone
// can reconstruct every approval (review 40).
func approveLogEntry(at time.Time, database *databaseState, approval config.Approval) config.LogEntry {
	entry := config.LogEntry{At: at, Profile: approval.Profile, DB: approval.DB, Action: config.ActionApprove, Revision: approval.Revision,
		Principal: approval.Principal, NewEnvironment: approval.Environment, Differences: append([]string(nil), database.comparison.diffs...)}
	newEvidence := config.CloneEvidence(approval.Evidence)
	entry.NewEvidence = &newEvidence
	if database.approval != nil {
		old := config.CloneEvidence(database.approval.Evidence)
		entry.OldEvidence = &old
		entry.OldEnvironment = database.approval.Environment
	}
	return entry
}

func validEnv(environment m.Environment) bool {
	switch environment {
	case m.EnvUnset, m.EnvDev, m.EnvStaging, m.EnvLive:
		return true
	}
	return false
}

// SetEnvironment changes an approved database's environment. It is a new
// approval revision, so reads in flight are discarded.
func (c *Core) SetEnvironment(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID, environment m.Environment) error {
	if !validEnv(environment) {
		return fmt.Errorf("unknown environment %q", environment)
	}
	c.mu.Lock()
	profile, database, err := c.dbLocked(profileID, databaseID)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	if database.approval == nil {
		c.mu.Unlock()
		return errors.New("the database is not approved; choose its environment when approving it")
	}
	approval := config.CloneApproval(*database.approval)
	if approval.Environment == environment {
		c.mu.Unlock()
		return nil
	}
	old := approval.Environment
	approval.Revision++
	approval.Environment = environment
	evidence := config.CloneEvidence(approval.Evidence)
	entry := config.LogEntry{At: c.clock.Now(), Profile: profileID, DB: databaseID, Action: config.ActionEnvironment, Revision: approval.Revision, Principal: profile.principal(),
		OldEvidence: &evidence, NewEvidence: &evidence, OldEnvironment: old, NewEnvironment: environment,
		Differences: []string{fmt.Sprintf("environment %s -> %s", envWord(old), envWord(environment))}}
	if err := c.store.Commit(config.Change{Approvals: []config.Approval{approval}}); err != nil {
		c.mu.Unlock()
		return fmt.Errorf("the environment was not changed: %w", err)
	}
	database.approval = &approval
	c.emitLocked(profileID, databaseID, nil)
	c.mu.Unlock()
	c.appendLog("An environment was changed", entry)
	return nil
}

func envWord(environment m.Environment) string {
	if environment == m.EnvUnset {
		return "unset (treated as live)"
	}
	return string(environment)
}
