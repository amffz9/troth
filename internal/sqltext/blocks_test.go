package sqltext

import (
	"fmt"
	"strings"
	"testing"
)

// describe writes a statement's blocks in one line each: role, sources as
// name=alias, and the names the select list puts out.
func describe(reading *Reading) string {
	names := map[Role]string{RoleStatement: "statement", RoleSubquery: "subquery", RoleDerived: "derived", RoleWith: "with"}
	var lines []string
	for _, block := range reading.Blocks {
		line := names[block.Role]
		if block.Lateral {
			line += "+"
		}
		if block.Name != "" {
			line += " " + block.Name
		}
		if len(block.Columns) > 0 {
			line += "(" + strings.Join(block.Columns, ",") + ")"
		}
		for _, source := range block.Sources {
			name := strings.Join(source.Parts, ".")
			if source.Query != nil {
				name = "query"
			}
			if source.Function {
				name += "()"
			}
			if source.Target {
				name += "!"
			}
			line += " " + name
			if source.Alias != "" {
				line += "=" + source.Alias
			}
		}
		if len(block.Items) > 0 {
			var out []string
			for _, item := range block.Items {
				name := item.Name()
				if qualifier, star := item.Star(); star {
					name = strings.TrimPrefix(qualifier+".*", ".")
				}
				out = append(out, name)
			}
			line += " -> " + strings.Join(out, ",")
		}
		lines = append(lines, line)
	}
	if reading.InsertInto != nil {
		lines = append(lines, "into "+strings.Join(reading.InsertInto.Parts, "."))
	}
	return strings.Join(lines, "; ")
}

func TestBlocks(t *testing.T) {
	cases := map[string]string{
		"SELECT o.Id, Name FROM dbo.Orders AS o, Audit..T x":                                      "statement dbo.Orders=o Audit..T=x -> Id,Name",
		"SELECT Id AS A, Id AS 'B', C = Id, Id D, COUNT(*) E, Id + 1, (SELECT 1 FROM u) F FROM t": "statement t -> A,B,C,D,E,,F; subquery u -> ",
		"SELECT DISTINCT TOP (5) PERCENT WITH TIES Id, * , o.* FROM t o":                          "statement t=o -> Id,*,o.*",
		"SELECT TOP 5 Id FROM t": "statement t -> Id",
		"SELECT x.A FROM (SELECT Id FROM t) AS x (A) JOIN u ON u.a = x.A WHERE EXISTS (SELECT 1 FROM v)":                "statement query=x u -> A; derived(A) t -> Id; subquery v -> ",
		"WITH a AS (SELECT Id FROM t), b (X, Y) AS (SELECT 1, 2 UNION ALL SELECT 3, 4) SELECT * FROM a JOIN b ON 1 = 1": "statement a b -> *; with a t -> Id; with b(X,Y) -> ,; with -> ,",
		"SELECT Id FROM t UNION SELECT No FROM u":                                                   "statement t -> Id; statement u -> No",
		"SELECT * FROM t CROSS APPLY (SELECT t.a) x OUTER APPLY dbo.f(t.b, 1) AS y JOIN z ON 1 = 1": "statement t query=x dbo.f()=y z -> *; derived+ -> a",
		"SELECT * FROM (a JOIN b AS c ON a.x = c.x) WHERE 1 = 1":                                    "statement a b=c -> *",
		"UPDATE o SET a = 1 FROM dbo.Orders AS o":                                                   "statement o! dbo.Orders=o",
		"DELETE FROM dbo.T WHERE a = 1":                                                             "statement dbo.T!",
		"DELETE o FROM dbo.Orders o":                                                                "statement o! dbo.Orders=o",
		"INSERT INTO dbo.T (a, b) SELECT x FROM u":                                                  "statement; statement u -> x; into dbo.T",
		"MERGE dbo.T AS t USING u ON t.a = u.a WHEN MATCHED THEN DELETE;":                           "statement dbo.T=t u; into dbo.T",
		"SELECT * FROM t WITH (NOLOCK) JOIN u o ON 1 = 1":                                           "statement t u=o -> *",
		"SELECT * FROM @rows AS r, #tmp":                                                            "statement @rows=r #tmp -> *",
		"SELECT SUM(a) OVER (PARTITION BY b ORDER BY c) s FROM t":                                   "statement t -> s",
	}
	for text, want := range cases {
		if got := describe(Read(Statements(text)[0])); got != want {
			t.Errorf("%s\n got %s\nwant %s", text, got, want)
		}
	}
}

