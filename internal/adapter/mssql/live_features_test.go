package mssql

import (
	"slices"
	"strings"
	"testing"

	"troth/internal/model"
	"troth/internal/testkit"
)

// featureFixture is one object whose detail must name certain features.
type featureFixture struct {
	object string   // dbo.<name>
	create []string // statements run as the administrator
	want   []string // NotShown sentences that must be present
}

// Features every supported version has.
var commonFeatures = []featureFixture{
	{
		object: "Temporal",
		create: []string{`CREATE TABLE dbo.Temporal (
			Id int NOT NULL CONSTRAINT PK_Temporal PRIMARY KEY,
			ValidFrom datetime2 GENERATED ALWAYS AS ROW START HIDDEN NOT NULL,
			ValidTo datetime2 GENERATED ALWAYS AS ROW END HIDDEN NOT NULL,
			PERIOD FOR SYSTEM_TIME (ValidFrom, ValidTo))
			WITH (SYSTEM_VERSIONING = ON (HISTORY_TABLE = dbo.TemporalHistory))`},
		want: []string{
			"Table is SYSTEM_VERSIONED with history table dbo.TemporalHistory and HISTORY_RETENTION_PERIOD = INFINITE.",
			"Column ValidFrom is GENERATED ALWAYS AS ROW START.",
			"Column ValidFrom is HIDDEN.",
			"Column ValidTo is GENERATED ALWAYS AS ROW END.",
		},
	},
	{
		object: "TemporalHistory",
		want:   []string{"Table is the history table of a system-versioned table."},
	},
	{
		object: "Cols",
		create: []string{
			`CREATE XML SCHEMA COLLECTION dbo.Schemas AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema"><xsd:element name="a" type="xsd:string"/></xsd:schema>'`,
			"CREATE RULE dbo.Positive AS @value > 0",
			"CREATE TABLE dbo.Parent (Id int NOT NULL CONSTRAINT PK_Parent PRIMARY KEY)",
			`CREATE TABLE dbo.Cols (
				Id int IDENTITY(1,1) NOT FOR REPLICATION NOT NULL CONSTRAINT PK_Cols PRIMARY KEY,
				S int SPARSE NULL,
				AllSparse xml COLUMN_SET FOR ALL_SPARSE_COLUMNS,
				G uniqueidentifier ROWGUIDCOL NOT NULL CONSTRAINT DF_Cols_G DEFAULT NEWID(),
				M varchar(20) MASKED WITH (FUNCTION = 'default()') NULL,
				X xml(DOCUMENT dbo.Schemas) NULL,
				R int NULL,
				ParentId int NULL CONSTRAINT FK_Cols_Parent REFERENCES dbo.Parent (Id) NOT FOR REPLICATION)`,
			"EXEC sp_bindrule 'dbo.Positive', 'dbo.Cols.R'",
			"ALTER TABLE dbo.Cols WITH NOCHECK ADD CONSTRAINT CK_Cols_Untrusted CHECK (R > 0)",
			"ALTER TABLE dbo.Cols ADD CONSTRAINT CK_Cols_Repl CHECK NOT FOR REPLICATION (R < 100)",
			"CREATE TRIGGER dbo.trg_Cols ON dbo.Cols AFTER INSERT NOT FOR REPLICATION AS SET NOCOUNT ON;",
			"EXEC sp_settriggerorder 'dbo.trg_Cols', 'First', 'INSERT'",
			"ALTER TABLE dbo.Cols SET (LOCK_ESCALATION = DISABLE)",
			"EXEC sp_tableoption 'dbo.Cols', 'large value types out of row', 1",
			"EXEC sp_tableoption 'dbo.Cols', 'table lock on bulk load', 1",
			"ALTER DATABASE CURRENT SET CHANGE_TRACKING = ON",
			"ALTER TABLE dbo.Cols ENABLE CHANGE_TRACKING",
		},
		want: []string{
			"Column Id's IDENTITY is NOT FOR REPLICATION.",
			"Column S is SPARSE.",
			"Column AllSparse is a COLUMN_SET FOR ALL_SPARSE_COLUMNS.",
			"Column G is ROWGUIDCOL.",
			"Column M is MASKED WITH (FUNCTION = 'default()').",
			"Column X is typed XML (DOCUMENT dbo.Schemas).",
			"Column R has the bound rule dbo.Positive.",
			"Foreign key FK_Cols_Parent is NOT FOR REPLICATION.",
			"Check constraint CK_Cols_Untrusted is not trusted by the server.",
			"Check constraint CK_Cols_Repl is NOT FOR REPLICATION.",
			"Trigger trg_Cols is NOT FOR REPLICATION.",
			"Trigger trg_Cols is set to fire first for INSERT.",
			"Table has LOCK_ESCALATION = DISABLE.",
			"Table has the 'large value types out of row' option set.",
			"Table has the 'table lock on bulk load' option set.",
			"Table has CHANGE_TRACKING enabled.",
		},
	},
	{
		// A separate table: a compressed index is not allowed on a table with
		// sparse columns.
		object: "Tuned",
		create: []string{
			"CREATE TABLE dbo.Tuned (G uniqueidentifier NOT NULL, V int NULL)",
			`CREATE UNIQUE INDEX UX_Tuned_G ON dbo.Tuned (G) WITH (FILLFACTOR = 80, PAD_INDEX = ON, IGNORE_DUP_KEY = ON,
				ALLOW_ROW_LOCKS = OFF, ALLOW_PAGE_LOCKS = OFF, OPTIMIZE_FOR_SEQUENTIAL_KEY = ON, STATISTICS_NORECOMPUTE = ON, DATA_COMPRESSION = PAGE)`,
		},
		want: []string{
			"Index UX_Tuned_G has FILLFACTOR = 80.",
			"Index UX_Tuned_G has PAD_INDEX = ON.",
			"Index UX_Tuned_G has IGNORE_DUP_KEY = ON.",
			"Index UX_Tuned_G has ALLOW_ROW_LOCKS = OFF.",
			"Index UX_Tuned_G has ALLOW_PAGE_LOCKS = OFF.",
			"Index UX_Tuned_G has OPTIMIZE_FOR_SEQUENTIAL_KEY = ON.",
			"Index UX_Tuned_G has STATISTICS_NORECOMPUTE = ON.",
			"Index UX_Tuned_G uses DATA_COMPRESSION = PAGE.",
		},
	},
	{
		object: "Padded",
		create: []string{"SET ANSI_PADDING OFF; CREATE TABLE dbo.Padded (V varchar(10) NULL); SET ANSI_PADDING ON;"},
		want:   []string{"Column V was created with ANSI_PADDING OFF."},
	},
	{
		object: "OldNulls",
		create: []string{"SET ANSI_NULLS OFF; CREATE TABLE dbo.OldNulls (Id int NULL); SET ANSI_NULLS ON;"},
		want:   []string{"Table was created with ANSI_NULLS OFF."},
	},
	{
		// Finding 4: the columns of XML and spatial indexes are parts.
		object: "Shapes",
		create: []string{
			"CREATE TABLE dbo.Shapes (Id int NOT NULL CONSTRAINT PK_Shapes PRIMARY KEY, Doc xml NULL, Area geometry NULL)",
			"CREATE PRIMARY XML INDEX PXML_Shapes ON dbo.Shapes (Doc)",
			"CREATE XML INDEX SXML_Shapes ON dbo.Shapes (Doc) USING XML INDEX PXML_Shapes FOR PATH",
			"CREATE SPATIAL INDEX SP_Shapes ON dbo.Shapes (Area) USING GEOMETRY_GRID WITH (BOUNDING_BOX = (0, 0, 100.5, 100), GRIDS = (LOW, MEDIUM, HIGH, MEDIUM), CELLS_PER_OBJECT = 32)",
			"CREATE SPATIAL INDEX SA_Shapes ON dbo.Shapes (Area) USING GEOMETRY_AUTO_GRID WITH (BOUNDING_BOX = (0, 0, 10, 10))",
		},
		want: []string{
			"Index PXML_Shapes is a PRIMARY XML index.",
			"Index SXML_Shapes is a secondary XML index USING XML INDEX PXML_Shapes FOR PATH.",
			"Index SP_Shapes is a spatial index with USING GEOMETRY_GRID, BOUNDING_BOX = (0, 0, 100.5, 100), GRIDS = (LOW, MEDIUM, HIGH, MEDIUM), CELLS_PER_OBJECT = 32.",
			"Index SA_Shapes is a spatial index with USING GEOMETRY_AUTO_GRID, BOUNDING_BOX = (0, 0, 10, 10), CELLS_PER_OBJECT = 8.",
		},
	},
	{
		// Finding 7: a partitioned heap has an index_columns row for index 0,
		// which made its detail fail to decode.
		object: "PartHeap",
		create: []string{
			"CREATE PARTITION FUNCTION pf_Feature (int) AS RANGE LEFT FOR VALUES (10, 20)",
			"CREATE PARTITION SCHEME ps_Feature AS PARTITION pf_Feature ALL TO ([PRIMARY])",
			"CREATE TABLE dbo.PartHeap (Id int NOT NULL, V int NULL) ON ps_Feature (Id)",
		},
		want: []string{"Table is partitioned by partition scheme ps_Feature on (Id)."},
	},
	{
		object: "PartIndexed",
		create: []string{
			"CREATE TABLE dbo.PartIndexed (Id int NOT NULL, V int NULL) ON ps_Feature (Id)",
			"CREATE INDEX IX_PartIndexed_V ON dbo.PartIndexed (V) ON ps_Feature (Id)",
		},
		want: []string{
			"Table is partitioned by partition scheme ps_Feature on (Id).",
			"Index IX_PartIndexed_V is partitioned by partition scheme ps_Feature on (Id).",
		},
	},
	{
		object: "Packed",
		create: []string{"CREATE TABLE dbo.Packed (Id int NULL) WITH (DATA_COMPRESSION = ROW)"},
		want:   []string{"Table uses DATA_COMPRESSION = ROW."},
	},
	{
		object: "Person",
		create: []string{"CREATE TABLE dbo.Person (Id int NULL) AS NODE"},
		want:   []string{"Table is a graph AS NODE table."},
	},
	{
		object: "Knows",
		create: []string{"CREATE TABLE dbo.Knows AS EDGE"},
		want:   []string{"Table is a graph AS EDGE table."},
	},
}

