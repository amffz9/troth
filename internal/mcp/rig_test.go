package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"troth/internal/api"
	"troth/internal/fakecore"
	m "troth/internal/model"
	"troth/internal/platform"
)

// The demo's databases used in the tests. Billing and Reporting both have
// dbo.Orders, dbo.Customers and dbo.OrderLines.
var (
	billing   = ref{"p-billing", "p-billing/billing"}
	reporting = ref{"p-live", "p-live/reporting"}
)

// rig is an assistant talking to `troth mcp` (RunProxy, in process), which
// talks to a hub over an in-memory link.
type rig struct {
	t     *testing.T
	fake  *fakecore.Fake
	hub   *Hub
	down  atomic.Bool // Troth "not running": the dial fails
	in    *io.PipeWriter
	lines chan string
	next  int
	done  chan int
	ctx   context.Context
}

func newFake(t *testing.T) *fakecore.Fake {
	f := fakecore.New()
	f.Delay = 0
	t.Cleanup(func() { f.Close() })
	return f
}

func newRig(t *testing.T, st Structure, f *fakecore.Fake) *rig {
	t.Helper()
	r := &rig{t: t, fake: f, lines: make(chan string, 64), done: make(chan int, 1), ctx: t.Context()}
	r.hub = NewHub(Config{Structure: st, Dir: t.TempDir()})
	t.Cleanup(r.hub.Close)
	dial := func() (io.ReadWriteCloser, error) {
		if r.down.Load() {
			return nil, platform.ErrEditorLinkAbsent
		}
		a, b := net.Pipe()
		go HandleConn(b, r.hub, "test")
		return a, nil
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	r.in = inW
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		r.done <- RunProxy(ctx, inR, outW, ProxyConfig{Dial: dial, Retry: 20 * time.Millisecond, Version: "test"})
		outW.Close()
	}()
	go func() {
		s := bufio.NewScanner(outR)
		s.Buffer(make([]byte, 1<<20), 16<<20)
		for s.Scan() {
			r.lines <- s.Text()
		}
		close(r.lines)
	}()
	t.Cleanup(func() {
		inW.Close()
		select {
		case <-r.done:
		case <-time.After(5 * time.Second):
			t.Error("the proxy did not stop")
		}
		cancel()
	})
	return r
}

func (r *rig) send(line string) {
	r.t.Helper()
	if _, err := io.WriteString(r.in, line+"\n"); err != nil {
		r.t.Fatal(err)
	}
}

// read returns the next line the proxy wrote.
func (r *rig) read() map[string]any {
	r.t.Helper()
	select {
	case line, ok := <-r.lines:
		if !ok {
			r.t.Fatal("the proxy closed its output")
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			r.t.Fatalf("not JSON on standard output: %q", line)
		}
		if msg["jsonrpc"] != "2.0" {
			r.t.Fatalf("not JSON-RPC 2.0: %q", line)
		}
		return msg
	case <-time.After(10 * time.Second):
		r.t.Fatal("no answer")
	}
	return nil
}

func (r *rig) request(method string, params any) map[string]any {
	r.t.Helper()
	r.next++
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": r.next, "method": method, "params": params})
	r.send(string(data))
	msg := r.read()
	if id, _ := msg["id"].(float64); int(id) != r.next {
		r.t.Fatalf("answer to another request: %v", msg)
	}
	return msg
}

func (r *rig) initialize(protocol string) map[string]any {
	r.t.Helper()
	msg := r.request("initialize", map[string]any{"protocolVersion": protocol, "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test-assistant", "version": "9.9"}})
	r.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return msg
}

// result is a tools/call answer.
type result struct {
	IsError    bool
	Text       string
	Structured map[string]any
	raw        map[string]any
}

func (r *rig) call(tool string, args any) result {
	r.t.Helper()
	msg := r.request("tools/call", map[string]any{"name": tool, "arguments": args})
	return toResult(r.t, msg)
}

func toResult(t *testing.T, msg map[string]any) result {
	t.Helper()
	res, ok := msg["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", msg)
	}
	out := result{raw: res}
	out.IsError, _ = res["isError"].(bool)
	content, _ := res["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content: %v", res)
	}
	item := content[0].(map[string]any)
	if item["type"] != "text" {
		t.Fatalf("content type: %v", item)
	}
	out.Text = item["text"].(string)
	out.Structured, _ = res["structuredContent"].(map[string]any)
	if out.Structured != nil {
		var fromText map[string]any
		if err := json.Unmarshal([]byte(out.Text), &fromText); err != nil {
			t.Fatalf("the text is not the JSON of the structured content: %q", out.Text)
		}
	}
	return out
}

func (r *rig) enable() {
	r.t.Helper()
	if _, err := r.hub.SetMCPEnabled(r.ctx, true); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) approve(db ref) {
	r.t.Helper()
	if _, err := r.hub.ApproveMCPDatabase(r.ctx, db.Profile, db.Database); err != nil {
		r.t.Fatal(err)
	}
}

// eventually polls cond.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting: " + what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func obj(v any) map[string]any {
	o, _ := v.(map[string]any)
	return o
}

// --- structures with a twist ---

// gated blocks Names until released, to hold a call in flight.
type gated struct {
	Structure
	mu      sync.Mutex
	gate    chan struct{}
	entered chan struct{}
}

func newGated(st Structure) *gated { return &gated{Structure: st} }

func (g *gated) hold() {
	g.mu.Lock()
	g.gate, g.entered = make(chan struct{}), make(chan struct{}, 1)
	g.mu.Unlock()
}

func (g *gated) release() {
	g.mu.Lock()
	close(g.gate)
	g.gate = nil
	g.mu.Unlock()
}

func (g *gated) Names(ctx context.Context, id m.ProfileID, db m.DatabaseID) (api.NamesView, error) {
	g.mu.Lock()
	gate, entered := g.gate, g.entered
	g.mu.Unlock()
	if gate != nil {
		entered <- struct{}{}
		<-gate
	}
	return g.Structure.Names(ctx, id, db)
}

// twisted changes what the core says of databases.
type twisted struct {
	Structure
	mu       sync.Mutex
	identity map[ref]string
	source   map[string]*api.SourceView // by object name
}

func (w *twisted) MCPDatabases() []api.MCPHeld {
	helds := w.Structure.MCPDatabases()
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, h := range helds {
		if id, ok := w.identity[ref{h.Profile, h.Database}]; ok {
			helds[i].Identity = id
		}
	}
	return helds
}

func (w *twisted) Object(ctx context.Context, id m.ProfileID, key m.ObjectKey) (api.ObjectView, error) {
	view, err := w.Structure.Object(ctx, id, key)
	w.mu.Lock()
	defer w.mu.Unlock()
	for name, src := range w.source {
		if obj, ok := w.lookup(ctx, id, key); ok && obj.Name == name {
			view.Source = src
		}
	}
	return view, err
}

func (w *twisted) lookup(ctx context.Context, id m.ProfileID, key m.ObjectKey) (m.Object, bool) {
	names, err := w.Structure.Names(ctx, id, key.DB)
	if err != nil {
		return m.Object{}, false
	}
	for _, row := range names.Objects {
		if row.Object.Key == key {
			return row.Object, true
		}
	}
	return m.Object{}, false
}

func describeHandles(t *testing.T, r result) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, d := range list(r.Structured["databases"]) {
		db := obj(d)
		out[fmt.Sprint(db["databaseName"])] = fmt.Sprint(db["database"])
	}
	return out
}

func mustContain(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Fatalf("%q does not contain %q", text, want)
	}
}
