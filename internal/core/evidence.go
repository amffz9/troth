package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"troth/internal/api"
	"troth/internal/config"
	m "troth/internal/model"
)

// evidenceComparison is the result of comparing observed evidence with an approval
// (sections 3.2 and 3.3).
type evidenceComparison struct {
	identity   api.IdentityState
	group      api.ApprovalGroup
	diffs      []string // differences in identity evidence
	notes      []string // differences shown for information only, such as the server name
	canApprove bool
	reason     string
}

// short shortens a GUID or fingerprint for messages; the full value is in the
// details panel and the log.
func short(text string) string {
	if len(text) > 8 {
		return text[:8] + ".."
	}
	return text
}

func guidText(guid *string) string {
	if guid == nil {
		return "not visible"
	}
	return short(*guid)
}

// compareEvidence decides identity. A weaker observation never replaces a
// stronger approval: an approved GUID that is now hidden is "cannot verify".
// On SQL Server the equality evidence is the GUID, the name and the creation
// date (section 3.2). The server name is not: a container recreated on the
// same data volume usually gets a new host name, so a different server name is
// a note shown with the evidence, never a changed identity.
func compareEvidence(approved, observed *m.DatabaseEvidence) evidenceComparison {
	if observed != nil {
		if err := config.ValidEvidence(*observed); err != nil {
			return incompleteObservation(approved, err)
		}
	}
	if approved == nil {
		if observed == nil {
			return evidenceComparison{identity: api.NotApproved, group: api.GroupNew, reason: "not approved and not observed"}
		}
		return evidenceComparison{identity: api.NotApproved, group: api.GroupNew, canApprove: true, reason: "not approved"}
	}
	if observed == nil {
		return evidenceComparison{identity: api.NotListed, group: api.GroupNotListed,
			reason: "not in the server's list now; it may be offline, hidden from this login, renamed or removed"}
	}
	var diffs, notes []string
	if approved.Name != observed.Name {
		diffs = append(diffs, fmt.Sprintf("name %s -> %s", approved.Name, observed.Name))
	}
	if approved.CreateDate != observed.CreateDate {
		diffs = append(diffs, fmt.Sprintf("created %s -> %s", approved.CreateDate, observed.CreateDate))
	}
	if approved.ServerName != "" && observed.ServerName != "" && approved.ServerName != observed.ServerName {
		notes = append(notes, fmt.Sprintf("server name %s -> %s (shown for information; not identity evidence on SQL Server)", approved.ServerName, observed.ServerName))
	}
	result := compareIdentity(approved, observed, diffs)
	result.notes = notes
	return result
}

// incompleteObservation is the comparison for evidence missing a required
// field: it is never approvable and never matches (review 16).
func incompleteObservation(approved *m.DatabaseEvidence, problem error) evidenceComparison {
	reason := "the server returned incomplete evidence (" + problem.Error() + "); it cannot be approved"
	if approved == nil {
		return evidenceComparison{identity: api.NotApproved, group: api.GroupNew, reason: reason}
	}
	return evidenceComparison{identity: api.CannotVerify, group: api.GroupCannotVerify, diffs: []string{reason}, reason: reason}
}

// compareIdentity decides identity from the GUID, the name and the creation
// date. With an approved GUID, a hidden one is "cannot verify" and a different
// one is a different database; a new name with the same GUID is a rename. An
// approval made without a GUID is weaker: any difference is a change, and a
// GUID that becomes visible must be approved before it is relied on.
func compareIdentity(approved, observed *m.DatabaseEvidence, diffs []string) evidenceComparison {
	guidDiff := false
	if approved.GUID != nil && observed.GUID != nil && *approved.GUID != *observed.GUID {
		guidDiff = true
		diffs = append([]string{fmt.Sprintf("GUID %s -> %s", short(*approved.GUID), short(*observed.GUID))}, diffs...)
	}

	if approved.GUID != nil {
		if observed.GUID == nil {
			reason := fmt.Sprintf("GUID was %s, now not visible", short(*approved.GUID))
			if observed.State != "" && observed.State != "ONLINE" {
				reason += "; database is " + observed.State
			}
			comparison := evidenceComparison{identity: api.CannotVerify, group: api.GroupCannotVerify, diffs: append([]string{reason}, diffs...), reason: reason}
			if observed.State == "ONLINE" {
				comparison.reason += "; a server that has just started shows it a moment later, so refresh, or check that this login may see it"
			}
			return comparison
		}
		if guidDiff {
			return evidenceComparison{identity: api.Changed, group: api.GroupChanged, diffs: diffs, canApprove: true, reason: "a different database answers under this name"}
		}
		if approved.Name != observed.Name {
			return evidenceComparison{identity: api.Changed, group: api.GroupRenamed, diffs: diffs, canApprove: true, reason: "renamed; needs approval"}
		}
		if len(diffs) > 0 {
			return evidenceComparison{identity: api.Changed, group: api.GroupChanged, diffs: diffs, canApprove: true, reason: "the database evidence changed"}
		}
		return evidenceComparison{identity: api.Matching, group: api.GroupUnchanged}
	}
	// Approved without a GUID (medium strength).
	if len(diffs) > 0 {
		return evidenceComparison{identity: api.Changed, group: api.GroupChanged, diffs: diffs, canApprove: true, reason: "the database evidence changed"}
	}
	if observed.GUID != nil {
		reason := fmt.Sprintf("GUID %s is now visible but was not part of the approval", short(*observed.GUID))
		return evidenceComparison{identity: api.CannotVerify, group: api.GroupCannotVerify, diffs: []string{reason}, canApprove: true, reason: reason + "; approve to record it"}
	}
	return evidenceComparison{identity: api.Matching, group: api.GroupUnchanged}
}