// Features only SQL Server 2022 has.
var features2022 = []featureFixture{
	{
		object: "Ledgered",
		create: []string{"CREATE TABLE dbo.Ledgered (Id int NULL) WITH (LEDGER = ON (APPEND_ONLY = ON))"},
		want:   []string{"Table is a ledger table (APPEND_ONLY_LEDGER_TABLE)."},
	},
	{
		// Finding 10: the order is in the catalog on 2019 too, but only 2022
		// can create an ordered columnstore index.
		object: "Facts",
		create: []string{
			"CREATE TABLE dbo.Facts (A int NULL, B int NULL)",
			"CREATE CLUSTERED COLUMNSTORE INDEX CCI_Facts ON dbo.Facts ORDER (B, A)",
		},
		want: []string{"Index CCI_Facts is a columnstore index ORDER (B, A)."},
	},
}

// Findings 4, 7, 9 and 10: every feature the catalog records and the fields
// cannot show is named in NotShown, on every supported version.
func TestFeaturesAreNamedNotLost(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		fixtures := commonFeatures
		if strings.HasSuffix(t.Name(), "/2022") {
			fixtures = append(slices.Clone(commonFeatures), features2022...)
		} else {
			t.Log("ledger tables and ordered columnstore indexes cannot be created on this version; their NotShown lines are proven on 2022 only")
		}
		dbName := newDB(t, container, "")
		adminDB := admin(t, container, dbName)
		for _, fixture := range fixtures {
			adminExec(t, adminDB, fixture.create...)
		}
		conn := openSA(t, container)
		listing, _ := readNames(t, conn, dbName)

		for _, fixture := range fixtures {
			detail := readDetail(t, conn, dbName, mustFind(t, listing, "dbo", fixture.object, model.ClassTable).Key)
			for _, sentence := range fixture.want {
				if !slices.Contains(detail.NotShown, sentence) {
					t.Errorf("%s: NotShown lacks %q; it has:\n  %s", fixture.object, sentence, strings.Join(detail.NotShown, "\n  "))
				}
			}
			t.Logf("%s NotShown:\n  %s", fixture.object, strings.Join(detail.NotShown, "\n  "))
		}

		shapes := readDetail(t, conn, dbName, mustFind(t, listing, "dbo", "Shapes", model.ClassTable).Key)
		checkIndexParts(t, shapes, "PXML_Shapes", "XML", "Doc")
		checkIndexParts(t, shapes, "SXML_Shapes", "XML", "Doc")
		checkIndexParts(t, shapes, "SP_Shapes", "SPATIAL", "Area")
		indexed := readDetail(t, conn, dbName, mustFind(t, listing, "dbo", "PartIndexed", model.ClassTable).Key)
		checkIndexParts(t, indexed, "IX_PartIndexed_V", "NONCLUSTERED", "V")
	})
}