// What can come next is known after every token: | marks the place.
func TestStates(t *testing.T) {
	cases := map[string]string{
		"SELECT |":                                 "select",
		"SELECT a FROM |":                          "from source",
		"SELECT a FROM dbo.|":                      "from source",
		"SELECT a FROM dbo.T |":                    "from",
		"SELECT a FROM dbo.T AS |":                 "from new",
		"SELECT a FROM dbo.T AS t |":               "from",
		"SELECT a FROM dbo.T t JOIN |":             "from source",
		"SELECT a FROM t JOIN u ON |":              "on",
		"SELECT a FROM t JOIN u ON a = b, |":       "from source",
		"SELECT a AS |":                            "select new",
		"SELECT CAST(a AS |":                       "select type",
		"SELECT TRY_CONVERT(|":                     "select type",
		"SELECT a FROM t WHERE a IN (|":            "where",
		"SELECT a FROM t ORDER BY |":               "order",
		"INSERT INTO t (|":                         "from list",
		"INSERT INTO t (a, |":                      "from list",
		"UPDATE |":                                 "from source",
		"UPDATE t SET |":                           "set",
		"DELETE FROM |":                            "from source",
		"USE |":                                    "use",
		"EXEC |":                                   "exec",
		"WITH x (|":                                "start new",
		"SELECT a FROM (|":                         "start",
		"SELECT a FROM (SELECT b FROM |":           "from source",
		"SELECT a FROM (SELECT b FROM u) AS |":     "from new",
		"SELECT a FROM (SELECT b FROM u) x JOIN |": "from source",
	}
	names := map[Clause]string{ClauseStart: "start", ClauseSelect: "select", ClauseFrom: "from", ClauseOn: "on", ClauseWhere: "where", ClauseOrder: "order", ClauseSet: "set", ClauseUse: "use", ClauseExec: "exec"}
	for text, want := range cases {
		reading := Read(Statements(strings.TrimSuffix(text, "|"))[0])
		state := reading.States[len(reading.States)-1]
		got := names[state.Clause]
		for _, flag := range []struct {
			on   bool
			name string
		}{{state.WantsSource, "source"}, {state.NewName, "new"}, {state.TypeName, "type"}, {state.ColumnList, "list"}} {
			if flag.on {
				got += " " + flag.name
			}
		}
		if got != want {
			t.Errorf("%s: %s, want %s", text, got, want)
		}
	}
}

// Nothing that somebody is in the middle of typing may stop the program.
func TestReadNeverFails(t *testing.T) {
	text := "WITH x (A) AS (SELECT TOP (5) a.[b c], CAST(d AS int) e FROM Db..T AS a (NOLOCK) CROSS APPLY f(1) g) UPDATE t SET a = 1 FROM x; MERGE a USING (SELECT 1) b (c) ON 1=1 WHEN MATCHED THEN UPDATE SET a=1;"
	for from := range len(text) {
		for to := from; to <= len(text); to++ {
			for _, statement := range Statements(text[from:to]) {
				reading := Read(statement)
				for i, state := range reading.States {
					if state.Block == nil {
						t.Fatal(fmt.Sprintf("%q: no state after token %d", text[from:to], i))
					}
				}
				for _, block := range reading.Blocks {
					for _, item := range block.Items {
						item.Name()
						item.Column()
						item.Star()
					}
				}
			}
		}
	}
}
