package mssql

import (
	"database/sql"
	"encoding/xml"
	"regexp"
	"strings"
	"testing"
	"time"

	"troth/internal/model"
)

type xeEvent struct {
	Name string `xml:"name,attr"`
	Data []struct {
		Name  string `xml:"name,attr"`
		Value string `xml:"value"`
	} `xml:"data"`
	Action []struct {
		Name  string `xml:"name,attr"`
		Value string `xml:"value"`
	} `xml:"action"`
}

func (e xeEvent) field(name string) string {
	for _, data := range e.Data {
		if data.Name == name {
			return data.Value
		}
	}
	return ""
}

// literalParameters matches what may follow the statement in a recorded
// sp_executesql: the parameter declarations and one literal per parameter.
var literalParameters = regexp.MustCompile(`^,N'@\w+ \w+(\(\w+\))?(,\s*@\w+ \w+(\(\w+\))?)*'(,@\w+=(N?'([^']|'')*'|-?\d+|NULL))+$`)

// executedSQL takes the recorded text of an sp_executesql call apart: its
// whole statement argument, unquoted, and the text after that argument.
func executedSQL(recorded string) (statement, rest string, ok bool) {
	quoted, ok := strings.CutPrefix(recorded, "exec sp_executesql N'")
	if !ok {
		return "", "", false
	}
	for i := 0; i < len(quoted); i++ {
		if quoted[i] != '\'' {
			continue
		}
		if i+1 < len(quoted) && quoted[i+1] == '\'' {
			i++ // a doubled quote is one quote inside the argument
			continue
		}
		return strings.ReplaceAll(quoted[:i], "''", "'"), quoted[i+1:], true
	}
	return "", "", false
}

// Finding 18: a call that contains a fixed statement and more is not a fixed
// statement.
func TestAuditComparesWholeStatement(t *testing.T) {
	const fixed = "SELECT N'a' AS a WHERE 1 = @id;\n"
	quote := func(sql string) string { return "exec sp_executesql N'" + strings.ReplaceAll(sql, "'", "''") + "'" }
	const parameters = ",N'@id int',@id=245575913"

	statement, rest, ok := executedSQL(quote(fixed) + parameters)
	if !ok || statement != fixed || !literalParameters.MatchString(rest) {
		t.Errorf("a fixed statement was not recognised: %q %q %v", statement, rest, ok)
	}
	if statement, _, _ := executedSQL(quote(fixed+"DROP TABLE dbo.T;") + parameters); statement == fixed {
		t.Error("an added statement went unnoticed")
	}
	if literalParameters.MatchString(parameters + "; DROP TABLE dbo.T") {
		t.Error("text after the parameters went unnoticed")
	}
	if !literalParameters.MatchString(",N'@schema nvarchar(3),@name nvarchar(6)',@schema=N'dbo',@name=N'Orders'") {
		t.Error("two text parameters were not recognised")
	}
}

// X4: record every statement the adapter sends, on the server, with an
// Extended Events session filtered to application name "troth". Every
// statement must be one of the adapter's fixed statements.
func TestX4OnlyFixedStatements(t *testing.T) {
	container := sharedServer(t, "2022")
	dbName := newDB(t, container, "")
	adminExec(t, admin(t, container, dbName), c9DDL, "CREATE VIEW dbo.vOrders AS SELECT Id FROM dbo.Orders")
	master := admin(t, container, "master")
	session := randomName("troth_test_x4_")
	adminExec(t, master, `CREATE EVENT SESSION [`+session+`] ON SERVER
ADD EVENT sqlserver.sql_batch_starting (ACTION (sqlserver.client_app_name, sqlserver.session_id) WHERE sqlserver.client_app_name = N'troth'),
ADD EVENT sqlserver.rpc_starting (ACTION (sqlserver.client_app_name, sqlserver.session_id) WHERE sqlserver.client_app_name = N'troth')
ADD TARGET package0.ring_buffer (SET max_memory = 65536, max_events_limit = 10000)
WITH (MAX_DISPATCH_LATENCY = 1 SECONDS, EVENT_RETENTION_MODE = NO_EVENT_LOSS)`,
		"ALTER EVENT SESSION ["+session+"] ON SERVER STATE = START")
	t.Cleanup(func() {
		masterPool, _ := container.Admin("master")
		defer masterPool.Close()
		masterPool.Exec("DROP EVENT SESSION [" + session + "] ON SERVER")
	})

	conn := openSA(t, container)
	ctx := withTimeout(t, 2*time.Minute)
	if _, _, err := conn.Server(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Probe(ctx, dbRef(dbName)); err != nil {
		t.Fatal(err)
	}
	listing, _ := readNames(t, conn, dbName)
	object := mustFind(t, listing, "dbo", "Orders", model.ClassTable)
	readDetail(t, conn, dbName, object.Key)
	view := mustFind(t, listing, "dbo", "vOrders", model.ClassView)
	if _, _, err := conn.Source(ctx, dbRef(dbName), view.Key); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Details(ctx, dbRef(dbName), []model.ObjectKey{object.Key, view.Key}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Sources(ctx, dbRef(dbName), []model.ObjectKey{view.Key, object.Key}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Resolve(ctx, dbRef(dbName), model.QualifiedName{Schema: "dbo", Name: "Orders"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.SecondSource(ctx, dbRef(dbName)); err != nil {
		t.Fatal(err)
	}
	// A second connection, whose sessions ask for the optional features again.
	conn2 := openSA(t, container)
	readNames(t, conn2, dbName)
	time.Sleep(3 * time.Second) // dispatch latency

	var raw string
	if err := master.QueryRow(`SELECT CAST(t.target_data AS nvarchar(max)) FROM sys.dm_xe_session_targets AS t
JOIN sys.dm_xe_sessions AS s ON s.address = t.event_session_address WHERE s.name = @n AND t.target_name = N'ring_buffer'`, sql.Named("n", session)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var ringBuffer struct {
		Events []xeEvent `xml:"event"`
	}
	if err := xml.Unmarshal([]byte(raw), &ringBuffer); err != nil {
		t.Fatal(err)
	}
	fixed := allStatements(int(5 * time.Second / time.Millisecond))
	isFixed := func(text string) bool {
		for _, statement := range fixed {
			if text == statement {
				return true
			}
		}
		return false
	}
	counts := map[string]int{}
	for _, event := range ringBuffer.Events {
		switch event.Name {
		case "sql_batch_starting":
			text := event.field("batch_text")
			if !isFixed(text) {
				t.Errorf("batch not among the fixed statements:\n%.300s", text)
			}
			counts["batch"]++
		case "rpc_starting":
			obj := event.field("object_name")
			stmt := event.field("statement")
			switch obj {
			case "sp_executesql":
				text, parameters, parsed := executedSQL(stmt)
				if !parsed || !isFixed(text) || !literalParameters.MatchString(parameters) {
					t.Errorf("sp_executesql with a statement not among the fixed ones:\n%.300s\nparameters: %.300s", stmt, parameters)
				}
				counts["sp_executesql"]++
			case "sp_reset_connection":
				counts["sp_reset_connection (driver session reset)"]++
			default:
				t.Errorf("unexpected procedure call %q: %.200s", obj, stmt)
			}
		default:
			counts[event.Name]++
		}
	}
	t.Logf("statements recorded for application troth: %v", counts)
	if counts["batch"] == 0 || counts["sp_executesql"] == 0 {
		t.Fatalf("the audit recorded too little: %v", counts)
	}
}