// checkIndexParts requires the index to have this engine type and parts.
func checkIndexParts(t *testing.T, detail model.ObjectDetail, name, engineType string, columns ...string) {
	t.Helper()
	for _, index := range detail.Indexes {
		if index.Name != name {
			continue
		}
		var got []string
		for _, part := range index.Parts {
			got = append(got, part.Text)
		}
		if index.Type != engineType || !slices.Equal(got, columns) {
			t.Errorf("index %s: type %q parts %v, want %q %v", name, index.Type, got, engineType, columns)
		}
		return
	}
	t.Errorf("index %s is not in the detail", name)
}

// A memory-optimized table needs its own filegroup, so it has its own test.
func TestMemoryOptimizedTableIsNamed(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminExec(t, admin(t, container, "master"),
			"ALTER DATABASE ["+dbName+"] ADD FILEGROUP mo CONTAINS MEMORY_OPTIMIZED_DATA",
			"ALTER DATABASE ["+dbName+"] ADD FILE (NAME = N'mo', FILENAME = N'/var/opt/mssql/data/"+dbName+"_mo') TO FILEGROUP mo")
		adminExec(t, admin(t, container, dbName),
			"CREATE TABLE dbo.Mem (Id int NOT NULL CONSTRAINT PK_Mem PRIMARY KEY NONCLUSTERED HASH WITH (BUCKET_COUNT = 1024)) WITH (MEMORY_OPTIMIZED = ON, DURABILITY = SCHEMA_ONLY)")
		conn := openSA(t, container)
		listing, _ := readNames(t, conn, dbName)

		detail := readDetail(t, conn, dbName, mustFind(t, listing, "dbo", "Mem", model.ClassTable).Key)

		for _, want := range []string{
			"Table is MEMORY_OPTIMIZED with DURABILITY = SCHEMA_ONLY.",
			"Index PK_Mem has BUCKET_COUNT = 1024.",
		} {
			if !slices.Contains(detail.NotShown, want) {
				t.Errorf("NotShown lacks %q: %q", want, detail.NotShown)
			}
		}
		checkIndexParts(t, detail, "PK_Mem", "NONCLUSTERED HASH", "Id")
	})
}