// strength is computed from what was returned (section 3.2).
func strength(evidence *m.DatabaseEvidence) string {
	if evidence == nil {
		return "none"
	}
	if err := config.ValidEvidence(*evidence); err != nil {
		return "incomplete: " + err.Error()
	}
	if evidence.GUID != nil {
		return "strong: GUID, name and creation date"
	}
	return "medium: name and creation date; the GUID is not visible to this login"
}

// evidenceToken binds an approval to exactly what was shown in the panel.
func evidenceToken(observed *m.DatabaseEvidence, cert, principal string) string {
	if observed == nil {
		return ""
	}
	encoded, _ := json.Marshal(struct {
		E    m.DatabaseEvidence
		C, P string
	}{*observed, cert, principal})
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:16])
}

func sameEvidence(a, b m.DatabaseEvidence) bool {
	if (a.GUID == nil) != (b.GUID == nil) {
		return false
	}
	if a.GUID != nil && *a.GUID != *b.GUID {
		return false
	}
	return a.Name == b.Name && a.CreateDate == b.CreateDate && a.State == b.State && a.ServerName == b.ServerName
}

func sameStamp(a, b m.Stamp) bool {
	return sameEvidence(a.Evidence, b.Evidence) && a.Principal == b.Principal && a.SessionID == b.SessionID && a.Coverage == b.Coverage
}

func emptyStamp(stamp m.Stamp) bool {
	return stamp.Evidence.Name == "" && stamp.Evidence.CreateDate == "" && stamp.Evidence.GUID == nil && stamp.Principal == ""
}

// checkStamps compares a read's header and trailer with each other, with the
// requested database and with the approval. The adapter only reports these;
// this is where they are judged (R1).
func checkStamps(readEvidence m.ReadEvidence, approved *m.DatabaseEvidence, ref m.DatabaseRef, principal string) *evidenceProblem {
	header, trailer := readEvidence.Header, readEvidence.Trailer
	if emptyStamp(header) || emptyStamp(trailer) {
		return &evidenceProblem{kind: problemInvalid, reason: "the read returned no database evidence"}
	}
	for _, stamp := range []m.Stamp{header, trailer} {
		if err := config.ValidEvidence(stamp.Evidence); err != nil {
			return &evidenceProblem{kind: problemInvalid, reason: "the read's evidence is incomplete: " + err.Error()}
		}
		if stamp.Principal == "" {
			return &evidenceProblem{kind: problemInvalid, reason: "the read's evidence names no principal"}
		}
	}
	if approved == nil {
		return &evidenceProblem{kind: problemIdentity, identity: string(api.NotApproved), reason: "the database is not approved"}
	}
	for _, check := range []struct {
		where string
		st    m.Stamp
	}{{"header", header}, {"trailer", trailer}} {
		evidence := check.st.Evidence
		if evidence.Name != ref.Name {
			comparison := compareEvidence(approved, &evidence)
			id := comparison.identity
			if id == api.Matching || id == api.NotApproved {
				id = api.Changed
			}
			return &evidenceProblem{kind: problemIdentity, identity: string(id),
				reason: fmt.Sprintf("the read's %s came from database %q, not %q", check.where, evidence.Name, ref.Name)}
		}
		if comparison := compareEvidence(approved, &evidence); comparison.identity != api.Matching {
			return &evidenceProblem{kind: problemIdentity, identity: string(comparison.identity),
				reason: fmt.Sprintf("the read's %s does not match the approval: %s", check.where, strings.Join(comparison.diffs, "; "))}
		}
	}
	if header.Principal != trailer.Principal || header.Principal != principal {
		return &evidenceProblem{kind: problemPrincipal,
			reason: fmt.Sprintf("the login's principal changed during the read (%s, %s; expected %s)", header.Principal, trailer.Principal, principal)}
	}
	if header.SessionID != trailer.SessionID {
		return &evidenceProblem{kind: problemInvalid, reason: "the session changed during the read"}
	}
	if !sameStamp(header, trailer) {
		return &evidenceProblem{kind: problemInvalid, reason: "the database's state or visibility changed during the read"}
	}
	return nil
}
