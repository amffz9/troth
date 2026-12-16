// Database approval (design §3.3): the approval panel, approving, and
// setting an environment.

package fakecore

import (
	"context"
	"errors"
	"fmt"

	"troth/internal/api"
	m "troth/internal/model"
)

func (f *Fake) Approval(ctx context.Context, id m.ProfileID) (api.ApprovalView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.conn(id)
	if err != nil {
		return api.ApprovalView{}, err
	}
	return f.approvalView(c), nil
}

func (f *Fake) Approve(ctx context.Context, id m.ProfileID, items []api.ApproveItem) (api.ApprovalView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(id)
	if err != nil {
		return api.ApprovalView{}, err
	}
	if conn.transport != api.Connected {
		return f.approvalView(conn), errors.New("Refused: not connected, so the evidence cannot be current.")
	}
	// All items are checked first: if one is refused, nothing is approved.
	var chosen []*fakeDatabase
	for _, item := range items {
		db, err := conn.db(item.ID)
		if err != nil {
			return f.approvalView(conn), err
		}
		if db.token != item.EvidenceToken {
			return f.approvalView(conn), errors.New(db.name + ": the evidence changed since the panel was read; review it again. Nothing was approved.")
		}
		if db.group != api.GroupChanged && db.group != api.GroupRenamed && db.group != api.GroupNew {
			return f.approvalView(conn), errors.New(db.name + ": nothing to approve. Nothing was approved.")
		}
		chosen = append(chosen, db)
	}
	for i, db := range chosen {
		db.approved = db.observed
		db.differences = nil
		db.group = api.GroupUnchanged
		db.identity = api.Matching
		db.env = items[i].Environment
		db.revision++
		db.approvedAt = timeAt(f.now())
		db.token = fmt.Sprintf("tok-%s-%d", db.id, db.revision)
		db.availability = api.AvailOnline
		db.engineState = "ONLINE"
		// No approval carries data over: earlier names are discarded.
		db.history, db.loaded, db.objects, db.edges, db.schemas = false, false, nil, nil, nil
		db.names = api.Unit{State: api.UnitNotLoaded}
		f.emit(api.Event{Profile: id, Database: db.id})
	}
	f.emit(api.Event{Profile: id})
	return f.approvalView(conn), nil
}

func (f *Fake) SetEnvironment(ctx context.Context, id m.ProfileID, dbID m.DatabaseID, env m.Environment) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	conn, err := f.conn(id)
	if err != nil {
		return err
	}
	db, err := conn.db(dbID)
	if err != nil {
		return err
	}
	switch env {
	case m.EnvUnset, m.EnvDev, m.EnvStaging, m.EnvLive:
	default:
		return errors.New("Unknown environment.")
	}
	db.env = env
	f.emit(api.Event{Profile: id, Database: dbID})
	return nil
}

func (f *Fake) approvalView(conn *fakeConnection) api.ApprovalView {
	view := api.ApprovalView{Profile: conn.profile.ID, Principal: conn.profile.User}
	if conn.server != nil {
		view.Principal = conn.server.Principal
	}
	for _, db := range conn.dbs {
		row := api.ApprovalRow{
			ID: db.id, Group: db.group, Approved: db.approved, Observed: db.observed,
			Differences: db.differences, Strength: db.strength, Environment: db.env,
			EvidenceToken: db.token, ApprovedAt: db.approvedAt,
		}
		row.CanApprove, row.Reason = approvable(conn, db)
		view.Rows = append(view.Rows, row)
	}
	return view
}