// An ordinary table, view, procedure and sequence have nothing left over:
// default settings must not produce NotShown lines.
func TestOrdinaryObjectsHaveNothingNotShown(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminExec(t, admin(t, container, dbName),
			"CREATE TABLE dbo.Parent (Id int IDENTITY(1,1) NOT NULL CONSTRAINT PK_Parent PRIMARY KEY)",
			`CREATE TABLE dbo.Plain (
				Id int NOT NULL CONSTRAINT PK_Plain PRIMARY KEY,
				Name nvarchar(50) NULL CONSTRAINT DF_Plain_Name DEFAULT N'x',
				Body varchar(max) NULL,
				Total AS (Id * 2) PERSISTED,
				ParentId int NULL CONSTRAINT FK_Plain_Parent REFERENCES dbo.Parent (Id),
				CONSTRAINT CK_Plain_Id CHECK (Id > 0))`,
			"CREATE INDEX IX_Plain_Name ON dbo.Plain (Name) INCLUDE (ParentId) WHERE Name IS NOT NULL",
			"CREATE TRIGGER dbo.trg_Plain ON dbo.Plain AFTER UPDATE AS SET NOCOUNT ON;",
			"CREATE VIEW dbo.vPlain AS SELECT Id, Name FROM dbo.Plain",
			"CREATE PROCEDURE dbo.pPlain @Id int, @Name nvarchar(50) OUTPUT AS SET NOCOUNT ON;",
			"CREATE SEQUENCE dbo.sPlain AS int START WITH 1 INCREMENT BY 1")
		conn := openSA(t, container)
		listing, _ := readNames(t, conn, dbName)

		for _, object := range []struct {
			name  string
			class model.Class
		}{
			{"Parent", model.ClassTable}, {"Plain", model.ClassTable}, {"vPlain", model.ClassView},
			{"pPlain", model.ClassProcedure}, {"sPlain", model.ClassSequence},
		} {
			detail := readDetail(t, conn, dbName, mustFind(t, listing, "dbo", object.name, object.class).Key)
			if len(detail.NotShown) != 0 {
				t.Errorf("%s: NotShown should be empty, got %q", object.name, detail.NotShown)
			}
		}
	})
}

