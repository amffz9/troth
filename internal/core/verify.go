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

const (
	outAgrees  = "agrees"
	outDiffers = "differs"
	outNot     = "not-checked"
)

var verifyTitles = [...]string{
	"V1 The name list against INFORMATION_SCHEMA, for tables and views",
	"V2 Names the server treats as equal within a schema and class",
	"V3 Each name resolved by the server returns the listed key",
	"V4 Columns of tables and views against INFORMATION_SCHEMA: name, position and type",
	"V5 Each loaded unit against a fresh read",
	"V6 The database evidence, principal and certificate against what is remembered",
}

// Verify compares held units with reads in a new session. It reports
// agreement or differences, never correctness. Every fresh read passes the
// same stamp, pass and validation rules as a normal read (review 19);
// differences mark the units inconsistent.
func (c *Core) Verify(ctx context.Context, profileID m.ProfileID, databaseID m.DatabaseID) (api.VerifyView, error) {
	if err := c.enter(); err != nil {
		return api.VerifyView{}, err
	}
	defer c.leave()
	ctx, cancel := c.opCtx(ctx)
	defer cancel()

	var results verifyResults
	c.mu.Lock()
	profile, database, err := c.dbLocked(profileID, databaseID)
	if err != nil {
		c.mu.Unlock()
		return api.VerifyView{}, err
	}
	if !c.readyForReadLocked(ctx, profile, database) {
		decision := may(api.ActRead, profile, database)
		name := database.name
		c.mu.Unlock()
		return results.nothingChecked(name, c.clock.Now(), decision.Reason), nil
	}
	capture := c.captureForVerifyLocked(profile, database)
	c.mu.Unlock()

	conn, refusal := c.openVerifySession(ctx, &capture, &results[checkV6])
	if refusal != "" {
		c.actOnOtherEvidence(ctx, profile, database, capture, results[checkV6].differs)
		return results.nothingChecked(capture.ref.Name, c.clock.Now(), refusal), nil
	}
	defer conn.Close()

	sessionTrusted := c.verifyEvidence(ctx, conn, capture, &results[checkV6])
	if !sessionTrusted {
		for check := checkV1; check <= checkV5; check++ {
			results[check].skip("the new session's evidence shows another database (V6), so nothing read in it is compared")
		}
		c.actOnOtherEvidence(ctx, profile, database, capture, results[checkV6].differs)
		return results.view(capture.ref.Name, c.clock.Now()), nil
	}
	findings := c.runVerifyChecks(ctx, conn, capture, &results)

	c.mu.Lock()
	c.applyVerifyLocked(profile, database, capture, findings)
	c.mu.Unlock()
	c.actOnOtherEvidence(ctx, profile, database, capture, results[checkV6].differs)
	return results.view(capture.ref.Name, c.clock.Now()), nil
}

// actOnOtherEvidence makes V6's differences count outside the Verify view too.
// Something else than what is remembered may be answering, so everything held is
// stale at once. Then the server list is read again: if the core's own
// connection finds the same, the database becomes "changed" in the usual
// way, with the new evidence to accept.
func (c *Core) actOnOtherEvidence(ctx context.Context, profile *profileState, database *databaseState, capture verifyCapture, differences []string) {
	if len(differences) == 0 {
		return
	}
	c.mu.Lock()
	current := c.stillVerifiedLocked(profile, database, capture)
	if current {
		database.invalidateLocked()
		c.staleDBLocked(profile, database, "Verify V6: "+strings.Join(differences, "; "))
	}
	c.mu.Unlock()
	if current {
		_, _ = c.RefreshServer(ctx, capture.profile.ID) // a failure shows in the connection's own state
	}
}

// stillVerifiedLocked reports whether the database is still the one Verify
// captured: same revision, same principal, and nothing found invalid since.
func (c *Core) stillVerifiedLocked(profile *profileState, database *databaseState, capture verifyCapture) bool {
	return profile.databases[database.id] == database && database.knownRevision() == capture.revision &&
		database.validity == capture.validity && profile.principal() == capture.principal
}

// The six checks of section 7, by position in the view.
const (
	checkV1 = iota
	checkV2
	checkV3
	checkV4
	checkV5
	checkV6
)

// verifyResults holds one result per check, in the order of verifyTitles.
type verifyResults [6]checkResult

