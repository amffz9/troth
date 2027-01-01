package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"troth/internal/api"
	"troth/internal/change"
	m "troth/internal/model"
	"troth/internal/platform"
)

// Reply is what every Invoke returns. Error is the core's own text, shown as given.
type Reply struct {
	Value any    `json:"value,omitempty"`
	Error string `json:"error,omitempty"`
}

// Info tells the window about the program around it.
type Info struct {
	Platform platform.Info `json:"platform"`
	Demo     bool          `json:"demo"`
	Version  string        `json:"version"`
	// The commit the program was built from, and when that commit was made
	// (RFC 3339). Both are empty in a build from outside a git checkout.
	Commit     string `json:"commit,omitempty"`
	CommitTime string `json:"commitTime,omitempty"`
	// Modified says the build held changes that were not committed.
	Modified  bool   `json:"modified,omitempty"`
	GoVersion string `json:"goVersion,omitempty"`
}

// Bridge dispatches window calls to the core and buffers its events.
type Bridge struct {
	core   api.Core
	info   Info
	cancel func()

	mu       sync.Mutex
	opens    []WantedOpen // see opens.go
	lastOpen uint64
	seq      uint64
	events   []seqEvent
	wake     chan struct{}

	// For closing.go.
	listening      int       // calls of Events that are waiting now
	listened       time.Time // when the last one ended
	closeConfirmed bool
	closeNow       func() // nil without a desktop window
	closeNumber    int    // counts requests to close and their answers; see mayClose
	changesRunning int    // changes of a table's structure that are being made now
	windowGone     bool   // the desktop window was closed and the program goes on
	endsWithWindow bool   // see closeWindowArgs
	quit           func() // ends the program; nil without a desktop window

	saveDialog saveDialog // nil without a desktop window (savedialog.go)
	openDialog openDialog // nil without a desktop window (opendialog.go)

	// For services.go.
	services       Services
	serviceCancels []func()
}

// NewBridge subscribes to the core's events.
func NewBridge(core api.Core, info Info) *Bridge {
	b := &Bridge{core: core, info: info, wake: make(chan struct{})}
	b.cancel = core.Subscribe(b.push)
	return b
}

