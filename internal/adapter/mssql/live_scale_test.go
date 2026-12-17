package mssql

import (
	"context"
	"database/sql"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

func median(durations []time.Duration) time.Duration {
	sorted := append([]time.Duration(nil), durations...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	return sorted[len(sorted)/2]
}

// createManyTables makes 5,000 tables of 20 columns, each with a primary key.
func createManyTables(t *testing.T, database *sql.DB) {
	t.Helper()
	var columns []string
	for i := 2; i <= 20; i++ {
		typ := []string{"int NULL", "nvarchar(50) NULL", "decimal(12,2) NULL", "datetime2(3) NULL"}[i%4]
		columns = append(columns, fmt.Sprintf("C%d %s", i, typ))
	}
	adminExec(t, database, `SET NOCOUNT ON; DECLARE @i int = 1, @s nvarchar(max);
WHILE @i <= 5000 BEGIN
  SET @s = N'CREATE TABLE dbo.T' + CAST(@i AS nvarchar(10)) + N' (C1 int NOT NULL CONSTRAINT PK_T' + CAST(@i AS nvarchar(10)) + N' PRIMARY KEY, `+strings.Join(columns, ", ")+`)';
  EXEC (@s); SET @i += 1;
END`)
}

// C8: 5,000 tables of 20 columns, and 300 databases. Correct results, and
// measurements recorded with no thresholds, including the cost of the second
// pass measured on its own.
func TestC8Scale(t *testing.T) {
	needLive(t)
	for _, version := range versions {
		t.Run(version.tag, func(t *testing.T) {
			ctx := withTimeout(t, 25*time.Minute)
			container, err := testkit.Start(ctx, testkit.StartOptions{Image: version.image, Tag: "c8-" + version.tag})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { container.Remove(context.Background()) })
			if err := container.WaitReady(ctx, 3*time.Minute); err != nil {
				t.Fatal(err)
			}
			logEngineBuild(t, container)
			master := admin(t, container, "master")
			setup := time.Now()
			adminExec(t, master, "CREATE DATABASE big")
			createManyTables(t, admin(t, container, "big"))
			for from := 1; from <= 300; from += 25 {
				adminExec(t, master, fmt.Sprintf(`SET NOCOUNT ON; DECLARE @i int = %d, @s nvarchar(max);
WHILE @i <= %d BEGIN
  SET @s = N'CREATE DATABASE db' + RIGHT(N'000' + CAST(@i AS nvarchar(10)), 3); EXEC (@s); SET @i += 1;
END`, from, from+24))
			}
			t.Logf("fixture built in %v", time.Since(setup).Round(time.Second))

			var opens []time.Duration
			var modelConn model.Conn
			for i := 0; i < 3; i++ {
				start := time.Now()
				adapterConn, err := New(Options{}).Open(withTimeout(t, time.Minute), profileFor("127.0.0.1", container.Port, "sa"), container.Password)
				if err != nil {
					t.Fatal(err)
				}
				opens = append(opens, time.Since(start))
				if modelConn != nil {
					modelConn.Close()
				}
				modelConn = adapterConn
			}
			adapterConn := modelConn.(*conn)
			conn := modelConn
			defer conn.Close()

			var servers []time.Duration
			var dbs []model.DatabaseEvidence
			for i := 0; i < 3; i++ {
				start := time.Now()
				_, dbs, err = conn.Server(withTimeout(t, time.Minute))
				if err != nil {
					t.Fatal(err)
				}
				servers = append(servers, time.Since(start))
			}
			if len(dbs) != 305 {
				t.Errorf("server listed %d databases, want 305 (4 system, big, 300)", len(dbs))
			}

			var namesT []time.Duration
			var listing model.NamesAndEdges
			var memStats runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&memStats)
			heapBefore := memStats.HeapAlloc
			for i := 0; i < 3; i++ {
				start := time.Now()
				var evidence model.ReadEvidence
				listing, evidence, err = conn.Names(withTimeout(t, 5*time.Minute), dbRef("big"))
				if err != nil || !evidence.PassesMatched {
					t.Fatalf("names: %v %v", err, evidence.Mismatch)
				}
				namesT = append(namesT, time.Since(start))
			}
			runtime.ReadMemStats(&memStats)
			tables := map[string]bool{}
			for _, object := range listing.Objects {
				if object.Key.Class == model.ClassTable && object.Schema == "dbo" {
					tables[object.Name] = true
				}
			}
			for i := 1; i <= 5000; i++ {
				if !tables[fmt.Sprintf("T%d", i)] {
					t.Fatalf("T%d missing", i)
				}
			}
			if len(tables) != 5000 || len(listing.Objects) != 10000 {
				t.Errorf("tables %d, objects %d", len(tables), len(listing.Objects))
			}

			// The second pass on its own: the same names sections, one pass and two.
			var secs []section
			if err := adapterConn.withSession(withTimeout(t, time.Minute), "big", func(ctx context.Context, session *sql.Conn) error {
				features, err := adapterConn.sessionFeatures(ctx, session)
				secs = namesSections(features)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			pass := map[int][]time.Duration{}
			rows := map[int]int{}
			for i := 0; i < 3; i++ {
				for _, passes := range []int{1, 2} {
					text := buildReadBatch(secs, passes, nil)
					start := time.Now()
					err := adapterConn.withSession(withTimeout(t, 5*time.Minute), "big", func(ctx context.Context, session *sql.Conn) error {
						sets, err := readAll(ctx, session, text)
						rows[passes] = 0
						for _, set := range sets {
							rows[passes] += len(set.rows)
						}
						return err
					})
					if err != nil {
						t.Fatal(err)
					}
					pass[passes] = append(pass[passes], time.Since(start))
				}
			}

			var detailT, smallDetailT []time.Duration
			key := mustFind(t, listing, "dbo", "T2500", model.ClassTable).Key
			for i := 0; i < 3; i++ {
				start := time.Now()
				objectDetail := readDetail(t, conn, "big", key)
				detailT = append(detailT, time.Since(start))
				if len(objectDetail.Columns) != 20 || objectDetail.Columns[19].Name != "C20" || objectDetail.Indexes[0].Name != "PK_T2500" {
					t.Errorf("detail of T2500: %d columns", len(objectDetail.Columns))
				}
			}
			// The whole database, as the core reads it: a few hundred at a time.
			var tableKeys []model.ObjectKey
			for _, object := range listing.Objects {
				if object.Key.Class == model.ClassTable {
					tableKeys = append(tableKeys, object.Key)
				}
			}
			wholeStart, readCount := time.Now(), 0
			for chunk := range slices.Chunk(tableKeys, model.MaxObjectsPerRead) {
				results, _, err := conn.Details(withTimeout(t, time.Minute), dbRef("big"), chunk)
				if err != nil {
					t.Fatal(err)
				}
				for i, result := range results {
					if result.Err != nil || !result.Evidence.PassesMatched || result.Detail.Object.Key != chunk[i] || len(result.Detail.Columns) != 20 {
						t.Fatalf("object %v: %v, %d columns", chunk[i], result.Err, len(result.Detail.Columns))
					}
					readCount++
				}
			}
			whole := time.Since(wholeStart)
			small := newDB(t, container, "")
			adminExec(t, admin(t, container, small), "CREATE TABLE dbo.S (C1 int NOT NULL PRIMARY KEY, C2 int NULL)")
			smallListing, _ := readNames(t, conn, small)
			smallKey := mustFind(t, smallListing, "dbo", "S", model.ClassTable).Key
			for i := 0; i < 3; i++ {
				start := time.Now()
				readDetail(t, conn, small, smallKey)
				smallDetailT = append(smallDetailT, time.Since(start))
			}
			var smallNames []time.Duration
			for i := 0; i < 3; i++ {
				start := time.Now()
				readNames(t, conn, "db150")
				smallNames = append(smallNames, time.Since(start))
			}

			t.Logf("C8 %s measurements (median of 3; all three in brackets):", version.tag)
			t.Logf("  open (login to master):                %v %v", median(opens), opens)
			t.Logf("  server unit, 305 databases:            %v %v", median(servers), servers)
			t.Logf("  names, 5,000 tables (10,000 objects):  %v %v", median(namesT), namesT)
			t.Logf("  names batch, one pass only:            %v %v (%d rows)", median(pass[1]), pass[1], rows[1])
			t.Logf("  names batch, two passes:               %v %v (%d rows)", median(pass[2]), pass[2], rows[2])
			t.Logf("  second pass cost:                      %v (%.0f%% of one pass)", median(pass[2])-median(pass[1]), 100*float64(median(pass[2])-median(pass[1]))/float64(median(pass[1])))
			t.Logf("  detail, one table in the big database: %v %v", median(detailT), detailT)
			t.Logf("  detail of all %d tables, %d at a time: %v", readCount, model.MaxObjectsPerRead, whole)
			t.Logf("  detail, one table in a small database: %v %v", median(smallDetailT), smallDetailT)
			t.Logf("  names, an empty database among 300:    %v %v", median(smallNames), smallNames)
			t.Logf("  heap after three big names reads:      %+d KiB (rough; includes garbage)", (int64(memStats.HeapAlloc)-int64(heapBefore))/1024)
			t.Logf("  names statement text:                  %d bytes", len(buildReadBatch(secs, 2, nil)))
		})
	}
}
