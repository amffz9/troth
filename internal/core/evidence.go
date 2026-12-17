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

// evidenceComparison is the result of comparing observed evidence with what is
// remembered (section 3.2).
type evidenceComparison struct {
	identity  api.IdentityState
	diffs     []string // differences in identity evidence
	notes     []string // differences shown for information only, such as the server name
	update    bool     // certainly the same database, with evidence worth storing
	canAccept bool     // a different database that the user may accept
	reason    string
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

// compareEvidence decides whether the observed database is the remembered one.
// On SQL Server the GUID decides if both are visible: the creation date also
// changes when a database is renamed. If one is hidden, the name and the
// creation date decide. The server name never does: a container recreated on the
// same data volume usually gets a new host name, so another one is only a note.
//
// The same GUID under another name is the same database renamed. It still
// counts as a change here, because a read was made in, or is shown under, the
// old name; the next server list makes Troth follow it (worthRemembering).
func compareEvidence(known, observed *m.DatabaseEvidence) evidenceComparison {
	if observed == nil {
		if known == nil {
			return evidenceComparison{identity: api.Unknown, reason: "nothing was read from it yet"}
		}
		return evidenceComparison{identity: api.NotListed,
			reason: "not in the server's list now; it may be hidden from this login, renamed or removed"}
	}
	if err := config.ValidEvidence(*observed); err != nil {
		return evidenceComparison{identity: api.Unknown, reason: "the server returned incomplete evidence (" + err.Error() + ")"}
	}
	if known == nil {
		return evidenceComparison{identity: api.Unknown, reason: "seen for the first time"}
	}

	result := evidenceComparison{identity: api.Matching}
	if known.Name != observed.Name {
		result.diffs = append(result.diffs, fmt.Sprintf("name %s -> %s", known.Name, observed.Name))
	}
	if known.CreateDate != observed.CreateDate {
		result.diffs = append(result.diffs, fmt.Sprintf("created %s -> %s", known.CreateDate, observed.CreateDate))
	}
	if known.ServerName != "" && observed.ServerName != "" && known.ServerName != observed.ServerName {
		result.notes = append(result.notes, fmt.Sprintf("server name %s -> %s (shown for information; not identity evidence on SQL Server)", known.ServerName, observed.ServerName))
	}
	sameName := known.Name == observed.Name
	switch bothGUIDs := known.GUID != nil && observed.GUID != nil; {
	case bothGUIDs && *known.GUID != *observed.GUID:
		result.diffs = append([]string{fmt.Sprintf("GUID %s -> %s", short(*known.GUID), short(*observed.GUID))}, result.diffs...)
		return result.changed("a different database answers under this name")
	case bothGUIDs && sameName:
		result.update = known.CreateDate != observed.CreateDate
		return result
	case !sameName:
		return result.changed("the database has another name")
	case known.CreateDate != observed.CreateDate:
		return result.changed("a different database answers under this name")
	case known.GUID != nil:
		result.notes = append(result.notes, "the GUID is not visible now; the name and the creation date match")
		return result
	}
	result.update = observed.GUID != nil // it became visible
	return result
}

func (comparison evidenceComparison) changed(reason string) evidenceComparison {
	comparison.identity, comparison.canAccept, comparison.reason = api.Changed, true, reason
	return comparison
}

// sameDatabase reports whether two pieces of evidence name the same database
// under the same name.
func sameDatabase(a, b m.DatabaseEvidence) bool {
	return compareEvidence(&a, &b).identity == api.Matching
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

// evidenceToken binds accepting a database to exactly what was shown.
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

func emptyStamp(stamp m.Stamp) bool {
	return stamp.Evidence.Name == "" && stamp.Evidence.CreateDate == "" && stamp.Evidence.GUID == nil && stamp.Principal == ""
}

// checkStamp compares what a read says of the database that answered with the
// requested database, with what is remembered and with the expected principal.
// The adapter only reports the stamp; this is where it is judged (R1).
func checkStamp(stamp m.Stamp, known *m.DatabaseEvidence, ref m.DatabaseRef, principal string) *evidenceProblem {
	if emptyStamp(stamp) {
		return &evidenceProblem{kind: problemInvalid, reason: "the read returned no database evidence"}
	}
	if err := config.ValidEvidence(stamp.Evidence); err != nil {
		return &evidenceProblem{kind: problemInvalid, reason: "the read's evidence is incomplete: " + err.Error()}
	}
	if stamp.Principal == "" {
		return &evidenceProblem{kind: problemInvalid, reason: "the read's evidence names no principal"}
	}
	if known == nil {
		return &evidenceProblem{kind: problemIdentity, identity: string(api.Unknown), reason: "nothing is known of the database yet"}
	}
	if stamp.Evidence.Name != ref.Name {
		return &evidenceProblem{kind: problemIdentity, identity: string(api.Changed),
			reason: fmt.Sprintf("the read came from database %q, not %q", stamp.Evidence.Name, ref.Name)}
	}
	if comparison := compareEvidence(known, &stamp.Evidence); comparison.identity != api.Matching {
		return &evidenceProblem{kind: problemIdentity, identity: string(comparison.identity),
			reason: "the read shows a different database: " + strings.Join(comparison.diffs, "; ")}
	}
	if stamp.Principal != principal {
		return &evidenceProblem{kind: problemPrincipal,
			reason: fmt.Sprintf("the login's principal changed (%s; expected %s)", stamp.Principal, principal)}
	}
	return nil
}
