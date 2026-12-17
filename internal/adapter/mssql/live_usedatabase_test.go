package mssql

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang-sql/sqlexp"
	mssqldrv "github.com/microsoft/go-mssqldb"
)

// A query can change its session's database with USE. These tests establish
// what the driver tells about that, because every result has to be labelled
// with the database it ran in (design §10.2).

// changedDatabase is the number of the server's message "Changed database
// context to 'name'."
const changedDatabase = 5701

// whatArrives runs a batch and returns its rows, database changes and errors
// in the order in which the driver hands them over.
func whatArrives(t *testing.T, session *sql.Conn, batch string) []string {
	t.Helper()
	messages := &sqlexp.ReturnMessage{}
	rows, err := session.QueryContext(withTimeout(t, 30*time.Second), batch, messages)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var arrived []string
	for more := true; more; {
		switch message := messages.Message(t.Context()).(type) {
		case sqlexp.MsgNotice:
			var notice mssqldrv.Error
			if errors.As(message.Message.(error), &notice) && notice.Number == changedDatabase {
				_, name, _ := strings.Cut(notice.Message, "'")
				arrived = append(arrived, "now in "+name[:strings.LastIndex(name, "'")])
			}
		case sqlexp.MsgNext:
			for rows.Next() {
				var value string
				if err := rows.Scan(&value); err != nil {
					t.Fatal(err)
				}
				arrived = append(arrived, "row "+value)
			}
		case sqlexp.MsgError:
			arrived = append(arrived, "error")
		case sqlexp.MsgNextResultSet:
			more = rows.NextResultSet()
		}
	}
	return arrived
}

func TestDatabaseChangesArriveInOrder(t *testing.T) {
	for _, version := range []string{"2019", "2022"} {
		t.Run(version, func(t *testing.T) {
			server := sharedServer(t, version)
			first, second := newDB(t, server, ""), newDB(t, server, "")
			session, err := admin(t, server, first).Conn(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			adminExec(t, admin(t, server, second), "CREATE TABLE dbo.OnlyThere (Id int NOT NULL)", "INSERT dbo.OnlyThere VALUES (7)")
			const here = "SELECT CAST(DB_NAME() AS nvarchar(128));"

			for _, test := range []struct {
				about, batch string
				want         []string
			}{
				{"USE between queries", here + "USE [" + second + "];" + here + "USE [" + first + "];" + here,
					[]string{"row " + first, "now in " + second, "row " + second, "now in " + first, "row " + first}},
				{"a name of another database does not change it", "SELECT CAST(Id AS nvarchar(9)) FROM [" + second + "].dbo.OnlyThere;" + here,
					[]string{"row 7", "row " + first}},
				// Nothing is said about a USE inside EXEC. It ends with the EXEC.
				{"USE inside EXEC", "EXEC (N'USE [" + second + "]; SELECT CAST(DB_NAME() AS nvarchar(128))');" + here,
					[]string{"row " + second, "row " + first}},
				{"USE before an error stays", "USE [" + second + "]; SELECT CAST(1/0 AS nvarchar(9));",
					[]string{"now in " + second, "error"}},
				{"and the next batch starts there", here, []string{"row " + second}},
			} {
				if got := whatArrives(t, session, test.batch); !slices.Equal(got, test.want) {
					t.Errorf("%s:\ngot  %s\nwant %s", test.about, fmt.Sprint(got), fmt.Sprint(test.want))
				}
			}
		})
	}
}
