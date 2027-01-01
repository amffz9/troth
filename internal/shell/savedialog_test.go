package shell

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"troth/internal/api"
)

// The dialog is offered a name with the format's extension, and what the
// user chose comes back as it is; a file that is there already is replaced
// only where the dialog has asked about it.
func TestChooseExportFile(t *testing.T) {
	bridge := NewBridge(&recorder{}, Info{})
	defer bridge.Close()
	existing := filepath.Join(t.TempDir(), "Orders.csv")
	if err := os.WriteFile(existing, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var offered string
	answer := existing
	bridge.saveDialog = func(name string, _ api.ExportFormat) (string, error) {
		offered = name
		return answer, nil
	}
	choose := func(args string) ExportChoice {
		t.Helper()
		reply := bridge.Invoke(context.Background(), "chooseExportFile", json.RawMessage(args))
		if reply.Error != "" {
			t.Fatal(reply.Error)
		}
		return reply.Value.(ExportChoice)
	}
	if choice := choose(`{"format":"csv","name":"../Orders"}`); offered != "Orders.csv" || choice.Path != existing || choice.Replace != dialogAsksBeforeReplacing {
		t.Errorf("offered %q, chose %+v", offered, choice)
	}
	answer = ""
	if choice := choose(`{"format":"json","name":""}`); offered != "result.json" || !choice.Cancelled {
		t.Errorf("offered %q, chose %+v", offered, choice)
	}
	if choose(`{"format":"csv","name":"Suggested: paid?\u202e*"}`); offered != "Suggested paid.csv" {
		t.Errorf("a name no file can have: offered %q", offered)
	}
	if reply := bridge.Invoke(context.Background(), "chooseExportFile", json.RawMessage(`{"format":"exe"}`)); reply.Error == "" {
		t.Error("a format that does not exist was offered")
	}
}

// The file dialog starts in the folder of the path typed, and its answer
// only fills the field.
func TestChooseDatabaseFile(t *testing.T) {
	bridge := NewBridge(&recorder{}, Info{})
	defer bridge.Close()
	folder := t.TempDir()
	var startedIn string
	answer := filepath.Join(folder, "shop.db")
	bridge.openDialog = func(start string) (string, error) {
		startedIn = start
		return answer, nil
	}
	choose := func(args string) FileChoice {
		t.Helper()
		reply := bridge.Invoke(context.Background(), "chooseDatabaseFile", json.RawMessage(args))
		if reply.Error != "" {
			t.Fatal(reply.Error)
		}
		return reply.Value.(FileChoice)
	}
	current, _ := json.Marshal(map[string]string{"current": filepath.Join(folder, "old.db")})
	if choice := choose(string(current)); startedIn != folder || choice.Path != answer {
		t.Errorf("started in %q, chose %+v", startedIn, choice)
	}
	answer = ""
	if choice := choose(`{"current":"relative.db"}`); startedIn != "" || !choice.Cancelled {
		t.Errorf("started in %q, chose %+v", startedIn, choice)
	}
}