// Close stops listening to the core. It does not close the core.
func (b *Bridge) Close() {
	if b.cancel != nil {
		b.cancel()
	}
	b.mu.Lock()
	cancels := b.serviceCancels
	b.serviceCancels = nil
	b.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// method decodes its own arguments and makes one core call.
type method func(ctx context.Context, b *Bridge, raw json.RawMessage) (any, error)

// Each method has an argument type with its own fields only, so a field that
// belongs to another method is refused, like any other unknown field: a
// mistaken or forged call fails loudly instead of being half understood.
type (
	noArgs      struct{}
	profileArgs struct {
		Profile m.ProfileID `json:"profile"`
	}
	databaseArgs struct {
		Profile  m.ProfileID  `json:"profile"`
		Database m.DatabaseID `json:"database"`
	}
	objectArgs struct {
		Profile m.ProfileID  `json:"profile"`
		Key     *m.ObjectKey `json:"key"`
	}
	saveConnectionArgs struct {
		Input *api.ProfileInput `json:"input"`
	}
	connectArgs struct {
		Profile  m.ProfileID `json:"profile"`
		Password string      `json:"password"`
	}
	acceptCertificateArgs struct {
		Profile   m.ProfileID `json:"profile"`
		Presented string      `json:"presented"`
	}
	acceptDatabasesArgs struct {
		Profile m.ProfileID      `json:"profile"`
		Items   []api.AcceptItem `json:"items"`
	}
	setDatabaseSettingsArgs struct {
		Profile  m.ProfileID           `json:"profile"`
		Database m.DatabaseID          `json:"database"`
		Settings *api.DatabaseSettings `json:"settings"`
	}
	searchArgs struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	detailsArgs struct {
		Profile  m.ProfileID  `json:"profile"`
		Database m.DatabaseID `json:"database"`
		Key      *m.ObjectKey `json:"key"`
	}
	queryArgs struct {
		Query api.QueryID `json:"query"`
	}
	closeQueryArgs struct {
		Query   api.QueryID `json:"query"`
		Discard bool        `json:"discard"`
	}
	moveQueryArgs struct {
		Query    api.QueryID  `json:"query"`
		Profile  m.ProfileID  `json:"profile"`
		Database m.DatabaseID `json:"database"`
	}
	runQueryArgs struct {
		Query api.QueryID     `json:"query"`
		Input *api.QueryInput `json:"input"`
	}
	queryRowsArgs struct {
		Query api.QueryID    `json:"query"`
		Rows  api.RowsWanted `json:"rows"`
	}
	saveQueriesArgs struct {
		Saved *m.SavedQueries `json:"saved"`
	}
	completeQueryArgs struct {
		Query  api.QueryID          `json:"query"`
		Wanted api.CompletionWanted `json:"wanted"`
	}
	transactionModeArgs struct {
		Query api.QueryID         `json:"query"`
		Mode  api.TransactionMode `json:"mode"`
	}
	endTransactionArgs struct {
		Query  api.QueryID `json:"query"`
		Commit *bool       `json:"commit"`
	}
	queryParametersArgs struct {
		Query api.QueryID     `json:"query"`
		Input *api.QueryInput `json:"input"`
	}
	rowActionsArgs struct {
		Query api.QueryID   `json:"query"`
		Row   api.RowWanted `json:"row"`
	}
	followKeyArgs struct {
		Query  api.QueryID      `json:"query"`
		Wanted api.FollowWanted `json:"wanted"`
	}
	planChangeArgs struct {
		Profile  m.ProfileID    `json:"profile"`
		Database m.DatabaseID   `json:"database"`
		Change   *change.Change `json:"change"`
	}
	planArgs struct {
		Plan api.PlanID `json:"plan"`
	}
	editRowArgs struct {
		Query api.QueryID  `json:"query"`
		Edit  *api.RowEdit `json:"edit"`
	}
	exportArgs struct {
		Query  api.QueryID      `json:"query"`
		Wanted api.ExportWanted `json:"wanted"`
	}
)

// methods is everything the window can ask for, by name.
var methods = map[string]method{
	"info": takes(func(ctx context.Context, b *Bridge, _ noArgs) (any, error) {
		return b.info, nil
	}),

	// Connections.
	"connections": takes(func(ctx context.Context, b *Bridge, _ noArgs) (any, error) {
		return b.core.Connections(ctx), nil
	}),
	"engines": takes(func(ctx context.Context, b *Bridge, _ noArgs) (any, error) {
		return b.core.Engines(ctx), nil
	}),
	"saveConnection": takes(func(ctx context.Context, b *Bridge, args saveConnectionArgs) (any, error) {
		if args.Input == nil {
			return nil, errors.New("missing connection input")
		}
		return b.core.SaveConnection(ctx, *args.Input)
	}),
	"deleteConnection": takes(func(ctx context.Context, b *Bridge, args profileArgs) (any, error) {
		return nil, b.core.DeleteConnection(ctx, args.Profile)
	}),
	"connect": takes(func(ctx context.Context, b *Bridge, args connectArgs) (any, error) {
		return b.core.Connect(ctx, args.Profile, args.Password)
	}),
	"disconnect": takes(func(ctx context.Context, b *Bridge, args profileArgs) (any, error) {
		return nil, b.core.Disconnect(ctx, args.Profile)
	}),
	"refreshServer": takes(func(ctx context.Context, b *Bridge, args profileArgs) (any, error) {
		return b.core.RefreshServer(ctx, args.Profile)
	}),
	"acceptCertificate": takes(func(ctx context.Context, b *Bridge, args acceptCertificateArgs) (any, error) {
		return b.core.AcceptCertificate(ctx, args.Profile, args.Presented)
	}),

	// Databases.
	"acceptDatabases": takes(func(ctx context.Context, b *Bridge, args acceptDatabasesArgs) (any, error) {
		return b.core.AcceptDatabases(ctx, args.Profile, args.Items)
	}),
	"setDatabaseSettings": takes(func(ctx context.Context, b *Bridge, args setDatabaseSettingsArgs) (any, error) {
		if args.Settings == nil {
			return nil, errors.New("missing settings")
		}
		return nil, b.core.SetDatabaseSettings(ctx, args.Profile, args.Database, *args.Settings)
	}),

	// Names and objects.
	"names": takes(func(ctx context.Context, b *Bridge, args databaseArgs) (any, error) {
		return b.core.Names(ctx, args.Profile, args.Database)
	}),
	"loadNames": takes(func(ctx context.Context, b *Bridge, args databaseArgs) (any, error) {
		return b.core.LoadNames(ctx, args.Profile, args.Database)
	}),
	"loadDetails": takes(func(ctx context.Context, b *Bridge, args databaseArgs) (any, error) {
		return b.core.LoadDetails(ctx, args.Profile, args.Database)
	}),
	"stopLoadingDetails": takes(func(ctx context.Context, b *Bridge, args databaseArgs) (any, error) {
		return nil, b.core.StopLoadingDetails(ctx, args.Profile, args.Database)
	}),
	"focusGained": takes(func(ctx context.Context, b *Bridge, _ noArgs) (any, error) {
		b.core.FocusGained(ctx)
		return nil, nil
	}),
	"openObject": takesObject(func(ctx context.Context, b *Bridge, profile m.ProfileID, key m.ObjectKey) (any, error) {
		return b.core.OpenObject(ctx, profile, key)
	}),
	"object": takesObject(func(ctx context.Context, b *Bridge, profile m.ProfileID, key m.ObjectKey) (any, error) {
		return b.core.Object(ctx, profile, key)
	}),
	"closeObject": takesObject(func(ctx context.Context, b *Bridge, profile m.ProfileID, key m.ObjectKey) (any, error) {
		b.core.CloseObject(ctx, profile, key)
		return nil, nil
	}),
	"source": takesObject(func(ctx context.Context, b *Bridge, profile m.ProfileID, key m.ObjectKey) (any, error) {
		return b.core.Source(ctx, profile, key)
	}),

	// Lookups.
	"search": takes(func(ctx context.Context, b *Bridge, args searchArgs) (any, error) {
		return b.core.Search(ctx, args.Query, args.Limit), nil
	}),
	"details": takes(func(ctx context.Context, b *Bridge, args detailsArgs) (any, error) {
		return b.core.Details(ctx, args.Profile, args.Database, args.Key)
	}),
	"verify": takes(func(ctx context.Context, b *Bridge, args databaseArgs) (any, error) {
		return b.core.Verify(ctx, args.Profile, args.Database)
	}),

	// Queries: the user's own SQL.
	"openQuery": takes(func(ctx context.Context, b *Bridge, args databaseArgs) (any, error) {
		return b.core.OpenQuery(ctx, args.Profile, args.Database)
	}),
	"queries": takes(func(ctx context.Context, b *Bridge, _ noArgs) (any, error) {
		return b.core.Queries(ctx), nil
	}),
	"query": takes(func(ctx context.Context, b *Bridge, args queryArgs) (any, error) {
		return b.core.Query(ctx, args.Query)
	}),
	"closeQuery": takes(func(ctx context.Context, b *Bridge, args closeQueryArgs) (any, error) {
		return nil, b.core.CloseQuery(ctx, args.Query, args.Discard)
	}),
	"moveQuery": takes(func(ctx context.Context, b *Bridge, args moveQueryArgs) (any, error) {
		return b.core.MoveQuery(ctx, args.Query, args.Profile, args.Database)
	}),
	"runQuery": takes(func(ctx context.Context, b *Bridge, args runQueryArgs) (any, error) {
		if args.Input == nil {
			return nil, errors.New("missing query text")
		}
		return b.core.RunQuery(ctx, args.Query, *args.Input)
	}),
	"stopQuery": takes(func(ctx context.Context, b *Bridge, args queryArgs) (any, error) {
		return b.core.StopQuery(ctx, args.Query)
	}),
	"queryRows": takes(func(ctx context.Context, b *Bridge, args queryRowsArgs) (any, error) {
		return b.core.QueryRows(ctx, args.Query, args.Rows)
	}),
	"setTransactionMode": takes(func(ctx context.Context, b *Bridge, args transactionModeArgs) (any, error) {
		return b.core.SetTransactionMode(ctx, args.Query, args.Mode)
	}),
	"endTransaction": takes(func(ctx context.Context, b *Bridge, args endTransactionArgs) (any, error) {
		if args.Commit == nil {
			return nil, errors.New("missing whether to commit")
		}
		return b.core.EndTransaction(ctx, args.Query, *args.Commit)
	}),
	"dismissNotice": takes(func(ctx context.Context, b *Bridge, args queryArgs) (any, error) {
		return b.core.DismissNotice(ctx, args.Query)
	}),
	"savedQueries": takes(func(ctx context.Context, b *Bridge, _ noArgs) (any, error) {
		return b.core.SavedQueries(ctx)
	}),
	"saveQueries": takes(func(ctx context.Context, b *Bridge, args saveQueriesArgs) (any, error) {
		if args.Saved == nil {
			return nil, errors.New("missing query texts")
		}
		return nil, b.core.SaveQueries(ctx, *args.Saved)
	}),
	"completeQuery": takes(func(ctx context.Context, b *Bridge, args completeQueryArgs) (any, error) {
		return b.core.CompleteQuery(ctx, args.Query, args.Wanted)
	}),
	"statementRange": takes(statementRange),
	"queryParameters": takes(func(ctx context.Context, b *Bridge, args queryParametersArgs) (any, error) {
		if args.Input == nil {
			return nil, errors.New("missing query text")
		}
		return b.core.QueryParameters(ctx, args.Query, *args.Input)
	}),
	"rowActions": takes(func(ctx context.Context, b *Bridge, args rowActionsArgs) (any, error) {
		return b.core.RowActions(ctx, args.Query, args.Row)
	}),
	"followKey": takes(func(ctx context.Context, b *Bridge, args followKeyArgs) (any, error) {
		return b.core.FollowKey(ctx, args.Query, args.Wanted)
	}),
	"editRow": takes(func(ctx context.Context, b *Bridge, args editRowArgs) (any, error) {
		if args.Edit == nil {
			return nil, errors.New("missing change")
		}
		return b.core.EditRow(ctx, args.Query, *args.Edit)
	}),
	"exportResult": takes(func(ctx context.Context, b *Bridge, args exportArgs) (any, error) {
		return b.core.ExportResult(ctx, args.Query, args.Wanted)
	}),
	"resultText": takes(func(ctx context.Context, b *Bridge, args exportArgs) (any, error) {
		return b.core.ResultText(ctx, args.Query, args.Wanted)
	}),
	"chooseExportFile": takes(func(ctx context.Context, b *Bridge, args chooseExportFileArgs) (any, error) {
		return b.chooseExportFile(ctx, args)
	}),
	"changeOptions": takes(func(ctx context.Context, b *Bridge, args databaseArgs) (any, error) {
		changes, err := b.changes()
		if err != nil {
			return nil, err
		}
		return changes.ChangeOptions(ctx, args.Profile, args.Database)
	}),
	"planChange": takes(func(ctx context.Context, b *Bridge, args planChangeArgs) (any, error) {
		if args.Change == nil {
			return nil, errors.New("missing change")
		}
		changes, err := b.changes()
		if err != nil {
			return nil, err
		}
		return changes.PlanChange(ctx, args.Profile, args.Database, *args.Change)
	}),
	"runPlan": takes(func(ctx context.Context, b *Bridge, args planArgs) (any, error) {
		changes, err := b.changes()
		if err != nil {
			return nil, err
		}
		b.changeStarts(1)
		defer b.changeStarts(-1)
		return changes.RunPlan(ctx, args.Plan)
	}),
	"discardPlan": takes(func(ctx context.Context, b *Bridge, args planArgs) (any, error) {
		changes, err := b.changes()
		if err != nil {
			return nil, err
		}
		return nil, changes.DiscardPlan(ctx, args.Plan)
	}),

	"closeWindow": takes(func(_ context.Context, b *Bridge, args closeWindowArgs) (any, error) {
		b.mu.Lock()
		b.endsWithWindow = args.Ends
		b.mu.Unlock()
		b.closeWindow()
		return nil, nil
	}),
	"warnings": takes(func(ctx context.Context, b *Bridge, _ noArgs) (any, error) {
		return b.core.Warnings(ctx), nil
	}),
}

// changes is the core's side of structure changes (api.Changes); a core
// without it cannot change structure.
func (b *Bridge) changes() (api.Changes, error) {
	if changes, ok := b.core.(api.Changes); ok {
		return changes, nil
	}
	return nil, errors.New("this version cannot change structure")
}

// errMalformed is what decoding returns; Invoke adds the method's name.
var errMalformed = errors.New("malformed arguments")

// takes makes a method whose arguments are exactly the fields of A.
func takes[A any](run func(context.Context, *Bridge, A) (any, error)) method {
	return func(ctx context.Context, b *Bridge, raw json.RawMessage) (any, error) {
		var args A
		if err := decodeStrict(raw, &args); err != nil {
			return nil, err
		}
		return run(ctx, b, args)
	}
}

// takesObject makes a method about one object; a call without a key is refused.
func takesObject(run func(context.Context, *Bridge, m.ProfileID, m.ObjectKey) (any, error)) method {
	return takes(func(ctx context.Context, b *Bridge, args objectArgs) (any, error) {
		if args.Key == nil {
			return nil, errors.New("missing object key")
		}
		return run(ctx, b, args.Profile, *args.Key)
	})
}

// decodeStrict reads one JSON object into args. Unknown fields, and anything
// after the object, are refused. No arguments at all leaves args empty.
func decodeStrict(raw json.RawMessage, args any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(args); err != nil {
		return errMalformed
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errMalformed
	}
	return nil
}

// Invoke calls one core method. It never returns a Go error to the window:
// failures are in Reply.Error.
func (b *Bridge) Invoke(ctx context.Context, name string, raw json.RawMessage) (reply Reply) {
	defer func() {
		if recovered := recover(); recovered != nil {
			b.logPanic(name, recovered)
			reply = Reply{Error: "Internal error in " + name + ". Troth's log says where."}
		}
	}()
	run, known := methods[name]
	if !known {
		return Reply{Error: fmt.Sprintf("unknown method %q", name)}
	}
	value, err := run(ctx, b, raw)
	if errors.Is(err, errMalformed) {
		return Reply{Error: "Malformed arguments for " + name + "."}
	}
	reply = Reply{Value: value}
	if err != nil {
		reply.Error = err.Error()
	}
	return reply
}

// Events reach the window by long-poll: the window asks for everything after
// the last sequence number it saw, and the call waits until there is something
// or the wait ends. The bridge keeps the last keepEvents events; a window that
// fell further behind is told to reset and fetch every view again.

type seqEvent struct {
	Seq   uint64    `json:"seq"`
	Event api.Event `json:"event"`
	// Closing is set alone: the user wants to close the window (closing.go).
	// Ends says that the program is to end with it.
	Closing bool `json:"closing,omitempty"`
	Ends    bool `json:"ends,omitempty"`
	// Editors and MCP are set alone when the editor approvals or the MCP
	// state may have changed; Opens when an editor asks to show something,
	// which stands in the batch (opens.go).
	Editors bool `json:"editors,omitempty"`
	MCP     bool `json:"mcp,omitempty"`
	Opens   bool `json:"opens,omitempty"`
}

// EventBatch is returned by Events. Reset means events were lost and the window
// must fetch every view again.
type EventBatch struct {
	Seq    uint64     `json:"seq"`
	Reset  bool       `json:"reset"`
	Events []seqEvent `json:"events"`
	// Opens is what editors asked to show and the window has not taken yet.
	Opens []WantedOpen `json:"opens,omitempty"`
}

const keepEvents = 1024

// push records one core event and wakes every waiting Events call.
func (b *Bridge) push(event api.Event) { b.add(seqEvent{Event: event}) }

func (b *Bridge) add(entry seqEvent) {
	b.mu.Lock()
	b.seq++
	entry.Seq = b.seq
	b.events = append(b.events, entry)
	if len(b.events) > keepEvents {
		b.events = append([]seqEvent(nil), b.events[len(b.events)-keepEvents:]...)
	}
	close(b.wake)
	b.wake = make(chan struct{})
	b.mu.Unlock()
}

// Events returns the events after since, waiting up to wait for one to arrive.
func (b *Bridge) Events(ctx context.Context, since uint64, wait time.Duration) EventBatch {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	b.mu.Lock()
	b.listening++
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.listening--
		b.listened = time.Now()
		b.mu.Unlock()
	}()
	for {
		b.mu.Lock()
		batch := EventBatch{Seq: b.seq}
		if since > b.seq {
			batch.Reset = true // the window outlived a restart of the bridge
		} else if since < b.seq {
			if len(b.events) == 0 || b.events[0].Seq > since+1 {
				batch.Reset = true
			}
			for _, entry := range b.events {
				if entry.Seq > since {
					batch.Events = append(batch.Events, entry)
				}
			}
		}
		batch.Opens = b.waitingOpensLocked()
		wake := b.wake
		b.mu.Unlock()
		if batch.Reset || len(batch.Events) > 0 {
			return batch
		}
		select {
		case <-ctx.Done():
			return batch
		case <-deadline.C:
			return batch
		case <-wake:
		}
	}
}
