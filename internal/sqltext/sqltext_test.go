package sqltext

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestTokens(t *testing.T) {
	cases := map[string]string{
		"SELECT [a]]b], \"c\"\"d\"": `SELECT|[a]]b]=a]b|,|"c""d"=c"d`,
		"N'it''s' 'x'":              `N'it''s'=it's|'x'=x`,
		"a--b\nc":                   `a|--b|c`,
		"/* a /* b */ c */ d":       `/* a /* b */ c */|d`,
		"1FROM 0xFFg 1.5e3DELETE":   `1|FROM|0xFF|g|1.5e3|DELETE`,
		"@@ROWCOUNT>=#tmp.x":        `@@ROWCOUNT|>=|#tmp|.|x`,
		"Straße.größe":              `Straße|.|größe`,
	}
	for text, want := range cases {
		var got []string
		for _, token := range Tokens(text) {
			written := token.Text
			if token.Name != token.Text {
				written += "=" + token.Name
			}
			got = append(got, written)
		}
		if strings.Join(got, "|") != want {
			t.Errorf("%s\n got %s\nwant %s", text, strings.Join(got, "|"), want)
		}
	}
}

// Nothing in a text may fall between two tokens: what the gate does not see, it
// cannot refuse.
func TestTokensCoverTheWholeText(t *testing.T) {
	for _, text := range []string{"a b", "x\x00y", "SELECT €1 ‹ ›", "\xff\xfe", "'open", "[open", "/* open /* x */"} {
		at := 0
		for _, token := range Tokens(text) {
			if between := text[at:token.Start]; strings.Trim(between, " \t\r\n\v\f") != "" {
				t.Errorf("%q: %q is in no token", text, between)
			}
			at = token.End
		}
		if strings.TrimRight(text[at:], " \t\r\n\v\f") != "" {
			t.Errorf("%q: %q is in no token", text, text[at:])
		}
	}
}

