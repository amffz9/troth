//go:build devserver

package endtoend

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"troth/frontend"
	"troth/internal/platform"
	"troth/internal/shell"
	"troth/internal/testkit"
)

// The window against a real server: a browser shows the real interface, joined
// to the real core and adapter. frontend/tests/live.mjs acts as the user and
// checks the screen; this test owns the server and restarts and replaces it
// when the script asks. It needs the devserver tag, Node and Edge or Chrome:
//
//	TROTH_LIVE=1 go test -tags devserver ./internal/endtoend -run Window
//
// TROTH_SHOTS=<folder> keeps a screenshot of each step.
func TestWindowAgainstRealServer(t *testing.T) {
	server := ownServer(t, "window")
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed: what the window shows for a real server stays unproven")
	}
	makeShop(t, server, "CREATE TABLE dbo.OnlyOnFirst (Id int NOT NULL)")
	expected, _ := json.Marshal(map[string]string{
		"orders":            catalogColumns(t, server, "Shop", "dbo.Orders"),
		"onlyOnReplacement": "OnlyOnReplacement",
	})
	troth := startTool(t)
	url := serveWindow(t, troth)

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	script := exec.CommandContext(ctx, node, "tests/live.mjs")
	script.Dir = filepath.Join("..", "..", "frontend")
	script.Env = append(os.Environ(), "TROTH_URL="+url, "TROTH_PORT="+strconv.Itoa(server.Port),
		"TROTH_PASSWORD="+server.Password, "TROTH_EXPECTED="+string(expected))
	var problems strings.Builder
	script.Stderr = &problems
	toScript, err := script.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	fromScript, err := script.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := script.Start(); err != nil {
		t.Fatal(err)
	}

	answerRequests(t, fromScript, toScript, map[string]func(){
		"check that there are 0 customers": func() { countsCustomers(t, server, 0) },
		"check that there are 2 customers": func() { countsCustomers(t, server, 2) },
		"restart the server": func() {
			if err := server.Restart(testContext(t)); err != nil {
				t.Error(err)
			}
			if err := server.WaitReady(testContext(t), 3*time.Minute); err != nil {
				t.Error(err)
			}
		},
		"replace the server": func() {
			replacement, err := testkit.Replace(testContext(t), server,
				testkit.StartOptions{Image: testkit.Image2022, Tag: "e2e-window-new", Password: server.Password})
			if err != nil {
				t.Error(err)
				return
			}
			removeAfter(t, replacement)
			if err := replacement.WaitReady(testContext(t), 3*time.Minute); err != nil {
				t.Error(err)
				return
			}
			makeShop(t, replacement, "CREATE TABLE dbo.OnlyOnReplacement (Id int NOT NULL)")
		},
	})
	if err := script.Wait(); err != nil {
		t.Fatalf("the window's user: %v\n%s", err, problems.String())
	}
}

// countsCustomers asks the server itself what the window's queries have kept.
// It does not wait for a transaction that is still open.
func countsCustomers(t *testing.T, server *testkit.Container, want int) {
	t.Helper()
	pool, err := server.Admin("Shop")
	if err != nil {
		t.Error(err)
		return
	}
	defer pool.Close()
	var count int
	if err := pool.QueryRow("SELECT COUNT(*) FROM dbo.Customers WITH (READPAST)").Scan(&count); err != nil {
		t.Error(err)
	} else if count != want {
		t.Errorf("the server has %d customers, not %d", count, want)
	}
}

// makeShop creates the database both servers have under the same name.
func makeShop(t *testing.T, server *testkit.Container, extraTable string) {
	t.Helper()
	makeDatabase(t, server, "Shop",
		"CREATE TABLE dbo.Customers (Id int NOT NULL PRIMARY KEY)",
		"CREATE TABLE dbo.Orders (Id bigint NOT NULL PRIMARY KEY, CustomerId int NOT NULL CONSTRAINT FK_Orders REFERENCES dbo.Customers (Id), Placed date NULL)",
		extraTable)
}

// serveWindow serves the real interface to a browser on a loopback address.
func serveWindow(t *testing.T, troth *tool) string {
	t.Helper()
	bridge := shell.NewBridge(troth.core, shell.Info{Platform: platform.Current(), Version: "test"})
	ctx, stop := context.WithCancel(context.Background())
	urls, stopped := make(chan string, 1), make(chan error, 1)
	go func() {
		stopped <- shell.ServeDev(ctx, "127.0.0.1:0", bridge, frontend.Dist(), func(url string) { urls <- url })
	}()
	t.Cleanup(func() {
		stop()
		<-stopped
		bridge.Close()
	})
	select {
	case url := <-urls:
		return url
	case err := <-stopped:
		stopped <- err // for the cleanup
		t.Fatalf("the window could not be served: %v", err)
		return ""
	}
}

// answerRequests does what the script asks for until its output ends.
func answerRequests(t *testing.T, output io.Reader, replies io.Writer, actions map[string]func()) {
	t.Helper()
	lines := bufio.NewScanner(output)
	for lines.Scan() {
		what, asked := strings.CutPrefix(lines.Text(), "ASK ")
		if !asked {
			t.Log(lines.Text())
			continue
		}
		action, known := actions[what]
		if !known {
			t.Errorf("the script asked for something unknown: %q", what)
			fmt.Fprintln(replies, "UNKNOWN")
			continue
		}
		action()
		answer := "DONE"
		if t.Failed() {
			answer = "FAILED"
		}
		fmt.Fprintln(replies, answer)
	}
}