// Finding 8: a sequence's structure is in Properties, in the engine's words,
// and drawing values from it does not make the passes differ.
func TestSequenceProperties(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminDB := admin(t, container, dbName)
		adminExec(t, adminDB,
			"CREATE TYPE dbo.Counter FROM int",
			"CREATE SEQUENCE dbo.Stepped AS bigint START WITH 10 INCREMENT BY 5 MINVALUE 0 MAXVALUE 1000 CYCLE CACHE 20",
			"CREATE SEQUENCE dbo.Plain AS decimal(12,0) START WITH 1 INCREMENT BY 1 NO CACHE",
			"CREATE SEQUENCE dbo.Typed AS dbo.Counter",
			"DECLARE @v bigint = NEXT VALUE FOR dbo.Stepped")
		conn := openSA(t, container)
		listing, _ := readNames(t, conn, dbName)

		want := map[string][]model.Property{
			"Stepped": {
				{Name: "data type", Value: "bigint"}, {Name: "start", Value: "10"}, {Name: "increment", Value: "5"},
				{Name: "minimum", Value: "0"}, {Name: "maximum", Value: "1000"}, {Name: "cycle", Value: "CYCLE"}, {Name: "cache", Value: "CACHE 20"},
			},
			"Plain": {
				{Name: "data type", Value: "decimal(12,0)"}, {Name: "start", Value: "1"}, {Name: "increment", Value: "1"},
				{Name: "minimum", Value: "-999999999999"}, {Name: "maximum", Value: "999999999999"}, {Name: "cycle", Value: "NO CYCLE"}, {Name: "cache", Value: "NO CACHE"},
			},
			"Typed": {
				{Name: "data type", Value: "dbo.Counter"}, {Name: "start", Value: "-2147483648"}, {Name: "increment", Value: "1"},
				{Name: "minimum", Value: "-2147483648"}, {Name: "maximum", Value: "2147483647"}, {Name: "cycle", Value: "NO CYCLE"}, {Name: "cache", Value: "CACHE"},
			},
		}
		for name, properties := range want {
			detail := readDetail(t, conn, dbName, mustFind(t, listing, "dbo", name, model.ClassSequence).Key)
			if !slices.Equal(detail.Properties, properties) {
				t.Errorf("%s properties:\n got %v\nwant %v", name, detail.Properties, properties)
			}
		}
	})
}

// Finding 11: a table type's key and check are marked as shipped by
// Microsoft (seen on 2019 and 2022), so they are not listed as names without
// a parent; the not-read list counts the table type itself and not its
// constraints.
func TestTableTypeConstraintsAreNotOrphans(t *testing.T) {
	forVersions(t, func(t *testing.T, container *testkit.Container) {
		dbName := newDB(t, container, "")
		adminExec(t, admin(t, container, dbName),
			"CREATE TYPE dbo.Keys AS TABLE (Id int NOT NULL PRIMARY KEY, C int CHECK (C > 0))")
		conn := openSA(t, container)

		listing, _ := readNames(t, conn, dbName)

		for _, object := range listing.Objects {
			if object.Key.Class == model.ClassConstraint {
				t.Errorf("a table type's constraint %s is listed without its parent", object.Name)
			}
		}
		counts := map[string]int{}
		for _, kind := range listing.NotRead {
			counts[kind.Kind] = kind.Count
		}
		if counts["user-defined table types"] != 1 || counts["objects marked as shipped by Microsoft"] != 0 {
			t.Errorf("not read: %v, want one table type and no shipped objects", counts)
		}
	})
}