func TestStatements(t *testing.T) {
	cases := []struct {
		text string
		want []string
	}{
		{"SELECT 1; SELECT 2", []string{"SELECT 1;", "SELECT 2"}},
		{"SELECT 1 SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"SELECT 1 UNION ALL SELECT 2", []string{"SELECT 1 UNION ALL SELECT 2"}},
		{"SELECT (SELECT 1) UPDATE t SET a = 1 WHERE b = 2 DELETE t", []string{"SELECT (SELECT 1)", "UPDATE t SET a = 1 WHERE b = 2", "DELETE t"}},
		{"WITH x AS (SELECT 1 a) SELECT * FROM x SELECT 3", []string{"WITH x AS (SELECT 1 a) SELECT * FROM x", "SELECT 3"}},
		{"WITH x AS (SELECT 1 a) UPDATE x SET a = 2", []string{"WITH x AS (SELECT 1 a) UPDATE x SET a = 2"}},
		{"INSERT INTO t (a) SELECT 1", []string{"INSERT INTO t (a) SELECT 1"}},
		{"INSERT t EXEC p", []string{"INSERT t EXEC p"}},
		{"SELECT CASE WHEN 1 = 1 THEN 2 END SELECT 3", []string{"SELECT CASE WHEN 1 = 1 THEN 2 END", "SELECT 3"}},
		{"SELECT * FROM t WITH (NOLOCK) ORDER BY a OFFSET 5 ROWS FETCH NEXT 5 ROWS ONLY", []string{"SELECT * FROM t WITH (NOLOCK) ORDER BY a OFFSET 5 ROWS FETCH NEXT 5 ROWS ONLY"}},
		{"DECLARE @a int = 1 SELECT @a", []string{"DECLARE @a int = 1", "SELECT @a"}},
		{"DECLARE c CURSOR FOR SELECT 1 OPEN c", []string{"DECLARE c CURSOR FOR SELECT 1", "OPEN c"}},
		{"CREATE TABLE t (a int) INSERT t VALUES (1)", []string{"CREATE TABLE t (a int)", "INSERT t VALUES (1)"}},
		{"ALTER TABLE t ADD CONSTRAINT f FOREIGN KEY (a) REFERENCES u (b) ON DELETE CASCADE SELECT 1", []string{"ALTER TABLE t ADD CONSTRAINT f FOREIGN KEY (a) REFERENCES u (b) ON DELETE CASCADE", "SELECT 1"}},
		{"ALTER TABLE t ALTER COLUMN a int", []string{"ALTER TABLE t ALTER COLUMN a int"}},
		{"CREATE PROCEDURE p AS SELECT 1 DELETE t", []string{"CREATE PROCEDURE p AS SELECT 1 DELETE t"}},
		{"MERGE t USING s ON t.a = s.a WHEN MATCHED THEN UPDATE SET a = 1 WHEN NOT MATCHED THEN INSERT (a) VALUES (1);", []string{"MERGE t USING s ON t.a = s.a WHEN MATCHED THEN UPDATE SET a = 1 WHEN NOT MATCHED THEN INSERT (a) VALUES (1);"}},
		{"BEGIN TRAN UPDATE t SET a = 1 COMMIT", []string{"BEGIN TRAN", "UPDATE t SET a = 1", "COMMIT"}},
		{"SET NOCOUNT ON COMMIT INSERT t SELECT 1", []string{"SET NOCOUNT ON", "COMMIT", "INSERT t SELECT 1"}},
		{"SET XACT_ABORT ON IF 1 = 0 BEGIN TRAN", []string{"SET XACT_ABORT ON", "IF 1 = 0", "BEGIN TRAN"}},
		{"GRANT SELECT, UPDATE ON t TO u WITH GRANT OPTION COMMIT DELETE t", []string{"GRANT SELECT, UPDATE ON t TO u WITH GRANT OPTION", "COMMIT", "DELETE t"}},
		{"ALTER TABLE t DISABLE TRIGGER ALL COMMIT DELETE t", []string{"ALTER TABLE t DISABLE TRIGGER ALL", "COMMIT", "DELETE t"}},
		{"UPDATE t SET a = DEFAULT ROLLBACK", []string{"UPDATE t SET a = DEFAULT", "ROLLBACK"}},
		{"SELECT CASE WHEN 1 = 1 THEN 2 ELSE 3 END IF 1 = 1 SELECT 4 ELSE SELECT 5", []string{"SELECT CASE WHEN 1 = 1 THEN 2 ELSE 3 END", "IF 1 = 1 SELECT 4", "ELSE", "SELECT 5"}},
		{"DROP TABLE IF EXISTS t IF 1 = 1 DROP TABLE u", []string{"DROP TABLE IF EXISTS t", "IF 1 = 1", "DROP TABLE u"}},
		{"CREATE OR ALTER PROC p AS BEGIN COMMIT END", []string{"CREATE OR ALTER PROC p AS BEGIN COMMIT END"}},
		{"ALTER DATABASE d SET SINGLE_USER WITH ROLLBACK IMMEDIATE", []string{"ALTER DATABASE d SET SINGLE_USER WITH ROLLBACK IMMEDIATE"}},
		{"BEGIN FETCH NEXT FROM c INTO @a END FETCH NEXT FROM c INTO @a", []string{"BEGIN", "FETCH NEXT FROM c INTO @a", "END", "FETCH NEXT FROM c INTO @a"}},
		{"BEGIN THROW END Past: PRINT 1", []string{"BEGIN", "THROW", "END", "Past:", "PRINT 1"}},
		{"BEGIN WITH x AS (SELECT 1 a) UPDATE x SET a = 2 END", []string{"BEGIN", "WITH x AS (SELECT 1 a) UPDATE x SET a = 2", "END"}},
		{"BEGIN TRY THROW END TRY BEGIN CATCH ENABLE TRIGGER a ON b END CATCH", []string{"BEGIN TRY", "THROW", "END TRY", "BEGIN CATCH", "ENABLE TRIGGER a ON b", "END CATCH"}},
		{"-- only a comment", nil},
		{";;", nil},
	}
	for _, c := range cases {
		var got []string
		for _, statement := range Statements(c.text) {
			got = append(got, c.text[statement.Start:statement.End])
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s\n got %q\nwant %q", c.text, got, c.want)
		}
	}
}

func TestBatches(t *testing.T) {
	text := "SELECT 1\nGO\n\nSELECT 2 -- GO\n  go 3\n-- nothing\nGO\nSELECT 'a\nGO\nb'\nSELECT go FROM t"
	var got []string
	for _, batch := range Batches(text) {
		got = append(got, fmt.Sprintf("%d line %d x%d %q", len(batch.Statements), batch.Line, batch.Times, strings.TrimSpace(batch.Text)))
		if text[batch.Start:batch.End] != batch.Text {
			t.Errorf("positions of %q", batch.Text)
		}
	}
	want := []string{`1 line 1 x1 "SELECT 1"`, `1 line 2 x3 "SELECT 2 -- GO"`, `2 line 7 x1 "SELECT 'a\nGO\nb'\nSELECT go FROM t"`}
	if !slices.Equal(got, want) {
		t.Errorf("\n got %v\nwant %v", got, want)
	}
}

func TestPositions(t *testing.T) {
	text := "ä😀b"
	for units, bytes := range map[int]int{0: 0, 1: 2, 3: 6, 4: 7, 9: 7} {
		if got := ByteAt(text, units); got != bytes {
			t.Errorf("ByteAt(%d) = %d, want %d", units, got, bytes)
		}
	}
	for bytes, units := range map[int]int{0: 0, 2: 1, 6: 3, 7: 4} {
		if got := UnitsAt(text, bytes); got != units {
			t.Errorf("UnitsAt(%d) = %d, want %d", bytes, got, units)
		}
	}
}

func TestTextsThatOnlyRead(t *testing.T) {
	for _, text := range []string{
		"SELECT * FROM dbo.Orders WHERE Note = 'DELETE me' -- DROP TABLE x",
		"WITH x AS (SELECT Id FROM dbo.Orders) SELECT * FROM x ORDER BY Id OFFSET 5 ROWS FETCH NEXT 5 ROWS ONLY;",
		"DECLARE @from date = '2026-01-01'; SET @from = DATEADD(day, 1, @from) SELECT [Update], o.[drop] FROM dbo.Orders AS o",
		"SET NOCOUNT ON; IF EXISTS (SELECT 1 FROM t) SELECT 1 ELSE SELECT 2",
		"USE Billing; SELECT 1\nGO\nSELECT * FROM t WITH (NOLOCK)",
		"SELECT /* a /* DELETE */ b */ 1",
	} {
		if findings := OnlyReads(text); len(findings) > 0 {
			t.Errorf("%s: refused: %+v", text, findings)
		}
	}
}

// Every one of these changes something, or may, however it is dressed up.
func TestTextsThatMayChangeSomething(t *testing.T) {
	for _, text := range []string{
		"DELETE FROM dbo.Orders",
		"delete dbo.Orders",
		"SELECT 1 DELETE FROM dbo.Orders",
		"SELECT 1DELETE FROM dbo.Orders",
		"SELECT 1;DELETE/**/FROM dbo.Orders",
		"/* /* */ */ DROP TABLE x",
		"SELECT 1 --\nUPDATE t SET a = 1",
		"WITH x AS (SELECT * FROM t) DELETE FROM x",
		"WITH x AS (SELECT * FROM t) UPDATE x SET a = 1",
		"SELECT * INTO dbo.Copy FROM dbo.Orders",
		"EXEC dbo.Change", "EXECUTE ('DROP TABLE x')", "sp_rename 'a', 'b'", "[sp_rename] 'a', 'b'", "dbo.Change",
		"SELECT 1\nGO\nsp_rename 'a', 'b'",
		"IF 1 = 1 DROP TABLE x",
		"IF 1 = 1 BEGIN TRUNCATE TABLE x END",
		"BEGIN TRAN", "COMMIT", "SET IMPLICIT_TRANSACTIONS ON", "SET IDENTITY_INSERT t ON", "SET QUOTED_IDENTIFIER OFF",
		"MERGE t USING s ON 1 = 1 WHEN MATCHED THEN DELETE;",
		"SELECT NEXT VALUE FOR dbo.Numbers",
		"SELECT * FROM OPENROWSET('x', 'y', 'z')", "SELECT * FROM OPENQUERY(other, 'DELETE t')",
		"SELECT * FROM t WITH (TABLOCKX)", "SELECT * FROM t (XLOCK)",
		"BACKUP DATABASE x TO DISK = 'y'", "DBCC FREEPROCCACHE", "KILL 55", "GRANT SELECT ON t TO u", "WAITFOR DELAY '1:00'",
		"RECEIVE * FROM q", "SEND ON CONVERSATION @x", "ENABLE TRIGGER a ON b", "ADD SIGNATURE TO x",
		"SELECT DELETE", "SELECT 'open", "SELECT [open", "SELECT 1 /* open", "SELECT 1 \x01",
	} {
		if findings := OnlyReads(text); len(findings) == 0 {
			t.Errorf("%q was taken for a text that only reads", text)
		}
	}
}

func TestDatabaseNames(t *testing.T) {
	cases := map[string]string{
		"SELECT * FROM Audit.dbo.Accounts a JOIN dbo.Orders o ON o.Id = a.Id": "Audit",
		"SELECT * FROM Audit..Accounts":                                       "Audit",
		"SELECT * FROM [My Db].dbo.T, HR.dbo.T":                               "My Db HR",
		"SELECT dbo.Orders.Id FROM dbo.Orders":                                "",
		"SELECT Audit.dbo.Accounts.Id FROM Audit.dbo.Accounts":                "Audit",
		"SELECT Audit.dbo.Today()":                                            "Audit",
		"EXEC Audit.dbo.Change; EXEC @r = HR.dbo.Other":                       "Audit HR",
		"INSERT INTO Audit.dbo.T SELECT 1":                                    "Audit",
		"USE [Audit]; SELECT 1":                                               "Audit(use)",
		"SELECT * FROM srv.Audit.dbo.T":                                       "srv(server)",
		"DELETE FROM t WHERE EXISTS (SELECT 1 FROM HR.dbo.People)":            "HR",
		"TRUNCATE TABLE HR.dbo.People":                                        "HR",
		"SELECT o.Place.STArea(), x.Doc.value('a', 'int') FROM dbo.Orders AS o CROSS JOIN (SELECT Doc FROM dbo.D) x": "",
	}
	for text, want := range cases {
		var got []string
		for _, name := range DatabaseNames(text) {
			written := name.Name
			if name.Use {
				written += "(use)"
			}
			if name.Server {
				written += "(server)"
			}
			got = append(got, written)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s\n got %q\nwant %q", text, strings.Join(got, " "), want)
		}
	}
}

func TestMayChange(t *testing.T) {
	for text, want := range map[string]bool{
		"SELECT 1": false, "SELECT * INTO t FROM u": true, "EXEC p": true, "sp_who": true, "SET NOCOUNT ON": false, "UPDATE t SET a = 1": true,
		"END CONVERSATION @h": true, "BEGIN DIALOG CONVERSATION @h FROM SERVICE a TO SERVICE 'b'": true, "WAITFOR (RECEIVE * FROM q)": true,
		"BEGIN TRAN": false, "WAITFOR DELAY '0:01'": false, "FETCH NEXT FROM c INTO @a": false, "THROW": false, "Again:": false,
		"IF 1 = 1 DISABLE TRIGGER a ON b": true, "IF 1 = 1 SEND ON CONVERSATION @h": true,
	} {
		if got := Statements(text)[0].MayChange(); got != want {
			t.Errorf("%s: %v", text, got)
		}
	}
	if !Batches("SELECT 1; DELETE t")[0].MayChange() || Batches("BEGIN SELECT 1 END")[0].MayChange() {
		t.Error("MayChange of a batch")
	}
}