func (results *verifyResults) view(database string, at time.Time) api.VerifyView {
	view := api.VerifyView{Database: database, At: at}
	for check, result := range results {
		view.Checks = append(view.Checks, result.view(check))
	}
	return view
}

// nothingChecked is the view when no session could be used for any check.
func (results *verifyResults) nothingChecked(database string, at time.Time, why string) api.VerifyView {
	for check := range results {
		results[check].skip("%s", why)
	}
	return results.view(database, at)
}

// openVerifySession opens the new session Verify reads in. It returns why it
// could not, for the view. A refused certificate is a difference V6 found, not
// merely a check that could not be made.
func (c *Core) openVerifySession(ctx context.Context, capture *verifyCapture, evidence *checkResult) (m.Conn, string) {
	if capture.password == "" {
		stored, found, err := c.storedPassword(capture.profile.ID, accountOf(capture.profile))
		if err != nil || !found {
			return nil, "Verify opens a new session and needs the password; connect again and enter it."
		}
		capture.password = stored
	}
	openCtx, cancelOpen := context.WithTimeout(ctx, c.limits.OpenTimeout)
	defer cancelOpen()
	conn, err := c.adapter.Open(openCtx, capture.profile, capture.password)
	if err != nil {
		var modelErr *m.Error
		if errors.As(err, &modelErr) && modelErr.Kind == m.ErrTLS && modelErr.PresentedCert != "" {
			evidence.differ("the server presented certificate %s to a new session, which was refused", short(modelErr.PresentedCert))
		}
		return nil, "A new session could not be opened: " + errorMessage(c.normalise(openCtx, err))
	}
	return conn, ""
}

// runVerifyChecks runs V1 to V5 in a trusted session and collects what each
// held unit is to be marked with.
func (c *Core) runVerifyChecks(ctx context.Context, conn m.Conn, capture verifyCapture, results *verifyResults) verifyFindings {
	findings := verifyFindings{details: map[m.ObjectKey][]string{}, sources: map[m.ObjectKey][]string{}}
	fresh := c.verifyFreshNames(ctx, conn, capture, &results[checkV5])
	if capture.names == nil {
		for _, check := range []int{checkV1, checkV2, checkV3} {
			results[check].skip("the names are not loaded")
		}
	} else {
		c.verifySecondSource(ctx, conn, capture, &results[checkV1], &results[checkV4], &findings)
		c.verifyResolution(ctx, conn, capture, &results[checkV2], &results[checkV3])
		if fresh != nil {
			results[checkV5].checked++
			for _, difference := range diffNames(*capture.names, *fresh) {
				results[checkV5].differ("names: %s", difference)
				findings.names = append(findings.names, "Verify V5: the name list differs from a fresh read: "+difference)
			}
		}
	}
	timeoutsLeft := timeoutsPerRun
	c.verifyDetails(ctx, conn, capture, &timeoutsLeft, &results[checkV5], &findings)
	c.verifySources(ctx, conn, capture, &timeoutsLeft, &results[checkV5], &findings)
	// The checks that are about the name list or the session mark the names.
	for _, check := range []int{checkV1, checkV2, checkV3, checkV6} {
		for _, difference := range results[check].differs {
			findings.names = append(findings.names, fmt.Sprintf("Verify V%d: %s", check+1, difference))
		}
	}
	if results[checkV5].checked == 0 && len(results[checkV5].notChecked) == 0 {
		results[checkV5].skip("nothing is loaded")
	}
	return findings
}

// verifyCapture is everything Verify takes from the core before its I/O.
type verifyCapture struct {
	seq        uint64
	revision   int
	validity   uint64
	principal  string
	profile    m.Profile
	password   string
	known      m.DatabaseEvidence
	ref        m.DatabaseRef
	connCert   string // certificate seen by the core's own connection
	names      *m.NamesAndEdges
	namesUnit  checkedUnit
	details    map[m.ObjectKey]m.ObjectDetail
	detailUnit map[m.ObjectKey]checkedUnit
	sources    map[m.ObjectKey]m.SourceText
	sourceUnit map[m.ObjectKey]checkedUnit
}

// heldUnit is a unit as Verify found it. Findings are applied only to the
// same unit at the same generation (review 18).
type checkedUnit struct {
	unit       *unitState
	generation uint64
}

