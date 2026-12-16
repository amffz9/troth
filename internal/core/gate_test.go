package core

import (
	"errors"
	"testing"

	"troth/internal/api"
	m "troth/internal/model"
)

// The gate as a pure function: every rule, in order.
func TestGateRules(t *testing.T) {
	obj := m.Object{Key: m.ObjectKey{DB: "d", Class: m.ClassTable, ID: "1", Created: "c"}, Schema: "dbo", Name: "Orders"}
	base := ticket{unit: unitRef{kind: kindDetail, key: obj.Key}, seq: 5, session: 1, approval: 2, principal: "sa", epoch: 9, expect: &obj}
	lookup := func(object m.Object) func(m.ObjectKey) (m.Object, bool) {
		return func(key m.ObjectKey) (m.Object, bool) { return object, key == object.Key }
	}
	now := gateNow{session: 1, approval: 2, principal: "sa", epoch: 9, lastFinished: 4, lookup: lookup(obj)}
	moved := obj
	moved.Schema = "sales"
	other := obj
	other.Key.Created = "c2"
	cases := []struct {
		name string
		mod  func(*ticket, *gateNow, *outcome)
		want verdict
	}{
		{"publish", func(*ticket, *gateNow, *outcome) {}, vPublish},
		{"cancelled", func(_ *ticket, now *gateNow, _ *outcome) { now.cancelled = true }, vDiscard},
		{"session", func(_ *ticket, now *gateNow, _ *outcome) { now.session = 2 }, vDiscard},
		{"approval", func(_ *ticket, now *gateNow, _ *outcome) { now.approval = 3 }, vDiscard},
		{"principal", func(_ *ticket, now *gateNow, _ *outcome) { now.principal = "x" }, vDiscard},
		{"epoch", func(_ *ticket, now *gateNow, _ *outcome) { now.epoch = 10 }, vDiscard},
		{"later-finished-success", func(_ *ticket, now *gateNow, _ *outcome) { now.lastFinished = 6 }, vDiscard},
		{"later-finished-failure-is-also-discard", func(_ *ticket, now *gateNow, result *outcome) { now.lastFinished = 6; result.err = errors.New("x") }, vDiscard},
		{"superseded-failure-discarded", func(_ *ticket, now *gateNow, result *outcome) { now.session = 2; result.err = errors.New("x") }, vDiscard},
		{"failure", func(_ *ticket, _ *gateNow, result *outcome) { result.err = errors.New("x") }, vFail},
		{"identity", func(_ *ticket, _ *gateNow, result *outcome) {
			result.evidence = &evidenceProblem{kind: problemIdentity}
		}, vIdentity},
		{"principal-mid-read", func(_ *ticket, _ *gateNow, result *outcome) {
			result.evidence = &evidenceProblem{kind: problemPrincipal}
		}, vPrincipal},
		{"invalid-stamps", func(_ *ticket, _ *gateNow, result *outcome) { result.evidence = &evidenceProblem{kind: problemInvalid} }, vFail},
		{"mismatch-retry", func(_ *ticket, _ *gateNow, result *outcome) { result.mismatch = "x"; result.attemptsLeft = true }, vRetry},
		{"mismatch-exhausted", func(_ *ticket, _ *gateNow, result *outcome) { result.mismatch = "x" }, vExhausted},
		{"moved", func(_ *ticket, now *gateNow, _ *outcome) { now.lookup = lookup(moved) }, vMoved},
		{"returned-other-object", func(_ *ticket, _ *gateNow, result *outcome) { result.returned = &other }, vMoved},
		{"no-name-list", func(_ *ticket, now *gateNow, _ *outcome) { now.lookup = nil }, vMoved},
		{"not-in-name-list", func(_ *ticket, now *gateNow, _ *outcome) { now.lookup = lookup(other) }, vMoved},
	}
	for _, c := range cases {
		captured, n := base, now
		ret := obj
		result := outcome{returned: &ret}
		c.mod(&captured, &n, &result)
		if got, why := (gate{}).judge(captured, n, result); got != c.want {
			t.Errorf("%s: got %s (%s), want %s", c.name, got, why, c.want)
		}
	}
}

func TestCheckStamps(t *testing.T) {
	guid := "g1"
	evidence := m.DatabaseEvidence{Name: "Billing", GUID: &guid, CreateDate: "c", State: "ONLINE", ServerName: "s"}
	stamp := m.Stamp{Evidence: evidence, Principal: "sa", SessionID: 7, Coverage: m.CoverageFull}
	ref := m.DatabaseRef{ID: "d", Name: "Billing"}
	ok := m.ReadEvidence{Header: stamp, Trailer: stamp, PassesMatched: true}
	if problem := checkStamps(ok, &evidence, ref, "sa"); problem != nil {
		t.Fatalf("matching stamps: %+v", problem)
	}
	mut := func(f func(*m.ReadEvidence)) m.ReadEvidence {
		readEvidence := ok
		f(&readEvidence)
		return readEvidence
	}
	otherGUID := "g2"
	cases := []struct {
		name string
		ev   m.ReadEvidence
		kind problemKind
		id   api.IdentityState
	}{
		{"header-trailer-session", mut(func(readEvidence *m.ReadEvidence) { readEvidence.Trailer.SessionID = 8 }), problemInvalid, ""},
		{"wrong-database", mut(func(readEvidence *m.ReadEvidence) { readEvidence.Header.Evidence.Name = "Archive" }), problemIdentity, api.Changed},
		{"identity-mid-read", mut(func(readEvidence *m.ReadEvidence) { readEvidence.Trailer.Evidence.GUID = &otherGUID }), problemIdentity, api.Changed},
		{"guid-hidden-mid-read", mut(func(readEvidence *m.ReadEvidence) { readEvidence.Trailer.Evidence.GUID = nil }), problemIdentity, api.CannotVerify},
		{"principal-mid-read", mut(func(readEvidence *m.ReadEvidence) { readEvidence.Trailer.Principal = "x" }), problemPrincipal, ""},
		{"state-mid-read", mut(func(readEvidence *m.ReadEvidence) { readEvidence.Trailer.Coverage = m.CoverageUnproven }), problemInvalid, ""},
		{"no-evidence", m.ReadEvidence{PassesMatched: true}, problemInvalid, ""},
	}
	for _, c := range cases {
		problem := checkStamps(c.ev, &evidence, ref, "sa")
		if problem == nil || problem.kind != c.kind || (c.id != "" && api.IdentityState(problem.identity) != c.id) {
			t.Errorf("%s: got %+v", c.name, problem)
		}
	}
	if problem := checkStamps(ok, &evidence, ref, "other"); problem == nil || problem.kind != problemPrincipal {
		t.Error("a principal different from the captured one must not publish")
	}
}
