package sqltext

import "testing"

// A statement that begins like one that reads, and changes something all the
// same, does not pass the read-only gate.
func TestGateRefusesChangesThatBeginLikeReads(t *testing.T) {
	refused := []string{
		"END CONVERSATION @handle;",
		"END CONVERSATION @handle WITH CLEANUP;",
		"BEGIN DIALOG CONVERSATION @handle FROM SERVICE [a] TO SERVICE 'b' ON CONTRACT [c];",
		"BEGIN DIALOG @handle FROM SERVICE [a] TO SERVICE 'b';",
		"IF EXISTS (SELECT 1 FROM dbo.Orders) DISABLE TRIGGER trg ON dbo.Orders;",
		"IF 1 = 1 ENABLE TRIGGER trg ON dbo.Orders;",
	}
	for _, text := range refused {
		if len(OnlyReads(text)) == 0 {
			t.Errorf("sent to a read-only database: %s", text)
		}
	}
	allowed := []string{
		"SELECT Id, Name FROM dbo.Customers WHERE Name LIKE 'a%';",
		"IF EXISTS (SELECT 1 FROM dbo.Orders) SELECT 1 ELSE SELECT 2;",
		"DECLARE @n int = 3; WHILE @n > 0 BEGIN SELECT @n; SET @n = @n - 1; END",
		"BEGIN SELECT 1; END",
		"WITH recent AS (SELECT TOP (5) * FROM dbo.Orders ORDER BY Id DESC) SELECT * FROM recent;",
		"SET NOCOUNT ON; SELECT COUNT(*) FROM sys.triggers;",
	}
	for _, text := range allowed {
		if findings := OnlyReads(text); len(findings) != 0 {
			t.Errorf("refused %s: %s", text, findings[0].Message)
		}
	}
}

// PostgreSQL calls the same function whether its name is in quotes or not.
func TestGateRefusesQuotedFunctions(t *testing.T) {
	for _, text := range []string{
		`SELECT "set_config"('default_transaction_read_only', 'off', false);`,
		`SELECT set_config('default_transaction_read_only', 'off', false);`,
		`SELECT "nextval"('orders_id_seq');`,
	} {
		if len(PostgreSQL.OnlyReads(text)) == 0 {
			t.Errorf("sent to a read-only database: %s", text)
		}
	}
	if findings := PostgreSQL.OnlyReads(`SELECT "nextval" FROM counters;`); len(findings) != 0 {
		t.Errorf("a column in quotes was refused: %s", findings[0].Message)
	}
}