func (c *Core) captureForVerifyLocked(profile *profileState, database *databaseState) verifyCapture {
	database.verifySeq++
	capture := verifyCapture{
		seq: database.verifySeq, revision: database.knownRevision(), validity: database.validity, principal: profile.principal(),
		profile: config.CloneProfile(profile.settings), password: profile.password, known: config.CloneEvidence(database.known.Evidence),
		ref: database.ref(profile.settings.ID), details: map[m.ObjectKey]m.ObjectDetail{}, detailUnit: map[m.ObjectKey]checkedUnit{},
		sources: map[m.ObjectKey]m.SourceText{}, sourceUnit: map[m.ObjectKey]checkedUnit{},
	}
	if profile.server != nil {
		capture.connCert = profile.server.CertSHA256
	}
	if database.names != nil && database.names.hasData {
		names := cloneNames(*database.names.names)
		capture.names = &names
		capture.namesUnit = checkedUnit{database.names, database.names.generation}
	}
	for key, unit := range database.details {
		if unit.hasData && unit.detail != nil {
			capture.details[key] = cloneDetail(*unit.detail)
			capture.detailUnit[key] = checkedUnit{unit, unit.generation}
		}
	}
	for key, unit := range database.sources {
		if unit.hasData && unit.source != nil {
			capture.sources[key] = *unit.source
			capture.sourceUnit[key] = checkedUnit{unit, unit.generation}
		}
	}
	return capture
}

// checkResult keeps what one check found apart: differences, parts it could
// not check, and the limits of what it compared (review 33).
type checkResult struct {
	checked    int
	differs    []string
	notChecked []string
	limits     []string
}

func (result *checkResult) differ(format string, a ...any) {
	result.differs = append(result.differs, fmt.Sprintf(format, a...))
}

func (result *checkResult) skip(format string, a ...any) {
	result.notChecked = append(result.notChecked, fmt.Sprintf(format, a...))
}

func (result checkResult) view(index int) api.VerifyCheck {
	check := api.VerifyCheck{ID: fmt.Sprintf("V%d", index+1), Title: verifyTitles[index], Outcome: outNot}
	switch {
	case len(result.differs) > 0:
		check.Outcome = outDiffers
	case result.checked > 0:
		check.Outcome = outAgrees
	}
	sort.Strings(result.differs)
	check.Findings = append(check.Findings, result.differs...)
	for _, text := range result.notChecked {
		check.Findings = append(check.Findings, "Not checked: "+text)
	}
	for _, text := range result.limits {
		check.Findings = append(check.Findings, "Limit: "+text)
	}
	return check
}

// verifyFindings are the differences to mark on held units.
type verifyFindings struct {
	names   []string
	details map[m.ObjectKey][]string
	sources map[m.ObjectKey][]string
}

// applyVerifyLocked marks the units Verify checked, if the database is still
// the one it checked and no later Verify has already reported.
func (c *Core) applyVerifyLocked(profile *profileState, database *databaseState, capture verifyCapture, findings verifyFindings) {
	newerVerifyReported := capture.seq < database.verifyApplied
	if !c.stillVerifiedLocked(profile, database, capture) || newerVerifyReported {
		return
	}
	database.verifyApplied = capture.seq
	mark := func(held checkedUnit, current *unitState, found []string) {
		unchanged := current != nil && current == held.unit && current.generation == held.generation && current.hasData
		if unchanged && len(found) > 0 {
			current.verify = found
		}
	}
	if capture.names != nil {
		mark(capture.namesUnit, database.names, findings.names)
	}
	for key, found := range findings.details {
		mark(capture.detailUnit[key], database.details[key], found)
	}
	for key, found := range findings.sources {
		mark(capture.sourceUnit[key], database.sources[key], found)
	}
	c.emitLocked(profile.settings.ID, database.id, nil)
}

// acceptFresh applies the normal acceptance rules to a fresh read: the stamps
// must show the remembered database and match each other, and the two passes must match.
func acceptFresh(readEvidence m.ReadEvidence, capture verifyCapture) string {
	if problem := checkStamps(readEvidence, &capture.known, capture.ref, capture.principal); problem != nil {
		return problem.reason
	}
	if !readEvidence.PassesMatched {
		return "its two passes differ (catalog changing)"
	}
	return ""
}
